package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/apimgr/citylist/src/common/i18n"
	"github.com/apimgr/citylist/src/config"
	"github.com/apimgr/citylist/src/database"
)

func TestRefreshCLIBinaryVersionsVerifiesAssetsAndReloadsDirectoryChanges(t *testing.T) {
	directory := t.TempDir()
	linuxName := "citylist-cli-linux-amd64"
	windowsName := "citylist-cli-windows-arm64.exe"
	invalidName := "citylist-cli-darwin-amd64"
	writeCLIReleaseFile(t, directory, "version.txt", "1.2.3\n")
	writeCLIReleaseFile(t, directory, linuxName, "linux cli bytes")
	writeCLIReleaseFile(t, directory, windowsName, "windows cli bytes")
	writeCLIReleaseFile(t, directory, invalidName, "checksum mismatch")
	writeCLIReleaseFile(t, directory, "citylist-cli-gui-linux-amd64", "not a server download")
	writeCLIReleaseChecksums(t, directory, linuxName, windowsName)
	wrongDigest := strings.Repeat("f", sha256.Size*2)
	if wrongDigest == hashCLIBytes("checksum mismatch") {
		wrongDigest = strings.Repeat("e", sha256.Size*2)
	}
	checksums, err := os.OpenFile(filepath.Join(directory, "sha256.txt"), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, writeErr := fmt.Fprintf(checksums, "%s  %s\n", wrongDigest, invalidName)
	closeErr := checksums.Close()
	if writeErr != nil || closeErr != nil {
		t.Fatalf("append invalid CLI checksum: write=%v close=%v", writeErr, closeErr)
	}

	cfg := config.DefaultConfig()
	cfg.CLI.BinaryDownload.Dir = directory
	s := testServerWithConfig(t, cfg)
	versions := s.refreshCLIBinaryVersions()
	if len(versions) != 2 || versions["linux-amd64"].Version != "1.2.3" || versions["windows-arm64"].Version != "1.2.3" {
		t.Fatalf("verified CLI versions = %#v", versions)
	}
	if _, exists := versions["darwin-amd64"]; exists {
		t.Fatal("checksum-mismatched CLI binary was published")
	}

	record, err := os.ReadFile(filepath.Join(directory, linuxName))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, linuxName), []byte("updated cli bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeCLIReleaseFile(t, directory, "version.txt", "2.0.0\n")
	writeCLIReleaseChecksums(t, directory, linuxName, windowsName)
	versions = s.refreshCLIBinaryVersions()
	if got := versions["linux-amd64"].Version; got != "2.0.0" {
		t.Fatalf("refreshed CLI version = %q, want 2.0.0 (previous bytes %q)", got, record)
	}

	if err := os.RemoveAll(directory); err != nil {
		t.Fatal(err)
	}
	if got := s.refreshCLIBinaryVersions(); len(got) != 0 {
		t.Fatalf("missing release directory published versions: %#v", got)
	}
}

func TestCLIBinaryDownloadAuthAuditAndOpenAPI(t *testing.T) {
	directory := t.TempDir()
	filename := "citylist-cli-linux-amd64"
	writeCLIReleaseFile(t, directory, "version.txt", "3.4.5\n")
	writeCLIReleaseFile(t, directory, filename, "verified cli payload")
	writeCLIReleaseChecksums(t, directory, filename)

	cfg := config.DefaultConfig()
	cfg.Server.Token = "adm_0123456789ABCDEFGHIJKLMNOPQRSTUV"
	cfg.CLI.BinaryDownload.Dir = directory
	cfg.CLI.BinaryDownload.RequireAuth = true
	s := testServerWithConfig(t, cfg)
	path := "/api/v1/cli/binaries/" + filename

	unauthorized := httptest.NewRequest(http.MethodGet, path, nil)
	unauthorized.RemoteAddr = "198.51.100.3:43210"
	unauthorized.Header.Set("User-Agent", "citylist-cli/1.0.0")
	unauthorized.Header.Set("Authorization", "Bearer invalid-test-token")
	unauthorized.Header.Set("Accept-Language", "es")
	unauthorizedResponse := httptest.NewRecorder()
	s.Router().ServeHTTP(unauthorizedResponse, unauthorized)
	var unauthorizedBody struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(unauthorizedResponse.Body.Bytes(), &unauthorizedBody); err != nil {
		t.Fatalf("decode unauthorized CLI response: %v", err)
	}
	if unauthorizedResponse.Code != http.StatusUnauthorized || unauthorizedBody.Message != i18n.Translate("es", "errors.unauthorized") || strings.Contains(unauthorizedResponse.Body.String(), "invalid-test-token") {
		t.Fatalf("unauthorized CLI download = %d %q", unauthorizedResponse.Code, unauthorizedResponse.Body.String())
	}
	var rejectedDetails string
	if err := s.store.Read(context.Background(), func(ctx context.Context, reader database.Reader) error {
		return reader.QueryRowContext(ctx, `SELECT details FROM audit_log WHERE action = 'cli.token_rejected'`).Scan(&rejectedDetails)
	}); err != nil {
		t.Fatalf("read CLI auth audit event: %v", err)
	}
	var rejectedAudit map[string]string
	if err := json.Unmarshal([]byte(rejectedDetails), &rejectedAudit); err != nil {
		t.Fatalf("decode CLI rejected-token audit details: %v", err)
	}
	tokenDigest := sha256.Sum256([]byte("invalid-test-token"))
	if rejectedAudit["token_prefix_sha256"] != hex.EncodeToString(tokenDigest[:])[:8] || strings.Contains(rejectedDetails, "invalid-test-token") {
		t.Fatalf("CLI rejected-token audit details = %q", rejectedDetails)
	}

	request := httptest.NewRequest(http.MethodGet, path, nil)
	request.RemoteAddr = "203.0.113.8:54321"
	request.Header.Set("Authorization", "Bearer "+cfg.Server.Token)
	response := httptest.NewRecorder()
	s.Router().ServeHTTP(response, request)
	if response.Code != http.StatusOK || response.Body.String() != "verified cli payload" {
		t.Fatalf("authorized CLI download = %d %q", response.Code, response.Body.String())
	}
	if response.Header().Get("Content-Type") != "application/octet-stream" || !strings.Contains(response.Header().Get("Content-Disposition"), filename) {
		t.Fatalf("CLI download headers = %#v", response.Header())
	}
	var audit struct {
		IP      string
		Details string
	}
	if err := s.store.Read(context.Background(), func(ctx context.Context, reader database.Reader) error {
		return reader.QueryRowContext(ctx, `SELECT actor_ip, details FROM audit_log WHERE action = 'cli.update_started'`).Scan(&audit.IP, &audit.Details)
	}); err != nil {
		t.Fatalf("read CLI download audit event: %v", err)
	}
	if audit.IP != "203.0.113.8" || !strings.Contains(audit.Details, "linux-amd64") || !strings.Contains(audit.Details, "3.4.5") {
		t.Fatalf("CLI download audit event = %+v", audit)
	}

	openAPI := openAPIPaths(s.router, "/api/v1", "en", s.cfg.CLI.BinaryDownload.RequireAuth)
	pathItem, ok := openAPI["/api/v1/cli/binaries/{filename}"].(map[string]interface{})
	if !ok {
		t.Fatalf("CLI download route missing from OpenAPI: %#v", openAPI)
	}
	operation, ok := pathItem["get"].(map[string]interface{})
	if !ok || operation["security"] == nil {
		t.Fatalf("protected CLI download operation = %#v", pathItem["get"])
	}
	responses := operation["responses"].(map[string]interface{})
	responseOK := responses["200"].(map[string]interface{})
	content := responseOK["content"].(map[string]interface{})
	if content["application/octet-stream"] == nil {
		t.Fatalf("CLI download OpenAPI content = %#v", content)
	}
}

func TestCLIBinaryDownloadRejectsSameSizeReplacementWithRestoredModTime(t *testing.T) {
	directory := t.TempDir()
	filename := "citylist-cli-linux-amd64"
	original := "verified cli payload"
	replacement := "tampered cli payload"
	if len(original) != len(replacement) {
		t.Fatal("replacement fixture must preserve the binary size")
	}
	writeCLIReleaseFile(t, directory, "version.txt", "1.0.0\n")
	writeCLIReleaseFile(t, directory, filename, original)
	writeCLIReleaseChecksums(t, directory, filename)
	cfg := config.DefaultConfig()
	cfg.CLI.BinaryDownload.Dir = directory
	s := testServerWithConfig(t, cfg)
	s.refreshCLIBinaryVersions()

	binaryPath := filepath.Join(directory, filename)
	info, err := os.Stat(binaryPath)
	if err != nil {
		t.Fatal(err)
	}
	writeCLIReleaseFile(t, directory, filename, replacement)
	if err := os.Chtimes(binaryPath, info.ModTime(), info.ModTime()); err != nil {
		t.Fatalf("restore original binary modification time: %v", err)
	}

	request := httptest.NewRequest(http.MethodGet, "/api/v1/cli/binaries/"+filename, nil)
	response := httptest.NewRecorder()
	s.Router().ServeHTTP(response, request)
	if response.Code != http.StatusNotFound || strings.Contains(response.Body.String(), replacement) {
		t.Fatalf("changed CLI binary download = %d %q, want a not-found response", response.Code, response.Body.String())
	}
}

func TestCLIBinaryDownloadNotFoundAndDefaultPath(t *testing.T) {
	dataDirectory := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Server.RuntimePaths.Data = dataDirectory
	s := testServerWithConfig(t, cfg)
	if got, want := s.cliBinaryDirectory(), filepath.Join(dataDirectory, "cli"); got != want {
		t.Fatalf("default CLI binary directory = %q, want %q", got, want)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/v1/cli/binaries/citylist-cli-linux-amd64", nil)
	request.Header.Set("Accept-Language", "es")
	response := httptest.NewRecorder()
	s.Router().ServeHTTP(response, request)
	var body struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode missing CLI binary response: %v", err)
	}
	if response.Code != http.StatusNotFound || body.Message != i18n.Translate("es", "errors.not_found") {
		t.Fatalf("missing CLI binary GET = %d, want 404", response.Code)
	}
	if versions := s.refreshCLIBinaryVersions(); len(versions) != 0 {
		t.Fatalf("empty CLI directory published versions: %#v", versions)
	}
}

func writeCLIReleaseFile(t *testing.T, directory, filename, contents string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(directory, filename), []byte(contents), 0o600); err != nil {
		t.Fatalf("write CLI release file %s: %v", filename, err)
	}
}

func writeCLIReleaseChecksums(t *testing.T, directory string, filenames ...string) {
	t.Helper()
	var contents strings.Builder
	for _, filename := range filenames {
		binary, err := os.ReadFile(filepath.Join(directory, filename))
		if err != nil {
			t.Fatalf("read CLI release file %s: %v", filename, err)
		}
		digest := sha256.Sum256(binary)
		_, _ = fmt.Fprintf(&contents, "%s  %s\n", hex.EncodeToString(digest[:]), filename)
	}
	if err := os.WriteFile(filepath.Join(directory, "sha256.txt"), []byte(contents.String()), 0o600); err != nil {
		t.Fatalf("write CLI checksums: %v", err)
	}
}

func hashCLIBytes(contents string) string {
	digest := sha256.Sum256([]byte(contents))
	return hex.EncodeToString(digest[:])
}

func TestCLIAutodiscoverPublishesVerifiedBinaryVersions(t *testing.T) {
	directory := t.TempDir()
	filename := "citylist-cli-linux-amd64"
	writeCLIReleaseFile(t, directory, "version.txt", "1.0.0\n")
	writeCLIReleaseFile(t, directory, filename, "cli release")
	writeCLIReleaseChecksums(t, directory, filename)
	cfg := config.DefaultConfig()
	cfg.CLI.BinaryDownload.Dir = directory
	s := testServerWithConfig(t, cfg)
	response := doRequest(t, s, http.MethodGet, "/api/autodiscover", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("GET /api/autodiscover = %d, want 200", response.Code)
	}
	var discovery autoDiscoverResponse
	if err := json.Unmarshal(response.Body.Bytes(), &discovery); err != nil {
		t.Fatalf("decode autodiscover: %v", err)
	}
	if got := discovery.CLIVersions["linux-amd64"]; got.Version != "1.0.0" || got.SHA256 == "" {
		t.Fatalf("published CLI metadata = %+v", got)
	}
}
