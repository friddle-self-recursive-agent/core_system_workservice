package i18n

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

// Dict 英文词典（键=中文源词形，值=英文词形；本体=web/src/core/locales/en.json）。
// 只维护已翻条目——缺译不入库，运行态回退中文键本身（诚实降级）。
type Dict struct {
	entries map[string]string
}

func (d *Dict) Lookup(k string) (string, bool) {
	if d == nil {
		return "", false
	}
	v, ok := d.entries[k]
	return v, ok
}

func (d *Dict) Len() int {
	if d == nil {
		return 0
	}
	return len(d.entries)
}

// Missing 给定键集合中缺译的键（诚实账：缺多少报多少，零掩盖）。
func (d *Dict) Missing(keys []string) []string {
	out := make([]string, 0)
	seen := make(map[string]bool, len(keys))
	for _, k := range keys {
		if seen[k] {
			continue
		}
		seen[k] = true
		if _, ok := d.Lookup(k); !ok {
			out = append(out, k)
		}
	}
	return out
}

// LoadDict 从 JSON 本体装载词典。路径缺省由 CanonicalDictPath 定位；
// 文件缺席/损坏返回空词典+error（调用方可降级为零译文——绝不冒充翻译）。
func LoadDict(path string) (*Dict, error) {
	if path == "" {
		path = CanonicalDictPath()
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return &Dict{entries: map[string]string{}}, err
	}
	var raw map[string]string
	if err := json.Unmarshal(b, &raw); err != nil {
		return &Dict{entries: map[string]string{}}, err
	}
	if raw == nil {
		raw = map[string]string{}
	}
	return &Dict{entries: raw}, nil
}

// CanonicalDictPath 词典本体定位：env CORE_SYSTEM_I18N_DICT 显式覆盖优先；
// 否则从 cwd 逐级上溯找 web/src/core/locales/en.json（go test ./... 从包目录起跑亦命中）。
// 找不到返回空串（由 LoadDict 报 error，运行态降级零译文）。
const dictRelPath = "web/src/core/locales/en.json"

const dictEnv = "CORE_SYSTEM_I18N_DICT"

func CanonicalDictPath() string {
	if p := os.Getenv(dictEnv); p != "" {
		return p
	}
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	for {
		p := filepath.Join(dir, filepath.FromSlash(dictRelPath))
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

var defaultOnce struct {
	sync.Once
	d   *Dict
	err error
}

// DefaultDict 懒装载单例：装载失败=空词典（零译文回退中文键，不 panic 不伪造）。
func DefaultDict() *Dict {
	defaultOnce.Do(func() {
		defaultOnce.d, defaultOnce.err = LoadDict("")
		if defaultOnce.d == nil {
			defaultOnce.d = &Dict{entries: map[string]string{}}
		}
	})
	return defaultOnce.d
}

// DefaultDictError 最近一次本体装载错误（诊断用；nil=装载成功）。
func DefaultDictError() error {
	DefaultDict()
	return defaultOnce.err
}
