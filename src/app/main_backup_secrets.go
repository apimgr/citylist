package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/apimgr/citylist/src/database"
)

func writeBackupAppSecrets(ctx context.Context, store *database.Store, directory string) (string, error) {
	secrets, err := store.ExportAppSecrets(ctx)
	if err != nil {
		return "", err
	}
	if secrets == nil {
		secrets = []database.AppSecret{}
	}
	contents, err := json.Marshal(secrets)
	if err != nil {
		return "", fmt.Errorf("encode application secrets backup: %w", err)
	}
	if err := os.MkdirAll(directory, 0700); err != nil {
		return "", fmt.Errorf("create application secrets backup directory: %w", err)
	}
	path := filepath.Join(directory, "app_secrets.json")
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", fmt.Errorf("create application secrets backup: %w", err)
	}
	_, writeErr := file.Write(contents)
	closeErr := file.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		_ = os.Remove(path)
		return "", fmt.Errorf("write application secrets backup: %w", err)
	}
	return path, nil
}

func importBackupAppSecrets(ctx context.Context, path string, store *database.Store, onlyIfAbsent bool) error {
	secrets, err := readBackupAppSecrets(path)
	if err != nil {
		return err
	}
	if err := store.EnsureSchema(ctx); err != nil {
		return fmt.Errorf("prepare database for application secrets restore: %w", err)
	}
	if err := store.ImportAppSecrets(ctx, secrets, onlyIfAbsent); err != nil {
		return fmt.Errorf("restore application secrets: %w", err)
	}
	return nil
}

func readBackupAppSecrets(path string) ([]database.AppSecret, error) {
	contents, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read application secrets backup: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(contents))
	decoder.DisallowUnknownFields()
	var secrets []database.AppSecret
	if err := decoder.Decode(&secrets); err != nil {
		return nil, fmt.Errorf("decode application secrets backup: %w", err)
	}
	if secrets == nil {
		return nil, errors.New("application secrets backup must contain a JSON array")
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, errors.New("application secrets backup contains trailing JSON data")
		}
		return nil, fmt.Errorf("validate application secrets backup: %w", err)
	}
	return secrets, nil
}
