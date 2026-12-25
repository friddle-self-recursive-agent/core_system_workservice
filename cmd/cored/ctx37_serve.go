// ctx37_serve.go —— issue #37 ctx37 装配回环面（纯新增文件，init 装配、零既有文件改动）。
//
// 为什么独立 listener：cmd/cored 的 apiserver.New 主 mux 属 G-14 既有契约面（本波禁止改动），
// 第一段真装配包经独立回环面供应给 dsh 宿主插件（插件设置 CORE_SYSTEM_CTX37_ADDR=127.0.0.1:0
// 后 spawn cored；本文件 init 打印 CORED_CTX37_READY addr=… 行，插件解析后真注入会话）。
// env 缺席=零 listener 零 stdout 行（go test / 独立 cored 行为面完全不变）。
//
// 接口：
//
//	GET  /ctx37/pack?session=<id>&q=<text>&tags=<a:b,c:d>&budget=<n>&reset=1  真实装配包
//	GET  /ctx37/healthz                                                      装配锚
//	POST /ctx37/recap   {sessionId,summary,attrs[]}  第三段·整理复盘·元数据回写候选（可见但不自动 apply）
//	GET  /ctx37/recap?session=<id>                   候选回读（partial 诚实形态）
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/mongodocs"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

const ctx37EnvAddr = "CORE_SYSTEM_CTX37_ADDR"

// init 装配：env 缺席零副作用；env 存在才监听并打印机器可读就绪行。
func init() {
	addr := strings.TrimSpace(os.Getenv(ctx37EnvAddr))
	if addr == "" {
		return
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "cored: ctx37 装配面监听失败 %s（宿主将诚实降级）: %v\n", addr, err)
		return
	}
	fmt.Printf("CORED_CTX37_READY addr=%s\n", ln.Addr().String())
	go func() {
		mux := http.NewServeMux()
		mux.HandleFunc("GET /ctx37/healthz", func(w http.ResponseWriter, _ *http.Request) {
			writeCtx37JSON(w, http.StatusOK, map[string]any{"ok": true, "face": "ctx37", "version": "v1"})
		})
		mux.HandleFunc("GET /ctx37/pack", ctx37PackHandler)
		mux.HandleFunc("POST /ctx37/recap", ctx37RecapWriteHandler)
		mux.HandleFunc("GET /ctx37/recap", ctx37RecapReadHandler)
		srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			fmt.Fprintf(os.Stderr, "cored: ctx37 装配面退场: %v\n", err)
		}
	}()
}

func writeCtx37JSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("content-type", "application/json; charset=utf-8")
	w.Header().Set("cache-control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// ctx37PackHandler 真实装配包读面（索引缺席=503 + degraded:true，绝不返回假包）。
func ctx37PackHandler(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	sessionID := strings.TrimSpace(q.Get("session"))
	if sessionID == "" {
		writeCtx37JSON(w, http.StatusBadRequest, map[string]any{
			"error": "session 必填", "degraded": true,
		})
		return
	}
	budget, err := strconv.Atoi(q.Get("budget"))
	if err != nil {
		budget = ctx37DefaultBudget
	}
	var tags []string
	for _, raw := range strings.Split(q.Get("tags"), ",") {
		if s := strings.TrimSpace(raw); s != "" {
			tags = append(tags, s)
		}
	}
	reset := q.Get("reset") == "1"
	if reset {
		_ = ctx37StateOf(sessionID, true)
		ctx37ResetIndex() // 显式刷新索引快照（文档更新后差量重装的诚实落点）
	}
	pack, err := ctx37Assemble(ctx37IndexSnapshot(), sessionID, q.Get("q"), tags, budget)
	if err != nil {
		writeCtx37JSON(w, http.StatusServiceUnavailable, map[string]any{
			"error": err.Error(), "degraded": true, "sessionId": sessionID,
		})
		return
	}
	writeCtx37JSON(w, http.StatusOK, pack)
}

// ctx37IndexSnapshot 第一段索引快照（独立派生、零既有装配点改动）：
//   - 首次请求时按 cored 的 --scheme / --docs-backend / --docs-db / --docs 旗标读同一权威源
//     自建 contextidx.Index（与 apiserver 主索引同源不同实例——派生只读零写路径）；
//   - reset=1 重建快照（文档更新后差量刷新由下一次 reset 承担——v1 诚实余量）；
//   - 测试可注入 ctx37IndexForTest（缺席/503 判据零副作用）。
var ctx37OwnIndexSlot = &ctx37IndexOnce{}
var ctx37IndexMu sync.Mutex
var ctx37IndexForTest func() *contextidx.Index

type ctx37IndexOnce struct {
	once sync.Once
	ix   *contextidx.Index
	err  error
}

func ctx37IndexSnapshot() *contextidx.Index {
	if ctx37IndexForTest != nil {
		return ctx37IndexForTest()
	}
	ctx37IndexMu.Lock()
	slot := ctx37OwnIndexSlot
	ctx37IndexMu.Unlock()
	slot.once.Do(func() {
		slot.ix, slot.err = ctx37OpenIndex()
	})
	if slot.err != nil {
		fmt.Fprintf(os.Stderr, "cored: ctx37 索引快照构建失败（装配面 503 诚实降级）: %v\n", slot.err)
	}
	return slot.ix
}

func ctx37ResetIndex() {
	ctx37IndexMu.Lock()
	ctx37OwnIndexSlot = &ctx37IndexOnce{}
	ctx37IndexMu.Unlock()
}

func ctx37Flag(name string) string {
	f := flag.Lookup(name)
	if f == nil {
		return ""
	}
	return f.Value.String()
}

func ctx37OpenIndex() (*contextidx.Index, error) {
	path := ctx37Flag("scheme")
	if path == "" {
		path = os.Getenv("CORE_SYSTEM_SCHEME")
	}
	sch, err := scheme.LoadFile(path)
	if err != nil {
		return nil, fmt.Errorf("scheme 载入失败: %w", err)
	}
	var src repository.Repository
	if ctx37Flag("docs-backend") == "mongodb" {
		sch.EnableDocuments()
		src, err = repository.OpenMongoDB(mongodocs.FromEnv(), sch, nil, "")
	} else if ctx37Flag("docs-backend") != "git" {
		src, err = repository.OpenSQLite(ctx37Flag("docs-db"), sch, &repository.Options{}, ctx37Flag("docs"))
	} else {
		src, err = repository.NewGit(ctx37Flag("docs"), sch, &repository.Options{})
	}
	if err != nil {
		return nil, fmt.Errorf("文档库打开失败: %w", err)
	}
	ix := contextidx.New(src, func() []string {
		out := []string{}
		for _, k := range sch.ListKinds() {
			out = append(out, k.Name)
		}
		return out
	})
	if err := ix.Build(context.Background()); err != nil {
		return nil, err
	}
	return ix, nil
}

// ── 第三段·整理复盘·元数据回写候选（partial：只落可见候选账，绝不自动 apply） ──

type ctx37Recap struct {
	SessionID   string           `json:"sessionId"`
	Summary     string           `json:"summary"`
	Attrs       []map[string]any `json:"attrs"`
	Applied     bool             `json:"applied"` // 恒 false——元数据回写候选≠已入库
	Reason      string           `json:"reason"`
	Trigger     string           `json:"trigger"`
	GeneratedAt string           `json:"generatedAt"`
}

var ctx37Recaps = struct {
	sync.Mutex
	m map[string]*ctx37Recap
}{m: map[string]*ctx37Recap{}}

func ctx37RecapWriteHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SessionID string           `json:"sessionId"`
		Summary   string           `json:"summary"`
		Attrs     []map[string]any `json:"attrs"`
		Trigger   string           `json:"trigger"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 128<<10)).Decode(&req); err != nil {
		writeCtx37JSON(w, http.StatusBadRequest, map[string]any{"error": "载荷解析失败: " + err.Error()})
		return
	}
	req.SessionID = strings.TrimSpace(req.SessionID)
	if req.SessionID == "" || strings.TrimSpace(req.Summary) == "" {
		writeCtx37JSON(w, http.StatusBadRequest, map[string]any{"error": "sessionId 与 summary 必填"})
		return
	}
	row := &ctx37Recap{
		SessionID: req.SessionID, Summary: req.Summary, Attrs: req.Attrs,
		Applied: false, Reason: "第三段 partial：元数据回写候选仅可见，写权威仍走 draft→apply 人审闸",
		Trigger: req.Trigger, GeneratedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	ctx37Recaps.Lock()
	ctx37Recaps.m[row.SessionID] = row
	ctx37Recaps.Unlock()
	writeCtx37JSON(w, http.StatusOK, row)
}

func ctx37RecapReadHandler(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("session"))
	ctx37Recaps.Lock()
	row := ctx37Recaps.m[id]
	ctx37Recaps.Unlock()
	if row == nil {
		writeCtx37JSON(w, http.StatusNotFound, map[string]any{"error": "该会话无元数据回写候选"})
		return
	}
	writeCtx37JSON(w, http.StatusOK, row)
}
