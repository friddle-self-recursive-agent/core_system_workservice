// docs-migrate copies just the cored docs database. The source is always read-only.
package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/mongodocs"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sqlcompat"
	"github.com/go-sql-driver/mysql"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func main() {
	apply := flag.Bool("apply", false, "copy into a new, empty database and verify every row")
	verify := flag.Bool("verify", false, "compare with a fresh source snapshot without writing")
	flag.Parse()
	if *apply && *verify || flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	if err := run(ctx, *apply, *verify); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, apply, verify bool) error {
	base := os.Getenv("CORE_SYSTEM_DB_DSN")
	if base == "" {
		return errors.New("missing CORE_SYSTEM_DB_DSN")
	}
	dsn, err := sqlcompat.PerDatabase(base, "docs")
	if err != nil {
		return errors.New("invalid source database")
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil || cfg.DBName != "docs" {
		return errors.New("invalid source DSN")
	}
	cfg.MultiStatements = false
	conn, err := mysql.NewConnector(cfg)
	if err != nil {
		return errors.New("invalid source connection")
	}
	src := sql.OpenDB(conn)
	defer src.Close()
	var tables int
	if err := src.QueryRowContext(ctx, "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE() AND engine='InnoDB'").Scan(&tables); err != nil || tables != len(mongodocs.Tables) {
		return errors.New("expected all eight InnoDB docs tables, check source schema and access")
	}
	tx, err := src.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return errors.New("cannot start read-only source snapshot")
	}
	defer tx.Rollback()
	var dst *mongo.Database
	if apply || verify {
		dst, err = mongodocs.FromEnv().Connect(ctx)
		if err != nil {
			return err
		}
		defer dst.Client().Disconnect(context.Background())
	}
	return copyDocs(ctx, tx, dst, apply)
}

func copyDocs(ctx context.Context, tx *sql.Tx, dst *mongo.Database, apply bool) error {
	if apply {
		names, err := dst.ListCollectionNames(ctx, bson.M{})
		if err != nil || len(names) != 0 {
			return errors.New("target must be a new, empty database")
		}
		if _, err := dst.Collection("docs_state").InsertOne(ctx, bson.M{"_id": "migration", "status": "copying"}); err != nil {
			return errors.New("cannot reserve target database")
		}
		if err := mongodocs.EnsureIndexes(ctx, dst); err != nil {
			return errors.New("cannot initialize target indexes")
		}
	} else if dst != nil {
		if err := mongodocs.Ready(ctx, dst); err != nil {
			return errors.New("target not ready")
		}
	}
	for _, table := range mongodocs.Tables {
		count, err := copyTable(ctx, tx, dst, table, apply)
		if err != nil {
			return fmt.Errorf("%s after %d rows: %w", table.Name, count, err)
		}
		fmt.Printf("%s %d\n", table.Name, count)
	}
	if apply {
		res, err := dst.Collection("docs_state").UpdateOne(ctx, bson.M{"_id": "migration", "status": "copying"}, bson.M{"$set": bson.M{"status": "verified", "verified_at": time.Now().UTC()}})
		if err != nil || res.MatchedCount != 1 {
			return errors.New("cannot mark verified snapshot")
		}
	}
	if dst != nil {
		fmt.Println("verified all rows against the same read-only snapshot")
	}
	return nil
}

// Hash typed fields in schema order. Row order and SQL collation don't affect verification.
// No payloads, connection strings or server error details are written to stdout/stderr.
func digest(row bson.M, fields []string) ([32]byte, error) {
	doc := make(bson.D, 0, len(fields))
	for _, k := range fields {
		doc = append(doc, bson.E{Key: k, Value: row[k]})
	}
	raw, err := bson.Marshal(doc)
	return sha256.Sum256(raw), err
}

func copyTable(ctx context.Context, tx *sql.Tx, dst *mongo.Database, t mongodocs.Table, apply bool) (int, error) {
	fields, numbers := strings.Fields(t.Fields), strings.Fields(t.Numbers)
	rows, err := tx.QueryContext(ctx, "SELECT "+strings.Join(fields, ",")+" FROM "+t.Name)
	if err != nil {
		return 0, errors.New("cannot read source schema")
	}
	defer rows.Close()
	columns := make([]sql.RawBytes, len(fields))
	args := make([]any, len(fields))
	for i := range columns {
		args[i] = &columns[i]
	}
	expected := map[[32]byte]bool{}
	var batch []bson.M
	count, size := 0, 0
	var high int64
	sequence := t.Name == "doc_history" || t.Name == "session_writeback"
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		if _, err := dst.Collection(t.Name).InsertMany(ctx, batch); err != nil {
			return errors.New("insert failed")
		}
		batch = nil
		size = 0
		return nil
	}
	for rows.Next() {
		if err := rows.Scan(args...); err != nil {
			return count, errors.New("source scan failed")
		}
		row := bson.M{}
		for i, key := range fields {
			raw := columns[i]
			if raw == nil || !utf8.Valid(raw) {
				return count, fmt.Errorf("invalid source column %s", key)
			}
			if slices.Contains(numbers, key) {
				n, e := strconv.ParseInt(string(raw), 10, 64)
				if e != nil {
					return count, fmt.Errorf("invalid integer %s", key)
				}
				row[key] = n
				if sequence && key == "id" {
					high = max(high, n)
				}
			} else {
				row[key] = string(raw)
			}
			size += len(raw)
		}
		count++
		if dst == nil {
			continue
		}
		hash, err := digest(row, fields)
		if err != nil || expected[hash] {
			return count, errors.New("invalid or duplicate source row")
		}
		expected[hash] = true
		if apply {
			batch = append(batch, row)
			if len(batch) >= 500 || size >= 4<<20 {
				if err := flush(); err != nil {
					return count, err
				}
			}
		}
	}
	if rows.Err() != nil {
		return count, errors.New("source scan interrupted")
	}
	if dst == nil {
		return count, nil
	}
	if err := flush(); err != nil {
		return count, err
	}
	if sequence {
		state := dst.Collection("docs_state")
		if apply {
			if _, err := state.InsertOne(ctx, bson.M{"_id": t.Name, "seq": high}); err != nil {
				return count, errors.New("cannot initialize sequence")
			}
		}
		if state.FindOne(ctx, bson.M{"_id": t.Name, "seq": bson.M{"$gte": high}}).Err() != nil {
			return count, errors.New("sequence behind source")
		}
	}
	cur, err := dst.Collection(t.Name).Find(ctx, bson.M{})
	if err != nil {
		return count, errors.New("cannot read target")
	}
	defer cur.Close(ctx)
	for cur.Next(ctx) {
		var row bson.M
		if cur.Decode(&row) != nil || len(row) != len(fields)+1 {
			return count, errors.New("unexpected BSON fields")
		}
		hash, err := digest(row, fields)
		if err != nil || !expected[hash] {
			return count, errors.New("unexpected or changed target row")
		}
		delete(expected, hash)
	}
	if cur.Err() != nil || len(expected) != 0 {
		return count, errors.New("missing target rows or incomplete read")
	}
	return count, nil
}
