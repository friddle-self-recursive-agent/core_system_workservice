package main

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/surfacebridge"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/surfaces"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// surfaceDirectory resolves the persistent surface runtime directory next to
// agent-questions (or the ops DB parent). Empty = in-memory only.
func surfaceDirectory(questionsDir, ops string) string {
	if strings.TrimSpace(questionsDir) != "" {
		return filepath.Join(filepath.Dir(strings.TrimSpace(questionsDir)), "surfaces")
	}
	dir, err := questionDirectory("", ops)
	if err != nil || strings.TrimSpace(dir) == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(dir), "surfaces")
}

// connectorSurfaceDeclaration reads spec.surfaces / spec.reverseHost from the
// ConnectorOps object in the repository. Missing/invalid declaration = false
// (the manager turns that into an explicit unsupported_kind rejection).
func connectorSurfaceDeclaration(ctx context.Context, repo repository.Repository, connector string) (surfaces.Declaration, bool) {
	connector = strings.TrimSpace(connector)
	if repo == nil || connector == "" {
		return surfaces.Declaration{}, false
	}
	if obj, err := repo.Get(ctx, schemelib.KindConnectorOps, "global", connector); err == nil && obj != nil {
		decl, perr := surfaces.ParseDeclaration(connector, obj.Content)
		if perr != nil {
			log.Printf("surface declaration %s invalid: %v", connector, perr)
			return surfaces.Declaration{}, false
		}
		return decl, true
	}
	rows, err := repo.List(ctx, schemelib.KindConnectorOps, "")
	if err != nil {
		return surfaces.Declaration{}, false
	}
	for _, obj := range rows {
		if obj == nil || obj.Name != connector {
			continue
		}
		decl, perr := surfaces.ParseDeclaration(connector, obj.Content)
		if perr != nil {
			log.Printf("surface declaration %s invalid: %v", connector, perr)
			return surfaces.Declaration{}, false
		}
		return decl, true
	}
	return surfaces.Declaration{}, false
}

// initSurfaces assembles the Surface Manager + Bridge + host credential.
func (boot *coredStartup) initSurfaces() {
	if boot.http.surfaceMgr != nil {
		return
	}
	var ops string
	if boot.flags != nil && boot.flags.OpsDB != nil {
		ops = *boot.flags.OpsDB
	}
	dir := surfaceDirectory(boot.http.questionsDir, ops)
	var store surfaces.Store = surfaces.MemoryStore{}
	if dir != "" {
		if fs, err := surfaces.NewFileStore(dir); err == nil {
			store = fs
		} else {
			log.Printf("surface state directory unavailable, using memory store: %v", err)
		}
	}
	mgr, err := surfaces.NewManager(store, surfaces.DefaultPolicy())
	if err != nil {
		log.Printf("surface manager restore failed, using memory store: %v", err)
		mgr, _ = surfaces.NewManager(surfaces.MemoryStore{}, surfaces.DefaultPolicy())
	}
	repo := boot.stores.repo
	mgr.SetDeclarationLookup(func(ctx context.Context, connector string) (surfaces.Declaration, bool) {
		return connectorSurfaceDeclaration(ctx, repo, connector)
	})
	bridge := surfacebridge.NewBridge(mgr)
	boot.http.surfaceMgr = mgr
	boot.http.surfaceBridge = bridge
	boot.http.surfaceHostToken = strings.TrimSpace(os.Getenv("CORE_SYSTEM_SURFACE_HOST_TOKEN"))
}
