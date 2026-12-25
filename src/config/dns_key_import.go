package config

import (
	"encoding/base64"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const dnsUpdateTSIGFileKey = "DNSUPDATE_TSIG_FILE"

var bindTSIGKeyPattern = regexp.MustCompile(`(?s)^\s*key\s+"([^"]+)"\s*\{\s*algorithm\s+([A-Za-z0-9._-]+)\s*;\s*secret\s+"([^"]+)"\s*;\s*\}\s*;?\s*$`)

// DNSKeyImport contains parsed values from one operator-owned RFC 2136 key file.
type DNSKeyImport struct {
	Key         string
	Secret      string
	Algorithm   string
	NameServer  string
	ChangedKeys []string
}

// ReadDNSKeyImport reads only the key-file path from server.yml and server.d,
// then parses that file without modifying it.
func ReadDNSKeyImport(configPath string) *DNSKeyImport {
	path, err := readDNSKeyFilePath(configPath)
	if err != nil || path == "" {
		return nil
	}
	if !filepath.IsAbs(path) {
		base := filepath.Join(filepath.Dir(configPath), "ssl")
		path = filepath.Clean(filepath.Join(base, path))
		relative, err := filepath.Rel(base, path)
		if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			logDNSKeyFileError(path, "invalid")
			return nil
		}
	}
	info, err := os.Lstat(path)
	if err != nil {
		logDNSKeyFileError(path, "unreadable")
		return nil
	}
	if !info.Mode().IsRegular() {
		logDNSKeyFileError(path, "invalid")
		return nil
	}
	file, err := os.Open(path)
	if err != nil {
		logDNSKeyFileError(path, "unreadable")
		return nil
	}
	defer func() { _ = file.Close() }()
	openedInfo, err := file.Stat()
	if err != nil || !openedInfo.Mode().IsRegular() || !os.SameFile(info, openedInfo) {
		logDNSKeyFileError(path, "invalid")
		return nil
	}
	if info.Mode().Perm()&0o044 != 0 {
		log.Printf("WARN ssl.letsencrypt.dns_credentials.%s file %q is readable by group or others", dnsUpdateTSIGFileKey, path)
	}
	contents, err := io.ReadAll(io.LimitReader(file, 64*1024+1))
	if err != nil {
		logDNSKeyFileError(path, "unreadable")
		return nil
	}
	if len(contents) > 64*1024 {
		logDNSKeyFileError(path, "invalid")
		return nil
	}
	imported, err := parseDNSKeyFile(contents)
	if err != nil {
		logDNSKeyFileError(path, "invalid")
		return nil
	}
	return imported
}

func logDNSKeyFileError(path, reason string) {
	log.Printf("ERROR ssl.letsencrypt.dns_credentials.%s file %q reason=%s", dnsUpdateTSIGFileKey, path, reason)
}

func readDNSKeyFilePath(configPath string) (string, error) {
	path := ""
	base, err := os.ReadFile(configPath)
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	if err == nil {
		var found bool
		path, found, err = dnsKeyPathFromYAML(base)
		if err != nil {
			return "", err
		}
		if !found {
			path = ""
		}
	}
	dropinDir := resolveServerDropinDir(filepath.Dir(configPath))
	if resolved, err := filepath.EvalSymlinks(dropinDir); err == nil {
		dropinDir = resolved
	}
	entries, err := os.ReadDir(dropinDir)
	if err != nil {
		if os.IsNotExist(err) {
			return strings.TrimSpace(path), nil
		}
		return "", err
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || (!strings.HasSuffix(name, ".yml") && !strings.HasSuffix(name, ".yaml")) {
			continue
		}
		candidate := filepath.Join(dropinDir, name)
		resolved, err := filepath.EvalSymlinks(candidate)
		if err != nil {
			continue
		}
		relative, err := filepath.Rel(dropinDir, resolved)
		if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			continue
		}
		info, err := os.Stat(resolved)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		data, err := os.ReadFile(resolved)
		if err != nil {
			continue
		}
		dropinPath, found, err := dnsKeyPathFromYAML(data)
		if err != nil {
			continue
		}
		if found {
			path = dropinPath
		}
	}
	return strings.TrimSpace(path), nil
}

func dnsKeyPathFromYAML(data []byte) (string, bool, error) {
	var document yaml.Node
	if err := yaml.Unmarshal(data, &document); err != nil {
		return "", false, err
	}
	if len(document.Content) == 0 {
		return "", false, nil
	}
	root := document.Content[0]
	ssl := yamlMapValue(root, "ssl")
	if ssl == nil {
		server := yamlMapValue(root, "server")
		ssl = yamlMapValue(server, "ssl")
	}
	letsEncrypt := yamlMapValue(ssl, "letsencrypt")
	credentials := yamlMapValue(letsEncrypt, "dns_credentials")
	keyFile := yamlMapValue(credentials, dnsUpdateTSIGFileKey)
	if keyFile == nil {
		return "", false, nil
	}
	if keyFile.Tag == "!!null" {
		return "", true, nil
	}
	if keyFile.Kind != yaml.ScalarNode || keyFile.Tag != "!!str" {
		return "", true, nil
	}
	return strings.TrimSpace(keyFile.Value), true, nil
}

func yamlMapValue(node *yaml.Node, key string) *yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for index := 0; index+1 < len(node.Content); index += 2 {
		if node.Content[index].Value == key {
			return node.Content[index+1]
		}
	}
	return nil
}

func parseDNSKeyFile(contents []byte) (*DNSKeyImport, error) {
	if match := bindTSIGKeyPattern.FindSubmatch(contents); len(match) == 4 {
		algorithm, err := normalizeDNSAlgorithm(string(match[2]))
		if err != nil {
			return nil, err
		}
		if _, err := base64.StdEncoding.DecodeString(string(match[3])); err != nil {
			return nil, fmt.Errorf("invalid key secret")
		}
		return &DNSKeyImport{Key: string(match[1]), Secret: string(match[3]), Algorithm: algorithm}, nil
	}

	values := map[string]string{}
	for _, rawLine := range strings.Split(string(contents), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, found := strings.Cut(line, "=")
		if !found {
			return nil, fmt.Errorf("unknown key file format")
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if strings.HasPrefix(key, "dns_rfc2136_") {
			if _, exists := values[key]; exists {
				return nil, fmt.Errorf("duplicate credential field")
			}
			values[key] = strings.Trim(value, "\"'")
		}
	}
	if len(values) == 0 {
		return nil, fmt.Errorf("unknown key file format")
	}
	server := values["dns_rfc2136_server"]
	key := values["dns_rfc2136_name"]
	secret := values["dns_rfc2136_secret"]
	if server == "" || key == "" || secret == "" {
		return nil, fmt.Errorf("required credential missing")
	}
	algorithmName := values["dns_rfc2136_algorithm"]
	if algorithmName == "" || strings.EqualFold(algorithmName, "HMAC-MD5") {
		return nil, fmt.Errorf("unsupported key algorithm")
	}
	algorithm, err := normalizeDNSAlgorithm(algorithmName)
	if err != nil {
		return nil, err
	}
	if _, err := base64.StdEncoding.DecodeString(secret); err != nil {
		return nil, fmt.Errorf("invalid key secret")
	}
	port := values["dns_rfc2136_port"]
	if port == "" {
		port = "53"
	}
	nameServer, err := dnsNameServer(server, port)
	if err != nil {
		return nil, err
	}
	return &DNSKeyImport{Key: key, Secret: secret, Algorithm: algorithm, NameServer: nameServer}, nil
}

func normalizeDNSAlgorithm(value string) (string, error) {
	algorithm := strings.ToLower(strings.TrimSpace(value))
	if !strings.HasSuffix(algorithm, ".") {
		algorithm += "."
	}
	switch algorithm {
	case "hmac-sha256.", "hmac-sha384.", "hmac-sha512.", "hmac-sha224.", "hmac-sha1.":
		return algorithm, nil
	default:
		return "", fmt.Errorf("unsupported key algorithm")
	}
}

func dnsNameServer(server, port string) (string, error) {
	portNumber, err := strconv.Atoi(port)
	if err != nil || portNumber < 1 || portNumber > 65535 {
		return "", fmt.Errorf("invalid nameserver port")
	}
	if host, existingPort, err := net.SplitHostPort(server); err == nil {
		if host == "" || existingPort == "" {
			return "", fmt.Errorf("invalid nameserver")
		}
		portNumber, err := strconv.Atoi(existingPort)
		if err != nil || portNumber < 1 || portNumber > 65535 {
			return "", fmt.Errorf("invalid nameserver port")
		}
		return net.JoinHostPort(host, existingPort), nil
	}
	if strings.HasPrefix(server, "[") && strings.HasSuffix(server, "]") {
		server = strings.TrimSuffix(strings.TrimPrefix(server, "["), "]")
	}
	if strings.Contains(server, ":") && net.ParseIP(server) == nil {
		return "", fmt.Errorf("invalid nameserver")
	}
	return net.JoinHostPort(server, port), nil
}

func (i *DNSKeyImport) apply(cfg *Config, stored map[string]any) {
	if i == nil || cfg == nil {
		return
	}
	credentials := cfg.Server.SSL.LetsEncrypt.DNSCredentials
	if credentials == nil {
		credentials = make(map[string]string)
		cfg.Server.SSL.LetsEncrypt.DNSCredentials = credentials
	}
	values := map[string]string{
		"DNSUPDATE_TSIG_KEY":       i.Key,
		"DNSUPDATE_TSIG_SECRET":    i.Secret,
		"DNSUPDATE_TSIG_ALGORITHM": i.Algorithm,
	}
	for key, value := range values {
		if credentials[key] != value {
			i.ChangedKeys = appendDNSChangedKey(i.ChangedKeys, key)
			credentials[key] = value
			stored[key] = value
		}
	}
	if i.NameServer != "" && credentials["DNSUPDATE_NAMESERVER"] == "" {
		i.ChangedKeys = appendDNSChangedKey(i.ChangedKeys, "DNSUPDATE_NAMESERVER")
		credentials["DNSUPDATE_NAMESERVER"] = i.NameServer
		stored["DNSUPDATE_NAMESERVER"] = i.NameServer
	}
	sort.Strings(i.ChangedKeys)
}

func appendDNSChangedKey(keys []string, key string) []string {
	for _, existing := range keys {
		if existing == key {
			return keys
		}
	}
	return append(keys, key)
}
