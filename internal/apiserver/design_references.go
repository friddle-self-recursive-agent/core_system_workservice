package apiserver

import (
	"context"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sysref"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

type docObjectReference struct {
	Object string `json:"object"`
	Ref    string `json:"ref"`
}

type designDocReferences struct {
	Documents []docrepo.Reference  `json:"documents"`
	Objects   []docObjectReference `json:"objects"`
}

// collectDesignDocReferences finds documents in the same repository and
// objects in the instance that point at repo/docPath. It is read-only and
// used by the impact view and by delete preflight.
func collectDesignDocReferences(ctx context.Context, docs DesignDocs, objects ObjectSource, sch *scheme.Scheme, repo, docPath string) designDocReferences {
	out := designDocReferences{Documents: []docrepo.Reference{}, Objects: []docObjectReference{}}
	if refs, ok := docs.(interface {
		References(repo, target string) ([]docrepo.Reference, error)
	}); ok {
		if list, err := refs.References(repo, docPath); err == nil && list != nil {
			out.Documents = list
		}
	}
	out.Objects = designDocObjectReferences(ctx, objects, sch, repo, docPath)
	return out
}

func designDocObjectReferences(ctx context.Context, objects ObjectSource, sch *scheme.Scheme, repo, docPath string) []docObjectReference {
	out := []docObjectReference{}
	if objects == nil {
		return out
	}
	candidates := []string{"DesignDoc/" + repo + "/" + docPath}
	// Documents under systems/<system>/docs are also addressed relative to the
	// system scope (goalRef, descRef and workflow reference documents).
	if rest, ok := strings.CutPrefix(docPath, "systems/"); ok {
		if system, tail, ok := strings.Cut(rest, "/docs/"); ok && system != "" && tail != "" {
			candidates = append(candidates, system+"/docs/"+tail)
		}
	}
	var kinds []string
	if sch != nil {
		for _, k := range sch.ListKinds() {
			kinds = append(kinds, k.Name)
		}
	} else {
		kinds = []string{schemelib.KindServiceDesc, schemelib.KindSystemScheme, schemelib.KindProvider, schemelib.KindWorkflow,
			schemelib.KindWorkScheme, schemelib.KindAgentWorkScheme, schemelib.KindRef, schemelib.KindAgent, schemelib.KindChangeScheme}
	}
	for _, kind := range kinds {
		if kind == schemelib.KindDoc || kind == "DesignDoc" || sysref.Historical(kind) {
			continue
		}
		rows, err := objects.List(ctx, kind, "")
		if err != nil {
			continue
		}
		for _, o := range rows {
			text := string(o.Content)
			for _, cand := range candidates {
				if strings.Contains(text, cand) {
					out = append(out, docObjectReference{Object: kind + "/" + o.Scope + "/" + o.Name, Ref: cand})
					break
				}
			}
		}
	}
	return out
}
