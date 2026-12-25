package repository

import (
	"context"
	"errors"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/mongodocs"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func (m *mongoStore) eachDoc(ctx context.Context, filter bson.M, opts *options.FindOptionsBuilder, f func(mongoDoc) error) error {
	cur, err := m.Collection("doc").Find(ctx, filter, opts)
	if err != nil {
		return err
	}
	defer cur.Close(ctx)
	for cur.Next(ctx) {
		var row mongoDoc
		if err := cur.Decode(&row); err != nil {
			return err
		}
		if err := f(row); err != nil {
			return err
		}
	}
	return cur.Err()
}

func (d mongoDoc) object(meta bool) *Object {
	o := &Object{Kind: d.Kind, Scope: d.Scope, Name: d.Name, ResourceVersion: d.RV}
	if !meta {
		o.Content = []byte(d.Content)
	}
	return o
}

func (m *mongoStore) list(ctx context.Context, kind, scope string, meta bool) ([]*Object, error) {
	filter := bson.M{"kind": kind}
	if scope != "" {
		filter["scope"] = scope
	}
	opts := options.Find().SetSort(mongodocs.Keys("scope name"))
	if meta {
		opts.SetProjection(bson.M{"content": 0})
	}
	var out []*Object
	err := m.eachDoc(ctx, filter, opts, func(row mongoDoc) error {
		if documentReadable(ctx, row.Kind, row.Scope) {
			out = append(out, row.object(meta))
		}
		return nil
	})
	return out, err
}

func (m *mongoStore) search(ctx context.Context, needle string, limit int) ([]*Object, int, int, map[string]int, error) {
	// Only matched rows need to transfer their content. Permissions precede all counts.
	matched, scanned := 0, 0
	byKind := map[string]int{}
	out := []*Object{}
	index := bson.M{"$indexOfBytes": bson.A{"$content", bson.M{"$literal": needle}}}
	hit := bson.M{"$gte": bson.A{index, 0}}
	projection := bson.M{"kind": 1, "scope": 1, "name": 1, "resource_version": 1, "content": bson.M{"$cond": bson.A{hit, "$content", ""}}}
	opts := options.Find().SetProjection(projection).SetSort(mongodocs.Keys("kind scope name"))
	err := m.eachDoc(ctx, bson.M{}, opts, func(row mongoDoc) error {
		if !documentReadable(ctx, row.Kind, row.Scope) {
			return nil
		}
		scanned++
		if row.Content != "" {
			matched++
			byKind[row.Kind]++
			if len(out) < limit {
				out = append(out, row.object(false))
			}
		}
		return nil
	})
	return out, scanned, matched, byKind, err
}

func (m *mongoStore) history(ctx context.Context, key bson.M) ([]DocHistoryRow, error) {
	projection := bson.M{"rev": 1, "field_manager": 1, "applied_at": 1, "bytes": bson.M{"$strLenBytes": "$content"}}
	cur, err := m.Collection("doc_history").Find(ctx, key, options.Find().SetSort(mongodocs.Keys("-rev -id")).SetProjection(projection))
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)
	out := []DocHistoryRow{}
	for cur.Next(ctx) {
		var row struct {
			Rev     int64
			At      string `bson:"applied_at"`
			Manager string `bson:"field_manager"`
			Bytes   int
		}
		if err := cur.Decode(&row); err != nil {
			return nil, err
		}
		at, _ := time.Parse(time.RFC3339Nano, row.At)
		out = append(out, DocHistoryRow{Rev: row.Rev, AppliedAt: at, FieldManager: row.Manager, Bytes: row.Bytes})
	}
	if err := cur.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		_, err = m.current(ctx, key)
	}
	return out, err
}

func (m *mongoStore) revision(ctx context.Context, key bson.M, rv int64) (string, error) {
	current, err := m.current(ctx, key)
	if err == nil && current.RV == rv {
		return current.Content, nil
	}
	if err != nil && !errors.Is(err, ErrNotFound) {
		return "", err
	}
	key["rev"] = rv
	var row mongoDoc
	e := m.Collection("doc_history").FindOne(ctx, key, options.FindOne().SetSort(mongodocs.Keys("-id"))).Decode(&row)
	if errors.Is(e, mongo.ErrNoDocuments) {
		if err != nil {
			return "", err
		}
		return "", ErrRevNotFound
	}
	return row.Content, e
}

func (m *mongoStore) seed(o *Object) error {
	return m.transaction(context.Background(), "doc_history", func(ctx context.Context, id int64) error {
		return m.save(ctx, o, o.ResourceVersion, id, o.Content, "seed:import")
	})
}

func (m *mongoStore) count(ctx context.Context) (int64, error) {
	return m.Collection("doc").CountDocuments(ctx, bson.M{})
}

func (m *mongoStore) cleanupRows(kind string) ([]cleanupRow, error) {
	var out []cleanupRow
	opts := options.Find().SetSort(mongodocs.Keys("-updated_at -resource_version -name")).SetProjection(bson.M{"content": 0})
	err := m.eachDoc(context.Background(), bson.M{"kind": kind}, opts, func(row mongoDoc) error {
		out = append(out, cleanupRow{row.Scope, row.Name, row.RV, row.UpdatedAt})
		return nil
	})
	return out, err
}
