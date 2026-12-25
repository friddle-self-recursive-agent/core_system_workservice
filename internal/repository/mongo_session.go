package repository

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/mongodocs"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type sessionRow struct {
	S1              string `bson:"stage_s1"`
	S2              string `bson:"stage_s2"`
	S3              string `bson:"stage_s3"`
	MaxChars        int64  `bson:"background_max_chars"`
	BlockAttr       int64  `bson:"block_attribution"`
	AutoUpdate      int64  `bson:"meta_auto_update"`
	Scope           string `bson:"meta_scope"`
	Provider, Model string
	StageScheme     string `bson:"stage_scheme"`
	ScopeScheme     string `bson:"scope_scheme"`
	UpdatedAt       string `bson:"updated_at"`
}

func configRow(cfg SessionConfig, stages, scopes, now string) sessionRow {
	return sessionRow{
		S1: cfg.Stages.S1, S2: cfg.Stages.S2, S3: cfg.Stages.S3,
		MaxChars: int64(cfg.BackgroundMaxChars), BlockAttr: int64(boolInt(cfg.BlockAttribution)), AutoUpdate: int64(boolInt(cfg.MetaAutoUpdate)),
		Scope: strings.Join(cfg.MetaScope, ","), Provider: cfg.Provider, Model: cfg.Model,
		StageScheme: stages, ScopeScheme: scopes, UpdatedAt: now,
	}
}

func (m *mongoStore) setConfig(ctx context.Context, cfg SessionConfig, stages, scopes, now string) error {
	row := configRow(cfg, stages, scopes, now)
	_, err := m.Collection("session_config").UpdateOne(ctx, bson.M{"id": int64(1)}, bson.M{"$set": row}, options.UpdateOne().SetUpsert(true))
	return err
}

func (m *mongoStore) getConfig(ctx context.Context) (sessionRow, error) {
	var row sessionRow
	err := m.Collection("session_config").FindOne(ctx, bson.M{"id": 1}).Decode(&row)
	if errors.Is(err, mongo.ErrNoDocuments) {
		cfg := DefaultSessionConfig()
		stages, _ := json.Marshal(cfg.Scheme)
		scopes, _ := json.Marshal(cfg.ScopeScheme)
		row = configRow(cfg, string(stages), string(scopes), stampNow())
		err = m.Collection("session_config").FindOneAndUpdate(ctx, bson.M{"id": int64(1)}, bson.M{"$setOnInsert": row}, options.FindOneAndUpdate().SetUpsert(true).SetReturnDocument(options.After)).Decode(&row)
	}
	return row, err
}

type writebackRow struct {
	ID                    int64
	At, Resource, Subject string
	SessionID             string `bson:"session_id"`
	Mode                  string
	Importance            int64  `bson:"importance_delta"`
	Tags                  string `bson:"tags_added"`
	Note                  string
	Files                 string `bson:"files_touched"`
	Verdict, Lessons      string
}

func (m *mongoStore) appendWriteback(ctx context.Context, wb SessionWriteback, files, lessons string) error {
	return m.transaction(ctx, "session_writeback", func(ctx context.Context, id int64) error {
		col := m.Collection("session_writeback")
		if wb.Mode == "work-memory" && strings.HasPrefix(wb.Note, "work-event/") {
			err := col.FindOne(ctx, bson.M{"mode": wb.Mode, "resource": wb.Resource, "note": wb.Note}).Err()
			if err == nil {
				return errMongoNoChange
			}
			if !errors.Is(err, mongo.ErrNoDocuments) {
				return err
			}
		}
		_, err := col.InsertOne(ctx, writebackRow{id, wb.At, wb.Resource, wb.Subject, wb.SessionID, wb.Mode, int64(wb.ImportanceDelta), strings.Join(wb.TagsAdded, ","), wb.Note, files, wb.Verdict, lessons})
		return err
	})
}

func (m *mongoStore) writebacks(ctx context.Context, n int, key string) ([]SessionWriteback, error) {
	filter := bson.M{"mode": bson.M{"$ne": "work-memory"}}
	if key != "" {
		filter = bson.M{"mode": "work-memory", "resource": key}
	}
	opts := options.Find().SetSort(mongodocs.Keys("-id")).SetLimit(int64(n))
	cur, err := m.Collection("session_writeback").Find(ctx, filter, opts)
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)
	var out []SessionWriteback
	for cur.Next(ctx) {
		var row writebackRow
		if err := cur.Decode(&row); err != nil {
			return nil, err
		}
		wb := SessionWriteback{At: row.At, Resource: row.Resource, Subject: row.Subject, SessionID: row.SessionID, Mode: row.Mode, ImportanceDelta: int(row.Importance), Note: row.Note, Verdict: row.Verdict}
		out = append(out, decodeWriteback(wb, row.Tags, row.Files, row.Lessons))
	}
	return out, cur.Err()
}
