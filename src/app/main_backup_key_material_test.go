package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/apimgr/citylist/src/config"
	"github.com/apimgr/citylist/src/database"
)

func TestRemoteRestoreKeyMaterialMismatchChecksInstallationSecret(t *testing.T) {
	ctx := context.Background()
	root := mainProjectTempDir(t)
	store, err := database.OpenSQLite(filepath.Join(root, "live.db"), database.DefaultPoolConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	if err := store.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	if err := store.ImportAppSecrets(ctx, []database.AppSecret{{Name: "cookie_signing_key", Value: "live", UpdatedAt: "2026-01-01T00:00:00Z"}}, false); err != nil {
		t.Fatal(err)
	}
	archivedPath := filepath.Join(root, "archived-app-secrets.json")
	content, err := json.Marshal([]database.AppSecret{{Name: "installation_secret", Value: "archived", UpdatedAt: "2026-01-01T00:00:00Z"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(archivedPath, content, 0600); err != nil {
		t.Fatal(err)
	}
	mismatch, reason, err := remoteRestoreKeyMaterialMismatch(ctx, filepath.Join(root, "archive-config"), filepath.Join(root, "live-config"), archivedPath, root, config.DefaultConfig(), store)
	if err != nil {
		t.Fatalf("compare key material: %v", err)
	}
	if !mismatch || reason != "installation_secret differs" {
		t.Fatalf("key material comparison = (%v, %q), want installation-secret mismatch", mismatch, reason)
	}
	sharedSecret := []database.AppSecret{{Name: "installation_secret", Value: "shared", UpdatedAt: "2026-01-02T00:00:00Z"}}
	if err := store.ImportAppSecrets(ctx, sharedSecret, false); err != nil {
		t.Fatal(err)
	}
	content, err = json.Marshal(sharedSecret)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(archivedPath, content, 0600); err != nil {
		t.Fatal(err)
	}
	mismatch, reason, err = remoteRestoreKeyMaterialMismatch(ctx, filepath.Join(root, "archive-config"), filepath.Join(root, "live-config"), archivedPath, root, config.DefaultConfig(), store)
	if err != nil {
		t.Fatalf("compare matching key material: %v", err)
	}
	if mismatch || reason != "" {
		t.Fatalf("matching key material comparison = (%v, %q), want no mismatch", mismatch, reason)
	}
}
