package server

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/apimgr/citylist/src/common/i18n"
	"github.com/apimgr/citylist/src/server/metrics"
	"github.com/go-chi/chi/v5"
)

const maxBrowserReportSize = 10 << 20

func configuredHeaderValue(value string, allowed []string, fallback string) string {
	value = strings.TrimSpace(strings.ToLower(value))
	for _, candidate := range allowed {
		if value == candidate {
			return value
		}
	}
	return fallback
}

func (s *Server) applyReportingHeaders(w http.ResponseWriter, r *http.Request) {
	defaultURL := s.BuildURL(r, "/api/"+s.cfg.Server.APIVersion+"/server/reports/default")
	nelURL := s.BuildURL(r, "/api/"+s.cfg.Server.APIVersion+"/server/reports/nel")
	endpoints := fmt.Sprintf("default=%q", defaultURL)
	groups := []struct {
		Group     string `json:"group"`
		MaxAge    int    `json:"max_age"`
		Endpoints []struct {
			URL string `json:"url"`
		} `json:"endpoints"`
	}{{Group: "default", MaxAge: 10886400, Endpoints: []struct {
		URL string `json:"url"`
	}{{URL: defaultURL}}}}
	nel := s.cfg.Web.Headers.NEL
	if nel.Enabled {
		endpoints += fmt.Sprintf(", nel=%q", nelURL)
		groups = append(groups, struct {
			Group     string `json:"group"`
			MaxAge    int    `json:"max_age"`
			Endpoints []struct {
				URL string `json:"url"`
			} `json:"endpoints"`
		}{Group: "nel", MaxAge: 10886400, Endpoints: []struct {
			URL string `json:"url"`
		}{{URL: nelURL}}})
	}
	if reportTo, err := json.Marshal(groups); err == nil {
		w.Header().Set("Report-To", string(reportTo))
	}
	w.Header().Set("Reporting-Endpoints", endpoints)
	if !nel.Enabled {
		return
	}
	maxAge := nel.MaxAgeSeconds
	if maxAge <= 0 {
		maxAge = 2592000
	}
	sampleRate := nel.SampleRate
	if sampleRate < 0 || sampleRate > 1 {
		sampleRate = 1
	}
	includeSubdomains := "false"
	if nel.IncludeSubdomains {
		includeSubdomains = "true"
	}
	w.Header().Set("NEL", fmt.Sprintf(`{"report_to":"nel","max_age":%d,"include_subdomains":%s,"failure_fraction":%g}`, maxAge, includeSubdomains, sampleRate))
}

func (s *Server) handleBrowserReport(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	if name != "csp" && name != "nel" && name != "default" {
		s.respondError(w, http.StatusNotFound, "NOT_FOUND", i18n.Translate(i18n.LangFromRequest(r), "errors.not_found"))
		return
	}
	allowed, rateErr := s.allowBrowserReport(r)
	if rateErr != nil {
		slog.Error("rate_limit.persistence_failed", "class", "reports", "error", safeRateLimitError(rateErr))
		s.respondError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", i18n.Translate(i18n.LangFromRequest(r), "errors.server_error"))
		return
	}
	if !allowed {
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusTooManyRequests)
		metrics.RateLimitBlocked.WithLabelValues("reports").Inc()
		limit := s.cfg.Web.Reports.RateLimitPerMinute
		if limit <= 0 {
			limit = 60
		}
		s.auditRateLimit(r.Context(), r, "reports", limit)
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/csp-report" && mediaType != "application/reports+json" {
		s.respondError(w, http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE", i18n.Translate(i18n.LangFromRequest(r), "errors.bad_request"))
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBrowserReportSize))
	if err != nil {
		body = nil
	}
	if name == "csp" {
		slog.Info("security.csp_violation", "route", r.URL.Path, "media_type", mediaType, "report_count", browserReportCount(body), "client_identity", s.rateLimitActor(r))
	} else {
		slog.Info("security.browser_report", "route", r.URL.Path, "media_type", mediaType, "report_count", browserReportCount(body), "client_identity", s.rateLimitActor(r))
	}
	w.WriteHeader(http.StatusNoContent)
}

func browserReportCount(body []byte) int {
	var value any
	if json.Unmarshal(body, &value) != nil {
		return 0
	}
	switch reports := value.(type) {
	case []any:
		return len(reports)
	case map[string]any:
		if nested, ok := reports["reports"].([]any); ok {
			return len(nested)
		}
		return 1
	default:
		return 0
	}
}

func (s *Server) allowBrowserReport(r *http.Request) (bool, error) {
	now := time.Now()
	identity := s.rateLimitActor(r)
	minuteLimit := s.cfg.Web.Reports.RateLimitPerMinute
	if minuteLimit <= 0 {
		minuteLimit = 60
	}
	burstLimit := s.cfg.Web.Reports.RateLimitPerIPBurst
	if burstLimit <= 0 {
		burstLimit = 10
	}
	minute, minuteErr := s.allowWeightedRequest(r.Context(), identity, "reports_minute", time.Minute, minuteLimit, now)
	burst, burstErr := s.allowWeightedRequest(r.Context(), identity, "reports_burst", 10*time.Second, burstLimit, now)
	if minuteErr != nil {
		return false, minuteErr
	}
	if burstErr != nil {
		return false, burstErr
	}
	if minute && burst {
		metrics.RateLimitRequests.WithLabelValues("reports", "allowed").Inc()
	}
	return minute && burst, nil
}

func openAPIReportOperation(operation map[string]interface{}) {
	responses := operation["responses"].(map[string]interface{})
	delete(responses, "200")
	responses["204"] = map[string]string{"description": "Report accepted; no content returned"}
	operation["requestBody"] = map[string]interface{}{
		"required": true,
		"content": map[string]interface{}{
			"application/csp-report":   map[string]interface{}{"schema": map[string]string{"type": "object"}},
			"application/reports+json": map[string]interface{}{"schema": map[string]interface{}{"type": "array", "items": map[string]string{"type": "object"}}},
		},
	}
}
