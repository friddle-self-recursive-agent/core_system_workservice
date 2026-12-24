// bugdoc_invalidate.go —— BugDoc 标记失效执行侧（T-ENG-01，workflow.md BugDoc invalidate 节）。
//
// RunLog.OnBugDocInvalidate 钩子 → 读 BugDoc 原文 → metadata.labels[core/invalidated]=true
// （yaml 无 metadata 区=诚实降级为追加 metadata 区；写入失败 stderr 可见不翻转 run 语义——
// 收尾事实在 run history bugdoc-invalidated 轨迹行权威在案）。删除路径本面不做：裁定=
// 缺省路径标记失效证据留存，cleanTempBugDoc=false=keep 保留原样。
package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// bugDocInvalidateHook 构造 RunOptions.OnBugDocInvalidate 钩子（RunLog 锁外调用）。
func bugDocInvalidateHook(repo repository.Repository, logf func(string, ...any)) func(workflow.RunRecord, string) {
	return func(run workflow.RunRecord, docRef string) {
		if repo == nil {
			return // 文档库缺席=诚实不写（轨迹行已留痕，不发明写路径）
		}
		parts := strings.Split(docRef, "/")
		if len(parts) != 3 {
			return
		}
		kind, scope, name := parts[0], parts[1], parts[2]
		o, err := repo.Get(context.Background(), kind, scope, name)
		if err != nil || o == nil {
			logf("BugDoc 收尾标记失败（读 %s 缺口）: %v", docRef, err)
			return
		}
		var root yaml.Node
		if err := yaml.Unmarshal(o.Content, &root); err != nil {
			logf("BugDoc 收尾标记失败（%s 原文不可解析）: %v", docRef, err)
			return
		}
		if root.Kind != yaml.DocumentNode || len(root.Content) == 0 {
			return
		}
		doc := root.Content[0]
		if doc.Kind != yaml.MappingNode {
			return
		}
		meta := mappingChild(doc, "metadata")
		if meta == nil || meta.Kind != yaml.MappingNode {
			mk := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: schemelib.EnvelopeFieldMetadata}
			meta = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			doc.Content = append(doc.Content, mk, meta)
		}
		labels := mappingChild(meta, "labels")
		if labels == nil || labels.Kind != yaml.MappingNode {
			lk := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "labels"}
			labels = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			meta.Content = append(meta.Content, lk, labels)
		}
		if hasLabel(labels, "core/invalidated") {
			return // 幂等：已标记零提交
		}
		labels.Content = append(labels.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "core/invalidated"},
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "true"})
		out, err := yaml.Marshal(&root)
		if err != nil {
			logf("BugDoc 收尾标记失败（%s 序列化）: %v", docRef, err)
			return
		}
		_, _, err = repo.Write(context.Background(), &repository.Object{
			Kind: kind, Scope: scope, Name: name, ResourceVersion: o.ResourceVersion, Content: out,
		}, "cored-bugdoc-invalidate", "bugdoc-invalidated:"+docRef)
		if err != nil {
			logf("BugDoc 收尾标记写回失败（%s——非权威，轨迹行已留痕）: %v", docRef, err)
			return
		}
		fmt.Fprintf(os.Stderr, "cored: BugDoc 标记失效 %s（core/invalidated=true——证据留存不删除）\n", docRef)
	}
}

// mappingChild 映射节点取键子节点（nil=缺席）。
func mappingChild(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// hasLabel 标签映射已含键判定（幂等锚）。
func hasLabel(labels *yaml.Node, key string) bool {
	for i := 0; i+1 < len(labels.Content); i += 2 {
		if labels.Content[i].Value == key {
			return true
		}
	}
	return false
}
