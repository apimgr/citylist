package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// AppSecret is one application secret row included in protected backups.
type AppSecret struct {
	Name      string `json:"name"`
	Value     string `json:"value"`
	UpdatedAt string `json:"updated_at"`
}

// ExportAppSecrets returns all secret rows directly from the primary database.
func (s *Store) ExportAppSecrets(ctx context.Context) ([]AppSecret, error) {
	if s == nil {
		return nil, errors.New("database store is required")
	}
	s.dbMu.RLock()
	defer s.dbMu.RUnlock()
	if s.readDB == nil {
		return nil, errors.New("database reader is unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, defaultReadTimeout)
	defer cancel()
	rows, err := s.readDB.QueryContext(ctx, `SELECT name,value,updated_at FROM app_secrets ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("read application secrets for backup: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var secrets []AppSecret
	for rows.Next() {
		var secret AppSecret
		if err := rows.Scan(&secret.Name, &secret.Value, &secret.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan application secret for backup: %w", err)
		}
		secrets = append(secrets, secret)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read application secrets for backup: %w", err)
	}
	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("close application secrets backup query: %w", err)
	}
	return secrets, nil
}

// ImportAppSecrets replaces local secrets, or initializes a remote store only
// when requested and no secret rows currently exist.
func (s *Store) ImportAppSecrets(ctx context.Context, secrets []AppSecret, onlyIfAbsent bool) error {
	if s == nil {
		return errors.New("database store is required")
	}
	seen := make(map[string]struct{}, len(secrets))
	for _, secret := range secrets {
		if strings.TrimSpace(secret.Name) == "" || secret.UpdatedAt == "" {
			return errors.New("application secret backup contains an invalid row")
		}
		if _, exists := seen[secret.Name]; exists {
			return fmt.Errorf("application secret backup contains duplicate name %q", secret.Name)
		}
		seen[secret.Name] = struct{}{}
	}
	return s.Write(ctx, func(tx *sql.Tx) error {
		if onlyIfAbsent {
			var count int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM app_secrets`).Scan(&count); err != nil {
				return fmt.Errorf("check existing application secrets: %w", err)
			}
			if count > 0 {
				return nil
			}
		} else if _, err := tx.ExecContext(ctx, `DELETE FROM app_secrets`); err != nil {
			return fmt.Errorf("replace application secrets: %w", err)
		}
		for _, secret := range secrets {
			if _, err := tx.ExecContext(ctx, `INSERT INTO app_secrets(name,value,updated_at) VALUES(?,?,?)`, secret.Name, secret.Value, secret.UpdatedAt); err != nil {
				return fmt.Errorf("restore application secret %q: %w", secret.Name, err)
			}
		}
		return nil
	})
}
