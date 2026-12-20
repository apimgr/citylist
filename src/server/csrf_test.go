package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/apimgr/citylist/src/config"
)

func TestCSRFTokenIsStableWithinRequest(t *testing.T) {
	s := testServer(t)
	r := httptest.NewRequest("GET", "/server/preferences/tokens", nil)
	w := httptest.NewRecorder()

	first := s.csrfToken(w, r)
	second := s.csrfToken(w, r)
	if first == "" || first != second {
		t.Fatal("repeated CSRF token requests produced different values")
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != csrfCookieName || cookies[0].Value != first {
		t.Fatal("CSRF response did not set exactly one cookie matching the form token")
	}
}

func TestCSRFValidationCoversMutatingMethodsAndConfiguredBypasses(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Server.CSRF.ExemptPaths = []string{"/server/contact/callback/*"}
	s := testServerWithConfig(t, cfg)
	handler := s.csrfMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	validToken := s.csrfToken(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		t.Run(method+" requires token", func(t *testing.T) {
			request := httptest.NewRequest(method, "/server/contact", nil)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusForbidden {
				t.Fatalf("missing token status = %d, want 403", response.Code)
			}
		})
		t.Run(method+" accepts matching token", func(t *testing.T) {
			request := httptest.NewRequest(method, "/server/contact", nil)
			request.AddCookie(&http.Cookie{Name: csrfCookieName, Value: validToken})
			request.Header.Set("X-CSRF-Token", validToken)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusNoContent {
				t.Fatalf("valid token status = %d, want 204", response.Code)
			}
		})
	}
	for _, test := range []struct {
		name      string
		path      string
		authority string
	}{
		{name: "bearer", path: "/server/contact", authority: "Bearer client-token"},
		{name: "configured frontend exemption", path: "/server/contact/callback/complete"},
		{name: "API route", path: "/api/v1/server/contact"},
		{name: "well-known resource", path: "/.well-known/security.txt"},
	} {
		t.Run(test.name+" bypasses", func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, test.path, nil)
			if test.authority != "" {
				request.Header.Set("Authorization", test.authority)
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusNoContent {
				t.Fatalf("bypass status = %d, want 204", response.Code)
			}
		})
	}
}

func TestCSRFTokenBindsToOwnerCookieAndCanonicalEncoding(t *testing.T) {
	s := testServer(t)
	request := httptest.NewRequest(http.MethodGet, "/server/preferences", nil)
	request.AddCookie(&http.Cookie{Name: s.ownerCookieName(), Value: "owner-one"})
	response := httptest.NewRecorder()
	token := s.csrfToken(response, request)
	secret := mustProjectSecret(t, s, "csrf_token_secret")
	if !verifyCSRFToken(secret, "owner-one", token) {
		t.Fatal("token did not validate for its owner cookie")
	}
	if verifyCSRFToken(secret, "owner-two", token) || verifyCSRFToken(secret, "", token) {
		t.Fatal("token validated outside its owner-cookie context")
	}
	if validCSRFToken(token+"=") || verifyCSRFToken(secret, "owner-one", token+"=") {
		t.Fatal("token accepted a noncanonical base64url encoding")
	}
}

func TestSecFetchValidationRejectsOnlyCrossSiteFrontendWrites(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Web.Headers.SecFetchValidation = true
	s := testServerWithConfig(t, cfg)
	handler := s.secFetchMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	tests := []struct {
		name      string
		method    string
		path      string
		fetchSite string
		authority string
		want      int
	}{
		{name: "cross-site frontend write", method: http.MethodPost, path: "/server/contact", fetchSite: "cross-site", want: http.StatusForbidden},
		{name: "missing header legacy browser", method: http.MethodPost, path: "/server/contact", want: http.StatusNoContent},
		{name: "API is outside frontend scope", method: http.MethodPost, path: "/api/v1/cities/search", fetchSite: "cross-site", want: http.StatusNoContent},
		{name: "bearer request", method: http.MethodDelete, path: "/server/preferences/tokens", fetchSite: "cross-site", authority: "Bearer test", want: http.StatusNoContent},
		{name: "safe method", method: http.MethodGet, path: "/server/preferences", fetchSite: "cross-site", want: http.StatusNoContent},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(test.method, test.path, nil)
			if test.fetchSite != "" {
				request.Header.Set("Sec-Fetch-Site", test.fetchSite)
			}
			if test.authority != "" {
				request.Header.Set("Authorization", test.authority)
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.want {
				t.Fatalf("status = %d, want %d", response.Code, test.want)
			}
		})
	}
}
