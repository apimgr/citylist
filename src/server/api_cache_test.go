package server

import (
	"net/http/httptest"
	"testing"
)

func TestCacheablePublicAPIRequest(t *testing.T) {
	request := httptest.NewRequest("GET", "/api/v1/cities/search?q=Springfield", nil)
	if !cacheablePublicAPIRequest(request) {
		t.Fatal("public city read was not cacheable")
	}
	request.Header.Set("Authorization", "Bearer token")
	if cacheablePublicAPIRequest(request) {
		t.Fatal("authorized request was cacheable")
	}
	request.Header.Del("Authorization")
	request.Header.Set("Cookie", "owner_token=token")
	if cacheablePublicAPIRequest(request) {
		t.Fatal("cookie-bearing request was cacheable")
	}
	request = httptest.NewRequest("GET", "/api/v1/server/health", nil)
	if cacheablePublicAPIRequest(request) {
		t.Fatal("per-request health response was cacheable")
	}
}

func TestAPIResponseCacheKeyIncludesNegotiation(t *testing.T) {
	first := httptest.NewRequest("GET", "/api/v1/cities?country=US&limit=5", nil)
	second := httptest.NewRequest("GET", "/api/v1/cities?limit=5&country=US", nil)
	if apiResponseCacheKey(first) != apiResponseCacheKey(second) {
		t.Fatal("query parameter order changed the cache key")
	}
	second.Header.Set("Accept-Language", "fr")
	if apiResponseCacheKey(first) == apiResponseCacheKey(second) {
		t.Fatal("language negotiation was omitted from the cache key")
	}
}
