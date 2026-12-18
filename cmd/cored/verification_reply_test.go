package main

import "testing"

func TestVerificationBlocked(t *testing.T) {
	for _, tt := range []struct {
		op, text string
		want     bool
	}{
		{"acceptance", "diff missing\n- [decision:blocked]\n", true},
		{"verify", "[decision:BLOCKED]", true},
		{"audit", "[decision:blocked]\n[decision:advance]", false},
		{"audit", "example: [decision:blocked]", false},
		{"develop", "[decision:blocked]", false},
		{"verify", "", false},
	} {
		if verificationBlocked(tt.op, tt.text) != tt.want {
			t.Fatalf("%#v", tt)
		}
	}
}
