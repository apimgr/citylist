package server

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/apimgr/citylist/src/config"
)

func TestRateLimitIdentityUsesValidBearerToken(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Server.Token = "adm_0123456789ABCDEFGHIJKLMNOPQRSTUV"
	s := testServerWithConfig(t, cfg)

	request := httptest.NewRequest("GET", "/api/v1/cities", nil)
	request.RemoteAddr = "192.0.2.10:1234"
	request.Header.Set("Authorization", "Bearer "+cfg.Server.Token)
	if got := s.rateLimitIdentity(request); got != "token:"+cfg.Server.Token {
		t.Fatalf("valid bearer identity = %q", got)
	}

	request.Header.Set("Authorization", "Bearer invalid-rate-token")
	if got := s.rateLimitIdentity(request); got != "192.0.2.10" {
		t.Fatalf("invalid bearer identity = %q, want client IP", got)
	}
	request = request.WithContext(context.WithValue(request.Context(), torCircuitRateIdentityKey{}, "circuit-token"))
	if got := s.rateLimitIdentity(request); got != "tor:circuit-token" {
		t.Fatalf("Tor circuit identity = %q", got)
	}
}

func TestOverlayRateIdentityUsesNetworkWideBuckets(t *testing.T) {
	for _, test := range []struct {
		host string
		want string
	}{
		{host: "example.onion", want: "tor"},
		{host: "destination.b32.i2p", want: "i2p"},
		{host: "example.com", want: ""},
	} {
		if got := overlayRateIdentity(test.host); got != test.want {
			t.Errorf("overlayRateIdentity(%q) = %q, want %q", test.host, got, test.want)
		}
	}
}
