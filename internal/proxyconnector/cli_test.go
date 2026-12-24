package proxyconnector

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const registration = "spec: {workservice: mihomo, mode: cli, ops: [ensure], config: {binary: connectops-mihomo, protocol: ensure-v1}}"

func TestRegistration(t *testing.T) {
	if !Registered([]byte(registration)) {
		t.Fatal("valid connector rejected")
	}
	for _, raw := range []string{strings.Replace(registration, "mode: cli", "enabled: false, mode: cli", 1), strings.Replace(registration, "ensure-v1", "other", 1), strings.Replace(registration, Command, "other", 1), strings.Replace(registration, "[ensure]", "[other]", 1)} {
		if Registered([]byte(raw)) {
			t.Fatal("invalid connector enabled")
		}
	}
}

func TestExternalCLI(t *testing.T) {
	for _, tc := range []struct {
		name, endpoint  string
		publish, commit bool
	}{
		{"success", "http://127.0.0.1:17890", true, true},
		{"provider-conflict", "http://127.0.0.1:17890", true, false},
		{"unexpected-address", "http://example.com", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, Command)
			t.Setenv("FAKE_UNRELATED_SECRET", "unexpected")
			body := `#!/bin/sh
set -eu
test "$#" = 1 && test "$1" = ensure
test -z "${FAKE_UNRELATED_SECRET:-}"
read -r payload
case "$payload" in *example-sensitive*) ;; *) exit 1;; esac
echo '{"endpoint":"` + tc.endpoint + `","count":2}'
read -r confirm
printf '%s' "$confirm" > "$0.response"
`
			if err := os.WriteFile(path, []byte(body), 0700); err != nil {
				t.Fatal(err)
			}
			src := Source{Name: "example", Mode: "cli", Port: 17890, Bind: "127.0.0.1", SecretRef: "secret:demo"}
			called := false
			_, err := runner(path)(t.Context(), src, "example-sensitive", func(r Result) error {
				called = true
				if !tc.commit {
					return errors.New("conflict")
				}
				return nil
			})
			ack, readErr := os.ReadFile(path + ".response")
			if (err == nil) != tc.commit || called != tc.publish || readErr != nil || strings.Contains(string(ack), "true") != tc.commit {
				t.Fatalf("unexpected publication %t, %v / %s %v", called, err, ack, readErr)
			}
		})
	}
}
