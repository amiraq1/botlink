package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"time"
)

// SessionIdleTimeoutMs defines the idle timeout for admin sessions (24 hours).
const SessionIdleTimeoutMs = int64(24 * 60 * 60 * 1000)

// NewSessionID returns a fresh 128-bit random id for a signed admin cookie.
func NewSessionID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// CreateAdminSession persists a session so logout can revoke it server-side.
func (s *Store) CreateAdminSession(ctx context.Context, id string, createdAt, expiresAt int64) error {
	_, err := s.writeExec().ExecContext(ctx,
		"INSERT INTO admin_sessions (id, created_at, expires_at, last_active_at, revoked_at) VALUES (?, ?, ?, ?, NULL)",
		id, createdAt, expiresAt, createdAt)
	return err
}

// RevokeAdminSession marks one session invalid without deleting the audit row.
func (s *Store) RevokeAdminSession(ctx context.Context, id string, nowMs int64) error {
	_, err := s.writeExec().ExecContext(ctx,
		"UPDATE admin_sessions SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL", nowMs, id)
	return err
}

// RevokeAllAdminSessions invalidates every live session at once.
func (s *Store) RevokeAllAdminSessions(ctx context.Context, nowMs int64) error {
	_, err := s.writeExec().ExecContext(ctx,
		"UPDATE admin_sessions SET revoked_at = ? WHERE revoked_at IS NULL", nowMs)
	return err
}

// IsAdminSessionValid checks validity, absolute expiry, and idle timeout.
// It fails closed on any database error.
func (s *Store) IsAdminSessionValid(ctx context.Context, id string, nowMs int64) bool {
	var revoked any
	var expiresAt int64
	var lastActiveAt int64
	err := s.readExec().QueryRowContext(ctx,
		"SELECT expires_at, last_active_at, revoked_at FROM admin_sessions WHERE id = ?", id).
		Scan(&expiresAt, &lastActiveAt, &revoked)
	if err != nil {
		return false
	}
	if revoked != nil || expiresAt <= nowMs {
		return false
	}
	if lastActiveAt > 0 && (nowMs-lastActiveAt) > SessionIdleTimeoutMs {
		return false
	}
	if nowMs-lastActiveAt > 60_000 {
		go func() {
			c, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_, _ = s.writeExec().ExecContext(c, "UPDATE admin_sessions SET last_active_at = ? WHERE id = ?", nowMs, id)
		}()
	}
	return true
}

// DeleteExpiredSessions keeps the session table bounded.
func (s *Store) DeleteExpiredSessions(ctx context.Context, nowMs int64) error {
	_, err := s.writeExec().ExecContext(ctx,
		"DELETE FROM admin_sessions WHERE expires_at <= ? OR (last_active_at > 0 AND ? - last_active_at > ?) OR revoked_at IS NOT NULL",
		nowMs, nowMs, SessionIdleTimeoutMs)
	return err
}
