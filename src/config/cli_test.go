package config

import (
	"strings"
	"testing"
)

func TestLoad(t *testing.T) {
	t.Run("parses flags and resolves paths without reading files", func(t *testing.T) {
		t.Setenv("CONFIG_DIR", "/env/config")
		t.Setenv("DATA_DIR", "/env/data")
		t.Setenv("LOG_DIR", "/env/logs")
		cfg, err := Load([]string{"--port", "8081", "--address", "127.0.0.1", "--config", "/flag/config", "--data", "/flag/data", "--log", "/flag/logs", "--cache", "/flag/cache", "--backup", "/flag/backup", "--pid", "/run/citylist.pid", "--baseurl", "/city", "--lang", "fr", "--mode", "debug", "--service", "status", "--maintenance", "backup", "--update", "check", "--debug", "--include-ssl", "--include-data"})
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.Port != "8081" || cfg.Address != "127.0.0.1" || cfg.BaseURL != "/city" {
			t.Fatalf("parsed server overrides = (%q, %q, %q)", cfg.Port, cfg.Address, cfg.BaseURL)
		}
		if cfg.RuntimePaths.Config != "/flag/config" || cfg.RuntimePaths.Data != "/flag/data" || cfg.RuntimePaths.Logs != "/flag/logs" || cfg.RuntimePaths.Cache != "/flag/cache" || cfg.RuntimePaths.Backup != "/flag/backup" || cfg.RuntimePaths.PID != "/run/citylist.pid" {
			t.Fatalf("resolved paths = %#v", cfg.RuntimePaths)
		}
		if cfg.Language != "fr" || cfg.Mode != "debug" || cfg.ServiceCommand != "status" || cfg.MaintenanceCommand != "backup" || cfg.UpdateCommand != "check" || !cfg.DebugEnabled || !cfg.IncludeSSL || !cfg.IncludeData {
			t.Fatalf("parsed runtime options = %#v", cfg)
		}
		if len(cfg.CommandArgs) != 0 {
			t.Fatalf("positional args = %#v, want none", cfg.CommandArgs)
		}
	})

	t.Run("environment paths apply without flags", func(t *testing.T) {
		t.Setenv("CONFIG_DIR", "/env/config")
		t.Setenv("DATA_DIR", "/env/data")
		t.Setenv("LOG_DIR", "/env/logs")
		cfg, err := Load(nil)
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.RuntimePaths.Config != "/env/config" || cfg.RuntimePaths.Data != "/env/data" || cfg.RuntimePaths.Logs != "/env/logs" {
			t.Fatalf("environment paths = %#v", cfg.RuntimePaths)
		}
	})

	t.Run("parses language options", func(t *testing.T) {
		for _, test := range []struct {
			name string
			args []string
			want string
		}{
			{name: "defaults to automatic", want: "auto"},
			{name: "space separated value", args: []string{"--lang", "fr"}, want: "fr"},
			{name: "equals value", args: []string{"--lang=es"}, want: "es"},
			{name: "after unrelated flags", args: []string{"--port", "8080", "--lang", "de"}, want: "de"},
		} {
			t.Run(test.name, func(t *testing.T) {
				cfg, err := Load(test.args)
				if err != nil {
					t.Fatalf("Load() error = %v", err)
				}
				if cfg.Language != test.want {
					t.Errorf("Load().Language = %q, want %q", cfg.Language, test.want)
				}
			})
		}
	})

	t.Run("command help bypasses value parsing", func(t *testing.T) {
		cfg, err := Load([]string{"--maintenance", "--help"})
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.MaintenanceCommand != "--help" {
			t.Fatalf("maintenance help command = %q", cfg.MaintenanceCommand)
		}
	})

	t.Run("normalizes optional I2P flag", func(t *testing.T) {
		cfg, err := Load([]string{"--i2p"})
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if len(cfg.CommandArgs) != 0 || cfg.I2PFlagValue != "true" || !cfg.I2PExplicit {
			t.Fatalf("parsed optional I2P flag = %#v", cfg)
		}
	})

	t.Run("preserves optional I2P values", func(t *testing.T) {
		for _, test := range []struct {
			name string
			args []string
			want string
		}{
			{name: "space value", args: []string{"--i2p", "no"}, want: "no"},
			{name: "equals value", args: []string{"--i2p=false"}, want: "false"},
			{name: "enabled value", args: []string{"--i2p", "enable"}, want: "enable"},
		} {
			t.Run(test.name, func(t *testing.T) {
				cfg, err := Load(test.args)
				if err != nil {
					t.Fatalf("Load() error = %v", err)
				}
				if cfg.I2PFlagValue != test.want || !cfg.I2PExplicit {
					t.Fatalf("I2P flag value/explicit = (%q, %t), want (%q, true)", cfg.I2PFlagValue, cfg.I2PExplicit, test.want)
				}
			})
		}
	})

	t.Run("does not override computed I2P default when absent", func(t *testing.T) {
		cfg, err := Load(nil)
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.I2P.Enabled != nil || cfg.I2PExplicit || cfg.I2PFlagValue != "" {
			t.Fatalf("omitted I2P flag set an override: %#v", cfg.I2P)
		}
	})

	t.Run("detects command flag help before value parsing", func(t *testing.T) {
		for _, args := range [][]string{{"--shell", "--help"}, {"--shell", "help"}, {"--shell", "-h"}} {
			if got, ok := commandHelp(args, "shell"); !ok || got != "shell" {
				t.Errorf("commandHelp(%v) = (%q, %t), want shell help", args, got, ok)
			}
		}
		if got, ok := commandHelp([]string{"--service", "backup"}, "service", "update"); ok || got != "" {
			t.Fatalf("commandHelp() for action = (%q, %t), want no match", got, ok)
		}
	})

	t.Run("preserves language and locale on subcommand help", func(t *testing.T) {
		t.Setenv("LC_ALL", "fr_CA.UTF-8")
		t.Setenv("LANG", "de_DE.UTF-8")
		for _, args := range [][]string{
			{"--lang", "es", "--service", "--help"},
			{"--lang=es", "--shell", "--help"},
			{"--lang", "es", "--maintenance", "--help"},
			{"--lang", "es", "--update", "--help"},
		} {
			cfg, err := Load(args)
			if err != nil {
				t.Fatalf("Load(%v) error = %v", args, err)
			}
			if cfg.Language != "es" || cfg.LocaleLanguage != "fr_CA.UTF-8" {
				t.Errorf("Load(%v) language/locale = (%q, %q), want (es, fr_CA.UTF-8)", args, cfg.Language, cfg.LocaleLanguage)
			}
		}
	})

	t.Run("normalizes optional boolean flags", func(t *testing.T) {
		for _, test := range []struct {
			args []string
			want []string
		}{
			{args: []string{"--i2p"}, want: []string{"--i2p=true"}},
			{args: []string{"--i2p", "no", "--help"}, want: []string{"--i2p=no", "--help"}},
			{args: []string{"--i2p=false"}, want: []string{"--i2p=false"}},
			{args: []string{"--port", "8080", "--i2p"}, want: []string{"--port", "8080", "--i2p=true"}},
		} {
			if got := normalizeOptionalBoolFlag(test.args, "--i2p"); strings.Join(got, " ") != strings.Join(test.want, " ") {
				t.Errorf("normalizeOptionalBoolFlag(%v) = %v, want %v", test.args, got, test.want)
			}
		}
	})

	t.Run("rejects invalid options", func(t *testing.T) {
		if _, err := Load([]string{"--color", "purple"}); err == nil {
			t.Fatal("Load() accepted an invalid color mode")
		}
		if _, err := Load([]string{"--i2p", "maybe"}); err == nil {
			t.Fatal("Load() accepted an invalid I2P flag value")
		}
		if _, err := Load([]string{"--unknown"}); err == nil {
			t.Fatal("Load() accepted an unknown flag")
		}
	})
}
