package repository

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sysref"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// guardedKind reports whether deleting an object of this kind must check
// references first. Every lifecycle input is guarded; a synced Doc page is a
// projection, not a declaration.
func guardedKind(kind string) bool {
	return scheme.SystemInput(kind) && kind != schemelib.KindDoc && kind != "DesignDoc"
}

// Check in the writer transaction, not only in the console. A direct DELETE
// or a stale plan cannot remove the target of a newly committed dependency.
func guardReferences(tx interface {
	Query(string, ...any) (*sql.Rows, error)
}, kind, scope, name string) error {
	if !guardedKind(kind) {
		return nil
	}
	rows, err := tx.Query("SELECT kind,scope,name,content FROM doc WHERE kind NOT IN ('SessionLog','Report','Judge','DocumentDiff','User','Task','ChangePlan')")
	if err != nil {
		return err
	}
	defer rows.Close()
	target := kind + "/" + scope + "/" + name
	for rows.Next() {
		var k, s, n string
		var raw []byte
		if e := rows.Scan(&k, &s, &n, &raw); e != nil {
			return e
		}
		if e := checkReferences(target, kind, scope, k, s, n, raw); e != nil {
			return e
		}
	}
	return rows.Err()
}

func (r *GitRepo) guardGitReferences(ctx context.Context, kind, scope, name string) error {
	if !guardedKind(kind) {
		return nil
	}
	target := kind + "/" + scope + "/" + name
	for _, k := range r.sch.ListKinds() {
		if sysref.Historical(k.Name) {
			continue
		}
		rows, err := r.List(ctx, k.Name, "")
		if err != nil {
			return err
		}
		for _, o := range rows {
			if e := checkReferences(target, kind, scope, o.Kind, o.Scope, o.Name, o.Content); e != nil {
				return e
			}
		}
	}
	return nil
}

func checkReferences(target, kind, scope, k, s, n string, raw []byte) error {
	if k+"/"+s+"/"+n == target || sysref.Historical(k) {
		return nil
	}
	if kind == schemelib.KindServiceDesc && strings.SplitN(s, "/", 2)[0] == scope && k != schemelib.KindDoc {
		return fmt.Errorf("仍有下属资源，必须先解除绑定或迁移")
	}
	fields, e := sysref.Fields(raw)
	if e != nil {
		return fmt.Errorf("依赖图无法完整解析，已阻止删除")
	}
	if k == schemelib.KindDoc && fields["managedBy"] == "cored.system-sync/v1" {
		return nil
	}
	for _, r := range sysref.Links(k, s, fields) {
		if r.To == target || kind == schemelib.KindServiceDesc && strings.Split(r.To, "/")[1] == scope {
			return fmt.Errorf("仍有引用，必须先迁移依赖")
		}
	}
	return nil
}
