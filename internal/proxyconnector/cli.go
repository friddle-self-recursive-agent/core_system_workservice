package proxyconnector

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"slices"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// A declaration can enable the fixed protocol. It cannot supply a binary path or arguments.
func Registered(raw []byte) bool {
	var doc schemelib.SpecDocument[schemelib.ConnectorOpsSpec]
	if yaml.Unmarshal(raw, &doc) != nil {
		return false
	}
	s := doc.Spec
	return (s.Enabled == nil || *s.Enabled) && s.Workservice == "mihomo" && s.Mode == schemelib.ConnectorOpsSpecModeCli && slices.Contains(s.Ops, "ensure") &&
		s.Config[schemelib.ProxyConnectorFieldBinary] == Command && s.Config[schemelib.ProxyConnectorFieldProtocol] == Protocol
}

type Start func(context.Context, Source, string, func(Result) error) (Result, error)

func Runner() (Start, error) {
	path, err := exec.LookPath(Command)
	if err != nil {
		return nil, errors.New("当前主机未安装 connectops-mihomo CLI")
	}
	return runner(path), nil
}

func runner(path string) Start {
	return func(ctx context.Context, s Source, secret string, publish func(Result) error) (Result, error) {
		var result Result
		if err := s.Validate(); err != nil {
			return result, err
		}
		if err := ctx.Err(); err != nil {
			return result, err
		}
		// Keep the process alive long enough to roll back after a cancelled request.
		control, cancel := context.WithTimeout(context.WithoutCancel(ctx), 260*time.Second)
		defer cancel()
		cmd := exec.CommandContext(control, path, "ensure")
		for _, k := range []string{"PATH", "HOME", "LANG", "USER", "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS", "DOCKER_HOST", "DOCKER_CONFIG", "TMPDIR"} {
			if v, ok := os.LookupEnv(k); ok {
				cmd.Env = append(cmd.Env, k+"="+v)
			}
		}
		cmd.WaitDelay = 2 * time.Second
		in, err := cmd.StdinPipe()
		if err != nil {
			return result, err
		}
		defer in.Close()
		out, err := cmd.StdoutPipe()
		if err != nil {
			return result, err
		}
		if err = cmd.Start(); err != nil {
			return result, errors.New("代理工具启动失败")
		}
		stop := context.AfterFunc(ctx, func() { in.Close() })
		defer stop()
		enc := json.NewEncoder(in)
		// Subscription data must not reach argv, the environment, logs or Provider objects.
		err = enc.Encode(schemelib.ProxyEnsureRequest{Source: schemelib.ProxySource(s), Subscription: secret})
		if err == nil {
			dec := json.NewDecoder(io.LimitReader(out, 4096))
			dec.DisallowUnknownFields()
			err = dec.Decode(&result)
		}
		if err != nil || result.Endpoint != s.Endpoint() || result.Count < 1 || result.Count > 4096 {
			err = errors.New("代理工具未返回有效的已验证地址")
		} else if err = ctx.Err(); err == nil {
			err = publish(result)
		}
		ackErr := enc.Encode(schemelib.ProxyConfirmation{Commit: err == nil})
		in.Close()
		waitErr := cmd.Wait()
		if err != nil {
			return Result{}, err
		}
		if waitErr != nil || ackErr != nil {
			return Result{}, errors.New("代理工具无法确认配置，请检查代理状态")
		}
		return result, nil
	}
}
