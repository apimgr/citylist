package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const publicAPIResponseTTL = 30 * time.Second

type apiResponseCacheEntry struct {
	Header http.Header `json:"header"`
	Status int         `json:"status"`
	Body   []byte      `json:"body"`
	Expiry time.Time   `json:"expiry"`
}

type apiResponseCapture struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (w *apiResponseCapture) Header() http.Header { return w.header }
func (w *apiResponseCapture) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}
func (w *apiResponseCapture) Write(body []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.body.Write(body)
}

func (s *Server) apiResponseCacheMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !cacheablePublicAPIRequest(r) {
			next.ServeHTTP(w, r)
			return
		}
		key := apiResponseCacheKey(r)
		if entry, ok := s.readAPIResponseCache(r.Context(), key); ok {
			writeAPIResponse(w, entry, r.Method == http.MethodHead)
			return
		}
		captured := &apiResponseCapture{header: make(http.Header)}
		next.ServeHTTP(captured, r)
		if captured.status == 0 {
			captured.status = http.StatusOK
		}
		if captured.status != http.StatusOK || captured.header.Get("Set-Cookie") != "" || !cacheableResponseHeaders(captured.header) {
			copyAPIResponse(w, captured, r.Method == http.MethodHead)
			return
		}
		captured.header.Set("Cache-Control", "public, max-age=30")
		entry := apiResponseCacheEntry{Header: captured.header.Clone(), Status: captured.status, Body: bytes.Clone(captured.body.Bytes()), Expiry: time.Now().Add(publicAPIResponseTTL)}
		s.writeAPIResponseCache(r.Context(), key, entry)
		writeAPIResponse(w, entry, r.Method == http.MethodHead)
	})
}

func cacheablePublicAPIRequest(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
		return false
	}
	if r.Header.Get("Origin") != "" {
		return false
	}
	segments := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(segments) < 3 || segments[0] != "api" || segments[1] == "" {
		return false
	}
	return segments[2] == "cities" || segments[2] == "zipcodes"
}

func cacheableResponseHeaders(header http.Header) bool {
	cacheControl := strings.ToLower(header.Get("Cache-Control"))
	return !strings.Contains(cacheControl, "no-store") && !strings.Contains(cacheControl, "private")
}

func apiResponseCacheKey(r *http.Request) string {
	query := r.URL.Query()
	canonical := url.Values{}
	for key, values := range query {
		for _, value := range values {
			canonical.Add(key, value)
		}
	}
	material := strings.Join([]string{r.Method, r.Host, r.URL.Path, canonical.Encode(), r.Header.Get("Accept"), r.Header.Get("Accept-Language")}, "\x00")
	digest := sha256.Sum256([]byte(material))
	return "api:v1:" + hex.EncodeToString(digest[:])
}

func (s *Server) readAPIResponseCache(ctx context.Context, key string) (apiResponseCacheEntry, bool) {
	if s.rateLimitRedis != nil {
		prefix := strings.TrimSpace(s.cfg.Server.Cache.Prefix)
		value, err := s.rateLimitRedis.Get(ctx, prefix+key).Bytes()
		if err == nil {
			var entry apiResponseCacheEntry
			if json.Unmarshal(value, &entry) == nil && time.Now().Before(entry.Expiry) {
				return entry, true
			}
		}
	}
	s.apiCacheMu.Lock()
	defer s.apiCacheMu.Unlock()
	entry, ok := s.apiCache[key]
	if !ok || !time.Now().Before(entry.Expiry) {
		delete(s.apiCache, key)
		return apiResponseCacheEntry{}, false
	}
	return entry, true
}

func (s *Server) writeAPIResponseCache(ctx context.Context, key string, entry apiResponseCacheEntry) {
	if s.rateLimitRedis != nil {
		if encoded, err := json.Marshal(entry); err == nil {
			prefix := strings.TrimSpace(s.cfg.Server.Cache.Prefix)
			_ = s.rateLimitRedis.Set(ctx, prefix+key, encoded, publicAPIResponseTTL).Err()
		}
	}
	s.apiCacheMu.Lock()
	if s.apiCache == nil {
		s.apiCache = make(map[string]apiResponseCacheEntry)
	}
	if len(s.apiCache) > 10000 {
		now := time.Now()
		for candidate, cached := range s.apiCache {
			if !now.Before(cached.Expiry) {
				delete(s.apiCache, candidate)
			}
		}
		for len(s.apiCache) >= 10000 {
			var oldestKey string
			var oldestExpiry time.Time
			for candidate, cached := range s.apiCache {
				if oldestKey == "" || cached.Expiry.Before(oldestExpiry) {
					oldestKey, oldestExpiry = candidate, cached.Expiry
				}
			}
			if oldestKey == "" {
				break
			}
			delete(s.apiCache, oldestKey)
		}
	}
	s.apiCache[key] = entry
	s.apiCacheMu.Unlock()
}

func copyAPIResponse(w http.ResponseWriter, captured *apiResponseCapture, head bool) {
	entry := apiResponseCacheEntry{Header: captured.header, Status: captured.status, Body: captured.body.Bytes()}
	writeAPIResponse(w, entry, head)
}

func writeAPIResponse(w http.ResponseWriter, entry apiResponseCacheEntry, head bool) {
	for key, values := range entry.Header {
		for _, value := range values {
			w.Header().Add(key, value)
		}
	}
	w.WriteHeader(entry.Status)
	if !head {
		_, _ = w.Write(entry.Body)
	}
}
