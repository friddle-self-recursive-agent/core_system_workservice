package main

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/surfacebridge"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"os"
)

// findConnectorOpsObject reads the ConnectorOps declaration used for Pull host
// startup (global first, then any scope by exact name).
func findConnectorOpsObject(ctx context.Context, repo repository.Repository, connector string) (*repository.Object, error) {
	if repo == nil {
		return nil, fmt.Errorf("文档库未装配")
	}
	connector = strings.TrimSpace(connector)
	if connector == "" {
		return nil, fmt.Errorf("连接器名为空")
	}
	if obj, err := repo.Get(ctx, schemelib.KindConnectorOps, "global", connector); err == nil && obj != nil {
		return obj, nil
	}
	rows, err := repo.List(ctx, schemelib.KindConnectorOps, "")
	if err != nil {
		return nil, err
	}
	var found *repository.Object
	for _, obj := range rows {
		if obj == nil || obj.Name != connector {
			continue
		}
		if found != nil {
			return nil, fmt.Errorf("ConnectorOps %s 在多个作用域中同名", connector)
		}
		found = obj
	}
	if found == nil {
		return nil, fmt.Errorf("ConnectorOps %s 不在册", connector)
	}
	return found, nil
}

type connectorPullSpec struct {
	Spec struct {
		Config map[string]any `yaml:"config"`
		Remote struct {
			Provider string `yaml:"provider"`
		} `yaml:"remote"`
	} `yaml:"spec"`
}

func surfaceBridgeBinary(config map[string]any, fallback string) string {
	if s, ok := config["surfaceBridgeBinary"].(string); ok && strings.TrimSpace(s) != "" {
		return strings.TrimSpace(s)
	}
	if s, ok := config["binary"].(string); ok && strings.Contains(strings.ToLower(s), "surface-bridge") {
		return strings.TrimSpace(s)
	}
	return fallback
}

// surfacePullStarter returns the Bridge callback that starts
// `connectops-surface-bridge --stdio` through the connector's machine channel
// when no reverse host is online. Machine binding comes from the surface's
// Provider or ConnectorOps spec.remote.provider; no Provider runs locally.
func surfacePullStarter(repo repository.Repository, secrets secretResolver) func(context.Context, string, string) (surfacebridge.FrameConn, func(), error) {
	return func(ctx context.Context, connector, provider string) (surfacebridge.FrameConn, func(), error) {
		obj, err := findConnectorOpsObject(ctx, repo, connector)
		if err != nil {
			return nil, nil, err
		}
		var doc connectorPullSpec
		if err := yaml.Unmarshal(obj.Content, &doc); err != nil {
			return nil, nil, fmt.Errorf("ConnectorOps 声明不可解析")
		}
		provider = strings.TrimSpace(provider)
		if provider == "" {
			provider = strings.TrimSpace(doc.Spec.Remote.Provider)
		}
		binary := surfaceBridgeBinary(doc.Spec.Config, "connectops-surface-bridge")
		args := []string{"--stdio", "--connector", connector}
		if provider != "" {
			args = append(args, "--provider", provider)
		}
		if obj.ResourceVersion > 0 {
			args = append(args, "--revision", strconv.FormatInt(obj.ResourceVersion, 10))
		}
		if provider != "" {
			if secrets == nil {
				return nil, nil, fmt.Errorf("秘密库未装配，无法解析 machine Provider")
			}
			channel, err := machineRuntimeChannel(ctx, repo, secrets, provider, binary)
			if err != nil {
				return nil, nil, err
			}
			stream, err := channel.Stdio(ctx, args)
			if err != nil {
				return nil, nil, err
			}
			return surfacebridge.NewStdioFrameConn(stream, stream, stream), func() { _ = stream.Close() }, nil
		}
		proc, err := startLocalSurfaceHost(ctx, binary, args)
		if err != nil {
			return nil, nil, err
		}
		return surfacebridge.NewStdioFrameConn(proc, proc, proc), func() { _ = proc.Close() }, nil
	}
}

type localStdioProcess struct {
	stdin  io.WriteCloser
	stdout io.ReadCloser
	cmd    *exec.Cmd
	once   sync.Once
}

func startLocalSurfaceHost(ctx context.Context, binary string, args []string) (*localStdioProcess, error) {
	cmd := exec.CommandContext(ctx, binary, args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = os.Stderr // 宿主诊断日志（适配器错误/输入链路）随 cored stderr 可见——不能没人收
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &localStdioProcess{stdin: stdin, stdout: stdout, cmd: cmd}, nil
}

func (p *localStdioProcess) Read(b []byte) (int, error)  { return p.stdout.Read(b) }
func (p *localStdioProcess) Write(b []byte) (int, error) { return p.stdin.Write(b) }
func (p *localStdioProcess) Close() error {
	p.once.Do(func() {
		_ = p.stdin.Close()
		_ = p.stdout.Close()
		if p.cmd != nil && p.cmd.Process != nil {
			_ = p.cmd.Process.Kill()
			_ = p.cmd.Wait()
		}
	})
	return nil
}

// startSurfacePullHosts attaches the Pull starter to a Bridge. Called from
// initSurfaces after the repository/secrets are available.
func startSurfacePullHosts(bridge *surfacebridge.Bridge, repo repository.Repository, secrets secretResolver) {
	if bridge == nil {
		return
	}
	bridge.SetPullStarter(surfacePullStarter(repo, secrets))
}
