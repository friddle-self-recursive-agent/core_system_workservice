package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type documentAccessKey struct{}

type documentAccess struct {
	actor string
	allow func(scope, action string) bool
}

// WithDocumentAccess carries the server's current authorization to document readers.
func WithDocumentAccess(ctx context.Context, actor string, allow func(scope, action string) bool) context.Context {
	return context.WithValue(ctx, documentAccessKey{}, documentAccess{actor: actor, allow: allow})
}

func DocumentActor(ctx context.Context) string {
	access, _ := ctx.Value(documentAccessKey{}).(documentAccess)
	return access.actor
}

func DocumentAllowed(ctx context.Context, scope, action string) bool {
	access, _ := ctx.Value(documentAccessKey{}).(documentAccess)
	return scope != "" && access.actor != "" && access.allow != nil && access.allow(scope, action)
}

// ScopedRuntimeObject identifies ordinary documents and Providers owned by a system.
func ScopedRuntimeObject(kind, scope string) bool {
	kind = strings.TrimSpace(kind)
	return kind == schemelib.KindReport || kind == "Judge" || strings.EqualFold(kind, scheme.DocumentKind) ||
		strings.EqualFold(kind, schemelib.KindProvider) && scope != "global" && scope != "builtin"
}

func documentReadable(ctx context.Context, kind, scope string) bool {
	return !ScopedRuntimeObject(kind, scope) || DocumentAllowed(ctx, scope, "read")
}

func (r *SQLiteRepo) documentMetaPage(ctx context.Context, kind, scope, search, afterScope, afterName string, limit int) ([]*Object, int, error) {
	rows, err := r.ListMeta(ctx, kind, scope)
	if err != nil {
		return nil, 0, err
	}
	var result []*Object
	total := 0
	search = strings.ToLower(strings.TrimSpace(search))
	for _, row := range rows {
		if !strings.Contains(strings.ToLower(row.Scope+" "+row.Name+" "+row.Kind), search) {
			continue
		}
		total++
		if len(result) < limit && (row.Scope > afterScope || row.Scope == afterScope && row.Name > afterName) {
			result = append(result, row)
		}
	}
	return result, total, nil
}

// ImportDocuments makes an entire prepared batch visible together. Existing versions
// can be retried with the same content or updated using their expected revision.
func (r *SQLiteRepo) ImportDocuments(ctx context.Context, objects []*Object, actor string) error {
	if len(objects) == 0 || actor == "" {
		return errors.New("document import requires documents and an authenticated actor")
	}
	for _, object := range objects {
		if object == nil || object.Kind != scheme.DocumentKind && (object.Kind != schemelib.KindProvider || !ScopedRuntimeObject(object.Kind, object.Scope)) ||
			!DocumentAllowed(ctx, object.Scope, "write") {
			return errors.New("document import denied")
		}
	}
	if r.mongo != nil {
		return r.mongoImport(ctx, objects, actor)
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, object := range objects {
		if err := r.importDocument(ctx, tx, object, actor, 0); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r *SQLiteRepo) importDocument(ctx context.Context, tx *sql.Tx, o *Object, actor string, historyID int64) error {
	kind, err := objectKeyValidation(r.sch, o.Kind, o.Scope, o.Name)
	if err != nil {
		return err
	}
	if err := scheme.ValidateDoc(kind, o.Content); err != nil {
		return err
	}
	if o.Kind == schemelib.KindProvider {
		if err := scheme.ValidateProviderSubtypeSpec(scheme.SpecOfYAMLDoc(o.Content)); err != nil {
			return err
		}
	}
	doc, container, body, markdown, err := splitDoc(o.Content)
	if err != nil {
		return err
	}
	meta, err := metaOf(container)
	if err != nil || meta.Name != o.Name || meta.Scope != o.Scope {
		return ErrIdentity
	}
	var old string
	var revision int64
	if r.mongo != nil {
		row, e := r.mongo.current(ctx, docKey(o.Kind, o.Scope, o.Name))
		old, revision, err = row.Content, row.RV, e
		if errors.Is(e, ErrNotFound) {
			err = sql.ErrNoRows
		}
	} else {
		err = tx.QueryRowContext(ctx, "SELECT content, resource_version FROM doc WHERE kind=? AND scope=? AND name=?",
			o.Kind, o.Scope, o.Name).Scan(&old, &revision)
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil {
		previous, err := canonicalWithoutRV([]byte(old))
		if err != nil {
			return err
		}
		next, err := canonicalWithoutRV(o.Content)
		if err != nil {
			return err
		}
		if previous == next {
			return nil
		}
	}
	if revision != o.ResourceVersion {
		return &ConflictError{Kind: o.Kind, Scope: o.Scope, Name: o.Name, Expected: o.ResourceVersion, Current: revision}
	}
	if err := setResourceVersion(container, revision+1); err != nil {
		return err
	}
	content, err := encodeDoc(doc, body, markdown)
	if err != nil {
		return err
	}
	if r.mongo != nil {
		return r.mongo.save(ctx, o, revision+1, historyID, content, actor)
	}
	now := stampNow()
	if revision == 0 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO doc
			(kind,scope,name,content,resource_version,updated_at) VALUES (?,?,?,?,?,?)`,
			o.Kind, o.Scope, o.Name, string(content), revision+1, now); err != nil {
			return err
		}
	} else {
		result, err := tx.ExecContext(ctx, `UPDATE doc SET content=?,resource_version=?,updated_at=?
			WHERE kind=? AND scope=? AND name=? AND resource_version=?`,
			string(content), revision+1, now, o.Kind, o.Scope, o.Name, revision)
		if err != nil {
			return err
		}
		changed, err := result.RowsAffected()
		if err != nil || changed != 1 {
			return fmt.Errorf("document revision changed during import")
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO doc_history
		(kind,scope,name,rev,content,applied_at,field_manager) VALUES (?,?,?,?,?,?,?)`,
		o.Kind, o.Scope, o.Name, revision+1, string(content), now, actor)
	return err
}

// DocumentMediaApproved records review against the immutable media ID in its scope.
func (r *SQLiteRepo) DocumentMediaApproved(ctx context.Context, scope, id string) (bool, error) {
	if !DocumentAllowed(ctx, scope, "read") {
		return false, ErrNotFound
	}
	if r.mongo != nil {
		return r.mongo.approved(ctx, scope, id)
	}
	var found int
	err := r.db.QueryRowContext(ctx, "SELECT 1 FROM doc_media_review WHERE scope=? AND media_id=?", scope, id).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (r *SQLiteRepo) ApproveDocumentMedia(ctx context.Context, scope, id, actor string) error {
	if !DocumentAllowed(ctx, scope, "media:review") || actor == "" {
		return ErrNotFound
	}
	if r.mongo != nil {
		return r.mongo.insertOnce(ctx, "doc_media_review", bson.M{"scope": scope, "media_id": id}, bson.M{"reviewed_by": actor, "reviewed_at": stampNow()})
	}
	_, err := r.db.ExecContext(ctx, `INSERT INTO doc_media_review (scope,media_id,reviewed_by,reviewed_at)
		VALUES (?,?,?,?) ON CONFLICT (scope,media_id) DO NOTHING`, scope, id, actor, stampNow())
	return err
}
