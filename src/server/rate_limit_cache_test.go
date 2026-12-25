package server

import (
	"testing"

	"github.com/apimgr/citylist/src/config"
)

func TestCacheRedisOptions(t *testing.T) {
	tests := []struct {
		name string
		cfg  config.CacheConfig
		net  string
		addr string
		db   int
		user string
	}{
		{name: "redis URL", cfg: config.CacheConfig{URL: "redis://user:secret@cache.example:6381/3"}, net: "tcp", addr: "cache.example:6381", db: 3, user: "user"},
		{name: "valkey TLS URL", cfg: config.CacheConfig{URL: "valkeys://:secret@cache.example:6379/0"}, net: "tcp", addr: "cache.example:6379", db: 0},
		{name: "unix socket", cfg: config.CacheConfig{URL: "unix:///run/valkey/valkey.sock?db=4"}, net: "unix", addr: "/run/valkey/valkey.sock", db: 4},
		{name: "separate values", cfg: config.CacheConfig{Type: "valkey", Host: "cache.internal", Port: 6380, Username: "service", DB: 2}, net: "tcp", addr: "cache.internal:6380", db: 2, user: "service"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			options, err := cacheRedisOptions(test.cfg)
			if err != nil {
				t.Fatalf("cacheRedisOptions() error = %v", err)
			}
			if options.Network != test.net || options.Addr != test.addr || options.DB != test.db || options.Username != test.user {
				t.Fatalf("Redis options = (%q, %q, %d, %q), want (%q, %q, %d, %q)", options.Network, options.Addr, options.DB, options.Username, test.net, test.addr, test.db, test.user)
			}
		})
	}
}

func TestMemoryCacheDoesNotCreateRedisClient(t *testing.T) {
	if client := newRateLimitRedis(config.CacheConfig{Type: "memory", Host: "localhost", Port: 6379}); client != nil {
		t.Fatal("memory cache configuration must not create a Redis client")
	}
}
