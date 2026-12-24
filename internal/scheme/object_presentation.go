package scheme

import (
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// ObjectPresentation returns the renderer declared on the registered kind or
// document type. Older Schemes inherit the built-in display formats.
func (s *Scheme) ObjectPresentation(name string) string {
	kind, err := s.Lookup(name)
	if err == nil && validObjectPresentation(kind.Presentation) {
		return kind.Presentation
	}
	if doc, ok := s.LookupDocType(name); ok && validObjectPresentation(doc.Presentation) {
		return doc.Presentation
	}
	switch name {
	case schemelib.KindConnectorOps, schemelib.KindConnectorScheme, schemelib.KindWorkService, schemelib.KindNotification, schemelib.KindProvider, schemelib.KindRef:
		return "connection"
	case "AttentionReport", schemelib.KindVerifyReport, "DriftReport", schemelib.KindDocumentDiff, "DeploymentReport", "PageAuditReport", "Report":
		return "report"
	case schemelib.KindDoc, "DesignDoc", "Goal", "Rule", "Runbook", schemelib.KindProposal, schemelib.KindTask, "BugDoc", "DocReview":
		return "markdown"
	}
	if strings.HasSuffix(strings.ToLower(kind.Storage), ".md") {
		return "markdown"
	}
	return "fields"
}

func validObjectPresentation(presentation string) bool {
	switch presentation {
	case "fields", "markdown", "connection", "report":
		return true
	default:
		return false
	}
}
