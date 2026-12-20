package server

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/apimgr/citylist/src/common/i18n"
	"github.com/go-chi/chi/v5"
)

const cliBinaryProjectName = "citylist"

type cliBinaryArtifact struct {
	Path     string
	Filename string
	Platform string
	Version  string
	SHA256   string
	Size     int64
	Modified time.Time
}

func (s *Server) cliBinaryDirectory() string {
	directory := strings.TrimSpace(s.cfg.CLI.BinaryDownload.Dir)
	if directory == "" {
		directory = "{data_dir}/cli"
	}
	dataDirectory := strings.TrimSpace(s.dataDir)
	if dataDirectory == "" {
		dataDirectory = strings.TrimSpace(s.cfg.Server.RuntimePaths.Data)
	}
	if dataDirectory == "" && strings.Contains(directory, "{data_dir}") {
		return ""
	}
	directory = strings.ReplaceAll(directory, "{data_dir}", dataDirectory)
	if strings.Contains(directory, "{data_dir}") {
		return ""
	}
	if !filepath.IsAbs(directory) && dataDirectory != "" {
		directory = filepath.Join(dataDirectory, directory)
	}
	return filepath.Clean(directory)
}

func (s *Server) refreshCLIBinaryVersions() map[string]cliBinaryVersion {
	directory := s.cliBinaryDirectory()
	if directory == "" {
		return map[string]cliBinaryVersion{}
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Warn("cli.binary_directory_unavailable", "error", err)
		}
		s.updateCLIBinaryCache("missing:"+directory, nil, nil)
		return map[string]cliBinaryVersion{}
	}
	signatureParts := []string{directory}
	for _, entry := range entries {
		info, infoErr := entry.Info()
		if infoErr != nil {
			signatureParts = append(signatureParts, entry.Name()+":unavailable")
			continue
		}
		signatureParts = append(signatureParts, fmt.Sprintf("%s:%d:%d:%d", entry.Name(), info.Size(), info.ModTime().UnixNano(), info.Mode()))
	}
	versionInfo, versionErr := os.Stat(filepath.Join(directory, "version.txt"))
	hashInfo, hashErr := os.Stat(filepath.Join(directory, "sha256.txt"))
	if versionErr == nil {
		signatureParts = append(signatureParts, fmt.Sprintf("version:%d:%d", versionInfo.Size(), versionInfo.ModTime().UnixNano()))
	} else {
		signatureParts = append(signatureParts, "version:missing")
	}
	if hashErr == nil {
		signatureParts = append(signatureParts, fmt.Sprintf("checksums:%d:%d", hashInfo.Size(), hashInfo.ModTime().UnixNano()))
	} else {
		signatureParts = append(signatureParts, "checksums:missing")
	}
	signature := strings.Join(signatureParts, "\n")
	s.cliBinaryMu.RLock()
	if signature == s.cliBinarySignature {
		versions := cloneCLIBinaryVersions(s.cliBinaryVersions)
		s.cliBinaryMu.RUnlock()
		return versions
	}
	s.cliBinaryMu.RUnlock()

	versionBytes, err := readCLIBinaryMetadata(filepath.Join(directory, "version.txt"), 4096)
	if err != nil {
		s.updateCLIBinaryCache(signature, nil, nil)
		return map[string]cliBinaryVersion{}
	}
	version := strings.TrimSpace(string(versionBytes))
	if newline := strings.IndexByte(version, '\n'); newline >= 0 {
		version = strings.TrimSpace(version[:newline])
	}
	if version == "" {
		s.updateCLIBinaryCache(signature, nil, nil)
		return map[string]cliBinaryVersion{}
	}
	checksumBytes, err := readCLIBinaryMetadata(filepath.Join(directory, "sha256.txt"), 64*1024)
	if err != nil {
		s.updateCLIBinaryCache(signature, nil, nil)
		return map[string]cliBinaryVersion{}
	}
	checksums := parseCLIBinaryChecksums(checksumBytes)
	projectName := strings.TrimSpace(s.cfg.Server.ProjectName)
	if projectName == "" {
		projectName = cliBinaryProjectName
	}
	versions := make(map[string]cliBinaryVersion)
	artifacts := make(map[string]cliBinaryArtifact)
	prefix := projectName + "-cli-"
	for _, entry := range entries {
		filename := entry.Name()
		platform, ok := cliBinaryPlatform(filename, prefix)
		if !ok || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		path := filepath.Join(directory, filename)
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		expected := checksums[filename]
		if expected == "" {
			continue
		}
		actual, err := checksumCLIBinary(path)
		if err != nil {
			slog.Warn("cli.binary_read_failed", "filename", filename, "error", err)
			continue
		}
		if !strings.EqualFold(expected, actual) {
			slog.Warn("cli.binary_checksum_mismatch", "filename", filename)
			continue
		}
		versions[platform] = cliBinaryVersion{Version: version, SHA256: actual}
		artifacts[filename] = cliBinaryArtifact{
			Path: path, Filename: filename, Platform: platform, Version: version,
			SHA256: actual, Size: info.Size(), Modified: info.ModTime(),
		}
	}
	s.updateCLIBinaryCache(signature, versions, artifacts)
	return cloneCLIBinaryVersions(versions)
}

func (s *Server) updateCLIBinaryCache(signature string, versions map[string]cliBinaryVersion, artifacts map[string]cliBinaryArtifact) {
	s.cliBinaryMu.Lock()
	s.cliBinarySignature = signature
	s.cliBinaryVersions = cloneCLIBinaryVersions(versions)
	s.cliBinaryArtifacts = make(map[string]cliBinaryArtifact, len(artifacts))
	for name, artifact := range artifacts {
		s.cliBinaryArtifacts[name] = artifact
	}
	s.cliBinaryMu.Unlock()
}

func cloneCLIBinaryVersions(versions map[string]cliBinaryVersion) map[string]cliBinaryVersion {
	cloned := make(map[string]cliBinaryVersion, len(versions))
	for platform, version := range versions {
		cloned[platform] = version
	}
	return cloned
}

func readCLIBinaryMetadata(path string, limit int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", filepath.Base(path))
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	contents, err := io.ReadAll(io.LimitReader(file, limit+1))
	closeErr := file.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, fmt.Errorf("close CLI binary metadata %s: %w", filepath.Base(path), closeErr)
	}
	if int64(len(contents)) > limit {
		return nil, fmt.Errorf("%s exceeds its %d-byte limit", filepath.Base(path), limit)
	}
	return contents, nil
}

func parseCLIBinaryChecksums(contents []byte) map[string]string {
	checksums := make(map[string]string)
	for _, line := range strings.Split(string(contents), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || len(fields[0]) != sha256.Size*2 {
			continue
		}
		if _, err := hex.DecodeString(fields[0]); err != nil {
			continue
		}
		filename := strings.TrimLeft(fields[len(fields)-1], "*")
		if filename != filepath.Base(filename) || filename == "." || filename == ".." {
			continue
		}
		checksums[filename] = strings.ToLower(fields[0])
	}
	return checksums
}

func cliBinaryPlatform(filename, prefix string) (string, bool) {
	if !strings.HasPrefix(filename, prefix) {
		return "", false
	}
	platform := strings.TrimPrefix(filename, prefix)
	if strings.HasSuffix(platform, ".exe") {
		platform = strings.TrimSuffix(platform, ".exe")
		if !strings.HasPrefix(platform, "windows-") {
			return "", false
		}
	} else if strings.HasPrefix(platform, "windows-") {
		return "", false
	}
	allowed := map[string]struct{}{
		"linux-amd64": {}, "linux-arm64": {}, "darwin-amd64": {}, "darwin-arm64": {},
		"windows-amd64": {}, "windows-arm64": {}, "freebsd-amd64": {}, "freebsd-arm64": {},
	}
	if _, exists := allowed[platform]; !exists {
		return "", false
	}
	return platform, true
}

func checksumCLIBinary(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	checksum, readErr := checksumCLIBinaryReader(file)
	closeErr := file.Close()
	if readErr != nil {
		return "", readErr
	}
	if closeErr != nil {
		return "", fmt.Errorf("close CLI binary %s: %w", filepath.Base(path), closeErr)
	}
	return checksum, nil
}

func checksumCLIBinaryReader(reader io.Reader) (string, error) {
	hash := sha256.New()
	if _, err := io.Copy(hash, reader); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func (s *Server) handleCLIBinaryDownload(w http.ResponseWriter, r *http.Request) {
	if s.cfg.CLI.BinaryDownload.RequireAuth {
		if _, _, valid := s.resolveBearerToken(r, false); !valid {
			if s.isCLIUserAgent(r) {
				s.auditCLIBinaryRequest(r, "cli.token_rejected", map[string]string{"token_prefix_sha256": bearerTokenPrefixSHA256(r.Header.Get("Authorization"))}, false)
			}
			s.respondError(w, http.StatusUnauthorized, "UNAUTHORIZED", i18n.Translate(i18n.LangFromRequest(r), "errors.unauthorized"))
			return
		}
	}
	filename := chi.URLParam(r, "filename")
	if filename != filepath.Base(filename) || filename == "." || filename == ".." {
		s.respondError(w, http.StatusNotFound, "NOT_FOUND", i18n.Translate(i18n.LangFromRequest(r), "errors.not_found"))
		return
	}
	s.refreshCLIBinaryVersions()
	s.cliBinaryMu.RLock()
	artifact, exists := s.cliBinaryArtifacts[filename]
	s.cliBinaryMu.RUnlock()
	if !exists {
		s.respondError(w, http.StatusNotFound, "NOT_FOUND", i18n.Translate(i18n.LangFromRequest(r), "errors.not_found"))
		return
	}
	file, err := os.Open(artifact.Path)
	if err != nil {
		s.respondError(w, http.StatusNotFound, "NOT_FOUND", i18n.Translate(i18n.LangFromRequest(r), "errors.not_found"))
		return
	}
	defer func() {
		if err := file.Close(); err != nil {
			slog.Warn("cli.binary_close_failed", "filename", artifact.Filename, "error", err)
		}
	}()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != artifact.Size || !info.ModTime().Equal(artifact.Modified) {
		s.cliBinaryMu.Lock()
		s.cliBinarySignature = ""
		s.cliBinaryMu.Unlock()
		s.refreshCLIBinaryVersions()
		s.respondError(w, http.StatusNotFound, "NOT_FOUND", i18n.Translate(i18n.LangFromRequest(r), "errors.not_found"))
		return
	}
	checksum, err := checksumCLIBinaryReader(file)
	if err != nil || checksum != artifact.SHA256 {
		s.cliBinaryMu.Lock()
		s.cliBinarySignature = ""
		s.cliBinaryMu.Unlock()
		s.respondError(w, http.StatusNotFound, "NOT_FOUND", i18n.Translate(i18n.LangFromRequest(r), "errors.not_found"))
		return
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		s.respondError(w, http.StatusNotFound, "NOT_FOUND", i18n.Translate(i18n.LangFromRequest(r), "errors.not_found"))
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+artifact.Filename+`"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	s.auditCLIBinaryRequest(r, "cli.update_started", map[string]string{
		"os_arch": artifact.Platform, "version": artifact.Version,
	}, true)
	http.ServeContent(w, r, artifact.Filename, info.ModTime(), file)
}

func bearerTokenPrefixSHA256(value string) string {
	parts := strings.Fields(value)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return ""
	}
	digest := sha256.Sum256([]byte(parts[1]))
	return hex.EncodeToString(digest[:])[:8]
}

func (s *Server) auditCLIBinaryRequest(r *http.Request, action string, values map[string]string, success bool) {
	if s.store == nil {
		return
	}
	details, _ := json.Marshal(values)
	level := "info"
	if !success {
		level = "warning"
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	err := s.store.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO audit_log (level, category, action, actor_ip, target_type, target_id, details, success) VALUES (?, 'cli', ?, ?, 'cli_binary', '', ?, ?)`, level, action, ownerTokenClientIP(r), string(details), success)
		return err
	})
	if err != nil {
		slog.Warn("cli.audit_write_failed", "action", action, "error", err)
	}
}

func (s *Server) isCLIUserAgent(r *http.Request) bool {
	projectName := strings.TrimSpace(s.cfg.Server.ProjectName)
	if projectName == "" {
		projectName = cliBinaryProjectName
	}
	return strings.HasPrefix(strings.ToLower(r.UserAgent()), strings.ToLower(projectName+"-cli/"))
}
