package main

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/mongodocs"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

func TestMongoStoreWiring(t *testing.T) {
	uri := os.Getenv("CORE_TEST_MONGO_URI")
	if uri == "" {
		t.Skip("requires isolated MongoDB replica set")
	}
	t.Setenv("CORE_SYSTEM_MONGODB_URI", uri)
	t.Setenv("CORE_SYSTEM_MONGODB_DATABASE", fmt.Sprintf("test_wiring_%d", time.Now().UnixNano()))
	t.Setenv("CORE_SYSTEM_MONGODB_USER", "")
	t.Setenv("CORE_SYSTEM_MONGODB_PASSWORD", "")
	ctx := context.Background()
	db, err := mongodocs.FromEnv().Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Client().Disconnect(ctx)
	defer db.Drop(ctx)
	backend, driver, empty := "mongodb", "memory", ""
	fl := &coredFlags{DocsBackend: &backend, DocsRoot: &empty, OpsDB: &empty, RuntimeStoreDriver: &driver, RuntimeDB: &empty, SecretsDB: &empty, SchemePath: &empty}
	open := func() *coredStores {
		st, err := openStores(fl, mustLedgerScheme(t))
		if err != nil {
			t.Fatal(err)
		}
		if st.ctxIndex == nil || st.managed == nil || st.rtDriver != driver {
			t.Fatal("unexpected store wiring")
		}
		return st
	}
	first := open()
	cfg := repository.DefaultSessionConfig()
	cfg.BackgroundMaxChars = 5555
	_, err = first.repo.(repository.SessionConfigStore).SetSessionConfig(ctx, cfg)
	first.closeFn()
	if err != nil {
		t.Fatal(err)
	}
	second := open()
	defer second.closeFn()
	got, err := second.repo.(repository.SessionConfigStore).GetSessionConfig(ctx)
	if err != nil || got.BackgroundMaxChars != 5555 {
		t.Fatal("configuration not preserved", err)
	}
}
