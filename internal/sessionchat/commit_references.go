package sessionchat

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Keep the actual history receipt in the transcript. Only the model sees
// numbered citations, so it need not transcribe opaque hexadecimal IDs.
type commitReferences []string

var (
	gitObjectID    = regexp.MustCompile("^[a-f0-9]{40}$")
	commitCitation = regexp.MustCompile(`\[\[git(-full)?:([0-9]+)\]\]|(?i:\b[0-9a-f]{7,40}\b)`)
)

func (refs *commitReferences) modelView(receipt string) string {
	var payload map[string]any
	if json.Unmarshal([]byte(receipt), &payload) != nil {
		return receipt
	}
	rows, _ := payload["commits"].([]any)
	if len(rows) == 0 {
		return receipt
	}
	hashes := make([]string, len(rows))
	for i, item := range rows {
		row, _ := item.(map[string]any)
		hashes[i], _ = row["hash"].(string)
		if !gitObjectID.MatchString(hashes[i]) {
			return receipt
		}
	}
	if payload["head"] != hashes[0] {
		return receipt
	}
	for i, h := range hashes {
		idx := slices.Index(*refs, h)
		if idx < 0 {
			idx = len(*refs)
			*refs = append(*refs, h)
		}
		ref := fmt.Sprintf("[[git:%d]]", idx+1)
		rows[i].(map[string]any)["hash"] = ref
		if i == 0 {
			payload["head"] = ref
		}
	}
	raw, _ := json.Marshal(payload)
	return string(raw)
}

func (refs commitReferences) render(reply string, err error) (string, error) {
	if err != nil || len(refs) == 0 {
		return reply, err
	}
	matched, invalid := false, false
	reply = commitCitation.ReplaceAllStringFunc(reply, func(token string) string {
		if m := commitCitation.FindStringSubmatch(token); m[2] != "" {
			i, e := strconv.Atoi(m[2])
			if e == nil && i >= 1 && i <= len(refs) {
				matched = true
				if m[1] != "" {
					return refs[i-1]
				}
				return refs[i-1][:8]
			}
		} else {
			// Do not treat decimal counts, timestamps or dates as unknown commits.
			for _, h := range refs {
				if strings.HasPrefix(h, strings.ToLower(token)) {
					matched = true
					return token
				}
			}
			if !strings.ContainsAny(token, "abcdefABCDEF") {
				return token
			}
		}
		invalid = true
		return "（未核验的提交号）"
	})
	if !matched || invalid {
		short := make([]string, len(refs))
		for i, h := range refs {
			short[i] = h[:8]
		}
		reply += "\n\n本轮查到的提交号（按查询顺序）\n" + strings.Join(short, "、")
	}
	return reply, nil
}
