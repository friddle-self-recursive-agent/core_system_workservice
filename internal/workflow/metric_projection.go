package workflow

import (
	"encoding/json"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
)

// Only count entries. A malformed optional manifest must not discard the
// usage and timing of every other snapshot in the same run.
type metricManifest []struct{}

func (m *metricManifest) UnmarshalJSON(raw []byte) error {
	var entries []struct{}
	_ = json.Unmarshal(raw, &entries)
	*m = entries
	return nil
}

// MetricRunFromRow reads just the inputs to BuildRunMetrics and the metrics
// list. The detail endpoint still restores the full run. Do not reuse the stored
// aggregate here: older rows may lack it and active durations depend on now.
func MetricRunFromRow(row runtimestore.RunRow) RunRecord {
	type metricSpec struct {
		WorkflowScope, SuspendWhy, LLMSnapshots, NodeArtifacts, RawSessions, Interventions string
	}
	spec := parseJSONT[metricSpec](row.SpecJSON)
	r := RunRecord{
		Run: row.Run, Workflow: row.Workflow, WorkflowScope: spec.WorkflowScope,
		Phase: row.Phase, Status: row.Status, Title: row.Title, SuspendWhy: spec.SuspendWhy,
		SpecSource: row.SpecSource, Involved: row.Involved, StartedAt: parseNano(row.StartedAt),
		NodeArtifacts: parseJSONT[[]NodeArtifact](spec.NodeArtifacts),
		RawSessions:   parseJSONT[[]RawSessionRef](spec.RawSessions),
		Interventions: parseJSONT[[]HumanIntervention](spec.Interventions),
	}
	_ = json.Unmarshal([]byte(row.HistoryJSON), &r.History)
	// Decode only counters and manifest cardinality. Never retain reference
	// text, prompts or responses in the metrics list.
	type snapshot struct {
		Node, Op, Kind, Model string
		Usage                 *LLMUsage
		Tokens                map[string]any
		Refs                  []string
		ContextSize           *ContextSize
		ContextPack           struct {
			ContextBytes, ContextBudgetBytes any
			Manifest                         metricManifest
		}
		Relevance *Relevance
	}
	for _, s := range parseJSONT[[]snapshot](spec.LLMSnapshots) {
		cp := s.ContextPack
		s.ContextSize = measuredContext(s.ContextSize, cp.ContextBytes, cp.ContextBudgetBytes, cp.Manifest)
		r.LLMSnapshots = append(r.LLMSnapshots, LLMSnapshot{
			Node: s.Node, Op: s.Op, Kind: s.Kind, Model: s.Model,
			Usage: s.Usage, Tokens: s.Tokens, Refs: s.Refs, ContextSize: s.ContextSize, Relevance: s.Relevance,
		})
	}
	return r
}
