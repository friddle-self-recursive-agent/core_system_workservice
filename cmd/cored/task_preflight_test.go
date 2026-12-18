package main

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestDesignExcerpt(t *testing.T) {
	body, clipped := designExcerpt("  内容  ")
	if body != "内容" || clipped {
		t.Fatal("lost short design")
	}
	body, clipped = designExcerpt("X" + strings.Repeat("设计", 3000))
	if !clipped || len(body) > 2670 || !utf8.ValidString(body) {
		t.Fatal("unsafe excerpt")
	}
}
