// Package proxyconnector implements the host side of the optional proxy CLI protocol.
package proxyconnector

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

const Command = "connectops-mihomo"
const Connector = schemelib.KindConnectorOps + "/global/" + Command
const Protocol = "ensure-v1"

type Source schemelib.ProxySource
type Result = schemelib.ProxyResult

var Name = regexp.MustCompile("^[a-z][a-z0-9-]{0,38}[a-z0-9]$")
var secret = regexp.MustCompile("^secret:[A-Za-z0-9_.-]{1,100}$")

func (s Source) Validate() error {
	if !Name.MatchString(s.Name) || (s.Mode != schemelib.ProviderSpecKindDocker && s.Mode != schemelib.ProviderSpecKindCli) || !secret.MatchString(s.SecretRef) || s.Port < 1024 || s.Port > 65535 {
		return errors.New("需要有效名称、docker 或 cli、Secret 引用及非特权端口")
	}
	ip, e := netip.ParseAddr(s.Bind)
	if e != nil || !ip.Is4() || !(ip.IsLoopback() || ip.IsPrivate()) {
		return errors.New("只允许本机回环或私有 IPv4 地址")
	}
	if !ip.IsLoopback() && len(s.Clients) == 0 {
		return errors.New("内网监听必须指定允许的客户端")
	}
	for _, raw := range s.Clients {
		a, e := netip.ParseAddr(raw)
		if e != nil || !a.Is4() || !a.IsPrivate() {
			return errors.New("仅接受明确的内网客户端 IP")
		}
	}
	return nil
}

func (s Source) Endpoint() string { return fmt.Sprintf("http://%s:%d", s.Bind, s.Port) }
