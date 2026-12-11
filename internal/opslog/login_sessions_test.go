package opslog

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/usersys"
)

func TestLoginSessionPersistsAcrossRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ops.db")
	t.Run("sqlite", func(t *testing.T) {
		verifyLoginSessionRestart(t, func() (*SQLiteStore, error) { return OpenSQLite(path) })
	})
	if dsn := os.Getenv("CORE_SYSTEM_TEST_MARIADB_DSN"); dsn != "" {
		t.Run("mariadb", func(t *testing.T) {
			verifyLoginSessionRestart(t, func() (*SQLiteStore, error) { return OpenMariaDB(dsn) })
		})
	}
}

func verifyLoginSessionRestart(t *testing.T, open func() (*SQLiteStore, error)) {
	t.Helper()
	store, err := open()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	ledger := usersys.New(usersys.WithSessionPersistence(store), usersys.WithSessionTTL(time.Hour))
	sess, err := ledger.Login(nil, "user/global/alice", "fixture-password", now, [][]string{{"fixture-password"}})
	if err != nil {
		t.Fatal(err)
	}
	var digest, payload string
	if err := store.db.QueryRowContext(context.Background(), "SELECT token_hash, payload FROM user_login_session WHERE token_hash = ?", loginTokenHash(sess.Token)).Scan(&digest, &payload); err != nil {
		t.Fatal(err)
	}
	if digest == sess.Token || strings.Contains(payload, sess.Token) || strings.Contains(payload, "fixture-password") {
		t.Fatal("persistent session contained a replayable credential")
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = open()
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ledger = usersys.New(usersys.WithSessionPersistence(store), usersys.WithSessionTTL(time.Hour))
	renewed, ok := ledger.Touch(sess.Token, now.Add(15*time.Minute))
	if !ok || renewed.User != sess.User || !renewed.ExpiresAt.Equal(now.Add(75*time.Minute)) {
		t.Fatalf("session missing or incorrectly renewed after restart: present=%t", ok)
	}
	if _, ok := ledger.Touch(sess.Token, now.Add(76*time.Minute)); ok {
		t.Fatal("expired session was accepted")
	}
	if err := ledger.Logout(sess.Token); err != nil {
		t.Fatal(err)
	}
	if _, ok := ledger.Touch(sess.Token, now.Add(20*time.Minute)); ok {
		t.Fatal("revoked session was accepted")
	}
}
