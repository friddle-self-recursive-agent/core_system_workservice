package main

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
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

// surfacesPolicyOf projects spec.runtime.surfaces over the built-in defaults.
func surfacesPolicyOf(sch *scheme.Scheme) surfaces.Policy {
	base := surfaces.DefaultPolicy()
	cfg := scheme.SurfacesConfig{
		Enabled: base.Enabled, AllowedKinds: base.AllowedKinds, TTL: base.TTL, TicketTTL: base.TicketTTL,
		MaxActivePerRun: base.MaxActivePerRun, SingleController: base.SingleController,
		AllowTakeover: base.AllowTakeover, OpenDefault: base.OpenModeDefault, AutoPopup: base.AutoPopup,
		RequireUserGesture: base.RequireUserGesture, AllowedExternalSchemes: base.AllowedExternalSchemes,
		AllowOrigins: base.AllowOrigins, BlockPrivateNetwork: base.BlockPrivateNetwork,
		DisplayDestination: base.DisplayDestination, ExternalAutoPopup: base.ExternalAutoPopup,
	}
	if sch != nil {
		cfg = sch.SurfacesOver(cfg)
	}
	return surfaces.Policy{
		Enabled: cfg.Enabled, AllowedKinds: cfg.AllowedKinds, TTL: cfg.TTL, TicketTTL: cfg.TicketTTL,
		MaxActivePerRun: cfg.MaxActivePerRun, SingleController: cfg.SingleController,
		AllowTakeover: cfg.AllowTakeover, OpenModeDefault: cfg.OpenDefault, AutoPopup: cfg.AutoPopup,
		RequireUserGesture: cfg.RequireUserGesture, AllowedExternalSchemes: cfg.AllowedExternalSchemes,
		AllowOrigins: cfg.AllowOrigins, BlockPrivateNetwork: cfg.BlockPrivateNetwork,
		DisplayDestination: cfg.DisplayDestination, ExternalAutoPopup: cfg.ExternalAutoPopup,
		MaxTitleChars: base.MaxTitleChars,
	}
}

// browserCdpEndpointOf reads scheme runtime.browserSurface.cdpEndpoint — the
// instance-level external CDP endpoint for browser page sessions. Empty/missing
// = 本机起无头 Chrome；实例可指向 chrome-driverless 服务的 /devtools WS 桥。
func browserCdpEndpointOf(sch *scheme.Scheme) string {
	return browserSurfaceLeafOf(sch, "cdpEndpoint")
}

// browserConnectorOf reads scheme runtime.browserSurface.connector — the fixed
// ConnectorOps hosting browser page sessions. Empty = apiserver 按声明扫描。
func browserConnectorOf(sch *scheme.Scheme) string {
	return browserSurfaceLeafOf(sch, "connector")
}

func browserSurfaceLeafOf(sch *scheme.Scheme, leaf string) string {
	if sch == nil || sch.Spec.Runtime == nil {
		return ""
	}
	rt, _ := sch.Spec.Runtime["browserSurface"].(map[string]any)
	if rt == nil {
		return ""
	}
	v, _ := rt[leaf].(string)
	return strings.TrimSpace(v)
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
	mgr, err := surfaces.NewManager(store, surfacesPolicyOf(boot.scheme))
	if err != nil {
		log.Printf("surface manager restore failed, using memory store: %v", err)
		mgr, _ = surfaces.NewManager(surfaces.MemoryStore{}, surfacesPolicyOf(boot.scheme))
	}
	mgr.SetPolicySource(func() surfaces.Policy { return surfacesPolicyOf(boot.scheme) })
	repo := boot.stores.repo
	mgr.SetDeclarationLookup(func(ctx context.Context, connector string) (surfaces.Declaration, bool) {
		return connectorSurfaceDeclaration(ctx, repo, connector)
	})
	bridge := surfacebridge.NewBridge(mgr)
	var sec secretResolver
	if boot.stores.secrets != nil {
		sec = boot.stores.secrets
	}
	startSurfacePullHosts(bridge, repo, sec)
	boot.http.surfaceMgr = mgr
	boot.http.surfaceBridge = bridge
	boot.http.surfaceHostToken = strings.TrimSpace(os.Getenv("CORE_SYSTEM_SURFACE_HOST_TOKEN"))
}
