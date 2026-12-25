package config

import (
	"log/slog"
	"os"
	"strings"
)

// seedI2PEnabledFromEnvironment uses I2P_ENABLED only when the base config is
// first created; future starts resolve the saved i2p.enabled setting.
func seedI2PEnabledFromEnvironment(cfg *Config) {
	value, set := os.LookupEnv("I2P_ENABLED")
	if !set || strings.TrimSpace(value) == "" {
		return
	}
	enabled, err := ParseBool(value, false)
	if err != nil {
		slog.Warn("invalid init-only I2P_ENABLED value; using computed default", "setting", "I2P_ENABLED")
		return
	}
	cfg.Server.I2P.Enabled = &enabled
}

// ResolveI2PEnabled applies explicit configuration and the container default.
func ResolveI2PEnabled(cfg *Config, inContainer bool) bool {
	if cfg != nil && cfg.Server.I2P.Enabled != nil {
		return *cfg.Server.I2P.Enabled
	}
	return inContainer
}
