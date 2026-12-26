package surfaces

import (
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"
)

// Policy is the control-plane policy for remote surfaces. Zero value is not
// safe: use DefaultPolicy() and override explicit fields.
type Policy struct {
	Enabled                bool
	AllowedKinds           []string
	TTL                    time.Duration
	TicketTTL              time.Duration
	MaxActivePerRun        int
	DefaultControlMode     string
	SingleController       bool
	AllowTakeover          bool
	OpenModeDefault        string
	AutoPopup              string // never | trusted | any
	RequireUserGesture     bool
	AllowedExternalSchemes []string
	AllowOrigins           []string
	BlockPrivateNetwork    bool
	DisplayDestination     bool
	ExternalAutoPopup      bool
	MaxTitleChars          int
}

// DefaultPolicy returns the fail-closed built-in policy: card-first, external
// connectors never auto-popup, https-only external links, no private targets.
func DefaultPolicy() Policy {
	return Policy{
		Enabled:                true,
		AllowedKinds:           append([]string(nil), Kinds...),
		TTL:                    time.Hour,
		TicketTTL:              time.Hour,
		MaxActivePerRun:        4,
		DefaultControlMode:     ControlObserve,
		SingleController:       true,
		AllowTakeover:          true,
		OpenModeDefault:        "card",
		AutoPopup:              "trusted",
		RequireUserGesture:     true,
		AllowedExternalSchemes: []string{"https"},
		BlockPrivateNetwork:    true,
		DisplayDestination:     true,
		MaxTitleChars:          160,
	}
}

// kindAllowed checks the policy allow-list.
func (p Policy) kindAllowed(kind string) bool {
	if len(p.AllowedKinds) == 0 {
		return KindAllowed(kind)
	}
	for _, k := range p.AllowedKinds {
		if k == kind {
			return true
		}
	}
	return false
}

// normalizeTrust turns empty trust into the conservative default.
func normalizeTrust(trustLevel, connector string) string {
	switch strings.ToLower(strings.TrimSpace(trustLevel)) {
	case "trusted", "external":
		return strings.ToLower(strings.TrimSpace(trustLevel))
	}
	if strings.TrimSpace(connector) != "" {
		return "external"
	}
	return "trusted"
}

// effectivePolicy evaluates the presentation decision for a request.
func (p Policy) effectivePolicy(req Request, trustLevel string) (PolicyView, error) {
	mode := strings.TrimSpace(p.OpenModeDefault)
	if mode == "" {
		mode = "card"
	}
	switch mode {
	case "card", "modal", "newTab", "deny":
	default:
		return PolicyView{}, Errorf("policy_denied", "策略 open.default 不在 card|modal|newTab|deny")
	}
	if mode == "deny" {
		return PolicyView{}, Errorf("policy_denied", "当前策略禁止打开远程界面")
	}
	auto := false
	switch strings.TrimSpace(p.AutoPopup) {
	case "any":
		auto = trustLevel == "trusted" || trustLevel == "external"
	case "trusted":
		auto = trustLevel == "trusted"
	}
	if trustLevel == "external" && !p.ExternalAutoPopup {
		auto = false
	}
	// Link surfaces only ever open via an explicit user click / redirect.
	if req.Kind == KindLink {
		auto = false
		if mode == "modal" {
			mode = "card"
		}
	}
	allowExternal := req.Kind == KindLink && p.externalLinkAllowed(req.Target)
	return PolicyView{OpenMode: mode, AutoPopup: auto, AllowExternalOpen: allowExternal}, nil
}

// externalLinkAllowed reports whether target passes the outbound link policy.
func (p Policy) externalLinkAllowed(target string) bool {
	return ValidateLinkTarget(target, p) == nil
}

// ValidateLinkTarget enforces scheme/origin/private-network rules for remote
// open-page requests. The URL itself is never returned to public read faces.
func ValidateLinkTarget(target string, policy Policy) error {
	raw := strings.TrimSpace(target)
	if raw == "" {
		return Errorf("policy_denied", "外跳目标为空")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return Errorf("policy_denied", "外跳目标不是合法的绝对 URL")
	}
	scheme := strings.ToLower(u.Scheme)
	allowed := false
	for _, s := range policy.AllowedExternalSchemes {
		if strings.EqualFold(s, scheme) {
			allowed = true
			break
		}
	}
	if !allowed {
		return Errorf("policy_denied", fmt.Sprintf("外跳协议 %s 不在允许列表", scheme))
	}
	if u.User != nil {
		return Errorf("policy_denied", "外跳 URL 不允许内嵌凭据")
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return Errorf("policy_denied", "外跳目标缺少主机名")
	}
	if policy.BlockPrivateNetwork && isPrivateHost(host) {
		return Errorf("policy_denied", "不允许跳转私有网段或回环地址")
	}
	if len(policy.AllowOrigins) > 0 && !originAllowed(host, policy.AllowOrigins) {
		return Errorf("policy_denied", "外跳来源不在允许列表")
	}
	return nil
}

func originAllowed(host string, allow []string) bool {
	for _, item := range allow {
		item = strings.ToLower(strings.TrimSpace(item))
		if item == "" {
			continue
		}
		if host == item {
			return true
		}
		if strings.HasPrefix(item, "*.") && strings.HasSuffix(host, item[1:]) && host != item[2:] {
			return true
		}
	}
	return false
}

func isPrivateHost(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
			return true
		}
		return false
	}
	return false
}

// sanitizeTitle trims and bounds a title.
func (p Policy) sanitizeTitle(title, fallback string) string {
	t := strings.TrimSpace(title)
	if t == "" {
		t = fallback
	}
	max := p.MaxTitleChars
	if max <= 0 {
		max = 160
	}
	r := []rune(t)
	if len(r) > max {
		t = string(r[:max])
	}
	return t
}
