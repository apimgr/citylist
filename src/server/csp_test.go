package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/apimgr/citylist/src/config"
)

func TestContentSecurityPolicyMatchesDefaultsAndReportRoute(t *testing.T) {
	server := testServer(t)
	request := httptest.NewRequest(http.MethodGet, "https://example.com/healthz", nil)
	response := httptest.NewRecorder()
	server.Router().ServeHTTP(response, request)
	policy := response.Header().Get("Content-Security-Policy")
	for _, required := range []string{
		"default-src 'self'", "script-src 'self'", "style-src 'self' 'unsafe-inline'",
		"img-src 'self' data: blob: https:", "font-src 'self' data: https:",
		"connect-src 'self'", "frame-ancestors 'self'", "form-action 'self'",
		"upgrade-insecure-requests", "report-to default", "report-uri /api/v1/server/reports/csp",
	} {
		if !strings.Contains(policy, required) {
			t.Errorf("CSP missing %q: %s", required, policy)
		}
	}
	if strings.Contains(policy, "report-uri //") {
		t.Errorf("CSP report URI contains a doubled slash: %s", policy)
	}
}

func TestContentSecurityPolicyHonorsModeAndReportSettings(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Web.CSP.Mode = "report-only"
	cfg.Web.CSP.ReportsEnabled = false
	server := testServerWithConfig(t, cfg)
	request := httptest.NewRequest(http.MethodGet, "http://example.com/healthz", nil)
	response := httptest.NewRecorder()
	server.Router().ServeHTTP(response, request)
	if response.Header().Get("Content-Security-Policy-Report-Only") == "" {
		t.Fatal("report-only policy header is missing")
	}
	if response.Header().Get("Content-Security-Policy") != "" {
		t.Fatal("enforcing policy header should be omitted in report-only mode")
	}
	if policy := response.Header().Get("Content-Security-Policy-Report-Only"); strings.Contains(policy, "report-to ") || strings.Contains(policy, "report-uri ") {
		t.Errorf("disabled CSP reports remain in policy: %s", policy)
	}
	if policy := response.Header().Get("Content-Security-Policy-Report-Only"); strings.Contains(policy, "upgrade-insecure-requests") {
		t.Errorf("HTTP response upgrades insecure requests: %s", policy)
	}
}

func TestContentSecurityPolicyDevelopmentDefaultsToReportOnly(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Server.Mode = "development"
	server := testServerWithConfig(t, cfg)
	request := httptest.NewRequest(http.MethodGet, "http://example.com/healthz", nil)
	response := httptest.NewRecorder()
	server.Router().ServeHTTP(response, request)
	if response.Header().Get("Content-Security-Policy-Report-Only") == "" {
		t.Fatal("development mode did not use report-only CSP")
	}
}

func TestContentSecurityPolicyHonorsOverridesAndRejectsDirectiveInjection(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Web.CSP.ScriptSrcExtra = "https://assets.example.test"
	cfg.Web.CSP.ScriptSrcOverride = "'self' https://override.example.test"
	cfg.Web.CSP.FrameAncestorsOverride = "'none'"
	cfg.Web.CSP.StyleSrcExtra = "https://safe.example.test; report-uri https://evil.test"
	server := testServerWithConfig(t, cfg)
	policy := server.contentSecurityPolicy(httptest.NewRequest(http.MethodGet, "http://example.com/", nil))
	if !strings.Contains(policy, "script-src 'self' https://override.example.test") || strings.Contains(policy, "assets.example.test") {
		t.Errorf("script-src override was not applied: %s", policy)
	}
	if !strings.Contains(policy, "frame-ancestors 'none'") {
		t.Errorf("frame-ancestors override was not applied: %s", policy)
	}
	if strings.Contains(policy, "evil.test") || strings.Contains(policy, "https://safe.example.test") {
		t.Errorf("CSP directive injection was not rejected: %s", policy)
	}
}

func TestContentSecurityPolicyOmitsUpgradeOnOverlayHosts(t *testing.T) {
	server := testServer(t)
	policy := server.contentSecurityPolicy(httptest.NewRequest(http.MethodGet, "https://citylist.onion/healthz", nil))
	if strings.Contains(policy, "upgrade-insecure-requests") {
		t.Errorf("overlay CSP must omit upgrade-insecure-requests: %s", policy)
	}
}

func TestContentSecurityPolicyCanBeDisabled(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Web.CSP.Enabled = false
	server := testServerWithConfig(t, cfg)
	request := httptest.NewRequest(http.MethodGet, "http://example.com/healthz", nil)
	response := httptest.NewRecorder()
	server.Router().ServeHTTP(response, request)
	if response.Header().Get("Content-Security-Policy") != "" || response.Header().Get("Content-Security-Policy-Report-Only") != "" {
		t.Fatal("disabled CSP emitted a policy header")
	}
}
