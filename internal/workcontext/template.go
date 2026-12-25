// Package workcontext compiles approved work references into versioned, expandable views.
package workcontext

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

// Count Unicode code points across all delivered reference bodies. A template
// can also set a smaller byte budget without making CJK text count as ASCII.
const MaxCharacters = 500_000
const MaxBytes = MaxCharacters * utf8.UTFMax

type Template struct {
	SyncCtx bool   `json:"syncctx,omitempty" yaml:"syncctx"`
	Sync    bool   `json:"sync,omitempty" yaml:"sync"`
	Budget  int    `json:"budgetBytes,omitempty" yaml:"budgetBytes"`
	Remote  bool   `json:"remote,omitempty" yaml:"remote"`
	Parts   []Part `json:"parts,omitempty" yaml:"parts"`
}

// DirectoryEnabled accepts the original sync spelling for saved schemes.
func (t Template) DirectoryEnabled() bool { return t.SyncCtx || t.Sync }

type Part struct {
	Name  string `json:"name" yaml:"name"`
	Stage string `json:"stage,omitempty" yaml:"stage"`
	Slots []Slot `json:"slots" yaml:"slots"`
}
type Slot struct {
	Ref string `json:"ref" yaml:"ref"`
	// Match an exact markdown heading (including its # level) or table row key.
	Selector string `json:"selector,omitempty" yaml:"selector"`
	View     string `json:"view" yaml:"view"`
	When     string `json:"when,omitempty" yaml:"when"`
	// The only permitted automatic downgrade is an explicit summary -> index.
	Flexible bool `json:"flexible,omitempty" yaml:"flexible"`
}
type Source struct {
	RawHash  string
	Revision string
	Body     string
}
type Entry struct {
	Ref      string `json:"ref"`
	Revision string `json:"revision,omitempty"`
	Hash     string `json:"sha256"`
	Selector string `json:"selector,omitempty"`
	View     string `json:"view"`
	Digest   string `json:"deliveredSHA256"`
	Bytes    int    `json:"bytes"`
	Part     string `json:"part"`
}
type Change struct {
	Ref             string `json:"ref"`
	Before          string `json:"before"`
	After           string `json:"after"`
	SelectedChanged bool   `json:"selectedChanged"`
}
type Pack struct {
	Trace      []Read            `json:"-"`
	Favored    []string          `json:"favored,omitempty"`
	Delta      []Change          `json:"delta,omitempty"`
	Selected   map[string]string `json:"-"`
	Manifest   []Entry           `json:"manifest"`
	Bytes      int               `json:"bytes"`
	Budget     int               `json:"budget"`
	Stage      string            `json:"stage,omitempty"`
	Previous   *Record           `json:"previous,omitempty"`
	Changes    []string          `json:"changes,omitempty"`
	References map[string]string `json:"-"`
	Sources    map[string]Source `json:"-"`
	Slots      []Slot            `json:"-"`
	Key        string            `json:"-"`
}

func Hash(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
func ID(v any) string      { b, _ := json.Marshal(v); return Hash(string(b)) }

func (t Template) Validate(docs, rules []string) error {
	if t.Budget < 0 || t.Budget > MaxBytes {
		return fmt.Errorf("context budget must be 1..%d or zero for default", MaxBytes)
	}
	names := map[string]bool{}
	used := map[string][]string{}
	for _, p := range t.Parts {
		if p.Name == "" || names[p.Name] || len(p.Slots) == 0 {
			return fmt.Errorf("invalid or duplicate context part %q", p.Name)
		}
		names[p.Name] = true
		for _, s := range p.Slots {
			for _, stage := range used[s.Ref] {
				if stage == "" || p.Stage == "" || stage == p.Stage {
					return fmt.Errorf("conflicting context slots for %s", s.Ref)
				}
			}
			used[s.Ref] = append(used[s.Ref], p.Stage)
			if !slices.Contains(docs, s.Ref) || slices.Contains(rules, s.Ref) || strings.HasPrefix(s.Ref, "Rule/") {
				return fmt.Errorf("template must reference a declared non-rule document: %s", s.Ref)
			}
			if !slices.Contains([]string{"full", "summary", "index", "concept"}, s.View) || s.View == "concept" && strings.TrimSpace(s.When) == "" || s.Flexible && s.View != "summary" || strings.ContainsAny(s.Selector, "\r\n") || len(s.When) > 512 || len(s.Selector) > 512 {
				return fmt.Errorf("invalid context slot %s", s.Ref)
			}
		}
	}
	return nil
}

// Select fails closed on missing or ambiguous anchors. Table rows remain atomic.
func Select(body, selector string) (string, error) {
	if selector == "" {
		return body, nil
	}
	lines := strings.SplitAfter(body, "\n")
	start, end := -1, len(lines)
	level := len(selector) - len(strings.TrimLeft(selector, "#"))
	for i, line := range lines {
		line = strings.TrimSpace(line)
		match := false
		if level > 0 {
			match = line == selector
			n := len(line) - len(strings.TrimLeft(line, "#"))
			if start >= 0 && n > 0 && n <= level && strings.HasPrefix(line[n:], " ") && end == len(lines) {
				end = i
			}
		} else if strings.HasPrefix(line, "|") {
			key, _, ok := strings.Cut(line[1:], "|")
			match = ok && strings.TrimSpace(key) == selector
		}
		if match {
			if start >= 0 {
				return "", fmt.Errorf("ambiguous selector %q", selector)
			}
			start = i
			if level == 0 {
				end = i + 1
			}
		}
	}
	if start < 0 {
		return "", fmt.Errorf("missing selector %q", selector)
	}
	return strings.Join(lines[start:end], ""), nil
}

type views struct {
	Summary string
	Index   string
	Concept string
}

func project(s Slot, body string) views {
	index := []string{}
	var abstract []string
	if s.Selector != "" {
		index = append(index, s.Selector)
	}
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.Contains(line, "data:image/") || strings.HasPrefix(line, "---") {
			continue
		}
		if strings.HasPrefix(line, "#") && len(index) < 8 && len(line) <= 180 && line != s.Selector {
			index = append(index, line)
		}
		if len(abstract) < 2 && !strings.HasPrefix(line, "#") {
			if strings.HasPrefix(line, "|") {
				fields := strings.Split(strings.Trim(line, "|"), "|")
				if len(fields) == 3 && s.Selector != "" {
					line = strings.TrimSpace(fields[0]) + " · " + strings.TrimSpace(fields[2])
				} else if len(fields) >= 2 {
					line = strings.TrimSpace(fields[0]) + " · " + strings.TrimSpace(fields[1])
				}
			}
			if len(line) <= 512 {
				abstract = append(abstract, line)
			}
		}
	}
	if len(index) == 0 {
		index = append(index, s.Ref)
	}
	idx := strings.Join(index, " / ")
	if len(abstract) == 0 {
		abstract = append(abstract, idx)
	}
	return views{"[摘录] " + strings.Join(abstract, "\n"), idx, s.When + " → " + s.Ref + " " + s.Selector}
}

func (l *Library) Assemble(t Template, stage, key string, refs, rules []string, docs map[string]Source) (*Pack, error) {
	if err := t.Validate(refs, rules); err != nil {
		return nil, err
	}
	p := &Pack{Selected: map[string]string{}, Budget: t.Budget, References: map[string]string{}, Sources: docs, Stage: stage, Key: key}
	if p.Budget == 0 {
		p.Budget = MaxBytes
	}
	p.Previous, p.Changes = l.previous(key, docs)
	slots := []Slot{}
	parts := []string{}
	used := map[string]bool{}
	for _, part := range t.Parts {
		if part.Stage != "" && part.Stage != stage {
			continue
		}
		for _, s := range part.Slots {
			if used[s.Ref] {
				return nil, fmt.Errorf("conflicting context slots for %s", s.Ref)
			}
			used[s.Ref] = true
			slots = append(slots, s)
			parts = append(parts, part.Name)
		}
	}
	for _, ref := range append(slices.Clone(rules), refs...) {
		if !used[ref] {
			slots = append(slots, Slot{Ref: ref, View: "full"})
			parts = append(parts, "required")
			used[ref] = true
		}
	}
	p.Slots = slots
	type upgrade struct {
		i          int
		text, view string
		rank       int
	}
	var upgrades []upgrade
	characters := 0
	for i, s := range slots {
		src := docs[s.Ref]
		if src.Body == "" || !utf8.ValidString(src.Body) {
			return nil, fmt.Errorf("empty or invalid reference %s", s.Ref)
		}
		body, err := Select(src.Body, s.Selector)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", s.Ref, err)
		}
		p.Selected[s.Ref] = Hash(body)
		if prev := p.Previous; prev != nil && prev.Hashes[s.Ref] != src.RawHash {
			p.Delta = append(p.Delta, Change{s.Ref, prev.Hashes[s.Ref], src.RawHash, prev.Selected[s.Ref] != p.Selected[s.Ref]})
		}
		text, view := body, s.View
		if view != "full" {
			v := l.materialize(s, src, body, false)
			switch view {
			case "summary":
				text = v.Summary
			case "index":
				text = v.Index
			case "concept":
				text = v.Concept
			}
			repair := p.Previous != nil && p.Previous.Hashes[s.Ref] == src.RawHash && slices.Contains(p.Previous.Repairs, s.Ref)
			if repair {
				// Never replay a rejected summary when the full source exceeds the budget.
				view, text = "concept", "需补读原文 → "+s.Ref+" "+s.Selector
			} else if s.Flexible && len(text) > len(v.Index) {
				upgrades = append(upgrades, upgrade{i, text, "summary", 1})
				view, text = "index", v.Index
			}
			if prev := p.Previous; prev != nil && prev.Hashes[s.Ref] == src.RawHash {
				if repair {
					upgrades = append(upgrades, upgrade{i, body, "full", 3})
				} else if prev.Verified && len(p.Changes) == 0 && slices.Contains(prev.Citations, s.Ref) && slices.Contains(prev.Reads, s.Ref) {
					p.Favored = append(p.Favored, s.Ref)
					upgrades = append(upgrades, upgrade{i, body, "full", 2})
				}
			}
		}
		characters += utf8.RuneCountInString(text)
		p.Bytes += len(text)
		p.References[s.Ref] = text
		p.Manifest = append(p.Manifest, Entry{s.Ref, src.Revision, src.RawHash, s.Selector, view, Hash(text), len(text), parts[i]})
	}
	if characters > MaxCharacters {
		return nil, fmt.Errorf("required work references exceed context budget: %d > %d characters", characters, MaxCharacters)
	}
	if p.Bytes > p.Budget {
		return nil, fmt.Errorf("required work references exceed context budget: %d > %d bytes", p.Bytes, p.Budget)
	}
	sort.SliceStable(upgrades, func(i, j int) bool { return upgrades[i].rank > upgrades[j].rank })
	for _, up := range upgrades {
		e := &p.Manifest[up.i]
		cost := len(up.text) - e.Bytes
		next := characters + utf8.RuneCountInString(up.text) - utf8.RuneCountInString(p.References[e.Ref])
		if e.View != "full" && p.Bytes+cost <= p.Budget && next <= MaxCharacters {
			characters = next
			p.Bytes += cost
			p.References[e.Ref] = up.text
			e.View, e.Digest, e.Bytes = up.view, Hash(up.text), len(up.text)
		}
	}
	return p, nil
}
