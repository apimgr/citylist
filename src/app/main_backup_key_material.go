package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/apimgr/citylist/src/config"
	"github.com/apimgr/citylist/src/database"
	"github.com/apimgr/citylist/src/server"
)

func remoteRestoreKeyMaterialMismatch(ctx context.Context, archiveConfigDir, liveConfigDir, appSecretsPath, tempDir string, cfg *config.Config, liveStore *database.Store) (bool, string, error) {
	archivedSecrets, err := readBackupAppSecrets(appSecretsPath)
	if err != nil {
		return false, "", err
	}
	liveSecrets, err := liveStore.ExportAppSecrets(ctx)
	if err != nil {
		return false, "", err
	}
	if len(liveSecrets) == 0 {
		return false, "", nil
	}
	archivedInstallationSecret := appSecretValue(archivedSecrets, "installation_secret")
	liveInstallationSecret := appSecretValue(liveSecrets, "installation_secret")
	if archivedInstallationSecret == "" || liveInstallationSecret == "" || archivedInstallationSecret != liveInstallationSecret {
		return true, "installation_secret differs", nil
	}
	archiveStore, err := database.OpenSQLite(filepath.Join(tempDir, "archive-key-material.db"), database.DefaultPoolConfig())
	if err != nil {
		return false, "", fmt.Errorf("open temporary database for archived key verification: %w", err)
	}
	defer func() { _ = archiveStore.Close() }()
	if err := archiveStore.EnsureSchema(ctx); err != nil {
		return false, "", err
	}
	if err := archiveStore.ImportAppSecrets(ctx, archivedSecrets, false); err != nil {
		return false, "", err
	}
	archivedFingerprint, err := projectPGPFingerprint(ctx, archiveConfigDir, cfg, archiveStore)
	if err != nil {
		return false, "", fmt.Errorf("verify archived PGP fingerprint: %w", err)
	}
	liveFingerprint, err := projectPGPFingerprint(ctx, liveConfigDir, cfg, liveStore)
	if err != nil {
		return true, "live PGP fingerprint is unavailable", nil
	}
	if !strings.EqualFold(archivedFingerprint, liveFingerprint) {
		return true, "PGP fingerprint differs", nil
	}
	return false, "", nil
}

func appSecretValue(secrets []database.AppSecret, name string) string {
	for _, secret := range secrets {
		if secret.Name == name {
			return secret.Value
		}
	}
	return ""
}

func projectPGPFingerprint(ctx context.Context, configDir string, cfg *config.Config, store *database.Store) (string, error) {
	securityDir := filepath.Join(configDir, "security")
	privatePath := filepath.Join(securityDir, "pgp.priv.asc.enc")
	publicPath := filepath.Join(securityDir, "pgp.pub.asc")
	_, privateErr := os.Lstat(privatePath)
	_, publicErr := os.Lstat(publicPath)
	privateMissing := errors.Is(privateErr, os.ErrNotExist)
	publicMissing := errors.Is(publicErr, os.ErrNotExist)
	if privateMissing && publicMissing {
		return "", nil
	}
	if privateErr != nil || publicErr != nil {
		return "", errors.New("PGP keypair files are incomplete or unavailable")
	}
	manager, err := server.NewPGPMaintenance(configDir, cfg, store)
	if err != nil {
		return "", err
	}
	key, err := manager.LoadProjectPGPKeypair(ctx)
	if err != nil {
		return "", err
	}
	if key == nil || strings.TrimSpace(key.Fingerprint) == "" {
		return "", errors.New("PGP keypair fingerprint is unavailable")
	}
	return key.Fingerprint, nil
}
