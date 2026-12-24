package apiserver

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

const rawSessionPrefix = "session-raw-run"

type spaceCleanupRequest struct {
	RunsVersion string `json:"runsVersion"`
	RawVersion  string `json:"rawVersion"`
}

type spaceCleanupPlan struct {
	runs          []int64
	raw           []*repository.Object
	active        int
	protectedRaw  int
	otherSessions int
	runsVersion   string
	rawVersion    string
}

func (p spaceCleanupPlan) preview(writable bool) map[string]any {
	return map[string]any{
		"endedRuns": len(p.runs), "activeRuns": p.active, "rawSessions": len(p.raw),
		"activeRawSessions": p.protectedRaw, "otherSessionLogs": p.otherSessions,
		"runsVersion": p.runsVersion, "rawVersion": p.rawVersion, "writable": writable,
	}
}

func registerSpaceCleanupRoutes(d *deps, mux *http.ServeMux) {
	var cleanup sync.Mutex
	mux.HandleFunc("GET /v1/system/space-cleanup", func(w http.ResponseWriter, r *http.Request) {
		if restartAdminAllowed(d, subjectFrom(r, nil)) != nil {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "需要系统管理权限"})
			return
		}
		plan, err := readSpaceCleanupPlan(r.Context(), d)
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "无法读取清理预览，请重试"})
			return
		}
		_, runOK := d.runs.(interface{ DeleteEndedRunRecords([]int64) (int, error) })
		_, rawOK := d.objects.(repository.ObjectDeleter)
		writeJSON(w, http.StatusOK, plan.preview(d.applier != nil && runOK && rawOK))
	})
	mux.HandleFunc("POST /v1/system/space-cleanup", func(w http.ResponseWriter, r *http.Request) {
		if restartAdminAllowed(d, subjectFrom(r, nil)) != nil {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "需要系统管理权限"})
			return
		}
		var in spaceCleanupRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); err != nil ||
			(in.RunsVersion == "" && in.RawVersion == "") {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请先预览并选择要清理的记录"})
			return
		}
		runs, runOK := d.runs.(interface{ DeleteEndedRunRecords([]int64) (int, error) })
		docs, rawOK := d.objects.(repository.ObjectDeleter)
		if d.applier == nil || !runOK || !rawOK {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "当前实例未开放清理"})
			return
		}
		if !cleanup.TryLock() {
			writeJSON(w, http.StatusConflict, map[string]any{"error": "已有一个清理操作在运行"})
			return
		}
		defer cleanup.Unlock()
		plan, err := readSpaceCleanupPlan(r.Context(), d)
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "无法读取清理预览，请重试"})
			return
		}
		if in.RunsVersion != "" && in.RunsVersion != plan.runsVersion || in.RawVersion != "" && in.RawVersion != plan.rawVersion {
			writeJSON(w, http.StatusConflict, map[string]any{"error": "记录已变化，请重新预览"})
			return
		}
		var deletedRuns, deletedRaw, remainingRaw int
		if in.RunsVersion != "" && len(plan.runs) > 0 {
			deletedRuns, err = runs.DeleteEndedRunRecords(plan.runs)
			if err != nil {
				writeJSON(w, http.StatusConflict, map[string]any{"error": "运行记录清理未完成，请重新预览"})
				return
			}
		}
		if in.RawVersion != "" {
			for _, obj := range plan.raw {
				if r.Context().Err() != nil {
					break
				}
				if _, err := docs.Delete(obj.Kind, obj.Scope, obj.Name, obj.ResourceVersion, "console:space-cleanup", "system:space-cleanup"); err == nil {
					deletedRaw++
				}
			}
			remainingRaw = len(plan.raw) - deletedRaw
		}
		remainingRuns := 0
		if in.RunsVersion != "" {
			remainingRuns = len(plan.runs) - deletedRuns
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"deletedRuns": deletedRuns, "deletedRawSessions": deletedRaw,
			"notDeletedRuns": remainingRuns, "notDeletedRawSessions": remainingRaw,
		})
	})
}

func readSpaceCleanupPlan(ctx context.Context, d *deps) (spaceCleanupPlan, error) {
	var p spaceCleanupPlan
	store, ok := d.o.runStore.(RunQueryStore)
	if !ok || d.runs == nil || d.objects == nil {
		return p, fmt.Errorf("运行存储或文档存储未配置")
	}
	statuses := map[int64]string{}
	const pageSize = 500
	var since int64
	for {
		if err := ctx.Err(); err != nil {
			return p, err
		}
		rows, err := store.ListRunsQuery(runtimestore.RunQuery{Since: since, Limit: pageSize, Slim: true})
		if err != nil {
			return p, err
		}
		for _, row := range rows {
			statuses[row.Run] = row.Status
		}
		if len(rows) < pageSize {
			break
		}
		next := rows[len(rows)-1].Run
		if next <= since {
			return p, fmt.Errorf("运行存储未推进游标")
		}
		since = next
	}
	for _, run := range d.runs.State().Runs {
		statuses[run.Run] = run.Status
	}
	for id, status := range statuses {
		if runtimestore.IsTerminalRunStatus(status) {
			p.runs = append(p.runs, id)
		} else {
			p.active++
		}
	}
	slices.Sort(p.runs)
	objects, err := listMetaOrList(d.objects, ctx, schemelib.KindSessionLog, "")
	if err != nil {
		return p, err
	}
	for _, obj := range objects {
		rest, raw := strings.CutPrefix(obj.Name, rawSessionPrefix)
		idText, _, hasNode := strings.Cut(rest, "-")
		id, valid := strconv.ParseInt(idText, 10, 64)
		if !raw || !hasNode || valid != nil || id <= 0 {
			p.otherSessions++
			continue
		}
		if status, exists := statuses[id]; exists && !runtimestore.IsTerminalRunStatus(status) {
			p.protectedRaw++
			continue
		}
		p.raw = append(p.raw, obj)
	}
	slices.SortFunc(p.raw, func(a, b *repository.Object) int {
		return cmp.Or(strings.Compare(a.Scope, b.Scope), strings.Compare(a.Name, b.Name))
	})
	runHash, rawHash := sha256.New(), sha256.New()
	for _, id := range p.runs {
		fmt.Fprintf(runHash, "%d\n", id)
	}
	for _, obj := range p.raw {
		fmt.Fprintf(rawHash, "%q/%q/%d\n", obj.Scope, obj.Name, obj.ResourceVersion)
	}
	p.runsVersion = fmt.Sprintf("%x", runHash.Sum(nil))
	p.rawVersion = fmt.Sprintf("%x", rawHash.Sum(nil))
	return p, nil
}
