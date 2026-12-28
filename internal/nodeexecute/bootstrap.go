package nodeexecute

import (
	"context"
	"fmt"
	"regexp"
	"strings"
)

type BootstrapSpec struct {
	Checks      []BootstrapCheck `json:"checks" yaml:"checks"`
	Initializer BootstrapAgent   `json:"initializer" yaml:"initializer"`
}

type BootstrapCheck struct {
	Name    string `json:"name" yaml:"name"`
	Command string `json:"command,omitempty" yaml:"command,omitempty"`
	Image   string `json:"image,omitempty" yaml:"image,omitempty"`
	Install string `json:"install,omitempty" yaml:"install,omitempty"`
}

type BootstrapAgent struct {
	AgentWorkRef string `json:"agentWorkRef,omitempty" yaml:"agentWorkRef,omitempty"`
	AgentRef     string `json:"agentRef" yaml:"agentRef"`
	Connector    string `json:"connector" yaml:"connector"`
	Prompt       string `json:"prompt" yaml:"prompt"`
}

type BootstrapReport struct {
	Missing []BootstrapGap `json:"missing"`
}

type BootstrapGap struct {
	Name          string `json:"name"`
	Kind          string `json:"kind"`
	CanInitialize bool   `json:"canInitialize"`
}

var (
	bootstrapName    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)
	bootstrapCommand = regexp.MustCompile(`^[a-zA-Z0-9_/][a-zA-Z0-9_./-]*$`)
)

func (s BootstrapSpec) Validate() error {
	requireAgent := s.Initializer != (BootstrapAgent{})
	for _, check := range s.Checks {
		requireAgent = requireAgent || strings.TrimSpace(check.Install) != ""
	}
	if len(s.Checks) == 0 || requireAgent && (strings.TrimSpace(s.Initializer.AgentRef) == "" ||
		strings.TrimSpace(s.Initializer.Connector) == "" || strings.TrimSpace(s.Initializer.Prompt) == "") {
		return fmt.Errorf("bootstrap 需要检查项及初始化 Agent 引用、连接器和 prompt")
	}
	seen := map[string]bool{}
	for _, check := range s.Checks {
		if !bootstrapName.MatchString(check.Name) || seen[check.Name] ||
			(check.Command == "") == (check.Image == "") ||
			(check.Command != "" && !bootstrapCommand.MatchString(check.Command)) ||
			(check.Image != "" && !validImageRef(check.Image)) {
			return fmt.Errorf("bootstrap 检查项需要唯一名称和有效的命令或镜像")
		}
		seen[check.Name] = true
	}
	return nil
}

type BootstrapShell func(context.Context, string) ([]byte, error)

// ProbeBootstrap checks the machine with its POSIX shell even before any worker is installed.
func ProbeBootstrap(ctx context.Context, spec BootstrapSpec, shell BootstrapShell) (BootstrapReport, error) {
	report := BootstrapReport{Missing: []BootstrapGap{}}
	probe := strings.Builder{}
	probe.WriteString("set -eu\n")
	checks := make(map[string]BootstrapCheck, len(spec.Checks))
	for _, check := range spec.Checks {
		checks[check.Name] = check
		fmt.Fprintf(&probe, "if ! %s >/dev/null 2>&1; then printf '%%s\\n' '%s'; fi\n", check.condition(), check.Name)
	}
	const probeEnd = "_bootstrap_complete"
	fmt.Fprintf(&probe, "printf '%%s\\n' '%s'\n", probeEnd)
	out, err := shell(ctx, probe.String())
	if err != nil {
		return report, err
	}
	lines := strings.Fields(string(out))
	if len(lines) == 0 || lines[len(lines)-1] != probeEnd {
		return report, fmt.Errorf("bootstrap 前置探测未完成")
	}
	for _, line := range lines[:len(lines)-1] {
		check, found := checks[line]
		if !found {
			return report, fmt.Errorf("bootstrap 收到不可识别的检查项")
		}
		delete(checks, line)
		kind := "command"
		if check.Image != "" {
			kind = "image"
		}
		report.Missing = append(report.Missing, BootstrapGap{Name: line, Kind: kind, CanInitialize: strings.TrimSpace(check.Install) != ""})
	}
	return report, nil
}

// InitializeBootstrap applies only the declared remedies for dependencies missing on a fresh probe.
func InitializeBootstrap(ctx context.Context, spec BootstrapSpec, shell BootstrapShell) (BootstrapReport, error) {
	report, err := ProbeBootstrap(ctx, spec, shell)
	if err != nil || len(report.Missing) == 0 {
		return report, err
	}
	gaps := map[string]bool{}
	for _, gap := range report.Missing {
		if !gap.CanInitialize {
			return report, fmt.Errorf("bootstrap 缺检查项 %s 的初始化动作", gap.Name)
		}
		gaps[gap.Name] = true
	}
	for _, check := range spec.Checks {
		if gaps[check.Name] {
			script := fmt.Sprintf("set -eu\nif %s >/dev/null 2>&1; then exit 0; fi\n%s\n", check.condition(), check.Install)
			if _, err := shell(ctx, script); err != nil {
				return report, fmt.Errorf("bootstrap 检查项 %s 初始化失败: %w", check.Name, err)
			}
		}
	}
	return ProbeBootstrap(ctx, spec, shell)
}

func (c BootstrapCheck) condition() string {
	if strings.Contains(c.Command, "/") {
		return "{ test -f '" + c.Command + "' && test -x '" + c.Command + "'; }"
	}
	if c.Command != "" {
		return "command -v '" + c.Command + "'"
	}
	return "docker image inspect '" + c.Image + "'"
}
