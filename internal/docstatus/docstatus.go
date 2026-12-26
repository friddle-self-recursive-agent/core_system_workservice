// Package docstatus defines the single document version/status model shared by
// the design-doc read faces, lifecycle actions, context index and alignment.
//
// A document has one effective version (git HEAD blob / online content) and an
// effective status:
//   - active: effective document participates in system sync.
//   - reference: reference only; readable and context-available, never triggers
//     a system ChangePlan. Stored in the sidecar (`status: reference`); legacy
//     `docType: ReferenceDoc` is normalized to the same effective status.
//   - disabled: hidden from catalog/search/index, still readable by direct link.
//
// A pending draft is the single candidate version for a document (derived from
// the backend draft store, never written into the document body). The presented
// status uses one explicit precedence to avoid contradictory states:
//
//	disabled > draft > reference > active
//
// `effectiveStatus` always reports the currently effective state
// (disabled|reference|active), while `draft` flags the unique pending candidate.
package docstatus

import (
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

const (
	Active    = "active"
	Draft     = "draft"
	Reference = "reference"
	Disabled  = "disabled"
	// Deleted is returned only as event metadata for a removed document; it is
	// not a stored status (delete events must not plan a system change).
	Deleted = "deleted"
)

// Snapshot is the backend-projected status/version model for one document.
type Snapshot struct {
	Status          string   `json:"status"`
	EffectiveStatus string   `json:"effectiveStatus"`
	BaseStatus      string   `json:"baseStatus,omitempty"`
	Version         string   `json:"version,omitempty"`
	Draft           bool     `json:"draft,omitempty"`
	DraftUpdatedAt  string   `json:"draftUpdatedAt,omitempty"`
	DraftBaseSha    string   `json:"draftBaseSha,omitempty"`
	ReferenceOnly   bool     `json:"referenceOnly,omitempty"`
	Disabled        bool     `json:"disabled,omitempty"`
	DocScope        string   `json:"docScope,omitempty"`
	Environments    []string `json:"environments,omitempty"`
}

// Valid reports whether s is one of the four canonical presented statuses.
func Valid(s string) bool {
	switch s {
	case Active, Draft, Reference, Disabled:
		return true
	}
	return false
}

// Underlying returns active|reference ignoring disabled. Explicit sidecar
// status wins over the legacy docType fallback, letting an operator switch a
// legacy ReferenceDoc to active (or any document to reference) explicitly.
func Underlying(docType, sidecar string) string {
	return EffectiveWithDisabled(docType, repository.SidecarStatus(sidecar), false)
}

// Effective returns the currently effective status: disabled|reference|active.
func Effective(docType, sidecar string) string {
	return EffectiveWithDisabled(docType, repository.SidecarStatus(sidecar), repository.SidecarDisabled(sidecar))
}

// EffectiveWithDisabled composes status and the independent disabled flag.
func EffectiveWithDisabled(docType, status string, disabled bool) string {
	if disabled {
		return Disabled
	}
	switch status {
	case Reference:
		return Reference
	case Active:
		return Active
	}
	if scheme.IsReferenceDoc(docType) {
		return Reference
	}
	return Active
}

// Presented applies the disabled > draft > reference > active precedence.
func Presented(effective string, hasDraft bool) string {
	if effective == Disabled {
		return Disabled
	}
	if hasDraft {
		return Draft
	}
	if effective == Reference {
		return Reference
	}
	return Active
}

// SnapshotOf builds the shared projection from backend state. version is the
// effective version (HEAD blob sha); draft fields are derived from the unique
// backend draft store.
func SnapshotOf(docType, sidecar string, version string, hasDraft bool, draftUpdatedAt, draftBaseSha string, extraEnvironments ...string) Snapshot {
	effective := Effective(docType, sidecar)
	s := Snapshot{
		Status:          Presented(effective, hasDraft),
		EffectiveStatus: effective,
		BaseStatus:      Underlying(docType, sidecar),
		Version:         version,
		Draft:           hasDraft,
		ReferenceOnly:   effective == Reference,
		Disabled:        effective == Disabled,
		DocScope:        repository.SidecarDocScope(sidecar),
	}
	seen := map[string]bool{}
	for _, env := range append(repository.SidecarEnvironments(sidecar), extraEnvironments...) {
		env = strings.ToLower(strings.TrimSpace(env))
		if env != "" && !seen[env] {
			seen[env] = true
			s.Environments = append(s.Environments, env)
		}
	}
	if hasDraft {
		s.DraftUpdatedAt = draftUpdatedAt
		s.DraftBaseSha = draftBaseSha
	}
	return s
}

// Apply writes status projection fields onto an API response map.
func (s Snapshot) Apply(out map[string]any) {
	out["status"] = s.Status
	out["effectiveStatus"] = s.EffectiveStatus
	if s.BaseStatus != "" {
		out["baseStatus"] = s.BaseStatus
	}
	if s.Version != "" {
		out["version"] = s.Version
	}
	if s.Draft {
		out["draft"] = true
		if s.DraftUpdatedAt != "" {
			out["draftUpdatedAt"] = s.DraftUpdatedAt
		}
		if s.DraftBaseSha != "" {
			out["draftBaseSha"] = s.DraftBaseSha
		}
	}
	if s.ReferenceOnly {
		out["referenceOnly"] = true
	}
	if s.Disabled {
		out["disabled"] = true
	}
	if s.DocScope != "" {
		out["docScope"] = s.DocScope
	}
	if len(s.Environments) > 0 {
		out["environments"] = s.Environments
	}
}

// SidecarDocScope exposes the orthogonal document scope metadata.
func SidecarDocScope(sidecar string) string { return repository.SidecarDocScope(sidecar) }
