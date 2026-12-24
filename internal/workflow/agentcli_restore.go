package workflow

import (
	"encoding/json"
	"fmt"
)

// RestoreError is immutable after construction. Never dispatch when a partial
// read leaves the next sequence or the set of active invocations unknown.
func (s *AgentCLISpawnLog) RestoreError() error { return s.restoreErr }

func (s *AgentCLISpawnLog) readSpawns(visit func(AgentCLISpawnRecord)) error {
	var cursor int64
	for {
		rows, err := s.opts.Store.ListAgentCLISpawns(restorePage, cursor)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if row.Seq <= cursor {
				return fmt.Errorf("agent-cli spawn cursor did not advance past %d", cursor)
			}
			cursor = row.Seq
			var fields []string
			if err := json.Unmarshal([]byte(row.Context), &fields); err != nil {
				fields = nil
			}
			rec := AgentCLISpawnRecord{
				Seq: row.Seq, Run: row.Run, Workflow: row.Workflow, Node: row.Node, Phase: row.Phase,
				Provider: row.Provider, Role: row.Role, Context: fields, Status: row.Status,
				FailureEdge: row.FailureEdge, Error: row.Error, Session: row.Session, At: parseNano(row.At),
			}
			if rec.Status == SpawnAgentCLIStarted {
				rec.LoginURL = row.LoginURL
			}
			visit(rec)
		}
		if len(rows) < restorePage {
			return nil
		}
	}
}

// Never evict an outstanding invocation. Otherwise a retry would bypass the
// single-flight check and its original completion could no longer be matched.
func (s *AgentCLISpawnLog) trimLocked() {
	for len(s.ring) > s.opts.RingSize {
		i := 0
		for i < len(s.ring) && s.ring[i].Status == SpawnAgentCLIStarted {
			i++
		}
		if i == len(s.ring) {
			return
		}
		copy(s.ring[i:], s.ring[i+1:])
		s.ring[len(s.ring)-1] = AgentCLISpawnRecord{}
		s.ring = s.ring[:len(s.ring)-1]
		s.dropped++
	}
}

// ReviewRecords consults the durable record for an explicit review only.
// Polling continues to use the bounded in-memory projection.
func (s *AgentCLISpawnLog) ReviewRecords(run int64) ([]AgentCLISpawnRecord, error) {
	if s.restoreErr != nil {
		return nil, s.restoreErr
	}
	if s.opts.Store == nil {
		return s.State().Records, nil
	}
	var records []AgentCLISpawnRecord
	err := s.readSpawns(func(rec AgentCLISpawnRecord) {
		if rec.Run == run {
			records = append(records, rec)
		}
	})
	if err != nil {
		return nil, err
	}
	return records, nil
}
