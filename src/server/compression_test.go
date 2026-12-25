package server

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/apimgr/citylist/src/config"
)

func TestChooseCompression(t *testing.T) {
	for _, test := range []struct {
		header string
		want   string
	}{
		{header: "gzip", want: "gzip"},
		{header: "br, gzip;q=0.5", want: "br"},
		{header: "gzip;q=0", want: ""},
		{header: "gzip;q=0.0", want: ""},
		{header: "br", want: "br"},
		{header: "*;q=0.8", want: "br"},
		{header: "br;q=0.2, gzip;q=0.8", want: "gzip"},
	} {
		if got := chooseCompression(test.header); got != test.want {
			t.Errorf("chooseCompression(%q) = %q; want %q", test.header, got, test.want)
		}
	}
}

func TestWantsCompressionType(t *testing.T) {
	if !wantsCompressionType("application/json; charset=utf-8", []string{"application/json"}) {
		t.Fatal("JSON response type was not selected for compression")
	}
	if wantsCompressionType("image/png", []string{"application/json"}) {
		t.Fatal("unconfigured response type was selected for compression")
	}
}

func TestCompressionMiddlewareCompletesGzipResponse(t *testing.T) {
	const expected = "server-rendered page with a complete compressed response"
	instance := &Server{cfg: &config.Config{Server: config.ServerConfig{
		Compression: config.CompressionConfig{Enabled: true, Level: gzip.DefaultCompression, Types: []string{"text/html"}},
	}}}
	handler := instance.compressionMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, expected)
	}))
	server := httptest.NewServer(handler)
	defer server.Close()

	response, err := http.Get(server.URL)
	if err != nil {
		t.Fatalf("get compressed response: %v", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read decompressed response: %v", err)
	}
	if string(body) != expected {
		t.Fatalf("decompressed response = %q, want %q", body, expected)
	}
}
