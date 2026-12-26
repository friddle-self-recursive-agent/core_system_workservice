package main

import (
	"errors"
	"strings"
	"unicode"
)

// trimProposalReason keeps S3 proposal summaries from doubling punctuation
// when the run already ended its reason with a full stop.
func trimProposalReason(reason string) string {
	s := strings.TrimSpace(reason)
	return strings.TrimRight(s, "。.；;，, ")
}

func lastRune(s string) rune {
	runes := []rune(s)
	if len(runes) == 0 {
		return 0
	}
	return runes[len(runes)-1]
}

func firstNonSpaceRune(s string) rune {
	for _, r := range s {
		if !unicode.IsSpace(r) {
			return r
		}
	}
	return 0
}

func isSentenceEnd(r rune) bool {
	switch r {
	case '。', '！', '？', '.', '!', '?':
		return true
	}
	return false
}

func isClausePunct(r rune) bool {
	switch r {
	case '。', '！', '？', '；', '：', '.', ';', ':', '!', '?':
		return true
	}
	return false
}

func isBoundaryPunct(r rune) bool {
	switch r {
	case '。', '！', '？', '；', '：', '，', '、', '.', ';', ':', ',', '!', '?':
		return true
	}
	return false
}

func countFenceLines(s string) int {
	n := 0
	for _, line := range strings.Split(s, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			n++
		}
	}
	return n
}

// validateProposalMarkdown catches replacements that unbalance code fences
// or otherwise corrupt the surrounding markdown block.
func validateProposalMarkdown(before, after string) error {
	if countFenceLines(before)%2 == 0 && countFenceLines(after)%2 != 0 {
		return errors.New("替换后代码围栏未闭合")
	}
	return nil
}

// validateDocumentReplacement rejects partial-phrase edits that leave dangling
// sentence or clause fragments (for example replacing only "…后签署" in
// "…后签署 `advance`，…" with a new sentence). Models supply literal before/after
// snippets; requiring complete sentence/line boundaries keeps the staged draft
// grammatical before it reaches human review.
func validateDocumentReplacement(doc, before, after string, idx int) error {
	if strings.TrimSpace(after) == "" {
		return errors.New("提案替换正文为空")
	}
	rest := doc[idx+len(before):]
	next := doc[:idx] + after + rest
	if err := validateProposalMarkdown(doc, next); err != nil {
		return err
	}
	afterTrim := strings.TrimSpace(after)
	last := lastRune(afterTrim)
	if isSentenceEnd(last) {
		boundary := idx+len(before) == len(doc) || rest == "" || strings.HasPrefix(rest, "\n")
		beforeTrim := strings.TrimRight(before, " \t")
		if beforeTrim != "" {
			lastBefore := lastRune(beforeTrim)
			if isSentenceEnd(lastBefore) || isClausePunct(lastBefore) || lastBefore == '\n' {
				boundary = true
			}
		}
		if !boundary {
			return errors.New("before/after 必须覆盖完整句子或整行，不能只替换半句导致原句残留")
		}
	}
	if rest != "" && last != 0 {
		firstRest := firstNonSpaceRune(rest)
		if (isSentenceEnd(last) || isClausePunct(last)) && isBoundaryPunct(firstRest) {
			return errors.New("替换后句读重复或断裂")
		}
	}
	if idx > 0 && doc[idx-1] != '\n' {
		trimmed := strings.TrimLeft(after, " \t")
		if strings.HasPrefix(trimmed, "# ") || strings.HasPrefix(trimmed, "- ") ||
			strings.HasPrefix(trimmed, "* ") || strings.HasPrefix(trimmed, "+ ") ||
			strings.HasPrefix(trimmed, "> ") || strings.HasPrefix(trimmed, "|") {
			return errors.New("不能把块级 Markdown 插入到行中间")
		}
	}
	return nil
}

// validateNewProposalMarkdown checks a generated document body before it is
// wrapped in frontmatter and staged. New documents must not arrive with an
// unclosed code fence.
func validateNewProposalMarkdown(body string) error {
	if countFenceLines(body)%2 != 0 {
		return errors.New("新文档代码围栏未闭合")
	}
	return nil
}
