package runtimestore

import (
	"database/sql"
	"encoding/json"
	"errors"
)

// Display metadata never changes a pinned workflow revision or its execution inputs.
type WorkflowDisplay struct {
	Scope       string `json:"scope"`
	Name        string `json:"name"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Revision    int64  `json:"revision"`
}
type DisplayStore interface {
	WorkflowDisplays() (map[string]WorkflowDisplay, error)
	SaveWorkflowDisplay(WorkflowDisplay) error
	UpdateRunDisplay(int64, string, *string) error
}

var ErrDisplayChanged = errors.New("名称或介绍已更新，请刷新后再修改")

func (s *SQLiteStore) WorkflowDisplays() (map[string]WorkflowDisplay, error) {
	rows, err := s.db.Query("SELECT scope,name,title,description,revision FROM rt_workflow_display")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string]WorkflowDisplay{}
	for rows.Next() {
		var d WorkflowDisplay
		if err := rows.Scan(&d.Scope, &d.Name, &d.Title, &d.Description, &d.Revision); err != nil {
			return nil, err
		}
		result[d.Scope+"/"+d.Name] = d
	}
	return result, rows.Err()
}
func (s *SQLiteStore) SaveWorkflowDisplay(d WorkflowDisplay) error {
	var result sql.Result
	var err error
	if d.Revision == 0 {
		result, err = s.db.Exec("INSERT OR IGNORE INTO rt_workflow_display (scope,name,title,description,revision) VALUES (?,?,?,?,1)", d.Scope, d.Name, d.Title, d.Description)
	} else {
		result, err = s.db.Exec("UPDATE rt_workflow_display SET title=?,description=?,revision=revision+1 WHERE scope=? AND name=? AND revision=?", d.Title, d.Description, d.Scope, d.Name, d.Revision)
	}
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrDisplayChanged
	}
	return nil
}
func (m *MemoryStore) WorkflowDisplays() (map[string]WorkflowDisplay, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]WorkflowDisplay{}
	for k, v := range m.displays {
		out[k] = v
	}
	return out, nil
}
func (m *MemoryStore) SaveWorkflowDisplay(d WorkflowDisplay) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.displays == nil {
		m.displays = map[string]WorkflowDisplay{}
	}
	key := d.Scope + "/" + d.Name
	if m.displays[key].Revision != d.Revision {
		return ErrDisplayChanged
	}
	d.Revision++
	m.displays[key] = d
	return nil
}

// Patch just the requested fields. Older, archived and newer-version rows may
// contain evidence that this process cannot reconstruct from a RunRecord.
func patchRunDisplay(raw string, description *string) (string, error) {
	fields := map[string]json.RawMessage{}
	if raw != "" && raw != "null" {
		if err := json.Unmarshal([]byte(raw), &fields); err != nil {
			return "", err
		}
	}
	if fields == nil {
		fields = map[string]json.RawMessage{}
	}
	fields["titleSource"] = json.RawMessage(`"manual"`)
	if description != nil {
		fields["description"], _ = json.Marshal(*description)
	}
	encoded, err := json.Marshal(fields)
	return string(encoded), err
}
func (s *SQLiteStore) UpdateRunDisplay(id int64, title string, description *string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var raw string
	if err := tx.QueryRow("SELECT spec_json FROM rt_run_records WHERE run=?", id).Scan(&raw); err != nil {
		return err
	}
	updated, err := patchRunDisplay(raw, description)
	if err != nil {
		return err
	}
	if _, err = tx.Exec("UPDATE rt_run_records SET title=?,spec_json=? WHERE run=?", title, updated, id); err != nil {
		return err
	}
	return tx.Commit()
}
func (m *MemoryStore) UpdateRunDisplay(id int64, title string, description *string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, row := range m.runs {
		if row.Run != id {
			continue
		}
		updated, err := patchRunDisplay(row.SpecJSON, description)
		if err != nil {
			return err
		}
		m.runs[i].Title = title
		m.runs[i].SpecJSON = updated
		return nil
	}
	return sql.ErrNoRows
}
