package repository

import (
	"context"
	"errors"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/mongodocs"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func (m *mongoStore) insertOnce(ctx context.Context, collection string, key, row bson.M) error {
	_, err := m.Collection(collection).UpdateOne(ctx, key, bson.M{"$setOnInsert": row}, options.UpdateOne().SetUpsert(true))
	return err
}

func (m *mongoStore) builtin(ref string, rev int64) (BuiltinRevision, error) {
	filter := bson.M{"ref": ref}
	if rev != 0 {
		filter["rev"] = rev
	}
	var v BuiltinRevision
	err := m.Collection("builtin_revision").FindOne(context.Background(), filter, options.FindOne().SetSort(mongodocs.Keys("-rev"))).Decode(&v)
	if errors.Is(err, mongo.ErrNoDocuments) {
		err = ErrNotFound
	}
	return v, err
}

func (m *mongoStore) builtinHistory(ref string) ([]BuiltinRevision, error) {
	filter := bson.M{"ref": ref}
	if ref == "" {
		filter = bson.M{"rev": 1}
	}
	ctx := context.Background()
	cur, err := m.Collection("builtin_revision").Find(ctx, filter, options.Find().SetSort(mongodocs.Keys("ref -rev")).SetProjection(bson.M{"body": 0}))
	if err != nil {
		return nil, err
	}
	var out []BuiltinRevision
	err = cur.All(ctx, &out)
	return out, err
}

func (r *SQLiteRepo) mongoImport(ctx context.Context, objects []*Object, actor string) error {
	return r.mongo.transaction(ctx, "doc_history", func(ctx context.Context, id int64) error {
		// Reserve the rest of this batch in the same transaction, so every history id is unique.
		if len(objects) > 1 {
			_, err := r.mongo.Collection("docs_state").UpdateOne(ctx, bson.M{"_id": "doc_history"}, bson.M{"$inc": bson.M{"seq": int64(len(objects) - 1)}})
			if err != nil {
				return err
			}
		}
		for i, o := range objects {
			if err := r.importDocument(ctx, nil, o, actor, id+int64(i)); err != nil {
				return err
			}
		}
		return nil
	})
}

func (m *mongoStore) approved(ctx context.Context, scope, id string) (bool, error) {
	err := m.Collection("doc_media_review").FindOne(ctx, bson.M{"scope": scope, "media_id": id}).Err()
	if errors.Is(err, mongo.ErrNoDocuments) {
		return false, nil
	}
	return err == nil, err
}
