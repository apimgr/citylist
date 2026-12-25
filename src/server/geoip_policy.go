package server

import (
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/apimgr/citylist/src/common/i18n"
	"github.com/oschwald/maxminddb-golang"
)

type geoIPPolicy struct {
	mu       sync.Mutex
	path     string
	reader   *maxminddb.Reader
	modTime  int64
}

type geoIPCountryRecord struct {
	Country struct {
		ISOCode string `maxminddb:"iso_code"`
	} `maxminddb:"country"`
}

func newGeoIPPolicy(dataDir string) *geoIPPolicy {
	if strings.TrimSpace(dataDir) == "" {
		return nil
	}
	return &geoIPPolicy{path: filepath.Join(dataDir, "security", "geoip", "user-country.mmdb")}
}

func (g *geoIPPolicy) country(address netip.Addr) (string, error) {
	if g == nil {
		return "", errors.New("GeoIP data directory is not configured")
	}
	info, err := os.Stat(g.path)
	if err != nil {
		return "", err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.reader == nil || info.ModTime().UnixNano() != g.modTime {
		reader, openErr := maxminddb.Open(g.path)
		if openErr != nil {
			return "", openErr
		}
		if g.reader != nil {
			_ = g.reader.Close()
		}
		g.reader = reader
		g.modTime = info.ModTime().UnixNano()
	}
	var record geoIPCountryRecord
	if err := g.reader.Lookup(net.IP(address.AsSlice()), &record); err != nil {
		return "", err
	}
	return strings.ToUpper(strings.TrimSpace(record.Country.ISOCode)), nil
}

func (g *geoIPPolicy) close() {
	if g == nil {
		return
	}
	g.mu.Lock()
	if g.reader != nil {
		_ = g.reader.Close()
		g.reader = nil
	}
	g.mu.Unlock()
}

func (s *Server) geoIPMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if allowlisted, _ := r.Context().Value(allowlistedClientKey{}).(bool); allowlisted {
			next.ServeHTTP(w, r)
			return
		}
		settings := s.cfg.Server.GeoIP
		if s.isTorHost(r) {
			if strings.EqualFold(settings.TorBehavior, "block") {
				slog.Warn("geoip.request_blocked", "source_ip", contactClientIP(r), "selector", "TOR")
				s.respondError(w, http.StatusForbidden, "FORBIDDEN", i18n.Translate(i18n.LangFromRequest(r), "errors.forbidden"))
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		address, valid := normalizeAddress(contactClientIP(r))
		if !valid || address.IsPrivate() || address.IsLoopback() || address.IsLinkLocalUnicast() {
			next.ServeHTTP(w, r)
			return
		}
		country, err := s.geoIPPolicy.country(address)
		if err != nil {
			s.geoIPLog.Do(func() { slog.Warn("geoip.country_lookup_unavailable", "error", err) })
			next.ServeHTTP(w, r)
			return
		}
		blocked := false
		if country == "" {
			blocked = strings.EqualFold(settings.UnknownBehavior, "block")
		} else if len(settings.AllowCountries) > 0 {
			blocked = !containsCountry(settings.AllowCountries, country)
		} else {
			blocked = containsCountry(settings.DenyCountries, country)
		}
		if blocked {
			selector := country
			if selector == "" {
				selector = "UNKNOWN"
			}
			slog.Warn("geoip.request_blocked", "source_ip", address.String(), "selector", selector)
			s.respondError(w, http.StatusForbidden, "FORBIDDEN", i18n.Translate(i18n.LangFromRequest(r), "errors.forbidden"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) isTorHost(r *http.Request) bool {
	if s == nil || r == nil || s.torManager == nil {
		return false
	}
	configured := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s.torManager.Snapshot().Hostname)), ".")
	requestHost := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(r.Host)), ".")
	return configured != "" && requestHost == configured
}

func containsCountry(countries []string, country string) bool {
	for _, candidate := range countries {
		if strings.EqualFold(strings.TrimSpace(candidate), country) {
			return true
		}
	}
	return false
}
