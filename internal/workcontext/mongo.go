package workcontext

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func NewMongo(db *mongo.Database, warn func(error)) (*Library, error) {
	if db == nil {
		return nil, errors.New("missing MongoDB document database")
	}
	return &Library{mongo: &mongoLibrary{db}, warn: warn}, nil
}

type mongoLibrary struct{ *mongo.Database }
type storedPayload struct{ ID, Payload string }

func (m *mongoLibrary) load(table string, filter bson.M, into any) error {
	var row storedPayload
	err := m.Collection(table).FindOne(context.Background(), filter, options.FindOne().SetSort(bson.M{"stamp": -1})).Decode(&row)
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(row.Payload), into)
}

func (m *mongoLibrary) get(key string) (item, error) {
	var v item
	err := m.load("work_context_views", bson.M{"id": key}, &v)
	if errors.Is(err, mongo.ErrNoDocuments) {
		err = nil
	}
	return v, err
}

func (m *mongoLibrary) put(key, ref string, v item) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	row := bson.M{"id": key, "dep": Hash(ref), "stamp": time.Now().UnixNano(), "payload": string(raw)}
	_, err = m.Collection("work_context_views").ReplaceOne(context.Background(), bson.M{"id": key}, row, options.Replace().SetUpsert(true))
	return err
}

func (m *mongoLibrary) affected(ref string, out map[string]item) error {
	ctx := context.Background()
	cur, err := m.Collection("work_context_views").Find(ctx, bson.M{"dep": Hash(ref)})
	if err != nil {
		return err
	}
	defer cur.Close(ctx)
	for cur.Next(ctx) {
		var row storedPayload
		var v item
		if err := cur.Decode(&row); err != nil {
			return err
		}
		if json.Unmarshal([]byte(row.Payload), &v) == nil && v.Recipe.Ref == ref && recipeID(v.Recipe) == row.ID {
			out[row.ID] = v
		}
	}
	return cur.Err()
}

func (m *mongoLibrary) remove(id string) error {
	_, err := m.Collection("work_context_views").DeleteOne(context.Background(), bson.M{"id": id})
	return err
}

func (m *mongoLibrary) previous(key string, r *Record) (bool, error) {
	err := m.load("work_context_records", bson.M{"bucket": Hash(key), "stamp": bson.M{"$gt": time.Now().Add(-30 * 24 * time.Hour).UnixNano()}}, r)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return false, nil
	}
	return err == nil, err
}

func (m *mongoLibrary) complete(key, event string, now time.Time, payload string) error {
	_, err := m.Collection("work_context_records").UpdateOne(context.Background(), bson.M{"id": ID([]string{key, event})}, bson.M{"$setOnInsert": bson.M{"bucket": Hash(key), "stamp": now.UnixNano(), "payload": payload}}, options.UpdateOne().SetUpsert(true))
	return err
}

func (m *mongoLibrary) expire(table string, cutoff int64) error {
	_, err := m.Collection(table).DeleteMany(context.Background(), bson.M{"stamp": bson.M{"$lt": cutoff}})
	return err
}
