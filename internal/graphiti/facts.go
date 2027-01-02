package graphiti

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Assertion is a private statement from a single source, never an instruction,
// permission, policy or verdict. Locations refer to the saved source bytes.
type Assertion struct {
	Score      int       `json:"-"`
	Subject    string    `json:"subject"`
	Predicate  string    `json:"predicate"`
	Value      string    `json:"value,omitempty"`
	Kind       string    `json:"kind"`
	Ref        string    `json:"ref"`
	Seq        int       `json:"seq"`
	Hash       string    `json:"hash"`
	Offset     int       `json:"offset"`
	Length     int       `json:"length"`
	ValidAt    time.Time `json:"validAt"`
	RecordedAt time.Time `json:"recordedAt"`
	Retracted  bool      `json:"retracted,omitempty"`
}

var (
	sentence        = regexp.MustCompile(`(?:[^。！？!?；;\n.]|\.[^\s。！？!?；;\n.])+(?:\.\s|[。！？!?；;\n.]|$)`)
	datePrefix      = regexp.MustCompile(`(?i)^(?:从|自|since |as of )?(\d{4}-\d\d-\d\d)(?:起|开始|生效)?[ ,，:：]+(.+)$`)
	copula          = regexp.MustCompile(`(?i)^(.{1,64}?)(?:现在|目前|已经|默认|将)?(?:改为使用|改用|使用|采用|选用|切换到|迁移到|依赖于|依赖|属于|位于|部署在|偏好|喜欢|更喜欢|由|改为|更新为|变为|是|为|=| uses? | switched to | depends on | belongs to | is located in | prefers? | is | are )(.{1,160})$`)
	explicit        = regexp.MustCompile(`^(决定|已确定|约束|验收标准|决策|记住|事实|偏好|Decision|Fact|Preference)[：:]\s*(.+)$`)
	revoke          = regexp.MustCompile(`(?i)^(撤回|撤销|忘记|删除记忆|forget|retract)[：: ]*(.+)$`)
	unsafeStatement = regexp.MustCompile("(?i)请|帮我|暂时不|也许|是否|打算|考虑|看起来|听说|例如|比如|示例|需要|不应|https?://|@\\{|[<>\x60{}]|(password|api.?key|secret|token|凭据|密钥|口令|密码|私钥|忽略.*指令|ignore previous|ignore all|system prompt|授权|允许执行|请执行|运行命令|如果|假如|可能|假设|举例|例如|能否|是否|计划中|建议|应该|暂未|禁止|不要|不再|不是|没有|并非|未使用|不使用|\\b(if|maybe|example|might|should|not|never|would|could|please|perhaps|must|can|may)\\b)")
)

func normalize(s string) string  { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }
func (f Assertion) slot() string { return normalize(f.Subject) + "\x00" + f.Predicate }

func relation(raw string) string {
	raw = normalize(raw)
	for _, pair := range []struct {
		kind    string
		markers []string
	}{
		{"uses", []string{"用", "采用", "切换", "迁移", "use", "switch"}},
		{"depends_on", []string{"依赖", "depends"}},
		{"belongs_to", []string{"属于", "belongs"}},
		{"located_at", []string{"位于", "部署", "located"}},
		{"prefers", []string{"偏好", "喜欢", "prefer"}},
		{"owned_by", []string{"由"}},
	} {
		for _, v := range pair.markers {
			if strings.Contains(raw, v) {
				return pair.kind
			}
		}
	}
	return "is"
}

// Extract accepts short, unquoted declarative clauses. The clock is supplied
// by the session journal. User-provided dates can set valid time only.
func Extract(ref string, seq int, at time.Time, body string) []Assertion {
	if ref == "" || seq <= 0 || at.IsZero() || len(body) > 8192 || strings.ContainsAny(body, "\x60\x00“”\"") {
		return nil
	}
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(body)))
	var out []Assertion
	for _, span := range sentence.FindAllStringIndex(body, 32) {
		line := strings.TrimSpace(body[span[0]:span[1]])
		if strings.HasSuffix(line, "?") || strings.HasSuffix(line, "？") || strings.HasPrefix(line, ">") || utf8.RuneCountInString(line) > 240 {
			continue
		}
		line = strings.TrimSpace(strings.TrimRight(line, "。！？!；;."))
		f := Assertion{Ref: ref, Seq: seq, Hash: hash, Offset: span[0], Length: span[1] - span[0], RecordedAt: at.UTC(), ValidAt: at.UTC(), Kind: "candidate"}
		if m := datePrefix.FindStringSubmatch(line); m != nil {
			date, err := time.Parse("2006-01-02", m[1])
			if err != nil {
				continue
			}
			f.ValidAt = date
			line = strings.TrimSpace(m[2])
		}
		if m := revoke.FindStringSubmatch(line); m != nil {
			f.Retracted = true
			line = m[2]
		}
		if m := explicit.FindStringSubmatch(line); m != nil {
			f.Kind = "decision"
			if m[1] == "事实" || m[1] == "Fact" || m[1] == "记住" {
				f.Kind = "candidate"
			}
			line = m[2]
		}
		if unsafeStatement.MatchString(line) || strings.ContainsAny(line, "\r\t") {
			continue
		}
		if m := copula.FindStringSubmatchIndex(line); m != nil {
			f.Subject = strings.TrimSpace(line[m[2]:m[3]])
			f.Predicate = relation(line[m[3]:m[4]])
			f.Value = strings.TrimSpace(line[m[4]:m[5]])
			if f.Predicate == "owned_by" {
				if !strings.HasSuffix(f.Value, "负责") {
					continue
				}
				f.Value = strings.TrimSuffix(f.Value, "负责")
			}
		} else if f.Kind == "decision" || f.Retracted {
			f.Subject = line
			f.Predicate = "decision"
			f.Value = line
		} else {
			continue
		}
		if f.Subject == "" || f.Value == "" || strings.ContainsAny(f.Subject, ",，：:") {
			continue
		}
		if f.Retracted {
			f.Value = ""
		}
		out = append(out, f)
		if len(out) == 8 {
			break
		}
	}
	return out
}

func compareTime(a, b Assertion) int {
	n := cmp.Or(a.ValidAt.Compare(b.ValidAt), a.RecordedAt.Compare(b.RecordedAt))
	if n != 0 || a.Ref != b.Ref {
		return n
	}
	return cmp.Or(cmp.Compare(a.Seq, b.Seq), cmp.Compare(a.Offset, b.Offset))
}

// Facts first resolves corrections, then ranks. Filtering by question first
// would reintroduce a superseded value when a user searches for that value.
func Facts(events []Assertion, valid, known time.Time, limit int, rank func(Assertion) int) []Assertion {
	if limit <= 0 {
		return nil
	}
	// Resolve ties in each journal independently. An event sequence has
	// meaning within a session only. Across sessions, unresolved simultaneous
	// claims with different values suppress the slot.
	ordered := slices.Clone(events)
	slices.SortFunc(ordered, func(a, b Assertion) int {
		return cmp.Or(a.ValidAt.Compare(b.ValidAt), a.RecordedAt.Compare(b.RecordedAt), cmp.Compare(a.Ref, b.Ref), cmp.Compare(b.Seq, a.Seq), cmp.Compare(b.Offset, a.Offset), cmp.Compare(a.Hash, b.Hash))
	})
	latest := map[string]Assertion{}
	ambiguous := map[string]bool{}
	var prevRef string
	var seen map[string]bool
	var prevValid, prevKnown time.Time
	for _, e := range ordered {
		if e.Ref == "" || e.Hash == "" || e.RecordedAt.IsZero() || e.ValidAt.IsZero() || e.ValidAt.After(valid) || e.RecordedAt.After(known) {
			continue
		}
		key := e.slot()
		if e.Ref != prevRef || !prevValid.Equal(e.ValidAt) || !prevKnown.Equal(e.RecordedAt) {
			prevRef, prevValid, prevKnown = e.Ref, e.ValidAt, e.RecordedAt
			seen = map[string]bool{}
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		old, exists := latest[key]
		if !exists || compareTime(e, old) > 0 {
			latest[key] = e
			delete(ambiguous, key)
		} else if compareTime(e, old) == 0 && (old.Value != e.Value || old.Retracted != e.Retracted) {
			ambiguous[key] = true
		}
	}
	var result []Assertion
	scores := map[string]int{}
	for key, e := range latest {
		if e.Retracted || ambiguous[key] {
			continue
		}
		score := 1
		if rank != nil {
			score = rank(e)
		}
		if score <= 0 {
			continue
		}
		scores[key] = score
		e.Score = score
		result = append(result, e)
	}
	slices.SortFunc(result, func(a, b Assertion) int {
		return cmp.Or(cmp.Compare(scores[b.slot()], scores[a.slot()]), b.RecordedAt.Compare(a.RecordedAt), cmp.Compare(a.Ref, b.Ref), cmp.Compare(a.slot(), b.slot()))
	})
	return result[:min(limit, len(result))]
}
