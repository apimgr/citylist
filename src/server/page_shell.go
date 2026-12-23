package server

import (
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/apimgr/citylist/src/common/i18n"
)

var (
	pageMainPattern    = regexp.MustCompile(`(?is)<main\b([^>]*)>(.*?)</main\s*>`)
	pageClassPattern   = regexp.MustCompile(`\bcontainer-(sm|md|lg)\b`)
	pageScriptPattern  = regexp.MustCompile(`(?is)<script\b[^>]*\bsrc=["'][^"']+["'][^>]*>\s*</script\s*>`)
	pageScriptSrc      = regexp.MustCompile(`(?is)\bsrc=["']([^"']+)["']`)
	pageAttributeClass = regexp.MustCompile(`(?is)\bclass=["']([^"']*)["']`)
)

var sharedPageShell = mustParseEmbeddedTemplate("template/layout/public.tmpl", template.FuncMap{
	"t":            i18n.Translate,
	"asset":        assetURL,
	"operatorHTML": func(string) template.HTML { return "" },
}, "template/partial/public/header.tmpl", "template/partial/public/footer.tmpl")

func (s *Server) applySharedPageShell(r *http.Request, rendered string, data map[string]interface{}) (string, error) {
	mainMatch := pageMainPattern.FindStringSubmatchIndex(rendered)
	if len(mainMatch) < 6 {
		return "", fmt.Errorf("rendered page has no main element")
	}
	mainAttrs := rendered[mainMatch[2]:mainMatch[3]]
	mainContent := rendered[mainMatch[4]:mainMatch[5]]
	mainClass := "container container-md"
	if classMatch := pageAttributeClass.FindStringSubmatch(mainAttrs); len(classMatch) == 2 {
		classes := strings.Fields(classMatch[1])
		width := "container-md"
		hasContainer := false
		hasWidth := false
		for _, className := range classes {
			if className == "container" {
				hasContainer = true
			}
			if match := pageClassPattern.FindStringSubmatch(className); len(match) == 2 {
				width = "container-" + match[1]
				hasWidth = true
			}
		}
		if !hasContainer {
			classes = append(classes, "container")
		}
		if !hasWidth {
			classes = append(classes, width)
		}
		mainClass = strings.Join(classes, " ")
	}
	head := ""
	if start := strings.Index(strings.ToLower(rendered), "<head>"); start >= 0 {
		start += len("<head>")
		if end := strings.Index(strings.ToLower(rendered[start:]), "</head>"); end >= 0 {
			head = rendered[start : start+end]
		}
	}
	var scripts strings.Builder
	for _, script := range pageScriptPattern.FindAllString(rendered[mainMatch[1]:], -1) {
		if match := pageScriptSrc.FindStringSubmatch(script); len(match) == 2 {
			parsed, err := url.Parse(match[1])
			if err == nil && strings.HasSuffix(parsed.Path, "/static/js/app.js") {
				continue
			}
			scripts.WriteString(script)
		}
	}
	lang := i18n.LangFromRequest(r)
	languageName := lang
	for _, language := range i18n.Languages() {
		if language.Code == lang {
			languageName = language.NativeName
			break
		}
	}
	returnTo, _ := data["ReturnTo"].(string)
	if returnTo == "" {
		returnTo = r.URL.RequestURI()
	}
	buildDate, buildDateISO := localizedTimestamp(r, s.buildDate, lang)
	torAddress, i2pAddress := s.publishedOverlayAddresses()
	variantValue := ""
	if s.publicOfflineCacheEligible(r, "public-page.tmpl", nil) {
		variantValue = offlineVariant(r)
	}
	offlineJSON, _ := json.Marshal(map[string]string{
		"lang": lang, "dir": i18n.Direction(lang),
		"title":       i18n.Translate(lang, "offline.title"),
		"heading":     i18n.Translate(lang, "offline.heading"),
		"message":     i18n.Translate(lang, "offline.message"),
		"unavailable": i18n.Translate(lang, "offline.unavailable"),
		"reload":      i18n.Translate(lang, "offline.reload"),
	})
	values := map[string]interface{}{
		"Head": template.HTML(head), "MainClass": mainClass, "MainContent": template.HTML(mainContent), "PageScripts": template.HTML(scripts.String()),
		"Lang": lang, "Dir": i18n.Direction(lang), "Theme": themePreference(r), "BaseURL": strings.TrimSuffix(s.baseURL, "/"),
		"BrandTitle": s.brandTitle(), "LogoURL": s.imageURL("logo", r), "CurrentPath": r.URL.Path, "CSRFToken": data["CSRFToken"],
		"LanguageName": languageName, "Version": s.version, "BuildDate": buildDate, "BuildDateISO": buildDateISO, "TorAddress": torAddress, "I2PAddress": i2pAddress,
		"BuildStamp": AssetStamp(),
		"ReturnTo":   returnTo, "NextTheme": nextTheme(themePreference(r)), "TrackingNoscript": data["TrackingNoscript"],
		"ToastDuration": s.cfg.Server.Notifications.WebUI.Duration, "ToastWarningDuration": s.cfg.Server.Notifications.WebUI.WarningDuration,
		"SiteBanners": data["SiteBanners"], "ConsentBanner": data["ConsentBanner"],
		"IsPreferencesPage": r.URL.Path == "/server/preferences",
		"OfflineStrings":    template.JS(offlineJSON),
		"OfflineVariant":    variantValue,
	}
	var output strings.Builder
	page, err := sharedPageShell.Clone()
	if err != nil {
		return "", err
	}
	page = page.Funcs(template.FuncMap{"operatorHTML": func(pageName string) template.HTML { return s.operatorHTML(r, pageName) }})
	if err := page.Execute(&output, values); err != nil {
		return "", err
	}
	return output.String(), nil
}

func localizedTimestamp(r *http.Request, raw, lang string) (string, string) {
	parsed, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return raw, ""
	}
	return i18n.FormatTime(r, parsed, lang), parsed.UTC().Format(time.RFC3339)
}
