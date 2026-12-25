// Package mongodocs holds the shared schema for cored and the offline docs copier.
package mongodocs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/mongo/writeconcern"
)

type Config struct {
	URI, Database, User, Password string
}

func FromEnv() Config {
	db := os.Getenv("CORE_SYSTEM_MONGODB_DATABASE")
	if db == "" {
		db = "docs"
	}
	return Config{os.Getenv("CORE_SYSTEM_MONGODB_URI"), db, os.Getenv("CORE_SYSTEM_MONGODB_USER"), os.Getenv("CORE_SYSTEM_MONGODB_PASSWORD")}
}

func (c Config) Connect(ctx context.Context) (*mongo.Database, error) {
	if !regexp.MustCompile("^[a-zA-Z0-9_]{1,63}$").MatchString(c.Database) ||
		c.Database == "admin" || c.Database == "local" || c.Database == "config" || c.Database == "ops" || c.Database == "secrets" {
		return nil, errors.New("invalid MongoDB docs database")
	}
	if c.URI == "" || strings.Contains(c.URI, "@") || (c.User == "") != (c.Password == "") {
		return nil, errors.New("set CORE_SYSTEM_MONGODB_URI and supply credentials separately")
	}
	opts := options.Client().ApplyURI(c.URI).SetServerSelectionTimeout(10 * time.Second).SetTimeout(45 * time.Second).SetWriteConcern(writeconcern.Majority())
	if c.User != "" {
		opts.SetAuth(options.Credential{Username: c.User, Password: c.Password, AuthSource: c.Database})
	}
	client, err := mongo.Connect(opts)
	if err != nil {
		return nil, errors.New("invalid MongoDB configuration")
	}
	var hello struct {
		SetName string `bson:"setName"`
		Primary bool   `bson:"isWritablePrimary"`
	}
	err = client.Database("admin").RunCommand(ctx, bson.D{{Key: "hello", Value: 1}}).Decode(&hello)
	if err != nil || hello.SetName == "" || !hello.Primary {
		client.Disconnect(context.Background())
		return nil, errors.New("MongoDB docs requires an authenticated connection to a writable replica set primary")
	}
	return client.Database(c.Database), nil
}

// SQL 主键原样保留。删除后重建可以再次产生 rev=1，历史只对 id 加唯一约束。
type Table struct {
	Name, Key, Fields, Numbers string
}

var Tables = []Table{
	{"doc", "kind scope name", "kind scope name content resource_version updated_at", "resource_version"},
	{"doc_history", "id", "id kind scope name rev content applied_at field_manager", "id rev"},
	{"builtin_revision", "ref rev", "ref rev sha body applied_at field_manager", "rev"},
	{"doc_media_review", "scope media_id", "scope media_id reviewed_by reviewed_at", ""},
	{"session_config", "id", "id stage_s1 stage_s2 stage_s3 background_max_chars block_attribution meta_auto_update meta_scope provider model stage_scheme scope_scheme updated_at", "id background_max_chars block_attribution meta_auto_update"},
	{"session_writeback", "id", "id at resource subject session_id mode importance_delta tags_added note files_touched verdict lessons", "id importance_delta"},
	{"work_context_records", "id", "id bucket stamp payload", "stamp"},
	{"work_context_views", "id", "id dep stamp payload", "stamp"},
}

func Keys(names string) bson.D {
	var keys bson.D
	for _, name := range strings.Fields(names) {
		dir := 1
		if strings.HasPrefix(name, "-") {
			dir = -1
			name = name[1:]
		}
		keys = append(keys, bson.E{Key: name, Value: dir})
	}
	return keys
}

func EnsureIndexes(ctx context.Context, db *mongo.Database) error {
	extra := map[string][]string{
		"doc":                  {"kind -updated_at -resource_version -name"},
		"doc_history":          {"kind scope name -rev -id"},
		"session_writeback":    {"mode resource -id"},
		"work_context_records": {"bucket -stamp", "stamp"},
		"work_context_views":   {"dep", "stamp"},
	}
	for _, t := range Tables {
		indexes := []mongo.IndexModel{{Keys: Keys(t.Key), Options: options.Index().SetUnique(true)}}
		for _, fields := range extra[t.Name] {
			indexes = append(indexes, mongo.IndexModel{Keys: Keys(fields)})
		}
		if _, err := db.Collection(t.Name).Indexes().CreateMany(ctx, indexes); err != nil {
			return fmt.Errorf("index %s: %w", t.Name, err)
		}
	}
	return nil
}

// A migration interrupted at any point must never become authoritative on startup.
func Ready(ctx context.Context, db *mongo.Database) error {
	err := db.Collection("docs_state").FindOne(ctx, bson.M{"_id": "migration", "status": bson.M{"$ne": "verified"}}).Err()
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil
	}
	if err != nil {
		return err
	}
	return errors.New("MongoDB docs migration incomplete")
}
