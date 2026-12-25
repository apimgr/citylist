package server

import (
	"net/http"
	"net/url"
	"log/slog"
	"strings"
	"time"
)

func (s *Server) urlDetectionMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.observeProxyURL(r)
		next.ServeHTTP(w, r)
	})
}

func (s *Server) observeProxyURL(r *http.Request) {
	settings := s.cfg.Server.URLDetection
	if !settings.Learning {
		return
	}
	peer, ok := normalizeAddress(originalPeer(r))
	if !ok || !trustedAddress(peer, s.trustedProxySnapshot()) {
		return
	}
	forwardedHost := false
	for _, header := range []string{"X-Forwarded-Host", "X-Real-Host", "X-Original-Host"} {
		if strings.TrimSpace(firstHeaderValue(r.Header.Values(header))) != "" {
			forwardedHost = true
			break
		}
	}
	if !forwardedHost {
		return
	}
	resolved, err := url.Parse(s.BuildURL(r, "/"))
	if err != nil {
		return
	}
	origin, ok := parseCORSOrigin(resolved.Scheme + "://" + resolved.Host)
	if !ok {
		return
	}
	host := strings.ToLower(resolved.Hostname())
	if host == "" {
		return
	}
	window, err := time.ParseDuration(settings.SampleWindow)
	if err != nil || window < time.Minute || window > 24*time.Hour {
		window = 5 * time.Minute
	}
	threshold := settings.MinSamples
	if threshold < 1 || threshold > 1000 {
		threshold = 3
	}
	now := time.Now()
	s.urlLearnedMu.Lock()
	if s.urlSamples == nil {
		s.urlSamples = make(map[string][]time.Time)
	}
	if s.urlLearnedOrigins == nil {
		s.urlLearnedOrigins = make(map[string]string)
	}
	samples := s.urlSamples[host]
	firstValid := 0
	for firstValid < len(samples) && now.Sub(samples[firstValid]) > window {
		firstValid++
	}
	samples = append(samples[firstValid:], now)
	s.urlSamples[host] = samples
	previous := s.urlLearnedOrigins[host]
	changed := previous != origin
	if settings.LiveReload && len(samples) >= threshold && previous != origin {
		s.urlLearnedOrigins[host] = origin
	}
	if len(s.urlSamples) > 10000 {
		for candidate, seen := range s.urlSamples {
			if len(seen) == 0 || now.Sub(seen[len(seen)-1]) > window {
				delete(s.urlSamples, candidate)
				delete(s.urlLearnedOrigins, candidate)
			}
		}
	}
	s.urlLearnedMu.Unlock()
	if changed && settings.LiveReload && len(samples) >= threshold && settings.LogChanges {
		slog.Info("url_detection.domain_changed", "host", host)
	}
}
