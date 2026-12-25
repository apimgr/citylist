package server

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	pathpkg "path"
	"strings"

	"github.com/apimgr/citylist/src/common/i18n"
	"github.com/apimgr/citylist/src/database"
)

const csrfCookieName = "csrf_token"

type csrfTokenContextKey struct{}

func (s *Server) csrfMiddleware(next http.Handler) http.Handler {
	if !s.cfg.Server.CSRF.Enabled {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isStateChangingMethod(r.Method) && isFrontendRoute(r.URL.Path) && !hasBearerAuthorization(r.Header.Get("Authorization")) &&
			!csrfPathExempt(s.cfg.Server.CSRF.ExemptPaths, r.URL.Path) && !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
			if err := r.ParseForm(); err != nil {
				s.csrfFailure(w, r, "malformed_form")
				return
			}
			cookie, err := r.Cookie(csrfCookieName)
			ownerCookie, _ := r.Cookie(s.ownerCookieName())
			ownerValue := ""
			if ownerCookie != nil {
				ownerValue = ownerCookie.Value
			}
			provided := r.Header.Get("X-CSRF-Token")
			if provided == "" {
				provided = r.FormValue("csrf_token")
			}
			secret, secretErr := s.projectSecret(r.Context(), "csrf_token_secret")
			if err != nil || provided == "" {
				s.csrfFailure(w, r, "missing_token")
				return
			}
			if secretErr != nil || !verifyCSRFToken(secret, ownerValue, cookie.Value) || !verifyCSRFToken(secret, ownerValue, provided) || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(provided)) != 1 {
				s.csrfFailure(w, r, "invalid_token")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) csrfFailure(w http.ResponseWriter, r *http.Request, reason string) {
	slog.Warn("security.csrf_failure", "ip", r.RemoteAddr, "endpoint", r.URL.Path, "reason", reason)
	s.respondError(w, http.StatusForbidden, "CSRF_FAILED", i18n.Translate(i18n.LangFromRequest(r), "errors.forbidden"))
}

func hasBearerAuthorization(value string) bool {
	fields := strings.Fields(value)
	return len(fields) == 2 && strings.EqualFold(fields[0], "Bearer") && fields[1] != ""
}

func csrfPathExempt(patterns []string, requestPath string) bool {
	for _, pattern := range patterns {
		if matched, err := pathpkg.Match(pattern, requestPath); err == nil && matched {
			return true
		}
	}
	return false
}

func (s *Server) secFetchMiddleware(next http.Handler) http.Handler {
	if !s.cfg.Web.Headers.SecFetchValidation {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetchSite := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")))
		_, ownerCookieErr := r.Cookie(s.ownerCookieName())
		hasOwnerCookie := ownerCookieErr == nil
		if isFrontendRoute(r.URL.Path) && isStateChangingMethod(r.Method) && fetchSite == "cross-site" &&
			!hasBearerAuthorization(r.Header.Get("Authorization")) && !csrfPathExempt(s.cfg.Server.CSRF.ExemptPaths, r.URL.Path) {
			s.csrfFailure(w, r, "cross_site_state_change")
			return
		}
		if isFrontendRoute(r.URL.Path) && fetchSite == "cross-site" && r.Header.Get("Sec-Fetch-Dest") == "iframe" && !s.secFetchFrameRefererAllowed(r) {
			s.csrfFailure(w, r, "untrusted_iframe")
			return
		}
		if isFrontendRoute(r.URL.Path) && isStateChangingMethod(r.Method) && r.Header.Get("Sec-Fetch-User") == "?0" &&
			strings.Contains(r.URL.Path, "/server/preferences/token") && (hasBearerAuthorization(r.Header.Get("Authorization")) || hasOwnerCookie) {
			s.csrfFailure(w, r, "non_user_initiated_token_action")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) secFetchFrameRefererAllowed(r *http.Request) bool {
	parsed, err := url.Parse(strings.TrimSpace(r.Header.Get("Referer")))
	if err != nil || parsed.Hostname() == "" {
		return false
	}
	referrerHost := strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
	for _, domain := range configuredDomains() {
		if strings.EqualFold(strings.TrimSuffix(domain, "."), referrerHost) {
			return true
		}
	}
	for _, origin := range s.cfg.Server.CORS.AllowedOrigins {
		if allowed, ok := parseCORSOrigin(origin); ok {
			parsedAllowed, parseErr := url.Parse(allowed)
			if parseErr == nil && strings.EqualFold(strings.TrimSuffix(parsedAllowed.Hostname(), "."), referrerHost) {
				return true
			}
		}
	}
	return false
}

func isStateChangingMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

func (s *Server) csrfToken(w http.ResponseWriter, r *http.Request) string {
	if !s.cfg.Server.CSRF.Enabled {
		return ""
	}
	if isHeadRequest(r) {
		return ""
	}
	if token, ok := r.Context().Value(csrfTokenContextKey{}).(string); ok {
		return token
	}
	secret, err := s.projectSecret(r.Context(), "csrf_token_secret")
	if err != nil {
		return ""
	}
	ownerValue := ""
	if ownerCookie, err := r.Cookie(s.ownerCookieName()); err == nil {
		ownerValue = ownerCookie.Value
	}
	if cookie, err := r.Cookie(csrfCookieName); err == nil && verifyCSRFToken(secret, ownerValue, cookie.Value) {
		return cookie.Value
	}
	return s.rotateCSRFToken(w, r)
}

func (s *Server) rotateCSRFToken(w http.ResponseWriter, r *http.Request) string {
	secret, err := s.projectSecret(r.Context(), "csrf_token_secret")
	if err != nil {
		return ""
	}
	value := make([]byte, 32)
	if _, err := rand.Read(value); err != nil {
		return ""
	}
	tokenBytes := append(value, csrfMAC(secret, ownerCookieValue(s, r), value)...)
	token := base64.RawURLEncoding.EncodeToString(tokenBytes)
	http.SetCookie(w, &http.Cookie{
		Name: csrfCookieName, Value: token, Path: "/", MaxAge: 12 * 60 * 60,
		SameSite: http.SameSiteStrictMode, Secure: s.csrfCookieSecure(r),
	})
	*r = *r.WithContext(context.WithValue(r.Context(), csrfTokenContextKey{}, token))
	return token
}

func (s *Server) csrfCookieSecure(r *http.Request) bool {
	switch strings.ToLower(s.cfg.Server.CSRF.Secure) {
	case "true":
		return true
	case "false":
		return false
	default:
		return s.requestUsesHTTPS(r)
	}
}

func isFrontendRoute(path string) bool {
	if strings.HasPrefix(path, "/api/") || strings.HasPrefix(path, "/graphql") || path == "/mcp" || strings.HasPrefix(path, "/server/tor/") || path == "/.well-known" || strings.HasPrefix(path, "/.well-known/") {
		return false
	}
	return true
}

func validCSRFToken(token string) bool {
	decoded, err := base64.RawURLEncoding.DecodeString(token)
	return err == nil && len(token) == 86 && len(decoded) == 64 && base64.RawURLEncoding.EncodeToString(decoded) == token
}

func verifyCSRFToken(secret []byte, ownerValue, token string) bool {
	decoded, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(token) != 86 || len(decoded) != 64 || base64.RawURLEncoding.EncodeToString(decoded) != token || len(secret) != 32 {
		return false
	}
	return subtle.ConstantTimeCompare(decoded[32:], csrfMAC(secret, ownerValue, decoded[:32])) == 1
}

func ownerCookieValue(s *Server, r *http.Request) string {
	if cookie, err := r.Cookie(s.ownerCookieName()); err == nil {
		return cookie.Value
	}
	return ""
}

func csrfMAC(secret []byte, ownerValue string, nonce []byte) []byte {
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte("csrf-v1\x00"))
	var length [4]byte
	binary.BigEndian.PutUint32(length[:], uint32(len(ownerValue)))
	_, _ = mac.Write(length[:])
	_, _ = mac.Write([]byte(ownerValue))
	binary.BigEndian.PutUint32(length[:], uint32(len(nonce)))
	_, _ = mac.Write(length[:])
	_, _ = mac.Write(nonce)
	return mac.Sum(nil)
}

func (s *Server) projectSecret(ctx context.Context, name string) ([]byte, error) {
	if s.store == nil {
		return nil, errors.New("application database is unavailable")
	}
	var encoded string
	if err := s.store.Read(ctx, func(ctx context.Context, reader database.Reader) error {
		return reader.QueryRowContext(ctx, `SELECT value FROM app_secrets WHERE name = ?`, name).Scan(&encoded)
	}); err != nil {
		return nil, err
	}
	secret, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(secret) != 32 {
		return nil, errors.New("stored project secret is invalid")
	}
	return secret, nil
}
