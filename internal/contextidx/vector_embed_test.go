package contextidx

// vector_embed_test.go —— #177 向量语义检索单测：cosine 数学面 / sqlite 承接回载 /
// 五因子融合（语义缺席=四因子零回归）/ Embedder 缺席诚实降级。
import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

func TestCosine32Math(t *testing.T) {
	if c := Cosine32([]float32{1, 0}, []float32{1, 0}); math.Abs(c-1) > 1e-9 {
		t.Fatalf("同向应=1: %v", c)
	}
	if c := Cosine32([]float32{1, 0}, []float32{0, 1}); c != 0 {
		t.Fatalf("正交应=0: %v", c)
	}
	if c := Cosine32([]float32{1, 0}, []float32{-1, 0}); c != 0 {
		t.Fatalf("反向截 0: %v", c)
	}
	if c := Cosine32([]float32{1}, []float32{1, 0}); c != 0 {
		t.Fatalf("维度漂移=0（诚实缺席）: %v", c)
	}
	if c := Cosine32(nil, nil); c != 0 {
		t.Fatalf("缺席=0: %v", c)
	}
}

type fakeEmbedder struct {
	dim    int
	fail   bool
	called int
}

func (f *fakeEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	f.called++
	if f.fail {
		return nil, errors.New("embedding 端点不可用")
	}
	out := make([][]float32, 0, len(texts))
	for _, tx := range texts {
		v := make([]float32, f.dim)
		switch {
		case stringContains(tx, "cache"):
			v[0] = 1
		case stringContains(tx, "notify"):
			v[1] = 1
		default:
			v[0], v[1] = 0.5, 0.5
		}
		out = append(out, v)
	}
	return out, nil
}

func stringContains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestRelevanceSemFactorZeroRegression(t *testing.T) {
	a := &Doc{Title: "缓存设计", Tags: []Tag{{Tag: "cache", TagType: "mech"}}, Keywords: []string{"缓存", "设计"}}
	b := &Doc{Title: "缓存实现", Tags: []Tag{{Tag: "cache", TagType: "mech"}}, Keywords: []string{"缓存", "实现"}}
	s1, bd1 := Relevance(a, b)
	// 嵌入在场但正交（语义零贡献）→ 总分与四因子基线一致（零回归红线）。
	a.Embedding = []float32{1, 0}
	b.Embedding = []float32{0, 1}
	s2, _ := Relevance(a, b)
	if math.Abs(s1-s2) > 1e-9 {
		t.Fatalf("语义零贡献应零回归: %v vs %v", s1, s2)
	}
	// 同向语义 → 增益恰为 WeightSem×100（clamp 上界内）。
	b.Embedding = []float32{1, 0}
	s3, bd3 := Relevance(a, b)
	if s3 < 100 && math.Abs(s3-(s1+WeightSem*100)) > 1e-9 {
		t.Fatalf("语义增益不符: base=%v sem=%v", s1, s3)
	}
	if bd3.Sem <= 0 {
		t.Fatalf("分项 Sem 应可见: %+v", bd3)
	}
	_ = bd1
}

func TestVectorStoreSQLiteRoundtrip(t *testing.T) {
	store, err := NewSQLiteVectorStore(":memory:")
	if err != nil {
		t.Fatalf("sqlite 打开: %v", err)
	}
	defer store.Close()
	vi := NewVectorIndex()
	vi.Set("Rule/core_system/a", []float32{1, 0, 0})
	vi.Set("Rule/core_system/b", []float32{0, 1, 0})
	if err := store.Put("Rule/core_system/a", vi.Get("Rule/core_system/a")); err != nil {
		t.Fatalf("put: %v", err)
	}
	if err := store.Put("Rule/core_system/b", vi.Get("Rule/core_system/b")); err != nil {
		t.Fatalf("put: %v", err)
	}
	// upsert 覆盖 + 零向量删除词形。
	if err := store.Put("Rule/core_system/a", []float32{0.5, 0.5, 0}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if err := store.Put("Rule/core_system/b", nil); err != nil {
		t.Fatalf("delete: %v", err)
	}
	// 新索引回载（重启路径——零重复嵌入）。
	vi2 := NewVectorIndex()
	if err := vi2.LoadFrom(store); err != nil {
		t.Fatalf("load: %v", err)
	}
	if vi2.Len() != 1 {
		t.Fatalf("回载应 1 条（b 已删）: %d", vi2.Len())
	}
	got := vi2.Get("Rule/core_system/a")
	if len(got) != 3 || got[0] != 0.5 || got[1] != 0.5 {
		t.Fatalf("回载向量不符: %v", got)
	}
}

func newVectorTestIndex(t *testing.T) (*Index, *fakeEmbedder) {
	t.Helper()
	src := &fakeSrc{objs: []*repository.Object{
		mdDoc("Rule", "core_system", "cache-doc", "name: cache-doc\ntags: [{tag: cache, tag_type: mech}]\nimportance: 80"),
		mdDoc("Rule", "core_system", "notify-doc", "name: notify-doc\ntags: [{tag: notify, tag_type: mech}]\nimportance: 80"),
	}}
	ix := New(src, func() []string { return []string{"Rule"} })
	if err := ix.Build(context.Background()); err != nil {
		t.Fatalf("构建: %v", err)
	}
	emb := &fakeEmbedder{dim: 2}
	ix.SetEmbedder(emb)
	if err := ix.EmbedAll(context.Background()); err != nil {
		t.Fatalf("嵌入: %v", err)
	}
	return ix, emb
}

func TestFindWithEmbedder(t *testing.T) {
	ix, _ := newVectorTestIndex(t)
	if ix.vectors.Len() != 2 {
		t.Fatalf("向量索引应 2 条: %d", ix.vectors.Len())
	}
	// 词形零重合的两文档，语义轴区分检索（纯四因子下两者打分对称——语义是唯一判别器）。
	hits := ix.Find(FindQuery{Q: "cache", K: 5})
	if len(hits) == 0 {
		t.Fatal("应非空")
	}
	if hits[0].Doc.Name != "cache-doc" {
		t.Fatalf("语义轴应拉高 cache-doc: %s", hits[0].Doc.Name)
	}
	if hits[0].Relevance.Sem <= 0 {
		t.Fatalf("命中分项应含 Sem: %+v", hits[0].Relevance)
	}
}

func TestFindEmbedderAbsentDegrade(t *testing.T) {
	src := &fakeSrc{objs: []*repository.Object{
		mdDoc("Rule", "core_system", "cache-doc", "name: cache-doc\ntags: [{tag: cache, tag_type: mech}]\nimportance: 80"),
	}}
	ix := New(src, func() []string { return []string{"Rule"} })
	if err := ix.Build(context.Background()); err != nil {
		t.Fatalf("构建: %v", err)
	}
	// Embedder 缺席=诚实降级（四因子原样，Find 照常）。
	hits := ix.Find(FindQuery{Q: "cache", K: 5})
	if len(hits) == 0 || hits[0].Relevance.Sem != 0 {
		t.Fatalf("缺席降级词形不符: %+v", hits)
	}
	// Embedder 失败=降级不崩（显式失败不冒充向量）。
	ix.SetEmbedder(&fakeEmbedder{dim: 2, fail: true})
	if err := ix.EmbedAll(context.Background()); err == nil {
		t.Fatal("嵌入失败应显式报错")
	}
	if ix.vectors.Len() != 0 {
		t.Fatalf("失败不得冒充向量: %d", ix.vectors.Len())
	}
	hits = ix.Find(FindQuery{Q: "cache", K: 5})
	if len(hits) == 0 || hits[0].Relevance.Sem != 0 {
		t.Fatalf("失败后应降级四因子: %+v", hits)
	}
}
