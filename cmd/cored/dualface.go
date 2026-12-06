// dualface.go —— issue #297 HTTP 与 HTTPS(mTLS) 双监听并存的装配辅助。
//
// 语义：--tls-addr 显式给定=照用；缺席=从 HTTP 面（--addr 实际监听地址）端口+1 派生
// HTTPS 面。HTTP 面端口为 0（内核随机分配）时 HTTPS 面同样落 0（派生无据，如实随机）。
package main

import (
	"fmt"
	"net"
	"strings"
)

// deriveTLSAddr HTTPS 面监听地址派生（explicit=--tls-addr 原词；httpAddr=HTTP 面
// 实际监听地址——已经 net.Listen 解析过随机端口的词形）。
func deriveTLSAddr(explicit, httpAddr string) string {
	if strings.TrimSpace(explicit) != "" {
		return strings.TrimSpace(explicit)
	}
	host, portStr, err := net.SplitHostPort(httpAddr)
	if err != nil {
		return "127.0.0.1:0" // 派生无据——落随机端口兜底，实际地址以就绪行/stderr 为准
	}
	port, perr := net.LookupPort("tcp", portStr)
	if perr != nil || port == 0 {
		// 端口随机分配（:0）或不可解析：派生无据，host 保留、端口随机。
		return net.JoinHostPort(host, "0")
	}
	return net.JoinHostPort(host, fmt.Sprintf("%d", port+1))
}
