package nodeexecute

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

// The caller is compiled Go code. The snapshot cannot name a path, a DSN or SQL.
func simulation(ctx context.Context, name string) (*sql.DB, map[string]string, func(), error) {
	dir, err := os.MkdirTemp("", "node-simulation-*")
	if err != nil {
		return nil, nil, nil, err
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, name))
	cleanup := func() {
		if db != nil {
			db.Close()
		}
		os.RemoveAll(dir)
	}
	if err == nil {
		db.SetMaxOpenConns(1)
		err = db.PingContext(ctx)
	}
	if err != nil {
		cleanup()
		return nil, nil, nil, err
	}
	return db, simulationMetadata(name), cleanup, nil
}

func simulationMetadata(name string) map[string]string {
	return map[string]string{"fileRef": "file:" + name, "address": "sqlite:///" + name, "lifetime": "simulation"}
}
