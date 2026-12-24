package opslog

import "context"

// ProposalOrigins reads only successful creation records. Approval, edits and
// retries must not replace the source of a proposal. When a key was reused,
// the newest creation belongs to the current object.
func (s *SQLiteStore) ProposalOrigins(ctx context.Context, ref string) (map[string]ApplyLog, error) {
	query := `SELECT obj,field_manager,reason_ref,provenance FROM apply_log
 WHERE result='ok' AND resource_version=1 AND obj LIKE 'Proposal/%'`
	var args []any
	if ref != "" {
		query += " AND obj=?"
		args = append(args, ref)
	}
	rows, err := s.db.QueryContext(ctx, query+" ORDER BY ts DESC", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]ApplyLog{}
	for rows.Next() {
		var l ApplyLog
		if err := rows.Scan(&l.Obj, &l.FieldManager, &l.ReasonRef, &l.Provenance); err != nil {
			return nil, err
		}
		if _, ok := out[l.Obj]; !ok {
			out[l.Obj] = l
		}
	}
	return out, rows.Err()
}
