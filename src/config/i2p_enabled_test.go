package config

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestResolveI2PEnabledUsesConfigurationAndContainerDefault(t *testing.T) {
	t.Setenv("I2P_ENABLED", "true")
	tests := []struct {
		name        string
		container   bool
		configValue *bool
		want        bool
	}{
		{name: "container default", container: true, want: true},
		{name: "host default", want: false},
		{name: "config explicit true", configValue: boolPointer(true), want: true},
		{name: "config explicit false wins over container default", container: true, configValue: boolPointer(false), want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cfg := DefaultConfig()
			cfg.Server.I2P.Enabled = test.configValue
			if got := ResolveI2PEnabled(cfg, test.container); got != test.want {
				t.Errorf("ResolveI2PEnabled() = %t, want %t", got, test.want)
			}
		})
	}
}

func TestI2PEnvironmentSeedsOnlyFirstRun(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "server.yml")
	t.Setenv("I2P_ENABLED", "yes")

	first, err := LoadFile(configPath)
	if err != nil {
		t.Fatalf("first LoadFile() error = %v", err)
	}
	if first.Server.I2P.Enabled == nil || !*first.Server.I2P.Enabled {
		t.Fatalf("first run i2p.enabled = %v, want true", first.Server.I2P.Enabled)
	}

	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read seeded server.yml: %v", err)
	}
	if !bytes.Contains(data, []byte("i2p:")) || !bytes.Contains(data, []byte("enabled: true")) {
		t.Fatalf("first-run I2P value was not persisted in server.yml: %s", data)
	}

	t.Setenv("I2P_ENABLED", "false")
	second, err := LoadFile(configPath)
	if err != nil {
		t.Fatalf("second LoadFile() error = %v", err)
	}
	if second.Server.I2P.Enabled == nil || !*second.Server.I2P.Enabled {
		t.Fatalf("second run changed i2p.enabled from saved config: %v", second.Server.I2P.Enabled)
	}
}

func TestI2PEnvironmentDoesNotOverrideExistingConfig(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "server.yml")
	if err := os.WriteFile(configPath, []byte("i2p:\n  enabled: false\n"), 0o600); err != nil {
		t.Fatalf("write existing server.yml: %v", err)
	}
	t.Setenv("I2P_ENABLED", "true")

	cfg, err := LoadFile(configPath)
	if err != nil {
		t.Fatalf("LoadFile() error = %v", err)
	}
	if cfg.Server.I2P.Enabled == nil || *cfg.Server.I2P.Enabled {
		t.Fatalf("existing i2p.enabled was overridden: %v", cfg.Server.I2P.Enabled)
	}
}

func boolPointer(value bool) *bool { return &value }

func TestInitOnlyEnvironmentSeedsConfigAndSecretsOnce(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "server.yml")
	for name, value := range map[string]string{
		"APPLICATION_NAME": "Seeded Citylist",
		"APPLICATION_TAGLINE": "First run only",
		"DB_TYPE": "sqlite",
		"DB_HOST": "/tmp/seeded.db",
		"DB_PASSWORD": "database-secret",
		"CACHE_TYPE": "redis",
		"CACHE_HOST": "cache.example",
		"CACHE_PASSWORD": "cache-secret",
		"SMTP_HOST": "mail.example",
		"SMTP_PORT": "2525",
		"SMTP_USERNAME": "mailer",
		"SMTP_PASSWORD": "smtp-secret",
		"SMTP_TLS": "starttls",
		"SMTP_FROM_NAME": "Citylist",
		"SMTP_FROM_EMAIL": "noreply@example.test",
	} {
		t.Setenv(name, value)
	}

	first, err := LoadFile(configPath)
	if err != nil {
		t.Fatalf("first LoadFile() error = %v", err)
	}
	if first.Server.Branding.Title != "Seeded Citylist" || first.Server.Branding.Tagline != "First run only" {
		t.Fatalf("first-run branding = (%q, %q)", first.Server.Branding.Title, first.Server.Branding.Tagline)
	}
	if first.Server.Database.Driver != "sqlite" || first.Server.Database.Host != "/tmp/seeded.db" || first.Server.Database.Password != "database-secret" {
		t.Fatalf("first-run database settings were not seeded: %+v", first.Server.Database)
	}
	if first.Server.Cache.Type != "redis" || first.Server.Cache.Host != "cache.example" || first.Server.Cache.Password != "cache-secret" {
		t.Fatalf("first-run cache settings were not seeded: %+v", first.Server.Cache)
	}
	if first.Server.Notifications.Email.SMTP.Host != "mail.example" || first.Server.Notifications.Email.SMTP.Port != 2525 || first.Server.Notifications.Email.SMTP.Username != "mailer" || first.Server.Notifications.Email.SMTP.Password != "smtp-secret" || first.Server.Notifications.Email.SMTP.TLS != "starttls" {
		t.Fatalf("first-run SMTP settings were not seeded: %+v", first.Server.Notifications.Email.SMTP)
	}
	if first.Server.Notifications.Email.From.Name != "Citylist" || first.Server.Notifications.Email.From.Email != "noreply@example.test" {
		t.Fatalf("first-run SMTP sender was not seeded: %+v", first.Server.Notifications.Email.From)
	}

	configData, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read server.yml: %v", err)
	}
	secretData, err := os.ReadFile(filepath.Join(filepath.Dir(configPath), "secrets.yml"))
	if err != nil {
		t.Fatalf("read secrets.yml: %v", err)
	}
	if bytes.Contains(configData, []byte("database-secret")) || bytes.Contains(configData, []byte("cache-secret")) || bytes.Contains(configData, []byte("smtp-secret")) {
		t.Fatal("a seeded credential was written to server.yml")
	}
	for _, secret := range [][]byte{[]byte("database-secret"), []byte("cache-secret"), []byte("smtp-secret")} {
		if !bytes.Contains(secretData, secret) {
			t.Fatalf("seeded credential %q was not written to secrets.yml", secret)
		}
	}

	t.Setenv("APPLICATION_NAME", "Changed later")
	t.Setenv("DB_HOST", "/tmp/later.db")
	t.Setenv("CACHE_HOST", "later.example")
	t.Setenv("SMTP_HOST", "later-mail.example")
	second, err := LoadFile(configPath)
	if err != nil {
		t.Fatalf("second LoadFile() error = %v", err)
	}
	if second.Server.Branding.Title != "Seeded Citylist" || second.Server.Database.Host != "/tmp/seeded.db" || second.Server.Cache.Host != "cache.example" || second.Server.Notifications.Email.SMTP.Host != "mail.example" {
		t.Fatalf("later environment values overrode saved configuration: branding=%q db=%q cache=%q smtp=%q", second.Server.Branding.Title, second.Server.Database.Host, second.Server.Cache.Host, second.Server.Notifications.Email.SMTP.Host)
	}
}

func TestInitOnlyConnectionURLsTakePrecedenceAndPersist(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "server.yml")
	t.Setenv("DATABASE_URL", "file:///tmp/citylist-url.db")
	t.Setenv("DB_TYPE", "postgres")
	t.Setenv("DB_HOST", "ignored.example")
	t.Setenv("DB_PASSWORD", "ignored-password")
	t.Setenv("CACHE_URL", "redis://cache-user:cache-password@cache.example:6380/4")
	t.Setenv("CACHE_TYPE", "valkey")
	t.Setenv("CACHE_HOST", "ignored-cache.example")

	first, err := LoadFile(configPath)
	if err != nil {
		t.Fatalf("first LoadFile() error = %v", err)
	}
	if first.Server.Database.Driver != "sqlite" || first.Server.Database.URL != "file:///tmp/citylist-url.db" || first.Server.Database.Host != "" {
		t.Fatalf("DATABASE_URL did not take precedence: %+v", first.Server.Database)
	}
	if first.Server.Cache.URL != "redis://cache-user:cache-password@cache.example:6380/4" || first.Server.Cache.Host != "localhost" {
		t.Fatalf("CACHE_URL did not take precedence: %+v", first.Server.Cache)
	}

	serverData, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read server.yml: %v", err)
	}
	if bytes.Contains(serverData, []byte("cache-password")) {
		t.Fatal("credential-bearing CACHE_URL was written to server.yml")
	}
	secretData, err := os.ReadFile(filepath.Join(filepath.Dir(configPath), "secrets.yml"))
	if err != nil {
		t.Fatalf("read secrets.yml: %v", err)
	}
	if !bytes.Contains(secretData, []byte("cache-password")) {
		t.Fatal("credential-bearing CACHE_URL was not written to secrets.yml")
	}

	t.Setenv("DATABASE_URL", "file:///tmp/later.db")
	t.Setenv("CACHE_URL", "redis://later.example:6379/0")
	second, err := LoadFile(configPath)
	if err != nil {
		t.Fatalf("second LoadFile() error = %v", err)
	}
	if second.Server.Database.URL != "file:///tmp/citylist-url.db" || second.Server.Cache.URL != "redis://cache-user:cache-password@cache.example:6380/4" {
		t.Fatalf("later connection URL environment values overrode saved configuration: db=%q cache=%q", second.Server.Database.URL, second.Server.Cache.URL)
	}
}
