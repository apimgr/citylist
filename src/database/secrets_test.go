package database

import (
	"context"
	"path/filepath"
	"testing"
)

func TestAppSecretBackupExportAndImportContracts(t *testing.T) {
	ctx := context.Background()
	store, err := OpenSQLite(filepath.Join(projectTempDir(t), "secrets.db"), DefaultPoolConfig())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	original := []AppSecret{{Name: "cookie_signing_key", Value: "old-secret", UpdatedAt: "2026-01-01T00:00:00Z"}}
	if err := store.ImportAppSecrets(ctx, original, false); err != nil {
		t.Fatalf("seed secrets: %v", err)
	}
	if err := store.ImportAppSecrets(ctx, []AppSecret{{Name: "cookie_signing_key", Value: "new-secret", UpdatedAt: "2026-01-02T00:00:00Z"}}, true); err != nil {
		t.Fatalf("initialize existing secrets: %v", err)
	}
	secrets, err := store.ExportAppSecrets(ctx)
	if err != nil {
		t.Fatalf("export secrets: %v", err)
	}
	if len(secrets) != 1 || secrets[0] != original[0] {
		t.Fatalf("remote-style absent-only import replaced existing secrets: %#v", secrets)
	}
	replacement := []AppSecret{{Name: "installation_secret", Value: "replacement", UpdatedAt: "2026-01-03T00:00:00Z"}}
	if err := store.ImportAppSecrets(ctx, replacement, false); err != nil {
		t.Fatalf("replace secrets: %v", err)
	}
	secrets, err = store.ExportAppSecrets(ctx)
	if err != nil {
		t.Fatalf("export replaced secrets: %v", err)
	}
	if len(secrets) != 1 || secrets[0] != replacement[0] {
		t.Fatalf("replacement import retained stale rows: %#v", secrets)
	}
	if err := store.ImportAppSecrets(ctx, []AppSecret{{Name: "", Value: "secret", UpdatedAt: "2026-01-04T00:00:00Z"}}, false); err == nil {
		t.Fatal("import accepted an invalid secret row")
	}
}
