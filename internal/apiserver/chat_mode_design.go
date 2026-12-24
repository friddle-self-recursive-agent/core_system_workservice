package apiserver

import (
	"context"
	"net/http"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/setup"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

func writeChatModeDesign(w http.ResponseWriter, r *http.Request, d *deps, route sessionchat.ModeRoute) {
	guide := readProjectGuideDesign(r.Context(), d.objects)
	if guide == nil && d.o.setup != nil && d.o.setup.ProjectGuide != nil {
		guide = d.o.setup.ProjectGuide.Design()
	}
	bodies := make(map[string]string, len(route.Modes))
	readErrors := make(map[string]string)
	for _, mode := range route.Modes {
		source, err := d.chatModeDesign(mode.DesignRef)
		if err != nil {
			readErrors[mode.Name] = err.Error()
			continue
		}
		bodies[mode.Name] = source.Text
	}
	policy, err := d.o.chat.PolicyForRequest(r, r.PathValue("sessionId"), route.Scope)
	if err != nil {
		writeJSON(w, 422, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"policy": policy,
		"chatMode": route, "designDocs": bodies, "designErrors": readErrors, "guideDesign": guide,
	})
}

// The setup guide saves its Scheme and context in global guide objects.
func readProjectGuideDesign(ctx context.Context, objects ObjectSource) *setup.ProjectGuideDesign {
	if objects == nil {
		return nil
	}
	scheme, err := objects.Get(ctx, schemelib.KindScheme, "builtin", "project-guide")
	if err != nil || scheme == nil {
		scheme, err = objects.Get(ctx, schemelib.KindScheme, "global", "project-guide")
	}
	if err != nil || scheme == nil || len(scheme.Content) == 0 {
		return nil
	}
	readMarkdown := func(name string) string {
		obj, err := objects.Get(ctx, schemelib.KindGuideDocument, "global", name)
		if err != nil || obj == nil {
			return ""
		}
		var spec struct{ Markdown string }
		if err := repository.DecodeObjectSpec(obj.Content, &spec); err != nil {
			return ""
		}
		return spec.Markdown
	}
	return &setup.ProjectGuideDesign{
		Scheme:   string(scheme.Content),
		Document: readMarkdown("project-guide"),
		Rules:    readMarkdown("project-guide-rules"),
	}
}
