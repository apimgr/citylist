package server

import (
	"compress/gzip"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/andybalholm/brotli"
)

type compressionResponseWriter struct {
	http.ResponseWriter
	level  int
	types  []string
	encoding string
	writer io.WriteCloser
	status int
}

func (w *compressionResponseWriter) WriteHeader(status int) {
	if w.status != 0 {
		return
	}
	w.status = status
	if status < http.StatusOK || status == http.StatusNoContent || status == http.StatusNotModified || w.Header().Get("Content-Encoding") != "" {
		w.ResponseWriter.WriteHeader(status)
		return
	}
	if !wantsCompressionType(w.Header().Get("Content-Type"), w.types) {
		w.ResponseWriter.WriteHeader(status)
		return
	}
	encoding := w.encoding
	if encoding == "" {
		w.ResponseWriter.WriteHeader(status)
		return
	}
	w.Header().Set("Content-Encoding", encoding)
	w.Header().Del("Content-Length")
	addVary(w.Header(), "Accept-Encoding")
	if encoding == "br" {
		w.writer = brotli.NewWriterLevel(w.ResponseWriter, w.level)
	} else {
		w.writer, _ = gzip.NewWriterLevel(w.ResponseWriter, w.level)
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *compressionResponseWriter) Write(body []byte) (int, error) {
	if w.status == 0 {
		if w.Header().Get("Content-Type") == "" {
			w.Header().Set("Content-Type", http.DetectContentType(body))
		}
		w.WriteHeader(http.StatusOK)
	}
	if w.writer != nil {
		return w.writer.Write(body)
	}
	return w.ResponseWriter.Write(body)
}

func (s *Server) compressionMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		settings := s.cfg.Server.Compression
		encoding := chooseCompression(r.Header.Get("Accept-Encoding"))
		if !settings.Enabled || r.Method == http.MethodHead || r.Header.Get("Range") != "" || encoding == "" {
			next.ServeHTTP(w, r)
			return
		}
		wrapped := &compressionResponseWriter{ResponseWriter: w, level: settings.Level, types: settings.Types}
		wrapped.encoding = encoding
		defer func() {
			if wrapped.writer != nil {
				_ = wrapped.writer.Close()
			}
		}()
		next.ServeHTTP(wrapped, r)
	})
}

func wantsCompressionType(contentType string, allowed []string) bool {
	mediaType := strings.ToLower(strings.TrimSpace(strings.SplitN(contentType, ";", 2)[0]))
	if mediaType == "" {
		return false
	}
	for _, candidate := range allowed {
		if strings.EqualFold(strings.TrimSpace(candidate), mediaType) {
			return true
		}
	}
	return false
}

func chooseCompression(header string) string {
	brQuality := encodingQuality(header, "br")
	gzipQuality := encodingQuality(header, "gzip")
	if brQuality <= 0 && gzipQuality <= 0 {
		return ""
	}
	if brQuality >= gzipQuality && brQuality > 0 {
		return "br"
	}
	return "gzip"
}

func encodingQuality(header, target string) float64 {
	wildcard := -1.0
	for _, item := range strings.Split(header, ",") {
		parts := strings.Split(strings.TrimSpace(item), ";")
		encoding := strings.ToLower(strings.TrimSpace(parts[0]))
		quality := 1.0
		for _, parameter := range parts[1:] {
			parameter = strings.TrimSpace(parameter)
			if strings.HasPrefix(strings.ToLower(parameter), "q=") {
				parsed, err := strconv.ParseFloat(strings.TrimSpace(parameter[2:]), 64)
				if err != nil || parsed < 0 || parsed > 1 {
					quality = 0
				} else {
					quality = parsed
				}
			}
		}
		if encoding == target {
			return quality
		}
		if encoding == "*" {
			wildcard = quality
		}
	}
	if wildcard >= 0 {
		return wildcard
	}
	return 0
}

func addVary(header http.Header, value string) {
	for _, existing := range header.Values("Vary") {
		for _, item := range strings.Split(existing, ",") {
			if strings.EqualFold(strings.TrimSpace(item), value) {
				return
			}
		}
	}
	header.Add("Vary", value)
}
