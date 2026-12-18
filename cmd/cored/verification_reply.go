package main

import "strings"

// Accept only a standalone final marker, including a Markdown list item.
// Earlier examples and references to a previous rejection are not verdicts.
func verificationBlocked(op, reply string) bool {
	switch op {
	case "verify", "acceptance", "audit":
	default:
		return false
	}
	text := strings.TrimSpace(reply)
	line := strings.TrimSpace(text[strings.LastIndexByte(text, '\n')+1:])
	line = strings.TrimSpace(strings.TrimPrefix(line, "- "))
	return strings.EqualFold(line, "[decision:blocked]")
}
