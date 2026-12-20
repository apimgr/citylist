package config

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestWebCSPAndReportingConfigurationDefaults(t *testing.T) {
	cfg := DefaultConfig()
	if !cfg.Web.CSP.Enabled || !cfg.Web.CSP.ReportsEnabled || cfg.Web.CSP.ReportsSampleRate != 1 {
		t.Fatalf("CSP defaults are incomplete: %+v", cfg.Web.CSP)
	}
	if cfg.Web.Reports.RateLimitPerMinute != 60 || cfg.Web.Reports.RateLimitPerIPBurst != 10 {
		t.Fatalf("browser report rate-limit defaults are incomplete: %+v", cfg.Web.Reports)
	}
	if !cfg.Web.Headers.NEL.Enabled || cfg.Web.Headers.NEL.MaxAgeSeconds != 2592000 || !cfg.Web.Headers.NEL.IncludeSubdomains || cfg.Web.Headers.NEL.SampleRate != 1 {
		t.Fatalf("NEL defaults are incomplete: %+v", cfg.Web.Headers.NEL)
	}
}

func TestWebCSPConfigurationDecodesAndValidates(t *testing.T) {
	cfg := DefaultConfig()
	data := []byte("web:\n  csp:\n    mode: report-only\n    script_src_extra: https://cdn.example.test\n    script_src_override: https://scripts.example.test\n    reports_sample_rate: 0.25\n  headers:\n    nel:\n      sample_rate: 0.1\n      max_age_seconds: 86400\n")
	if err := yaml.Unmarshal(data, cfg); err != nil {
		t.Fatalf("decode web config: %v", err)
	}
	validateWeb(cfg, "test")
	if cfg.Web.CSP.Mode != "report-only" || cfg.Web.CSP.ScriptSrcExtra != "https://cdn.example.test" ||
		cfg.Web.CSP.ScriptSrcOverride != "https://scripts.example.test" || cfg.Web.CSP.ReportsSampleRate != 0.25 {
		t.Fatalf("CSP configuration was not decoded: %+v", cfg.Web.CSP)
	}
	if cfg.Web.Headers.NEL.SampleRate != 0.1 || cfg.Web.Headers.NEL.MaxAgeSeconds != 86400 {
		t.Fatalf("NEL configuration was not decoded: %+v", cfg.Web.Headers.NEL)
	}
}

func TestWebCSPValidationRejectsDirectiveInjectionAndInvalidMode(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Web.CSP.Mode = "unsafe-mode"
	cfg.Web.CSP.ScriptSrcExtra = "https://safe.example.test; report-uri https://evil.example.test"
	cfg.Web.CSP.ReportsSampleRate = 2
	validateWeb(cfg, "test")
	if cfg.Web.CSP.Mode != "" {
		t.Errorf("invalid CSP mode = %q, want automatic mode", cfg.Web.CSP.Mode)
	}
	if cfg.Web.CSP.ScriptSrcExtra != "" || strings.Contains(cfg.Web.CSP.ScriptSrcExtra, ";") {
		t.Errorf("unsafe CSP source list was retained: %q", cfg.Web.CSP.ScriptSrcExtra)
	}
	if cfg.Web.CSP.ReportsSampleRate != 1 {
		t.Errorf("invalid CSP sample rate = %v, want default 1", cfg.Web.CSP.ReportsSampleRate)
	}
}

func TestCSRFDefaultsAndConfigurationValidation(t *testing.T) {
	cfg := DefaultConfig()
	if !cfg.Server.CSRF.Enabled || cfg.Server.CSRF.Secure != "auto" || len(cfg.Server.CSRF.ExemptPaths) != 0 {
		t.Fatalf("CSRF defaults are incomplete: %+v", cfg.Server.CSRF)
	}
	data := []byte("server:\n  csrf:\n    enabled: false\n    secure: true\n    exempt_paths:\n      - /server/contact/callback/*\n")
	if err := yaml.Unmarshal(data, cfg); err != nil {
		t.Fatalf("decode CSRF config: %v", err)
	}
	if err := validateCSRF(cfg.Server.CSRF); err != nil {
		t.Fatalf("validate valid CSRF config: %v", err)
	}
	if cfg.Server.CSRF.Enabled || cfg.Server.CSRF.Secure != "true" || len(cfg.Server.CSRF.ExemptPaths) != 1 {
		t.Fatalf("CSRF configuration did not decode: %+v", cfg.Server.CSRF)
	}
}

func TestCSRFConfigurationRejectsInvalidSecureModeAndBackendExemptions(t *testing.T) {
	for _, cfg := range []CSRFConfig{
		{Enabled: true, Secure: "sometimes"},
		{Enabled: true, Secure: "auto", ExemptPaths: []string{"/api/v1/*"}},
		{Enabled: true, Secure: "auto", ExemptPaths: []string{"/server/["}},
	} {
		if err := validateCSRF(cfg); err == nil {
			t.Errorf("validateCSRF(%+v) succeeded, want error", cfg)
		}
	}
}
