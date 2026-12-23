package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseDNSKeyFileFormats(t *testing.T) {
	const secret = "MDEyMzQ1Njc4OWFiY2RlZg=="
	tests := []struct {
		name       string
		contents   string
		wantServer string
	}{
		{
			name:     "BIND",
			contents: `key "acme" { algorithm hmac-sha256.; secret "` + secret + `"; };`,
		},
		{
			name: "certbot",
			contents: "dns_rfc2136_server = ns.example.test\n" +
				"dns_rfc2136_name = acme\n" +
				"dns_rfc2136_secret = " + secret + "\n" +
				"dns_rfc2136_algorithm = HMAC-SHA512\n" +
				"dns_rfc2136_port = 5353\n" +
				"dns_rfc2136_sign_query = true\n",
			wantServer: "ns.example.test:5353",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := parseDNSKeyFile([]byte(test.contents))
			if err != nil {
				t.Fatal(err)
			}
			if got.Key != "acme" || got.Secret != secret {
				t.Fatalf("key import = %+v, want key and secret", got)
			}
			wantAlgorithm := "hmac-sha256."
			if test.name == "certbot" {
				wantAlgorithm = "hmac-sha512."
			}
			if got.Algorithm != wantAlgorithm || got.NameServer != test.wantServer {
				t.Fatalf("algorithm/name server = %q/%q, want %q/%q", got.Algorithm, got.NameServer, wantAlgorithm, test.wantServer)
			}
		})
	}
}

func TestReadDNSKeyImportRejectsSymlinkAndKeepsFile(t *testing.T) {
	dir := t.TempDir()
	sslDir := filepath.Join(dir, "ssl")
	if err := os.MkdirAll(sslDir, 0o700); err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(sslDir, "dns.conf")
	contents := []byte("dns_rfc2136_server = ns.example.test\ndns_rfc2136_name = acme\ndns_rfc2136_secret = MDEyMzQ1Njc4OWFiY2RlZg==\ndns_rfc2136_algorithm = HMAC-SHA256\n")
	if err := os.WriteFile(keyFile, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	configFile := filepath.Join(dir, "server.yml")
	if err := os.WriteFile(configFile, []byte("server:\n  ssl:\n    letsencrypt:\n      dns_credentials:\n        DNSUPDATE_TSIG_FILE: dns.conf\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	imported := ReadDNSKeyImport(configFile)
	if imported == nil || imported.NameServer != "ns.example.test:53" {
		t.Fatalf("ReadDNSKeyImport() = %+v, want imported certbot settings", imported)
	}
	gotContents, err := os.ReadFile(keyFile)
	if err != nil || string(gotContents) != string(contents) {
		t.Fatalf("key file changed during import: err=%v", err)
	}
	link := filepath.Join(sslDir, "linked.conf")
	if err := os.Symlink(keyFile, link); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configFile, []byte("server:\n  ssl:\n    letsencrypt:\n      dns_credentials:\n        DNSUPDATE_TSIG_FILE: linked.conf\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ReadDNSKeyImport(configFile); got != nil {
		t.Fatalf("ReadDNSKeyImport() accepted symlink: %+v", got)
	}
}

func TestLoadFileWithDNSKeyImportEncryptsAndRefreshesCredentials(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "server.yml")
	keyPath := filepath.Join(dir, "ssl", "dns.conf")
	if err := os.MkdirAll(filepath.Dir(keyPath), 0o700); err != nil {
		t.Fatal(err)
	}
	config := []byte("server:\n  ssl:\n    letsencrypt:\n      dns_credentials:\n        DNSUPDATE_TSIG_FILE: dns.conf\n")
	if err := os.WriteFile(configPath, config, 0o600); err != nil {
		t.Fatal(err)
	}
	secret := "MDEyMzQ1Njc4OWFiY2RlZg=="
	writeKeyFile := func(value string) {
		t.Helper()
		contents := "dns_rfc2136_server = ns.example.test\ndns_rfc2136_name = acme\ndns_rfc2136_secret = " + value + "\ndns_rfc2136_algorithm = HMAC-SHA256\n"
		if err := os.WriteFile(keyPath, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeKeyFile(secret)
	imported := ReadDNSKeyImport(configPath)
	cfg, err := LoadFileWithDNSKeyImport(configPath, imported)
	if err != nil {
		t.Fatalf("LoadFileWithDNSKeyImport() error: %v", err)
	}
	if cfg.Server.SSL.LetsEncrypt.DNSCredentials["DNSUPDATE_TSIG_SECRET"] != secret {
		t.Fatal("imported DNS secret was not available in runtime configuration")
	}
	stored, err := os.ReadFile(filepath.Join(dir, "secrets.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(stored), secret) || !strings.Contains(string(stored), encryptedSecretPrefix) || strings.Contains(string(stored), "DNSUPDATE_TSIG_FILE") {
		t.Fatal("DNS key import was not encrypted or left the file path in secrets.yml")
	}
	writeKeyFile("c2Vjb25kLXNlY3JldA==")
	imported = ReadDNSKeyImport(configPath)
	cfg, err = LoadFileWithDNSKeyImport(configPath, imported)
	if err != nil {
		t.Fatalf("LoadFileWithDNSKeyImport() after key rotation error: %v", err)
	}
	if cfg.Server.SSL.LetsEncrypt.DNSCredentials["DNSUPDATE_TSIG_SECRET"] != "c2Vjb25kLXNlY3JldA==" {
		t.Fatal("changed key file did not update credentials on the next load")
	}
}

func TestParseDNSKeyFileRejectsCertbotMD5AndMissingAlgorithm(t *testing.T) {
	base := "dns_rfc2136_server = ns.example.test\ndns_rfc2136_name = acme\ndns_rfc2136_secret = MDEyMzQ1Njc4OWFiY2RlZg==\n"
	for _, contents := range []string{base, base + "dns_rfc2136_algorithm = HMAC-MD5\n"} {
		if _, err := parseDNSKeyFile([]byte(contents)); err == nil {
			t.Errorf("parseDNSKeyFile accepted unsupported certbot algorithm in %q", contents)
		}
	}
}
