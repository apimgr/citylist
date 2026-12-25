package server

import (
	"context"
	"net/netip"
	"net/http"

	"github.com/apimgr/citylist/src/common/i18n"
	"github.com/apimgr/citylist/src/config"
)

type allowlistedClientKey struct{}

func parseConfiguredIPEntries(entries []config.AllowlistEntry) []netip.Prefix {
	prefixes := make([]netip.Prefix, 0, len(entries))
	for _, entry := range entries {
		value := entry.CIDR
		if prefix, err := netip.ParsePrefix(value); err == nil {
			prefixes = append(prefixes, prefix.Masked())
			continue
		}
		address, err := netip.ParseAddr(value)
		if err != nil {
			continue
		}
		address = address.Unmap()
		prefixes = append(prefixes, netip.PrefixFrom(address, address.BitLen()))
	}
	return prefixes
}

func containsClientAddress(prefixes []netip.Prefix, address netip.Addr) bool {
	address = address.Unmap()
	for _, prefix := range prefixes {
		if prefix.Contains(address) {
			return true
		}
	}
	return false
}

func (s *Server) configuredIPPolicyMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		address, valid := normalizeAddress(contactClientIP(r))
		if valid && containsClientAddress(s.allowlistPrefixes, address) {
			r = r.WithContext(context.WithValue(r.Context(), allowlistedClientKey{}, true))
			next.ServeHTTP(w, r)
			return
		}
		if valid && containsClientAddress(s.blockedPrefixes, address) {
			s.respondError(w, http.StatusForbidden, "FORBIDDEN", i18n.Translate(i18n.LangFromRequest(r), "errors.forbidden"))
			return
		}
		next.ServeHTTP(w, r)
	})
}
