package scheme

import (
	"net/netip"
	"regexp"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

const DNSRecordUpsert = "upsert-dns-record"

var dnsOperation = regexp.MustCompile("(?i)(dns|route53|cloudflare|resolv[.]conf|/etc/hosts|domain-record)")
var readDNSOperation = regexp.MustCompile("(?i)^(get|list|read|resolve|lookup|describe|inspect|check|probe)([-_.]|$)")
var changingDNSOperation = regexp.MustCompile("(?i)create|upsert|update|change|apply|patch|set|delete|remove|write|replace|insert|modify|edit")

// DNSWrite classifies maintenance operations before either execution bridge runs them.
func DNSWrite(connector, op string) bool {
	return dnsOperation.MatchString(connector+" "+op) && (!readDNSOperation.MatchString(strings.TrimSpace(op)) || changingDNSOperation.MatchString(op))
}

// DNSMaintenanceConfigured preserves the behavior of installations without a DNS policy.
func (s *Scheme) DNSMaintenanceConfigured() bool {
	if s == nil {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	rules, _ := s.Spec.Runtime["maintenanceRules"].(map[string]any)
	_, exists := rules["dns"]
	return exists
}

// AllowsDNSRecord matches a single DNS-only IPv4 record against the running workflow's
// trusted identity. Extra input (including transport overrides) fails closed.
func (s *Scheme) AllowsDNSRecord(scope, workflow, connector, provider, providerAddress string, params map[string]any) bool {
	if s == nil || scope == "" || workflow == "" || connector == "" || provider == "" || len(params) != 4 {
		return false
	}
	name, _ := params[schemelib.DNSRecordFieldName].(string)
	address, _ := params[schemelib.DNSRecordFieldContent].(string)
	ip, err := netip.ParseAddr(address)
	if err != nil || !ip.Is4() || name == "" || params[schemelib.DNSRecordFieldType] != "A" || params[schemelib.DNSRecordFieldProxied] != false {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	rules, _ := s.Spec.Runtime["maintenanceRules"].(map[string]any)
	dns, _ := rules["dns"].(map[string]any)
	if dns["mode"] != "scoped-edit" {
		return false
	}
	scopes, _ := dns["scopes"].(map[string]any)
	grant, _ := scopes[scope].(map[string]any)
	addressMatches := grant["address"] == address && grant["addressFrom"] == nil
	if grant["addressFrom"] == "provider.config.address" && grant["address"] == nil {
		addressMatches = address == providerAddress
	}
	return grant["mode"] == "scoped-edit" && grant["workflow"] == workflow &&
		grant["connector"] == connector && grant["provider"] == provider &&
		grant["record"] == name && addressMatches
}
