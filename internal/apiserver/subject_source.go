// subject_source.go —— permission.md 规则 8：主体头的注入权归认证层。
//
// 请求上下文承载「主体来源」词形：cert/session=认证层注入的结论，local-trust=无认证装配
// 的本地信任模式（单机调试）。客户端可伪造 header/body，但伪造不了 Go request context——
// 认证层注入主体时同步标注来源，下游 subjectFrom 据此决定「认证结论优先」还是
// 「显式声明仅在本地信任生效」，并随审计行落列（谁判的链条从主体来源开始）。
package apiserver

import (
	"context"
	"net/http"
)

// 主体来源闭合词表（审计列 subject-source 词形）。
const (
	SubjectSourceCert       = "cert"
	SubjectSourceSession    = "session"
	SubjectSourceLocalTrust = "local-trust"
)

// subjectSourceKey 请求上下文键（私有类型——客户端无法构造）。
type subjectSourceKey struct{}

// withSubjectSource 认证层落主体来源到请求上下文（返回新 request，须透传给 next）。
func withSubjectSource(r *http.Request, source string) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), subjectSourceKey{}, source))
}

// subjectSourceOf 读主体来源；未标注=local-trust（显式头/请求体 subject 仅在此时生效）。
func subjectSourceOf(r *http.Request) string {
	if r != nil {
		if s, ok := r.Context().Value(subjectSourceKey{}).(string); ok && s != "" {
			return s
		}
	}
	return SubjectSourceLocalTrust
}

// authenticatedSubject 认证层已注入主体（cert/session 在场）。
// 真=忽略请求体 subject 与客户端显式 X-Core-Subject，只认认证结论注入的头。
func authenticatedSubject(r *http.Request) bool {
	return subjectSourceOf(r) != SubjectSourceLocalTrust
}
