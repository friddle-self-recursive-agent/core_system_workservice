package apiserver

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/delivery"
	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func WithDeliveryWorkflow(bind func(context.Context, *lc.Object, string) workflow.SpecView) Option {
	return func(o *options) { o.deliveryWorkflow = bind }
}
func (l *systemLifecycle) graph(ctx context.Context) (*lc.Graph, error) {
	g, err := lc.Snapshot(ctx, l.objects, l.sch)
	if err != nil {
		return nil, err
	}
	g.EnvironmentDocs = l.environmentDocs(ctx)
	if l.o != nil && l.o.designDocs != nil {
		g.RefreshSystemEnvironments()
	}
	if l.o.deliveryWorkflow == nil {
		return g, nil
	}
	g.DeliveryBindings = func(obj *lc.Object, system string) (delivery.Bindings, error) {
		b := delivery.Bindings{Versions: map[string]int64{lc.ID(obj): obj.ResourceVersion}, Documents: map[string]string{}}
		view := l.o.deliveryWorkflow(ctx, obj, system)
		if view.BindingError != "" {
			return b, fmt.Errorf("%s", view.BindingError)
		}
		b.WorkflowDigest = workflow.ExecutionSpecDigest(view)
		for _, n := range view.Nodes {
			for ref, rv := range n.PrerequisiteVersions {
				b.Versions[ref] = rv
			}
			for ref, rv := range n.SchemeVersions {
				b.Versions[ref] = rv
			}
			if n.Connector != "" && n.Op != "" {
				b.Operations = append(b.Operations, "ConnectorOps/global/"+n.Connector+"#"+n.Op)
			}
			if n.NodeExecute != "" {
				ref := n.NodeExecute
				if !strings.Contains(ref, "/") {
					ref = "NodeExecuteOps/global/" + ref
				}
				for bound := range n.SchemeVersions {
					if strings.HasPrefix(bound, "NodeExecuteOps/") {
						ref = bound
						break
					}
				}
				b.Operations = append(b.Operations, ref+"#"+n.Op)
			}
			for _, op := range n.Startup {
				for _, name := range op.Ops {
					b.Operations = append(b.Operations, op.Ref+"#"+name)
				}
			}
			for _, ref := range slices.Concat(n.RefDocs, n.RefRules, n.DocumentDiffRefs) {
				if _, seen := b.Documents[ref]; seen {
					continue
				}
				parts := strings.SplitN(ref, "/", 3)
				if len(parts) != 3 {
					return b, fmt.Errorf("无效工作引用 %s", ref)
				}
				var data []byte
				if parts[0] == "DesignDoc" {
					d, e := (bundledDesignDocs{DesignDocs: l.o.designDocs}).Read(parts[1], parts[2])
					if e != nil || d == nil {
						return b, fmt.Errorf("无法读取 %s", ref)
					}
					data = []byte(d.ContentStr)
				} else {
					doc, e := l.objects.Get(ctx, parts[0], parts[1], parts[2])
					if e != nil || doc == nil {
						return b, fmt.Errorf("无法读取 %s", ref)
					}
					data = doc.Content
					b.Versions[ref] = doc.ResourceVersion
				}
				b.Documents[ref] = fmt.Sprintf("%x", sha256.Sum256(data))
			}
		}
		for _, op := range b.Operations {
			ref, _, _ := strings.Cut(op, "#")
			if n := g.Index[ref]; n != nil {
				b.Versions[ref] = n.Revision
			} else if _, pinned := b.Versions[ref]; !pinned {
				return b, fmt.Errorf("操作引用不存在 %s", ref)
			}
		}
		slices.Sort(b.Operations)
		b.Operations = slices.Compact(b.Operations)
		return b, nil
	}
	return g, nil
}
