package main

import (
	"context"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apiserver"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/pmezard/go-difflib/difflib"
)

type workDocumentDiff struct {
	Before    string `json:"before,omitempty"`
	After     string `json:"after"`
	Status    string `json:"status"`
	Patch     string `json:"patch,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}

func objectDocumentDiff(ctx context.Context, repo repository.Repository, doc *repository.Object, ref, current string, budget *int) workDocumentDiff {
	after := strconv.FormatInt(doc.ResourceVersion, 10)
	if doc.ResourceVersion == 1 {
		return documentDiff(ref, "", after, "", current, budget)
	}
	if history, ok := repo.(apiserver.RevContentFace); ok && doc.ResourceVersion > 1 {
		old, err := history.RevContent(ctx, doc.Kind, doc.Scope, doc.Name, doc.ResourceVersion-1)
		if err == nil {
			return documentDiff(ref, strconv.FormatInt(doc.ResourceVersion-1, 10), after, old, current, budget)
		}
	}
	return workDocumentDiff{After: after, Status: "unavailable"}
}

func documentDiff(ref, before, after, previous, current string, budget *int) workDocumentDiff {
	d := workDocumentDiff{Before: before, After: after, Status: "modified"}
	if before == "" {
		d.Status = "added"
	}
	// Bound both the previous body and the number of input lines before invoking
	// the sequence matcher. The full current reference has its own payload budget.
	limit := min(*budget, 6<<10)
	if limit == 0 || len(previous)+len(current) > 256<<10 || strings.Count(previous, "\n")+strings.Count(current, "\n") > 5000 {
		d.Truncated = true
		return d
	}
	previous, current = workflow.RedactSecrets(previous), workflow.RedactSecrets(current)
	if previous == current {
		if before != "" {
			d.Status = "unchanged"
		}
		return d
	}
	from := ref + "@" + before
	if before == "" {
		from = "/dev/null"
	}
	patch, err := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{A: patchLines(previous), B: patchLines(current), FromFile: from, ToFile: ref + "@" + after, Context: 3})
	if err != nil {
		d.Status = "unavailable"
		return d
	}
	if len(patch) > limit {
		for limit > 0 && !utf8.RuneStart(patch[limit]) {
			limit--
		}
		patch = patch[:limit]
		d.Truncated = true
	}
	d.Patch = patch
	*budget -= len(patch)
	return d
}

// Keep an unterminated final line distinguishable from an LF-terminated one.
func patchLines(s string) []string {
	if s == "" {
		return nil
	}
	lines := strings.SplitAfter(s, "\n")
	last := len(lines) - 1
	if lines[last] == "" {
		return lines[:last]
	}
	lines[last] += "\n\\ No newline at end of file\n"
	return lines
}
