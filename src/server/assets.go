package server

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// AssetStamp changes whenever the application version or source revision changes.
func AssetStamp() string {
	version := strings.TrimSpace(Version)
	if version == "" {
		version = "dev"
	}
	commit := strings.TrimSpace(Commit)
	if commit == "" {
		commit = "unknown"
	}
	if commit != "unknown" && len(commit) > 7 {
		commit = commit[:7]
	}
	return version + "-" + commit
}

func (s *Server) generatedCSSURL(name, inputs string) string {
	hash := sha256.Sum256([]byte(inputs))
	return strings.TrimSuffix(s.baseURL, "/") + "/static/css/" + name + "?v=" + hex.EncodeToString(hash[:])
}

func (s *Server) runtimeCSSURL() string {
	content := runtimeCSSForConfig(s.cfg.Web.UI.Accent, s.cfg.Server.Notifications.WebUI)
	if content == "" {
		return ""
	}
	return s.generatedCSSURL("runtime.css", content)
}

func assetURL(value string) string {
	if !strings.HasPrefix(value, "/") || strings.ContainsAny(value, "?#") {
		return value
	}
	return fmt.Sprintf("%s?v=%s", value, url.QueryEscape(AssetStamp()))
}

func setAssetCacheHeaders(w http.ResponseWriter, r *http.Request) bool {
	stamp := AssetStamp()
	etag := `"` + stamp + `"`
	w.Header().Set("ETag", etag)
	if r.URL.Query().Get("v") == stamp {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return true
	}
	return false
}

func setRevalidatingCacheHeaders(w http.ResponseWriter, r *http.Request) bool {
	etag := `"` + AssetStamp() + `"`
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return true
	}
	return false
}

func setHTMLCacheHeaders(w http.ResponseWriter, r *http.Request, status int, clearExecutionContexts ...bool) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("ETag", `"`+AssetStamp()+`"`)
	if cookie, err := r.Cookie("citylist_build"); err == nil && cookie.Value != AssetStamp() && status < 300 && isTopLevelNavigation(r) {
		value := `"cache", "storage"`
		if len(clearExecutionContexts) > 0 && clearExecutionContexts[0] {
			value += `, "executionContexts"`
		}
		w.Header().Set("Clear-Site-Data", value)
	}
	if r.Method != http.MethodHead {
		http.SetCookie(w, &http.Cookie{
			Name: "citylist_build", Value: AssetStamp(), Path: "/", MaxAge: 31536000,
			Secure: !onI2P(r), SameSite: http.SameSiteLaxMode,
		})
	}
}

func onI2P(r *http.Request) bool {
	return strings.HasSuffix(strings.ToLower(strings.TrimSuffix(hostnameOnly(r.Host), ".")), ".i2p")
}

func isTopLevelNavigation(r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	dest, mode := r.Header.Get("Sec-Fetch-Dest"), r.Header.Get("Sec-Fetch-Mode")
	return (dest == "" && mode == "") || (dest == "document" && mode == "navigate")
}
