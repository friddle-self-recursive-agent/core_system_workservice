package contextidx

import (
	"context"
	"slices"
	"strings"
)

// Community describes a topic within one result, never a count of all
// documents in a shard. Member versions are the hashes in the same response.
type Community struct {
	Topic   string   `json:"topic"`
	Members []string `json:"members"`
}

// GraphitiCommunities projects the same tag keys as TagCtxShard over the
// exact authorized result. Never reuse a global shard count or a stale
// member list: a shared shard may include a different reader's sources.
func (ix *Index) GraphitiCommunities(ctx context.Context, grants []string, delivered map[string]string) []Community {
	if ix == nil || len(delivered) < 2 || len(delivered) > 50 {
		return nil
	}
	allowed := grantKeys(grants)
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	groups := map[string][]string{}
	for ref, hash := range delivered {
		d := ix.docs[ref]
		if ctx.Err() != nil || d == nil || hash == "" || d.sourceHash != hash || grants != nil && !allowed[ref] || !graphVisible(ctx, d, grants != nil) {
			return nil
		}
		for _, tag := range d.Tags {
			key := tag.Key()
			if tag.Tag == "" || len(key) > 128 || strings.ContainsAny(key, "\r\n\x00") || slices.Contains(groups[key], ref) {
				continue
			}
			groups[key] = append(groups[key], ref)
		}
	}
	var result []Community
	for key, refs := range groups {
		if len(refs) < 2 {
			continue
		}
		slices.Sort(refs)
		result = append(result, Community{Topic: key, Members: refs})
	}
	slices.SortFunc(result, func(a, b Community) int {
		if len(a.Members) != len(b.Members) {
			return len(b.Members) - len(a.Members)
		}
		return strings.Compare(a.Topic, b.Topic)
	})
	return result[:min(len(result), 5)]
}
