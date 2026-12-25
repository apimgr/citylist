package server

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/apimgr/citylist/src/config"
	"github.com/redis/go-redis/v9"
)

var weightedRateScript = redis.NewScript(`
local window = tonumber(ARGV[1])
local now = tonumber(ARGV[2])
local limit = tonumber(ARGV[3])
local current_start = math.floor(now / window) * window
local start = tonumber(redis.call('HGET', KEYS[1], 'start'))
local count = tonumber(redis.call('HGET', KEYS[1], 'count')) or 0
local previous = tonumber(redis.call('HGET', KEYS[1], 'previous')) or 0
if not start then
  start = current_start
  count = 1
  previous = 0
elseif current_start > start then
  if current_start - start == window then previous = count else previous = 0 end
  start = current_start
  count = 1
else
  count = count + 1
end
local elapsed = now - start
if elapsed < 0 then elapsed = 0 end
if elapsed > window then elapsed = window end
local weighted = count + previous * (window - elapsed) / window
redis.call('HSET', KEYS[1], 'start', start, 'count', count, 'previous', previous)
redis.call('PEXPIRE', KEYS[1], window * 2000)
if weighted <= limit then return 1 else return 0 end
`)

var rateLimitCredentialPattern = regexp.MustCompile(`(?i)(password|passwd|pwd|token|authToken|auth_token)=([^\s&;,]+)`)

func safeRateLimitError(err error) string {
	if err == nil {
		return ""
	}
	message := rateLimitCredentialPattern.ReplaceAllString(err.Error(), "$1=xxxxx")
	if strings.Contains(message, "://") {
		fields := strings.Fields(message)
		for index, field := range fields {
			parsed, parseErr := url.Parse(field)
			if parseErr == nil && parsed.User != nil {
				parsed.User = url.UserPassword(parsed.User.Username(), "xxxxx")
				fields[index] = parsed.String()
			}
		}
		message = strings.Join(fields, " ")
	}
	return message
}

func newRateLimitRedis(cfg config.CacheConfig) *redis.Client {
	kind := strings.ToLower(strings.TrimSpace(cfg.Type))
	if kind == "" || kind == "memory" {
		if strings.TrimSpace(cfg.URL) == "" {
			return nil
		}
	}
	if raw := strings.TrimSpace(cfg.URL); raw != "" {
		if parsed, err := url.Parse(raw); err == nil {
			switch parsed.Scheme {
			case "redis", "rediss":
				kind = "redis"
			case "valkey", "valkeys":
				kind = "valkey"
			case "unix":
				if kind != "redis" && kind != "valkey" {
					kind = "valkey"
				}
			}
		}
	}
	if kind != "redis" && kind != "valkey" {
		return nil
	}
	options, err := cacheRedisOptions(cfg)
	if err != nil {
		slog.Error("rate_limit.cache_configuration_invalid", "backend", kind, "error", err)
		return nil
	}
	return redis.NewClient(options)
}

func cacheRedisOptions(cfg config.CacheConfig) (*redis.Options, error) {
	var options *redis.Options
	if strings.TrimSpace(cfg.URL) != "" {
		raw := strings.TrimSpace(cfg.URL)
		parsed, err := url.Parse(raw)
		if err != nil {
			return nil, errors.New("cache.url is invalid")
		}
		switch parsed.Scheme {
		case "valkey":
			parsed.Scheme = "redis"
		case "valkeys":
			parsed.Scheme = "rediss"
		}
		options, err = redis.ParseURL(parsed.String())
		if err != nil {
			return nil, errors.New("cache.url is invalid")
		}
		if options.TLSConfig != nil {
			options.TLSConfig.InsecureSkipVerify = cfg.TLSSkipVerify
		}
	} else {
		options = &redis.Options{Network: "tcp", Addr: net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)), Username: cfg.Username, Password: cfg.Password, DB: cfg.DB}
		if strings.HasPrefix(cfg.Host, "unix://") {
			options.Network = "unix"
			options.Addr = strings.TrimPrefix(cfg.Host, "unix://")
		}
	}
	if cfg.PoolSize > 0 {
		options.PoolSize = cfg.PoolSize
	}
	if cfg.MinIdle >= 0 {
		options.MinIdleConns = cfg.MinIdle
	}
	if timeout, err := time.ParseDuration(cfg.Timeout); err == nil && timeout > 0 {
		options.ReadTimeout = timeout
		options.WriteTimeout = timeout
		options.DialTimeout = timeout
	}
	if cfg.TLS || cfg.TLSCA != "" {
		serverName := ""
		if options.Network == "tcp" {
			serverName, _, _ = net.SplitHostPort(options.Addr)
		}
		tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: serverName, InsecureSkipVerify: cfg.TLSSkipVerify}
		if cfg.TLSCA != "" {
			ca, err := os.ReadFile(cfg.TLSCA)
			if err != nil {
				return nil, fmt.Errorf("read cache.tls_ca: %w", err)
			}
			pool := x509.NewCertPool()
			if !pool.AppendCertsFromPEM(ca) {
				return nil, errors.New("cache.tls_ca contains no usable certificate")
			}
			tlsConfig.RootCAs = pool
			tlsConfig.InsecureSkipVerify = false
		}
		options.TLSConfig = tlsConfig
	}
	return options, nil
}

func (s *Server) allowRedisWeightedRate(ctx context.Context, key string, now time.Time, window time.Duration, limit int) (bool, error) {
	windowSeconds := int64(window / time.Second)
	if windowSeconds < 1 {
		return false, errors.New("rate-limit window must be at least one second")
	}
	prefix := strings.TrimSpace(s.cfg.Server.Cache.Prefix)
	result, err := weightedRateScript.Run(ctx, s.rateLimitRedis, []string{prefix + "rate:v1:" + key}, windowSeconds, now.UTC().Unix(), limit).Int()
	if err != nil {
		return false, err
	}
	return result == 1, nil
}

func (s *Server) allowLocalWeightedRate(key string, now time.Time, window time.Duration, limit int) (bool, error) {
	windowSeconds := int64(window / time.Second)
	if key == "" || windowSeconds < 1 || limit < 1 {
		return false, errors.New("rate-limit window and limit must be positive")
	}
	currentStart := now.UTC().Unix() / windowSeconds * windowSeconds
	s.rateLimitLocalMu.Lock()
	defer s.rateLimitLocalMu.Unlock()
	if s.rateLimitLocal == nil {
		s.rateLimitLocal = make(map[string]localRateWindow)
	}
	state := s.rateLimitLocal[key]
	if state.start == 0 {
		state = localRateWindow{start: currentStart, count: 1}
	} else if currentStart > state.start {
		if currentStart-state.start == windowSeconds {
			state.previous = state.count
		} else {
			state.previous = 0
		}
		state.start = currentStart
		state.count = 1
	} else {
		state.count++
	}
	s.rateLimitLocal[key] = state
	if len(s.rateLimitLocal) > 10000 {
		for candidate, item := range s.rateLimitLocal {
			if now.Unix()-item.start > 2*windowSeconds {
				delete(s.rateLimitLocal, candidate)
			}
		}
	}
	elapsed := now.UTC().Unix() - state.start
	if elapsed < 0 {
		elapsed = 0
	}
	if elapsed > windowSeconds {
		elapsed = windowSeconds
	}
	weighted := float64(state.count) + float64(state.previous)*(1-float64(elapsed)/float64(windowSeconds))
	return weighted <= float64(limit), nil
}

func (s *Server) closeRateLimitRedis() {
	if s.rateLimitRedis != nil {
		if err := s.rateLimitRedis.Close(); err != nil {
			slog.Warn("rate_limit.cache_close_failed", "error", err)
		}
	}
}
