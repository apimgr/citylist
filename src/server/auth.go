package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"strings"

	"github.com/apimgr/citylist/src/common/i18n"
	"github.com/apimgr/citylist/src/config"
)

func (s *Server) handleAuthCheck(w http.ResponseWriter, r *http.Request) {
	kind, _, valid := s.resolveBearerToken(r, false)
	if !valid {
		s.respondError(w, http.StatusUnauthorized, "UNAUTHORIZED", i18n.Translate(i18n.LangFromRequest(r), "errors.unauthorized"))
		return
	}
	s.respondSuccess(w, map[string]string{"kind": kind}, 1)
}

func (s *Server) resolveBearerToken(r *http.Request, updateUse bool) (kind, ownerID string, ok bool) {
	identity, ok := s.resolveBearerIdentity(r, updateUse)
	if !ok {
		return "", "", false
	}
	if identity.Kind == "operator" {
		return "operator", "", true
	}
	return "owner", identity.ID, true
}

func (s *Server) resolveBearerIdentity(r *http.Request, updateUse bool) (ownerIdentity, bool) {
	parts := strings.Fields(r.Header.Get("Authorization"))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || parts[1] == "" {
		return ownerIdentity{}, false
	}
	providedHash := sha256.Sum256([]byte(parts[1]))
	if config.ValidOperatorToken(s.cfg.Server.Token) {
		wantedHash := sha256.Sum256([]byte(s.cfg.Server.Token))
		if subtle.ConstantTimeCompare(providedHash[:], wantedHash[:]) == 1 {
			return ownerIdentity{Kind: "operator", Scope: "global"}, true
		}
	}
	identity, valid := s.lookupOwnerToken(r.Context(), parts[1], updateUse)
	if !valid {
		return ownerIdentity{}, false
	}
	return identity, true
}
