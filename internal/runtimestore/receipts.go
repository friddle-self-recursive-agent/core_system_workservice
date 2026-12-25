package runtimestore

import (
	"cmp"
	"slices"
	"strings"
)

// SpawnReceipt deliberately excludes dispatch inputs, login URLs and session IDs.
type SpawnReceipt struct {
	Run                                                              int64
	Source, Node, Phase, Service, Op, Status, FailureEdge, Error, At string
}

type ReceiptReader interface {
	SpawnReceipts(ids []int64, service, node string, limit int) ([]SpawnReceipt, error)
}

func (s *SQLiteStore) SpawnReceipts(ids []int64, service, node string, limit int) ([]SpawnReceipt, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var out []SpawnReceipt
	for _, src := range []string{"service", "agent"} {
		var args []any
		for _, id := range ids {
			args = append(args, id)
		}
		fields := "service, op FROM rt_service_spawns"
		if src == "agent" {
			if service != "" {
				continue
			}
			fields = "'', '' FROM rt_agentcli_spawns"
		}
		query := "SELECT run, node, phase, status, failure_edge, error, at, " + fields + " WHERE run IN (?" + strings.Repeat(",?", len(ids)-1) + ")"
		if service != "" {
			query += " AND service=?"
			args = append(args, service)
		}
		if node != "" {
			query += " AND node=?"
			args = append(args, node)
		}
		rows, err := s.db.Query(query+" ORDER BY seq DESC LIMIT ?", append(args, listLimit(limit))...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			r := SpawnReceipt{Source: src}
			if err := rows.Scan(&r.Run, &r.Node, &r.Phase, &r.Status, &r.FailureEdge, &r.Error, &r.At, &r.Service, &r.Op); err != nil {
				rows.Close()
				return nil, err
			}
			out = append(out, r)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (m *MemoryStore) SpawnReceipts(ids []int64, service, node string, limit int) ([]SpawnReceipt, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []SpawnReceipt
	matches := func(id int64, n string) bool { return slices.Contains(ids, id) && (node == "" || n == node) }
	// Sequence numbers, not completion order, identify the newest attempts.
	services := slices.Clone(m.spawns)
	slices.SortFunc(services, func(a, b ServiceSpawnRow) int { return cmp.Compare(b.Seq, a.Seq) })
	for _, r := range services {
		if (service == "" || r.Service == service) && matches(r.Run, r.Node) {
			out = append(out, SpawnReceipt{Run: r.Run, Source: "service", Node: r.Node, Phase: r.Phase, Service: r.Service, Op: r.Op, Status: r.Status, FailureEdge: r.FailureEdge, Error: r.Error, At: r.At})
			if len(out) >= listLimit(limit) {
				break
			}
		}
	}
	if service == "" {
		agents := slices.Clone(m.cliSpawns)
		slices.SortFunc(agents, func(a, b AgentCLISpawnRow) int { return cmp.Compare(b.Seq, a.Seq) })
		base := len(out)
		for _, r := range agents {
			if matches(r.Run, r.Node) {
				out = append(out, SpawnReceipt{Run: r.Run, Source: "agent", Node: r.Node, Phase: r.Phase, Status: r.Status, FailureEdge: r.FailureEdge, Error: r.Error, At: r.At})
				if len(out)-base >= listLimit(limit) {
					break
				}
			}
		}
	}
	return out, nil
}
