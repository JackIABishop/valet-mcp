package web

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"time"
)

const sessionLifetime = 30 * 24 * time.Hour

func (h *handler) createSession(ctx context.Context) (string, time.Time, error) {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return "", time.Time{}, fmt.Errorf("generate session token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(secret)
	hash := sha256.Sum256([]byte(token))
	now := h.now().UTC()
	expires := now.Add(sessionLifetime)

	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("begin session: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM web_sessions WHERE expires_at <= ?`, now.Unix()); err != nil {
		return "", time.Time{}, fmt.Errorf("remove expired sessions: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO web_sessions (token_hash, created_at, expires_at) VALUES (?, ?, ?)`,
		hash[:], now.Unix(), expires.Unix()); err != nil {
		return "", time.Time{}, fmt.Errorf("store session: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return "", time.Time{}, fmt.Errorf("commit session: %w", err)
	}
	return token, expires, nil
}

func (h *handler) sessionActive(ctx context.Context, token string) bool {
	if token == "" {
		return false
	}
	hash := sha256.Sum256([]byte(token))
	var active int
	err := h.db.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM web_sessions WHERE token_hash = ? AND expires_at > ?)`,
		hash[:], h.now().UTC().Unix()).Scan(&active)
	return err == nil && active == 1
}

func (h *handler) revokeSession(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	hash := sha256.Sum256([]byte(token))
	if _, err := h.db.ExecContext(ctx, `DELETE FROM web_sessions WHERE token_hash = ?`, hash[:]); err != nil {
		return fmt.Errorf("revoke session: %w", err)
	}
	return nil
}
