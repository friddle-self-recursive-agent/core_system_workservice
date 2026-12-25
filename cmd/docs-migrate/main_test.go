package main

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/mongodocs"
	"go.mongodb.org/mongo-driver/v2/bson"
	_ "modernc.org/sqlite"
)

func TestCopy(t *testing.T) {
	ctx := context.Background()
	source, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	tx, err := source.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, table := range mongodocs.Tables {
		var columns, values []string
		numbers := strings.Fields(table.Numbers)
		for _, field := range strings.Fields(table.Fields) {
			if slices.Contains(numbers, field) {
				columns = append(columns, field+" INTEGER")
				values = append(values, "42")
			} else {
				columns = append(columns, field+" TEXT")
				values = append(values, "'原文 "+field+"\n'")
			}
		}
		if _, err := tx.Exec("CREATE TABLE " + table.Name + "(" + strings.Join(columns, ",") + ")"); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec("INSERT INTO " + table.Name + " VALUES (" + strings.Join(values, ",") + ")"); err != nil {
			t.Fatal(err)
		}
	}
	if err := copyDocs(ctx, tx, nil, false); err != nil {
		t.Fatal(err)
	}
	t.Run("replica", func(t *testing.T) {
		uri := os.Getenv("CORE_TEST_MONGO_URI")
		if uri == "" {
			t.Skip("requires isolated MongoDB replica set")
		}
		cfg := mongodocs.Config{URI: uri, Database: fmt.Sprintf("test_copy_%d", time.Now().UnixNano())}
		db, err := cfg.Connect(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Client().Disconnect(ctx)
		defer db.Drop(ctx)
		if err := copyDocs(ctx, tx, db, true); err != nil {
			t.Fatal(err)
		}
		if err := copyDocs(ctx, tx, db, true); err == nil {
			t.Fatal("overwriting snapshot permitted")
		}
		if err := copyDocs(ctx, tx, db, false); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Collection("doc").UpdateOne(ctx, bson.M{}, bson.M{"$set": bson.M{"content": "changed"}}); err != nil {
			t.Fatal(err)
		}
		if err := copyDocs(ctx, tx, db, false); err == nil {
			t.Fatal("missed content change")
		}
		if _, err := db.Collection("docs_state").UpdateOne(ctx, bson.M{"_id": "migration"}, bson.M{"$set": bson.M{"status": "copying"}}); err != nil {
			t.Fatal(err)
		}
		if err := mongodocs.Ready(ctx, db); err == nil {
			t.Fatal("accepted incomplete copy")
		}
	})
}
