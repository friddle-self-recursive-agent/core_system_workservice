// Package delivery defines the reviewed unit of work shared by the planner and executor.
package delivery

import (
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
)

type Unit struct {
	Name           string   `json:"name" yaml:"name"`
	Repo           string   `json:"repo" yaml:"repo"`
	WritePaths     []string `json:"writePaths" yaml:"writePaths"`
	AcceptanceRefs []string `json:"acceptanceRefs" yaml:"acceptanceRefs"`
}

type Criterion struct {
	Owner        string   `json:"owner" yaml:"owner"`
	Level        string   `json:"level" yaml:"level"`
	Evidence     []string `json:"evidence" yaml:"evidence"`
	Participants []string `json:"participants,omitempty" yaml:"participants,omitempty"`
}

type Config struct {
	Units      []Unit               `json:"units" yaml:"units"`
	Acceptance map[string]Criterion `json:"acceptance" yaml:"acceptance"`
}

type Bindings struct {
	QueuedDocument string            `json:"queuedDocument,omitempty" yaml:"queuedDocument,omitempty"`
	StageScheme    string            `json:"stageScheme,omitempty" yaml:"stageScheme,omitempty"`
	WorkflowDigest string            `json:"workflowDigest" yaml:"workflowDigest"`
	Versions       map[string]int64  `json:"versions" yaml:"versions"`
	Documents      map[string]string `json:"documents,omitempty" yaml:"documents,omitempty"`
	Operations     []string          `json:"operations,omitempty" yaml:"operations,omitempty"`
}
type Snapshot struct {
	Config         `yaml:",inline"`
	Bindings       map[string]Bindings `json:"bindings" yaml:"bindings"`
	SchemeVersions map[string]int64    `json:"schemeVersions" yaml:"schemeVersions"`
	Digest         string              `json:"digest" yaml:"digest"`
}

// Assignment contains only this stage's unit and acceptance slice.
type Assignment struct {
	Unit       Unit                 `json:"unit"`
	Stage      string               `json:"stage"`
	Digest     string               `json:"digest"`
	Acceptance map[string]Criterion `json:"acceptance"`
	Bindings   Bindings             `json:"bindings"`
}

// A trusted checkout adapter collects this diff against the assigned baseline.
type WriteSet struct {
	Repo        string   `json:"repo"`
	InputDigest string   `json:"inputDigest"`
	Paths       []string `json:"paths"`
}

func (a Assignment) ValidateWriteSet(w *WriteSet) error {
	if w == nil || w.Repo != a.Unit.Repo || w.InputDigest != a.Digest || w.Paths == nil {
		return fmt.Errorf("missing scoped repository write receipt")
	}
	for _, p := range w.Paths {
		if !a.Unit.Allows(p) {
			return fmt.Errorf("path outside %s: %s", a.Unit.Name, p)
		}
	}
	return nil
}

var id = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,79}$`)
var repoID = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*(/[a-z0-9][a-z0-9._-]*)*$`)

func namesValid(list []string) bool {
	seen := map[string]bool{}
	for _, n := range list {
		if !id.MatchString(n) || seen[n] {
			return false
		}
		seen[n] = true
	}
	return len(list) > 0
}
func cleanPath(p string) bool {
	return p != "" && fs.ValidPath(p) && !strings.ContainsAny(p, "\\:\x00\r\n\t*?[]") && !slices.Contains(strings.Split(strings.ToLower(p), "/"), ".git")
}
func (u Unit) Allows(p string) bool {
	if p == "." || !cleanPath(p) {
		return false
	}
	for _, root := range u.WritePaths {
		root = strings.TrimSuffix(root, "/")
		if root == "." || p == root || strings.HasPrefix(p, root+"/") {
			return true
		}
	}
	return false
}
func (c Config) Validate() error {
	if len(c.Units) == 0 || len(c.Units) > 128 {
		return fmt.Errorf("delivery.units requires 1–128 units")
	}
	units := map[string]bool{}
	used := map[string]bool{}
	for _, u := range c.Units {
		if !id.MatchString(u.Name) || units[u.Name] || !repoID.MatchString(u.Repo) || path.Clean(u.Repo) != u.Repo || len(u.Repo) > 255 || len(u.WritePaths) == 0 || !namesValid(u.AcceptanceRefs) {
			return fmt.Errorf("invalid or duplicate delivery unit %q", u.Name)
		}
		units[u.Name] = true
		for _, p := range u.WritePaths {
			if !cleanPath(strings.TrimSuffix(p, "/")) {
				return fmt.Errorf("%s: invalid write path %q", u.Name, p)
			}
		}
		for _, ref := range u.AcceptanceRefs {
			a, ok := c.Acceptance[ref]
			if !ok || a.Owner != u.Name || !namesValid(a.Evidence) || !slices.Contains([]string{"unit", "contract", "integration"}, a.Level) {
				return fmt.Errorf("%s: invalid acceptance owner, level or evidence for %s", u.Name, ref)
			}
			if a.Level == "integration" && (len(a.Participants) < 2 || !namesValid(a.Participants)) || a.Level != "integration" && len(a.Participants) != 0 {
				return fmt.Errorf("%s: integration evidence requires distinct participants", ref)
			}
			used[ref] = true
		}
	}
	if len(used) != len(c.Acceptance) {
		return fmt.Errorf("unassigned delivery acceptance criteria")
	}
	return nil
}

// A single shared flow may implement several different reviewed stages.
// Old snapshots and standalone workflows continue using the bare reference.
func (s *Snapshot) Binding(wf, stage string) (Bindings, bool) {
	if s == nil {
		return Bindings{}, false
	}
	if b, ok := s.Bindings[wf+"#"+stage]; ok {
		return b, true
	}
	b, ok := s.Bindings[wf]
	return b, ok
}

func (s *Snapshot) Assignment(unit, stage, wf string) *Assignment {
	if s == nil {
		return nil
	}
	for _, u := range s.Units {
		if u.Name == unit {
			b, _ := s.Binding(wf, stage)
			a := &Assignment{Unit: u, Stage: stage, Digest: s.Digest, Bindings: b, Acceptance: map[string]Criterion{}}
			for _, id := range u.AcceptanceRefs {
				a.Acceptance[id] = s.Acceptance[id]
			}
			return a
		}
	}
	return nil
}

type ParticipantReceipt struct {
	Participant string `json:"participant"`
	Ref         string `json:"ref"`
	SHA256      string `json:"sha256"`
	Correlation string `json:"correlation"`
}
type Proof struct {
	Criterion string               `json:"criterion"`
	Owner     string               `json:"owner"`
	Level     string               `json:"level"`
	Checks    []string             `json:"checks"`
	Receipts  []ParticipantReceipt `json:"receipts,omitempty"`
}

var hashPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

func (a Assignment) Verify(proofs []Proof, passed map[string]bool) error {
	seen := map[string]bool{}
	for _, p := range proofs {
		c, ok := a.Acceptance[p.Criterion]
		if !ok || seen[p.Criterion] || p.Owner != a.Unit.Name || p.Owner != c.Owner || p.Level != c.Level {
			return fmt.Errorf("验收归属或层级不符 %s", p.Criterion)
		}
		seen[p.Criterion] = true
		for _, check := range c.Evidence {
			if !passed[check] || !slices.Contains(p.Checks, check) {
				return fmt.Errorf("%s 缺少证据 %s", p.Criterion, check)
			}
		}
		if c.Level == "integration" {
			participants, refs := map[string]bool{}, map[string]bool{}
			correlation := ""
			for _, r := range p.Receipts {
				if !slices.Contains(c.Participants, r.Participant) || participants[r.Participant] || r.Ref == "" || refs[r.Ref] || !hashPattern.MatchString(r.SHA256) || r.Correlation == "" || correlation != "" && correlation != r.Correlation {
					return fmt.Errorf("%s 联调回执不匹配", p.Criterion)
				}
				participants[r.Participant], refs[r.Ref], correlation = true, true, r.Correlation
			}
			if len(participants) != len(c.Participants) {
				return fmt.Errorf("%s 联调方回执不全", p.Criterion)
			}
		}
	}
	if len(seen) != len(a.Acceptance) || len(seen) == 0 {
		return fmt.Errorf("验收尚未覆盖所有分配项")
	}
	return nil
}
