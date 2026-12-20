package server

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"

	"github.com/apimgr/citylist/src/common/i18n"
	"github.com/apimgr/citylist/src/common/theme"
	"github.com/apimgr/citylist/src/config"
	graphiqltheme "github.com/apimgr/citylist/src/graphql"
	swaggertheme "github.com/apimgr/citylist/src/swagger"
)

func (s *Server) handleCommonCSS(w http.ResponseWriter, r *http.Request) {
	data, err := staticFS.ReadFile("static/css/common.css")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	dark, light := theme.ThemePaletteDark, theme.ThemePaletteLight
	replacer := strings.NewReplacer(
		"__CITYLIST_DARK_BACKGROUND__", dark.Background,
		"__CITYLIST_DARK_FOREGROUND__", dark.Foreground,
		"__CITYLIST_DARK_PRIMARY__", dark.Primary,
		"__CITYLIST_DARK_SECONDARY__", dark.Secondary,
		"__CITYLIST_DARK_ACCENT__", dark.Accent,
		"__CITYLIST_DARK_SUCCESS__", dark.Success,
		"__CITYLIST_DARK_WARNING__", dark.Warning,
		"__CITYLIST_DARK_ERROR__", dark.Error,
		"__CITYLIST_DARK_INFO__", dark.Info,
		"__CITYLIST_DARK_SURFACE__", dark.Surface,
		"__CITYLIST_DARK_SURFACE_ALT__", dark.SurfaceAlt,
		"__CITYLIST_DARK_HOVER__", dark.BackgroundHover,
		"__CITYLIST_DARK_MUTED__", dark.Muted,
		"__CITYLIST_DARK_BORDER__", dark.Border,
		"__CITYLIST_DARK_BORDER_HOVER__", dark.BorderHover,
		"__CITYLIST_DARK_ON_ERROR__", dark.OnError,
		"__CITYLIST_LIGHT_BACKGROUND__", light.Background,
		"__CITYLIST_LIGHT_FOREGROUND__", light.Foreground,
		"__CITYLIST_LIGHT_PRIMARY__", light.Primary,
		"__CITYLIST_LIGHT_SECONDARY__", light.Secondary,
		"__CITYLIST_LIGHT_ACCENT__", light.Accent,
		"__CITYLIST_LIGHT_SUCCESS__", light.Success,
		"__CITYLIST_LIGHT_WARNING__", light.Warning,
		"__CITYLIST_LIGHT_ERROR__", light.Error,
		"__CITYLIST_LIGHT_INFO__", light.Info,
		"__CITYLIST_LIGHT_SURFACE__", light.Surface,
		"__CITYLIST_LIGHT_SURFACE_ALT__", light.SurfaceAlt,
		"__CITYLIST_LIGHT_HOVER__", light.BackgroundHover,
		"__CITYLIST_LIGHT_MUTED__", light.Muted,
		"__CITYLIST_LIGHT_BORDER__", light.Border,
		"__CITYLIST_LIGHT_BORDER_HOVER__", light.BorderHover,
		"__CITYLIST_LIGHT_ON_ERROR__", light.OnError,
	)
	content := []byte(replacer.Replace(string(data)))
	if strings.Contains(string(content), "__CITYLIST_") {
		http.Error(w, i18n.Translate(i18n.LangFromRequest(r), "errors.server_error"), http.StatusInternalServerError)
		return
	}
	serveGeneratedCSS(w, r, content, string(content))
}

func (s *Server) handleRuntimeCSS(w http.ResponseWriter, r *http.Request) {
	ui := s.cfg.Server.Notifications.WebUI
	content := []byte(runtimeCSSForConfig(s.cfg.Web.UI.Accent, ui))
	if len(content) == 0 {
		http.NotFound(w, r)
		return
	}
	serveGeneratedCSS(w, r, content, string(content))
}

func runtimeCSSContent(ui config.WebUINotificationConfig) string {
	var values []string
	if ui.Duration != 3 {
		values = append(values, "--toast-duration: "+strconv.Itoa(ui.Duration)+"s")
	}
	if ui.WarningDuration != 5 {
		values = append(values, "--toast-duration-warning: "+strconv.Itoa(ui.WarningDuration)+"s")
	}
	if len(values) == 0 {
		return ""
	}
	return "@layer tokens { :root { " + strings.Join(values, "; ") + "; } }\n"
}

func runtimeCSSForConfig(accent string, ui config.WebUINotificationConfig) string {
	var content strings.Builder
	if accent != "" {
		if css, err := accentCSS(accent); err == nil {
			content.WriteString(css)
		}
	}
	content.WriteString(runtimeCSSContent(ui))
	return content.String()
}

func (s *Server) handleSwaggerThemeCSS(w http.ResponseWriter, r *http.Request) {
	content := []byte(swaggertheme.ThemeCSS())
	serveGeneratedCSS(w, r, content, string(content))
}

func (s *Server) handleGraphQLThemeCSS(w http.ResponseWriter, r *http.Request) {
	content := []byte(graphiqltheme.ThemeCSS())
	serveGeneratedCSS(w, r, content, string(content))
}

func serveGeneratedCSS(w http.ResponseWriter, r *http.Request, content []byte, inputs string) {
	hash := sha256.Sum256([]byte(inputs))
	stamp := hex.EncodeToString(hash[:])
	etag := `"` + stamp + `"`
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(content)))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("ETag", etag)
	if r.URL.Query().Get("v") == stamp {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(content)
	}
}
