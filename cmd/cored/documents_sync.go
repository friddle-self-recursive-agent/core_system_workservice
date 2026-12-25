package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/mongodocs"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sqlcompat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// Run in the operator's trusted deployment environment. No DSN or credentials
// travel in command arguments. A fresh snapshot must match the reviewed digest.
func runDocumentSync(args []string) error {
	f := flag.NewFlagSet("documents sync", flag.ContinueOnError)
	backend := f.String("docs-backend", "", "mariadb or mongodb (required when both are configured)")
	file := f.String("scheme", "", "instance scheme file")
	target := f.String("system", "", "target system, or * for all systems")
	confirm := f.String("confirm", "", "reviewed change plan digest")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *file == "" || *target == "" || f.NArg() != 0 {
		return errors.New("usage: cored documents sync --scheme FILE --system NAME [--confirm DIGEST]")
	}
	sch, e := scheme.LoadFile(*file)
	if e != nil {
		return errors.New("cannot read instance scheme")
	}
	var db *repository.SQLiteRepo
	if *backend == "" {
		*backend = "mariadb"
		if os.Getenv("CORE_SYSTEM_MONGODB_URI") != "" {
			if os.Getenv("CORE_SYSTEM_DB_DSN") != "" {
				return errors.New("select --docs-backend mariadb or mongodb explicitly when both databases are configured")
			}
			*backend = "mongodb"
		}
	}
	switch *backend {
	case "mongodb":
		db, e = repository.OpenMongoDB(mongodocs.FromEnv(), sch, nil, "")
	case "mariadb":
		if os.Getenv("CORE_SYSTEM_DB_DSN") == "" {
			return errors.New("MariaDB instance is not configured")
		}
		dsn, err := sqlcompat.PerDatabase(os.Getenv("CORE_SYSTEM_DB_DSN"), "docs")
		if err != nil {
			return err
		}
		db, e = repository.OpenMariaDB(dsn, sch, nil, "")
	default:
		return errors.New("documents sync requires mariadb or mongodb")
	}
	if e != nil {
		return errors.New("cannot open instance document repository")
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	ctx = repository.WithDocumentAccess(ctx, "cored-cli", func(_, a string) bool { return a == "read" || *confirm != "" && a == "write" })
	scope, name := sch.RootObjectKey()
	root, e := db.Get(ctx, schemelib.KindScheme, scope, name)
	if e != nil {
		return errors.New("cannot read stored scheme")
	}
	current, e := scheme.Load(root.Content)
	if e != nil {
		return errors.New("invalid stored scheme")
	}
	sch.Replace(current)
	sch.EnableDocuments()
	sch.EnableLifecycle()
	sessionpolicy.Register(sch)
	g, e := lifecycle.Snapshot(ctx, db, sch)
	if e != nil {
		return errors.New("cannot build instance graph")
	}
	p, e := g.Plan(ctx, lifecycle.Request{Operation: "sync", System: *target}, nil)
	if e != nil {
		return e
	}
	if *confirm != "" {
		if *confirm != p.Digest || p.Phase == schemelib.ChangePhaseBlocked {
			return errors.New("plan changed or blocked, review a fresh preview")
		}
		if p.Sync.Create+p.Sync.Update > 0 {
			if e = p.Sync.Apply(ctx, db, p.Sync.Digest); e != nil {
				return e
			}
			sc := "global"
			if len(p.Sync.Systems) == 1 {
				sc = p.Sync.Systems[0].Scope
			}
			p.Phase = schemelib.ChangePhaseDocumentsSynced
			rec := p.Record(sc, 0)
			if _, _, err := db.Write(ctx, rec, "lifecycle:cored-cli", p.Digest); err != nil {
				return errors.New("documents committed but the change receipt could not be stored")
			}
			p.Receipt = lifecycle.ID(rec)
		} else {
			p.Phase = schemelib.ChangePhaseDocumentsSynced
		}
	}
	return json.NewEncoder(os.Stdout).Encode(p)
}
