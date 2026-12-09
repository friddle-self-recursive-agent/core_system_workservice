package contextidx

// vector.go —— RAG 向量语义检索：sqlite 承接（issue #177；2026-11-30 用户裁决「原生实现，
// 不引外部检索服务；向量能力用 sqlite 承接」）。
//
// 小设计（先注释后实现）：
//   - **调研定标**：目标环境 sqlite 驱动=modernc.org/sqlite（纯 Go 零 CGO——运行时扩展
//     加载面缺席，sqlite-vec 不可接）→ **方案 B**：`ctx_vectors` 表（doc_key/dim/blob）
//     + Go 侧 cosine，批量一次 load 进内存算（本件实现）；
//   - **嵌入来源**：Embedder 接口装配层注入（Provider 已注册的 embedding 能力）——
//     **缺席=诚实降级**：S_sem 因子零贡献，四因子公式按原权重原样生效（不冒充语义）；
//   - **融合公式**：Relevance 五因子 = w_tag·S_tag + w_aff·S_aff + w_kw·S_kw +
//     w_scope·S_scope + w_sem·S_sem（w_sem=0.15，WeightSem；双方嵌入在场才计入，
//     缺席=与既有四因子分数逐位一致——零回归）；S_sem=cosine(q,d)×100（0–100 同标度）。
//
// 纪律：向量是派生数据（读侧缓存，非账本）；embed 失败/维度漂移=诚实缺席（零值不入榜
// 计算时不冒充 0 相关以外的语义）；查询面与索引面同一 Embedder（双通道同词形零漂移）。

import (
	"context"
	"database/sql"
	"encoding/binary"
	"math"
	"sync"

	_ "modernc.org/sqlite" // DriverName=sqlite（repository/runtimestore 同款驱动）
)

// Embedder 嵌入能力口面（装配层注入——Provider embedding 端点适配；nil=缺席诚实降级）。
// texts 与返回向量一一对应；失败=error（调用方降级，不冒充向量）。
type Embedder interface {
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}

// VectorIndex 内存向量索引（doc_key → 嵌入向量；读侧派生数据，重启经 SQLiteVectorStore
// 回载——零重复嵌入开销）。并发安全（RWMutex）；O(N) cosine 打分在 Find 路径内联。
type VectorIndex struct {
	mu sync.RWMutex
	m  map[string][]float32
}

// NewVectorIndex 空向量索引。
func NewVectorIndex() *VectorIndex { return &VectorIndex{m: map[string][]float32{}} }

// Set 单键 upsert（零向量/nil=摘除——诚实缺席，不冒充零相关以外的语义）。
func (v *VectorIndex) Set(key string, vec []float32) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(vec) == 0 {
		delete(v.m, key)
		return
	}
	v.m[key] = vec
}

// Get 读键向量（缺席=nil）。
func (v *VectorIndex) Get(key string) []float32 {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return v.m[key]
}

// Len 现量数。
func (v *VectorIndex) Len() int {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return len(v.m)
}

// LoadFrom sqlite 存量全量回载（启动路径——零重复嵌入；store 缺席/读败=空索引诚实降级）。
func (v *VectorIndex) LoadFrom(store *SQLiteVectorStore) error {
	if store == nil {
		return nil
	}
	all, err := store.LoadAll()
	if err != nil {
		return err
	}
	v.mu.Lock()
	v.m = all
	v.mu.Unlock()
	return nil
}

// Cosine32 余弦相似度 ∈ [0,1]（负值截 0——相关性词形非相似度度量；零范数/维度漂移=0
// 诚实缺席）。O(dim) 单遍。
func Cosine32(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	c := dot / math.Sqrt(na*nb)
	if c < 0 {
		c = 0
	}
	return c
}

// SQLiteVectorStore 向量 sqlite 承接（方案 B——`ctx_vectors` 表；doc_key 主键 upsert，
// blob=小端 float32 定长序列）。无 sqlite-vec（modernc 纯 Go 零扩展加载面）——应用层
// cosine 在 VectorIndex/Cosine32（批量内存算，O(N·dim) 单遍）。
type SQLiteVectorStore struct {
	db *sql.DB
}

// NewSQLiteVectorStore 打开/建表（dsn=sqlite 文件路径；:memory:=测试词形）。
func NewSQLiteVectorStore(dsn string) (*SQLiteVectorStore, error) {
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS ctx_vectors (
		doc_key TEXT PRIMARY KEY,
		dim     INTEGER NOT NULL,
		blob    BLOB    NOT NULL
	)`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &SQLiteVectorStore{db: db}, nil
}

// Put 单键 upsert（零向量=删除——诚实缺席）。
func (s *SQLiteVectorStore) Put(key string, vec []float32) error {
	if s == nil || s.db == nil {
		return nil
	}
	if len(vec) == 0 {
		_, err := s.db.Exec(`DELETE FROM ctx_vectors WHERE doc_key = ?`, key)
		return err
	}
	blob := encodeVec(vec)
	_, err := s.db.Exec(`INSERT INTO ctx_vectors (doc_key, dim, blob) VALUES (?, ?, ?)
		ON CONFLICT(doc_key) DO UPDATE SET dim = excluded.dim, blob = excluded.blob`,
		key, len(vec), blob)
	return err
}

// LoadAll 全量回载（doc_key → 向量；解维校验不符的行=诚实跳过不冒充）。
func (s *SQLiteVectorStore) LoadAll() (map[string][]float32, error) {
	out := map[string][]float32{}
	if s == nil || s.db == nil {
		return out, nil
	}
	rows, err := s.db.Query(`SELECT doc_key, dim, blob FROM ctx_vectors`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var dim int
		var blob []byte
		if err := rows.Scan(&key, &dim, &blob); err != nil {
			return out, err
		}
		vec := decodeVec(blob, dim)
		if len(vec) == dim && dim > 0 {
			out[key] = vec
		}
	}
	return out, rows.Err()
}

// Close 关停（幂等）。
func (s *SQLiteVectorStore) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// encodeVec / decodeVec float32 序列 ↔ 小端 blob（定长字序——跨进程零歧义）。
func encodeVec(vec []float32) []byte {
	b := make([]byte, 4*len(vec))
	for i, f := range vec {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(f))
	}
	return b
}

func decodeVec(b []byte, dim int) []float32 {
	if dim <= 0 || len(b) != 4*dim {
		return nil
	}
	out := make([]float32, dim)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
	return out
}
