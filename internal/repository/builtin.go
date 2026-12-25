package repository

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
)

var ErrBuiltin = errors.New("系统内置项可停用或还原，不能删除")

// BuiltinRevision stores the immutable installation baseline. Object edits use
// doc_history. Markdown has no object key, so later revisions live here too.
type BuiltinRevision struct {
	Ref          string `json:"ref"`
	Rev          int64  `json:"rev"`
	Sha          string `json:"sha"`
	At           string `json:"at" bson:"applied_at"`
	FieldManager string `json:"fieldManager" bson:"field_manager"`
	Content      string `json:"content,omitempty" bson:"body"`
}

func (r *SQLiteRepo) InitBuiltins() error {
	if r.mongo != nil {
		return nil
	}
	_, err := r.db.Exec(`CREATE TABLE IF NOT EXISTS builtin_revision (
 ref VARCHAR(512) NOT NULL, rev BIGINT NOT NULL, sha VARCHAR(64) NOT NULL,
 body MEDIUMTEXT NOT NULL, applied_at VARCHAR(64) NOT NULL, field_manager VARCHAR(255) NOT NULL,
 PRIMARY KEY(ref,rev))`)
	return err
}

func (r *SQLiteRepo) SeedBuiltin(ref string, body []byte) error {
	if r.mongo != nil {
		return r.mongo.insertOnce(context.Background(), "builtin_revision", bson.M{"ref": ref, "rev": int64(1)}, bson.M{"sha": fmt.Sprintf("%x", sha256.Sum256(body)), "body": string(body), "applied_at": stampNow(), "field_manager": "cored:initialize"})
	}
	_, err := r.db.Exec(`INSERT OR IGNORE INTO builtin_revision (ref,rev,sha,body,applied_at,field_manager) VALUES (?,1,?,?,?,?)`,
		ref, fmt.Sprintf("%x", sha256.Sum256(body)), string(body), stampNow(), "cored:initialize")
	return err
}

// Builtin returns the current revision for zero, or a specific revision.
func (r *SQLiteRepo) Builtin(ref string, rev int64) (BuiltinRevision, error) {
	if r.mongo != nil {
		return r.mongo.builtin(ref, rev)
	}
	var v BuiltinRevision
	v.Ref = ref
	err := r.db.QueryRow(`SELECT rev,sha,body,applied_at,field_manager FROM builtin_revision
 WHERE ref=? AND (?=0 OR rev=?) ORDER BY rev DESC LIMIT 1`, ref, rev, rev).
		Scan(&v.Rev, &v.Sha, &v.Content, &v.At, &v.FieldManager)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return v, err
}

// BuiltinHistory excludes bodies, including the large root Scheme.
func (r *SQLiteRepo) BuiltinHistory(ref string) ([]BuiltinRevision, error) {
	if r.mongo != nil {
		return r.mongo.builtinHistory(ref)
	}
	rows, err := r.db.Query(`SELECT ref,rev,sha,applied_at,field_manager FROM builtin_revision WHERE ref=? OR (?='' AND rev=1) ORDER BY ref,rev DESC`, ref, ref)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BuiltinRevision
	for rows.Next() {
		var v BuiltinRevision
		if err := rows.Scan(&v.Ref, &v.Rev, &v.Sha, &v.At, &v.FieldManager); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// The unique (ref,rev) key serializes competing writers across replicas.
// Include rev in the token so a restore cannot revive a stale editor.
func (r *SQLiteRepo) AppendBuiltin(prev BuiltinRevision, body []byte, manager string) (BuiltinRevision, error) {
	v := BuiltinRevision{Ref: prev.Ref, Rev: prev.Rev + 1, Content: string(body), At: stampNow(), FieldManager: manager}
	v.Sha = fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%d\n%s", v.Rev, body))))
	var err error
	if r.mongo != nil {
		_, err = r.mongo.Collection("builtin_revision").InsertOne(context.Background(), v)
	} else {
		_, err = r.db.Exec(`INSERT INTO builtin_revision (ref,rev,sha,body,applied_at,field_manager) VALUES (?,?,?,?,?,?)`, v.Ref, v.Rev, v.Sha, v.Content, v.At, manager)
	}
	if err != nil {
		if current, e := r.Builtin(prev.Ref, 0); e == nil && current.Rev != prev.Rev {
			return current, ErrAlreadyExists
		}
	}
	return v, err
}

func (r *SQLiteRepo) IsBuiltin(kind, scope, name string) bool {
	if scope != "global" && scope != "builtin" {
		return false
	}
	if r.mongo != nil {
		_, err := r.Builtin(kind+"/"+scope+"/"+name, 1)
		return err == nil
	}
	var n int
	return r.db.QueryRow("SELECT 1 FROM builtin_revision WHERE ref=? AND rev=1", kind+"/"+scope+"/"+name).Scan(&n) == nil
}
