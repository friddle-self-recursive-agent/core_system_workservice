package opslog

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/usersys"
)

const loginSessionDDL = `
CREATE TABLE IF NOT EXISTS user_login_session (
	token_hash CHAR(64) NOT NULL PRIMARY KEY,
	expires_at BIGINT NOT NULL,
	payload MEDIUMTEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS user_login_session_expiry ON user_login_session(expires_at);
`

func loginTokenHash(token string) string {
	digest := sha256.Sum256([]byte(token))
	return hex.EncodeToString(digest[:])
}

func (s *SQLiteStore) CreateLoginSession(session usersys.LoginSession) error {
	key := loginTokenHash(session.Token)
	session.Token = ""
	payload, err := json.Marshal(session)
	if err != nil {
		return err
	}
	_, err = s.db.Exec("INSERT INTO user_login_session (token_hash, expires_at, payload) VALUES (?, ?, ?)",
		key, session.ExpiresAt.UnixNano(), string(payload))
	return err
}

func (s *SQLiteStore) ReadLoginSession(token string, now time.Time, ttl time.Duration) (*usersys.LoginSession, error) {
	key := loginTokenHash(token)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var row *sql.Row
	if ttl > 0 {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return nil, err
		}
		defer tx.Rollback()
		expires := now.Add(ttl).UnixNano()
		if _, err = tx.ExecContext(ctx, "UPDATE user_login_session SET expires_at = CASE WHEN expires_at < ? THEN ? ELSE expires_at END WHERE token_hash = ? AND expires_at >= ?",
			expires, expires, key, now.UnixNano()); err != nil {
			return nil, err
		}
		row = tx.QueryRowContext(ctx, "SELECT expires_at, payload FROM user_login_session WHERE token_hash = ? AND expires_at >= ?", key, now.UnixNano())
		session, err := scanLoginSession(row)
		if err != nil {
			return nil, err
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		session.Token = token
		return session, nil
	}
	row = s.db.QueryRowContext(ctx, "SELECT expires_at, payload FROM user_login_session WHERE token_hash = ? AND expires_at >= ?", key, now.UnixNano())
	session, err := scanLoginSession(row)
	if err != nil {
		return nil, err
	}
	session.Token = token
	return session, nil
}

func scanLoginSession(row interface{ Scan(...any) error }) (*usersys.LoginSession, error) {
	var session usersys.LoginSession
	var expiry int64
	var payload []byte
	if err := row.Scan(&expiry, &payload); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(payload, &session); err != nil {
		return nil, err
	}
	session.ExpiresAt = time.Unix(0, expiry).UTC()
	return &session, nil
}

func (s *SQLiteStore) RemoveLoginSession(token string) error {
	_, err := s.db.Exec("DELETE FROM user_login_session WHERE token_hash = ?", loginTokenHash(token))
	return err
}

func (s *SQLiteStore) ActiveLoginSessions(now time.Time) ([]usersys.LoginSession, error) {
	if _, err := s.db.Exec("DELETE FROM user_login_session WHERE expires_at < ?", now.UnixNano()); err != nil {
		return nil, err
	}
	rows, err := s.db.Query("SELECT expires_at, payload FROM user_login_session WHERE expires_at >= ?", now.UnixNano())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var sessions []usersys.LoginSession
	for rows.Next() {
		session, err := scanLoginSession(rows)
		if err != nil {
			return nil, err
		}
		sessions = append(sessions, *session)
	}
	return sessions, rows.Err()
}
