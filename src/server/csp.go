package server

import (
	"math/rand"
	"net/http"
	"strings"

	"github.com/apimgr/citylist/src/mode"
)

type cspDirective struct {
	name      string
	base      string
	extra     string
	override  string
	automatic []string
}

func appendUniqueCSPSources(sources []string, values ...string) []string {
	for _, value := range values {
		sources = appendUniqueDomain(sources, value)
	}
	return sources
}

func safeCSPSourceList(value string) string {
	if len(value) > 2048 || strings.ContainsAny(value, ";\r\n\x00") {
		return ""
	}
	return strings.Join(strings.Fields(value), " ")
}

func buildCSPDirective(directive cspDirective) string {
	override := safeCSPSourceList(directive.override)
	if override != "" {
		return directive.name + " " + override
	}
	parts := []string{directive.base, safeCSPSourceList(directive.extra)}
	parts = append(parts, directive.automatic...)
	seen := make(map[string]struct{})
	sources := make([]string, 0, len(parts))
	for _, part := range parts {
		for _, source := range strings.Fields(part) {
			if _, exists := seen[source]; exists {
				continue
			}
			seen[source] = struct{}{}
			sources = append(sources, source)
		}
	}
	return directive.name + " " + strings.Join(sources, " ")
}

func (s *Server) applyCSPHeader(w http.ResponseWriter, r *http.Request) {
	csp := s.cfg.Web.CSP
	if !csp.Enabled {
		return
	}
	header := "Content-Security-Policy"
	switch csp.Mode {
	case "report-only":
		header = "Content-Security-Policy-Report-Only"
	case "enforce":
	default:
		if strings.EqualFold(s.cfg.Server.Mode, "development") || strings.EqualFold(s.cfg.Server.Mode, "dev") ||
			mode.Get() == mode.Development || mode.Get() == mode.Debug {
			header = "Content-Security-Policy-Report-Only"
		}
	}
	w.Header().Set(header, s.contentSecurityPolicy(r))
}

func (s *Server) contentSecurityPolicy(r *http.Request) string {
	csp := s.cfg.Web.CSP
	trackingScripts, trackingConnects, trackingImages := s.trackingCSPHosts()
	connectSources := append([]string(nil), trackingConnects...)
	for _, origin := range s.cfg.Server.CORS.AllowedOrigins {
		if parsed, ok := parseCORSOrigin(origin); ok {
			connectSources = appendUniqueDomain(connectSources, parsed)
		}
	}
	domains := make([]string, 0)
	for _, domain := range configuredDomains() {
		if parsed, ok := parseCORSOrigin("https://" + domain); ok {
			connectSources = appendUniqueDomain(connectSources, parsed)
			domains = appendUniqueDomain(domains, parsed)
		}
	}
	learned := s.proxyLearnedOrigin(r)
	if learned != "" {
		connectSources = appendUniqueDomain(connectSources, learned)
		domains = appendUniqueDomain(domains, learned)
	}
	frameSources := []string(nil)
	provider := strings.ToLower(s.cfg.Server.Pages.Contact.Captcha)
	switch provider {
	case "recaptcha":
		trackingScripts = appendUniqueCSPSources(trackingScripts, "https://www.google.com", "https://www.gstatic.com")
		frameSources = appendUniqueDomain(frameSources, "https://www.google.com")
	case "hcaptcha":
		trackingScripts = appendUniqueCSPSources(trackingScripts, "https://js.hcaptcha.com", "https://*.hcaptcha.com")
		frameSources = appendUniqueDomain(frameSources, "https://*.hcaptcha.com")
	}
	frameAncestors := appendUniqueCSPSources(nil, domains...)
	formSources := appendUniqueCSPSources(nil, domains...)
	directives := []cspDirective{
		{name: "default-src", base: "'self'", extra: csp.DefaultSrcExtra, override: csp.DefaultSrcOverride},
		{name: "script-src", base: "'self'", extra: csp.ScriptSrcExtra, override: csp.ScriptSrcOverride, automatic: trackingScripts},
		{name: "style-src", base: "'self' 'unsafe-inline'", extra: csp.StyleSrcExtra, override: csp.StyleSrcOverride},
		{name: "img-src", base: "'self' data: blob: https:", extra: csp.ImgSrcExtra, override: csp.ImgSrcOverride, automatic: trackingImages},
		{name: "font-src", base: "'self' data: https:", extra: csp.FontSrcExtra, override: csp.FontSrcOverride},
		{name: "connect-src", base: "'self'", extra: csp.ConnectSrcExtra, override: csp.ConnectSrcOverride, automatic: connectSources},
		{name: "media-src", base: "'self' blob:", extra: csp.MediaSrcExtra, override: csp.MediaSrcOverride},
		{name: "worker-src", base: "'self' blob:", extra: csp.WorkerSrcExtra, override: csp.WorkerSrcOverride},
		{name: "manifest-src", base: "'self'", extra: csp.ManifestSrcExtra, override: csp.ManifestSrcOverride},
		{name: "frame-src", base: "'self'", extra: csp.FrameSrcExtra, override: csp.FrameSrcOverride, automatic: frameSources},
		{name: "frame-ancestors", base: "'self'", extra: csp.FrameAncestorsExtra, override: csp.FrameAncestorsOverride, automatic: frameAncestors},
		{name: "base-uri", base: "'self'", extra: csp.BaseURIExtra, override: csp.BaseURIOverride},
		{name: "form-action", base: "'self'", extra: csp.FormActionExtra, override: csp.FormActionOverride, automatic: formSources},
		{name: "object-src", base: "'none'", extra: csp.ObjectSrcExtra, override: csp.ObjectSrcOverride},
	}
	policy := make([]string, 0, len(directives)+3)
	for _, directive := range directives {
		policy = append(policy, buildCSPDirective(directive))
	}
	if s.requestUsesHTTPS(r) && !isOverlayHost(r.Host) {
		policy = append(policy, "upgrade-insecure-requests")
	}
	rate := csp.ReportsSampleRate
	if csp.ReportsEnabled && rate > 0 && (rate >= 1 || rand.Float64() < rate) {
		policy = append(policy, "report-to default")
		reportPath := strings.TrimSuffix(s.baseURL, "/") + "/api/" + s.cfg.Server.APIVersion + "/server/reports/csp"
		policy = append(policy, "report-uri "+reportPath)
	}
	return strings.Join(policy, "; ")
}
