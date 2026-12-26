// stores.go —— cored 存储开装段（R-ENG-7 main.go 行数收口纯搬家：ops DB/运行态投影存储/
// 秘密库/文档库后端（sqlite|git）/上下文索引——零语义变化；返回装配产物桶。2026-11-29 拆分）。
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	apiserver "github.com/friddle-self-recursive-agent/core_system_workservice/internal/apiserver"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/mongodocs"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/objectmanager"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sqlcompat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/secretstore"
)

// mariadbDSNPrefix ops DB/秘密库 MariaDB 后端路由形态前缀（issue #268）：--ops-db /
// --secrets-db / --runtime-db 值以 "mariadb:" 开头=MariaDB DSN（尾段 database 由代码按
// 一库一名映射派生——docs/ops/secrets 一一对应）；否则按既有 sqlite 文件路径口径。
const mariadbDSNPrefix = "mariadb:"

// mariadbDSN 基础 DSN 解析（显式 DSN 去前缀 > CORE_SYSTEM_DB_DSN 环境变量）并按目标
// database 名派生（sqlcompat.PerDatabase——docs/ops/secrets 一库一名）。
func mariadbDSN(explicit, envName, targetDB string) (string, error) {
	base := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(explicit), mariadbDSNPrefix))
	if base == "" {
		base = strings.TrimSpace(os.Getenv(envName))
	}
	if base == "" {
		return "", fmt.Errorf("mariadb 后端需 DSN：%s 给 mariadb:<dsn> 或环境变量 %s（尾段 database 由部署预建，cored 按 %s 一库一名派生）", explicit, envName, targetDB)
	}
	return sqlcompat.PerDatabase(base, targetDB)
}

// contextIndexReader 装配上下文索引的读源：索引建立是对全量对象的结构化派生，
// 不受单次请求文档权限过滤（SQLite 的 Doc/Report/scoped Provider 列表默认按
// DocumentAccess 过滤）；各读面在输出前按请求主体做可见性过滤。
type contextIndexReader struct{ repo repository.Repository }

func (r contextIndexReader) List(ctx context.Context, kind, scope string) ([]*repository.Object, error) {
	ctx = repository.WithDocumentAccess(ctx, "context-index", func(_, _ string) bool { return true })
	return r.repo.List(ctx, kind, scope)
}

func (r contextIndexReader) Get(ctx context.Context, kind, scope, name string) (*repository.Object, error) {
	ctx = repository.WithDocumentAccess(ctx, "context-index", func(_, _ string) bool { return true })
	return r.repo.Get(ctx, kind, scope, name)
}

// coredStores 存储开装产物桶（run() 后续装配的依赖实体；Closer 链随 run() defer 语义保持）。
type coredStores struct {
	store    *opslog.SQLiteStore
	store2   apiserver.ObjectSource
	repo     repository.Repository
	rtStore  runtimestore.Store
	rtDriver string
	secrets  *secretstore.Store
	ctxIndex *contextidx.Index
	managed  *objectmanager.Manager
	closeFn  func() // 装配的 defer 链（LIFO——原 run() 内 defer 顺序等价迁移）
}

// openStores 存储开装（原 run() 段原词搬家——fl 为旗标桶，sch 为已自检 scheme）。
func openStores(fl *coredFlags, sch *scheme.Scheme) (*coredStores, error) {
	// ops DB：apply_log/event_log 双轨审计的 DB 侧（可丢弃可重建；git 才是权威）。
	// issue #268：值带 "mariadb:" 前缀=MariaDB 后端（database ops）——同接口同语义。
	st := &coredStores{}
	closers := []func(){}
	var store *opslog.SQLiteStore
	var err error
	if strings.HasPrefix(strings.TrimSpace(*fl.OpsDB), mariadbDSNPrefix) {
		dsn, derr := mariadbDSN(*fl.OpsDB, "CORE_SYSTEM_DB_DSN", "ops")
		if derr != nil {
			return nil, derr
		}
		store, err = opslog.OpenMariaDB(dsn)
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(os.Stderr, "cored: ops DB=mariadb（database ops；apply_log/event_log 账面可重建）\n")
	} else {
		store, err = opslog.OpenSQLite(*fl.OpsDB)
		if err != nil {
			return nil, err
		}
	}

	if *fl.OpsDB == "" {
		fmt.Fprintf(os.Stderr, "cored: ops DB=进程内存（未配 --ops-db；重启即清，DB 非权威）\n")
	}

	// 运行态投影存储（G-01 收口——R-ENG §1/perf-lint-baseline.md §2.2）：六类进程内投影
	// （触发留痕/对账 run/送达/唤醒/派单/intake 会话）的统一持久化落点。缺省 sqlite 当
	// --ops-db 给定（rt_* 表族建在 ops DB 同库）；cored 启动时全量装载重建投影（各投影
	// 落点构造器内装载——下方 workflow/flowbind/intake 构造注入）。未知驱动形态=启动拒绝。
	rtDriver, rtDSN, rtState := runtimeStoreChoice(*fl.RuntimeStoreDriver, *fl.OpsDB, *fl.RuntimeDB)
	st.rtDriver = rtDriver
	if rtDriver == "" {
		return nil, fmt.Errorf("--runtime-store 只允许 sqlite|memory|mariadb（实得 %q）", *fl.RuntimeStoreDriver)
	}
	if rtDriver == "mariadb" {
		dsn, derr := mariadbDSN(rtDSN, "CORE_SYSTEM_DB_DSN", "ops")
		if derr != nil {
			return nil, derr
		}
		rtDSN = dsn
	}
	rtStore, err := assembleRuntimeStore(rtDriver, rtDSN)
	if err != nil {
		return nil, err
	}

	fmt.Fprintf(os.Stderr, "cored: 运行态投影存储=%s（--runtime-store %s；G-01 六类投影写穿透+启动恢复——调度器/读面语义零变化）\n",
		runtimeStoreStateOr(rtStore, rtState), rtDriver)

	// 秘密库（v0.34 secret 存储落地首段）：凭据真实值的部署侧权威面（--secrets-db 独立
	// 文件 0600——秘密不随可丢弃的 ops DB 走）。--secrets-db 给定时装配 API 面（列表只出
	// 名称零值出）与引用式解析锚（CORE_SYSTEM_SECRETS_DB 经出站桥 env 传给实现侧命令——
	// 凭据值本身永不跨进程边界）。空=关断：secret: 来源解析缺口可见（引用面照常声明）。
	var secrets *secretstore.Store
	secretsState := "off"
	if *fl.SecretsDB != "" {
		if strings.HasPrefix(strings.TrimSpace(*fl.SecretsDB), mariadbDSNPrefix) {
			// issue #268：secrets 库 ↔ database secrets（凭据值部署侧权威面走 MariaDB；
			// 传输面 TLS 由 DSN 决策，诊断词不携明文凭据）。
			dsn, derr := mariadbDSN(*fl.SecretsDB, "CORE_SYSTEM_DB_DSN", "secrets")
			if derr != nil {
				return nil, derr
			}
			secrets, err = secretstore.OpenMariaDB(dsn)
			if err != nil {
				return nil, err
			}
			secretsState = "on(mariadb:" + secrets.Path() + ")"
		} else {
			secrets, err = secretstore.OpenSQLite(*fl.SecretsDB)
			if err != nil {
				return nil, err
			}
			secretsState = "on(" + secrets.Path() + ")"
		}
	}
	fmt.Fprintf(os.Stderr, "cored: 秘密库=%s（--secrets-db；on=凭据值部署侧权威面+脱敏 API 面 /v1/secrets 零值出；off=secret: 来源解析缺口可见——引用面照常声明）\n", secretsState)

	// 文档对象读面 + 串行写队列：--docs/--docs-db 给定则打开文档库后端（野对象闸门=scheme 注册表）。
	// --docs-backend 选择权威后端（缺省 sqlite=root 默认）：sqlite=docs DB 权威内容面
	// （--docs 旧布局根作空库种子导入来源，保留 rv；非空库不导入=幂等）；git=兼容后端（显式选择）。
	var repo repository.Repository
	sch.EnableLifecycle()
	managed := newManagedObjects(sch)
	var ctxIndex *contextidx.Index
	repoOpts := &repository.Options{Ops: store, OnCommit: managed.Invalidate}
	if *fl.DocsBackend != "git" {
		sch.EnableDocuments()
		sessionpolicy.Register(sch)
		repoOpts.OnObjectCommit = func(obj repository.Object) {
			// 索引是只读派生面：所有对象（含 Doc/Report/系统级 Provider 等权限作用域对象）
			// 写入即增量入索引；读面（contextDocs/会话搜索授权）再按主体权限过滤。
			if ctxIndex != nil {
				ctxIndex.UpdateObject(&obj)
			}
		}
	}
	switch {
	case *fl.DocsBackend == "sqlite":
		repo, err = repository.OpenSQLite(*fl.DocsDB, sch, repoOpts, *fl.DocsRoot)
		if err != nil {
			return nil, err
		}

		st.store2 = repo
		fmt.Fprintf(os.Stderr, "cored: 文档库已挂载 db=%s（sqlite 后端，串行写+乐观锁；种子导入来源=%q 空库一次性导入）\n",
			*fl.DocsDB, *fl.DocsRoot)
	case *fl.DocsBackend == "mongodb":
		repo, err = repository.OpenMongoDB(mongodocs.FromEnv(), sch, repoOpts, *fl.DocsRoot)
		if err != nil {
			return nil, err
		}
		st.store2 = repo
		fmt.Fprintln(os.Stderr, "cored: 文档库已挂载 MongoDB")
	case *fl.DocsBackend == "mariadb":
		// issue #268：docs DB ↔ database docs（--docs-db 给 DSN 或 CORE_SYSTEM_DB_DSN）。
		docsDSN, derr := mariadbDSN(*fl.DocsDB, "CORE_SYSTEM_DB_DSN", "docs")
		if derr != nil {
			return nil, derr
		}
		repo, err = repository.OpenMariaDB(docsDSN, sch, repoOpts, *fl.DocsRoot)
		if err != nil {
			return nil, err
		}

		st.store2 = repo
		fmt.Fprintf(os.Stderr, "cored: 文档库已挂载 mariadb（database docs；串行写+乐观锁+InnoDB 行锁事务；种子导入来源=%q 空库一次性导入）\n",
			*fl.DocsRoot)
	case *fl.DocsRoot != "":
		gr, err := repository.NewGit(*fl.DocsRoot, sch, repoOpts)
		if err != nil {
			return nil, err
		}
		repo = gr

		st.store2 = repo
		fmt.Fprintf(os.Stderr, "cored: 文档库已挂载 %s（git 后端，串行写+乐观锁）\n", gr.Root())
	}

	// Build after the persisted Scheme is loaded in run().
	if repo != nil {
		ctxIndex = contextidx.New(contextIndexReader{repo: repo}, func() []string {
			kinds, docTypes := sch.ListKinds(), sch.ListDocTypes()
			seen := make(map[string]bool, len(kinds))
			out := make([]string, 0, len(kinds)+len(docTypes))
			for _, k := range kinds {
				seen[k.Name] = true
				out = append(out, k.Name)
			}
			for _, t := range docTypes {
				if !seen[t.Name] {
					out = append(out, t.Name)
				}
			}
			return out
		})
		fmt.Fprintf(os.Stderr, "cored: 上下文索引=on（/v1/context/index|find|relevance 与 /v1/trace 读面——读侧派生零入库；分片 stale 阈值 env CORE_SYSTEM_CTX_REBUILD_THRESHOLD 缺省 75）\n")

		// #189 空态可操作化：trace 三族全空时 Declared 带据可查设计锚（tracebasis 基线投影装配
		// 适配——读侧零写路径；「未声明设计关联——[去声明]」一键预填数据源）。
		ctxIndex.SetDeclareSink(traceDeclareSink{})

		// bundle 上游链形态映射根（R-TYPE-4 / scheme v2.1 P1）：core://=core_system 概念仓根
		// （--scheme 权威路径上溯两级：<repo>/core/scheme.yaml→<repo>；判不出=缺席判不了不误报）；
		// self://=docsRoot。读侧零写路径，缺席=该形态诚实降级。
		coreRepoRoot := chainCoreRepoRoot(*fl.SchemePath)
		ctxIndex.SetChainRoots(coreRepoRoot, *fl.DocsRoot)
		if coreRepoRoot != "" {
			fmt.Fprintf(os.Stderr, "cored: docChain 形态根=core:// → %s | self:// → %s（R-TYPE-4 警告态读面）\n", coreRepoRoot, *fl.DocsRoot)
		}
	}

	st.store = store
	// #71 修复：局部 store2 恒 nil（case 分支只赋 repo），末尾覆盖会把已装配文档库读面清掉——
	// 现直接回填 repo（sqlite/git 两分支均已赋值），对象面/snapshot objects 恢复。
	st.store2 = repo
	st.repo = repo // 回填文档库读面（R-ENG-7 拆分遗漏修复——缺失致 --allow-apply 启动即拒「权限对象装载需文档库」，2026-11-29 批次 213 发布收口实际暴露）
	st.rtStore = rtStore
	st.secrets = secrets
	st.ctxIndex = ctxIndex
	if repo != nil {
		st.managed = managed
	}
	closers = append(closers, func() { store.Close() }, func() { rtStore.Close() })
	if secrets != nil {
		c := secrets
		closers = append(closers, func() { c.Close() })
	}
	if closer, ok := st.store2.(interface{ Close() error }); ok && st.store2 != nil {
		closers = append(closers, func() { _ = closer.Close() })
	}
	// LIFO 退场（原 run() defer 顺序等价——store 先声先关……逆序执行）：
	st.closeFn = func() {
		for i := len(closers) - 1; i >= 0; i-- {
			closers[i]()
		}
	}
	return st, nil
}

// chainCoreRepoRoot 从 --scheme 权威路径上溯 core_system 概念仓根（<repo>/core/scheme.yaml
// 形态→<repo>；非两段形态=判不出→空串——R-TYPE-4 chain 面 core:// 形态诚实缺席）。
func chainCoreRepoRoot(schemePath string) string {
	p := filepath.ToSlash(strings.TrimSpace(schemePath))
	if p == "" {
		return ""
	}
	dir := filepath.ToSlash(filepath.Dir(p))
	if filepath.Base(dir) != "core" {
		return ""
	}
	return filepath.Dir(dir)
}
