package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/apimgr/citylist/src/config"
)

func TestBrowserReportAcceptsSupportedMediaTypesWithoutEchoingBody(t *testing.T) {
	server := testServer(t)
	tests := []struct {
		name      string
		mediaType string
		body      string
	}{
		{name: "legacy CSP", mediaType: "application/csp-report", body: `{"csp-report":{"document-uri":"https://example.test/private"}}`},
		{name: "Reporting API", mediaType: "application/reports+json", body: `[{"type":"csp-violation","url":"https://example.test/private"}]`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/api/v1/server/reports/default", strings.NewReader(test.body))
			request.Header.Set("Content-Type", test.mediaType)
			response := httptest.NewRecorder()
			server.Router().ServeHTTP(response, request)
			if response.Code != http.StatusNoContent {
				t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusNoContent, response.Body.String())
			}
			if response.Body.Len() != 0 {
				t.Fatalf("response echoed report data: %q", response.Body.String())
			}
		})
	}
}

func TestBrowserReportRejectsUnsupportedMediaTypeAndName(t *testing.T) {
	server := testServer(t)
	tests := []struct {
		path      string
		mediaType string
		want      int
	}{
		{path: "/api/v1/server/reports/default", mediaType: "text/plain", want: http.StatusUnsupportedMediaType},
		{path: "/api/v1/server/reports/unknown", mediaType: "application/reports+json", want: http.StatusNotFound},
	}
	for _, test := range tests {
		request := httptest.NewRequest(http.MethodPost, test.path, strings.NewReader("{}"))
		request.Header.Set("Content-Type", test.mediaType)
		response := httptest.NewRecorder()
		server.Router().ServeHTTP(response, request)
		if response.Code != test.want {
			t.Errorf("POST %s status = %d, want %d", test.path, response.Code, test.want)
		}
	}
}

func TestBrowserReportEnforcesPerIPBurstLimit(t *testing.T) {
	cfg := config.DefaultConfig()
	server := testServerWithConfig(t, cfg)
	for index := 0; index < 11; index++ {
		request := httptest.NewRequest(http.MethodPost, "/api/v1/server/reports/csp", strings.NewReader(`{}`))
		request.RemoteAddr = "192.0.2.10:1234"
		request.Header.Set("Content-Type", "application/csp-report")
		response := httptest.NewRecorder()
		server.Router().ServeHTTP(response, request)
		want := http.StatusNoContent
		if index == 10 {
			want = http.StatusTooManyRequests
		}
		if response.Code != want {
			t.Errorf("request %d status = %d, want %d", index+1, response.Code, want)
		}
	}
}

func TestBrowserReportRateLimitUsesTorCircuitIdentity(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Web.Reports.RateLimitPerMinute = 1
	cfg.Web.Reports.RateLimitPerIPBurst = 1
	server := testServerWithConfig(t, cfg)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/server/reports/csp", nil)
	request.RemoteAddr = "192.0.2.10:1234"
	request = request.WithContext(context.WithValue(request.Context(), torCircuitRateIdentityKey{}, "circuit-a"))

	if allowed, err := server.allowBrowserReport(request); err != nil || !allowed {
		t.Fatalf("first report for circuit = %t, %v; want allowed", allowed, err)
	}
	if allowed, err := server.allowBrowserReport(request); err != nil || allowed {
		t.Fatalf("second report for circuit = %t, %v; want limited", allowed, err)
	}
	otherCircuit := request.WithContext(context.WithValue(request.Context(), torCircuitRateIdentityKey{}, "circuit-b"))
	if allowed, err := server.allowBrowserReport(otherCircuit); err != nil || !allowed {
		t.Fatalf("first report for separate circuit = %t, %v; want allowed", allowed, err)
	}
}

func TestSecurityHeadersAdvertiseReportingEndpointsAndNEL(t *testing.T) {
	server := testServer(t)
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	response := httptest.NewRecorder()
	server.Router().ServeHTTP(response, request)
	if got := response.Header().Get("Reporting-Endpoints"); !strings.Contains(got, `default="http://example.com:8080/api/v1/server/reports/default"`) || !strings.Contains(got, `nel="http://example.com:8080/api/v1/server/reports/nel"`) {
		t.Errorf("Reporting-Endpoints = %q", got)
	}
	if got := response.Header().Get("NEL"); !strings.Contains(got, `"report_to":"nel"`) || !strings.Contains(got, `"failure_fraction":1`) {
		t.Errorf("NEL = %q", got)
	}
	var reportGroups []map[string]interface{}
	if err := json.Unmarshal([]byte(response.Header().Get("Report-To")), &reportGroups); err != nil {
		t.Fatalf("Report-To is not valid JSON: %v", err)
	}
	if len(reportGroups) != 2 {
		t.Fatalf("Report-To contains %d groups, want default and nel", len(reportGroups))
	}
}

func TestSecurityHeadersOmitNELWhenDisabled(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Web.Headers.NEL.Enabled = false
	server := testServerWithConfig(t, cfg)
	request := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	response := httptest.NewRecorder()
	server.Router().ServeHTTP(response, request)
	if response.Header().Get("NEL") != "" {
		t.Errorf("NEL header = %q, want omitted", response.Header().Get("NEL"))
	}
	if got := response.Header().Get("Reporting-Endpoints"); strings.Contains(got, "nel=") {
		t.Errorf("Reporting-Endpoints = %q, should omit disabled NEL group", got)
	}
}

func TestSecurityHeadersRespectHSTSConfiguration(t *testing.T) {
	tests := []struct {
		name string
		cfg  func(*config.Config)
		want string
	}{
		{name: "custom directives", cfg: func(cfg *config.Config) {
			cfg.Web.HSTS.MaxAgeSeconds = 86400
			cfg.Web.HSTS.IncludeSubdomains = false
			cfg.Web.HSTS.Preload = false
		}, want: "max-age=86400"},
		{name: "disabled", cfg: func(cfg *config.Config) {
			cfg.Web.HSTS.Enabled = false
		}, want: ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cfg := config.DefaultConfig()
			test.cfg(cfg)
			server := testServerWithConfig(t, cfg)
			request := httptest.NewRequest(http.MethodGet, "https://example.com/healthz", nil)
			response := httptest.NewRecorder()
			server.Router().ServeHTTP(response, request)
			if got := response.Header().Get("Strict-Transport-Security"); got != test.want {
				t.Errorf("Strict-Transport-Security = %q, want %q", got, test.want)
			}
		})
	}
}

func TestOpenAPIReportOperationDocumentsAcceptedContentAnd204(t *testing.T) {
	paths := openAPIPaths(testServer(t).router, "/api/v1", "en", false)
	path, ok := paths["/api/v1/server/reports/{name}"].(map[string]interface{})
	if !ok {
		t.Fatal("reports route missing from OpenAPI")
	}
	post := path["post"].(map[string]interface{})
	responses := post["responses"].(map[string]interface{})
	if _, ok := responses["204"]; !ok {
		t.Fatal("reports operation missing 204 response")
	}
	if _, ok := responses["200"]; ok {
		t.Fatal("reports operation must not document a response body")
	}
	requestBody := post["requestBody"].(map[string]interface{})
	content := requestBody["content"].(map[string]interface{})
	for _, mediaType := range []string{"application/csp-report", "application/reports+json"} {
		if _, ok := content[mediaType]; !ok {
			t.Errorf("OpenAPI request body missing %s", mediaType)
		}
	}
}
