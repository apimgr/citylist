package config

import (
	"bytes"
	"fmt"
	"html"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

func readMergedConfig(path string) ([]byte, error) {
	base, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	defaults, err := yaml.Marshal(DefaultConfig())
	if err != nil {
		return nil, fmt.Errorf("marshal configuration defaults: %w", err)
	}
	defaultValues, err := decodeConfigMap(defaults)
	if err != nil {
		return nil, fmt.Errorf("decode configuration defaults: %w", err)
	}
	operatorValues, err := decodeConfigMap(base)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	normalizeCanonicalConfigLayout(operatorValues)
	removeNullConfigValues(operatorValues)

	dropinDir := resolveServerDropinDir(filepath.Dir(path))
	dropins, err := readDropins(dropinDir)
	if err != nil {
		return nil, err
	}
	for _, dropin := range dropins {
		values, err := decodeConfigMap(dropin.data)
		if err != nil {
			log.Printf("Ignoring invalid configuration drop-in %s: %v", dropin.path, err)
			continue
		}
		normalizeCanonicalConfigLayout(values)
		mergeConfigMap(operatorValues, values)
		log.Printf("Loaded configuration drop-in %s", dropin.path)
	}
	merged := cloneConfigMap(defaultValues)
	mergeConfigMap(merged, operatorValues)
	return yaml.Marshal(merged)
}

var dropinLayoutWarnings sync.Map

func resolveServerDropinDir(configDir string) string {
	serverDir := filepath.Join(configDir, "server.d")
	legacyDir := filepath.Join(configDir, "yaml.d")
	_, serverErr := os.Lstat(serverDir)
	_, legacyErr := os.Lstat(legacyDir)
	serverExists := serverErr == nil
	legacyExists := legacyErr == nil
	if serverExists {
		if legacyExists {
			if _, loaded := dropinLayoutWarnings.LoadOrStore(filepath.Clean(configDir), true); !loaded {
				log.Printf("Ignoring legacy configuration directory %s because %s is active", legacyDir, serverDir)
			}
		}
		return serverDir
	}
	if legacyExists {
		if err := os.Rename(legacyDir, serverDir); err == nil {
			return serverDir
		}
		if _, loaded := dropinLayoutWarnings.LoadOrStore(filepath.Clean(configDir), true); !loaded {
			log.Printf("Could not migrate legacy configuration directory %s; reading it as %s", legacyDir, serverDir)
		}
		return legacyDir
	}
	return serverDir
}

func unmarshalConfig(data []byte, cfg *Config) error {
	values, err := decodeConfigMap(data)
	if err != nil {
		return err
	}
	normalizeCanonicalConfigLayout(values)
	server, _ := values["server"].(map[string]any)
	metrics, _ := server["metrics"].(map[string]any)
	auth, _ := metrics["auth"].(map[string]any)
	if tokens, ok := auth["tokens"].(map[string]any); ok {
		delete(tokens, "prometheus")
		delete(tokens, "grafana")
		delete(tokens, "loki")
	}
	normalizeConfigBooleans(values, reflect.TypeOf(Config{}), reflect.ValueOf(DefaultConfig()).Elem(), "")
	discardUnknownConfigKeys(values, reflect.TypeOf(Config{}), "")
	data, err = yaml.Marshal(values)
	if err != nil {
		return err
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(cfg); err != nil {
		return err
	}
	return nil
}

// normalizeCanonicalConfigLayout adapts canonical top-level sections to the
// legacy runtime struct layout. Canonical values override the equivalent
// nested server values when both layouts appear in one file.
func normalizeCanonicalConfigLayout(values map[string]any) {
	normalizeLegacyMemoryLayout(values)
	server, _ := values["server"].(map[string]any)
	if rawServer, exists := values["server"]; exists {
		if _, ok := rawServer.(map[string]any); !ok {
			return
		}
	}
	if email, exists := server["email"]; exists {
		notifications, _ := server["notifications"].(map[string]any)
		if notifications == nil {
			notifications = map[string]any{}
			server["notifications"] = notifications
		}
		if current, exists := notifications["email"]; exists {
			notifications["email"] = mergeCanonicalValue(email, current)
		} else {
			notifications["email"] = email
		}
		delete(server, "email")
	}
	normalizeCanonicalNotifyLayout(values)
	normalizeCanonicalBackupLayout(values)
	normalizeCanonicalMetricsTokens(values)
	normalizeCanonicalContactWebhooks(values)
	normalizeCanonicalClearSiteData(values)
	normalizeCanonicalProxyLayout(values)
	normalizeCanonicalSecurityAllowlist(values)
	if web, ok := values["web"].(map[string]any); ok {
		for _, key := range []string{"cors", "csrf"} {
			value, exists := web[key]
			if !exists {
				continue
			}
			if server == nil {
				server = map[string]any{}
				values["server"] = server
			}
			if existing, exists := server[key]; exists {
				server[key] = mergeCanonicalValue(existing, value)
			} else {
				server[key] = value
			}
			delete(web, key)
		}
	}
	normalizeCanonicalLogLayout(values)
	sections := map[string]string{
		"cache": "cache", "ssl": "ssl", "db": "database", "limit": "rate_limit",
		"log":    "logs",
		"update": "update", "scheduler": "scheduler", "backup": "backup", "restore": "restore",
		"tor": "tor", "i2p": "i2p", "healthz": "healthz", "metrics": "metrics",
		"compliance": "compliance", "maintenance": "maintenance", "security": "security",
		"i18n": "i18n", "privacy": "privacy", "contact": "contact", "notify": "notifications",
		"page": "pages", "proxy": "trusted_proxies", "token": "tokens", "branding": "branding",
		"tracking": "tracking", "seo": "seo", "geoip": "geoip",
		"url_detection": "url_detection", "compression": "compression",
	}
	for key, value := range values {
		target, ok := sections[key]
		if !ok {
			continue
		}
		if server == nil {
			server = map[string]any{}
			values["server"] = server
		}
		if _, exists := server[target]; exists {
			server[target] = mergeCanonicalValue(server[target], value)
		} else {
			server[target] = value
		}
		delete(values, key)
	}
}

func normalizeCanonicalSecurityAllowlist(values map[string]any) {
	security, _ := values["security"].(map[string]any)
	if security == nil {
		return
	}
	for _, key := range []string{"allowlist", "blocked_ips"} {
		entries, ok := security[key].([]any)
		if !ok {
			continue
		}
		for index, item := range entries {
			if cidr, ok := item.(string); ok {
				entries[index] = map[string]any{"cidr": cidr}
			}
		}
	}
}

func normalizeCanonicalProxyLayout(values map[string]any) {
	proxy, _ := values["proxy"].(map[string]any)
	if proxy == nil {
		return
	}
	for _, pair := range [][2]string{{"trusted", "additional"}, {"ip_header", "client_ip_header"}} {
		if value, exists := proxy[pair[0]]; exists {
			if _, canonicalExists := proxy[pair[1]]; !canonicalExists {
				proxy[pair[1]] = value
			}
			delete(proxy, pair[0])
		}
	}
}

func normalizeCanonicalClearSiteData(values map[string]any) {
	web, _ := values["web"].(map[string]any)
	headers, _ := web["headers"].(map[string]any)
	if headers == nil {
		return
	}
	clearSiteData, _ := headers["clear_site_data"].(map[string]any)
	if clearSiteData == nil {
		clearSiteData = map[string]any{}
	}
	for key, value := range headers {
		if !strings.HasPrefix(key, "clear_site_data_") {
			continue
		}
		clearSiteData[strings.TrimPrefix(key, "clear_site_data_")] = value
		delete(headers, key)
	}
	if len(clearSiteData) > 0 {
		headers["clear_site_data"] = clearSiteData
	}
}

func normalizeLegacyMemoryLayout(values map[string]any) {
	if database, ok := values["db"].(map[string]any); ok {
		if _, exists := database["driver"]; !exists {
			if legacy, exists := database["type"]; exists {
				database["driver"] = legacy
			}
		}
		delete(database, "type")
		if primary, ok := database["primary"].(map[string]any); ok {
			for key, value := range primary {
				if _, exists := database[key]; !exists {
					database[key] = value
				}
			}
			delete(database, "primary")
		}
	}
	server, _ := values["server"].(map[string]any)
	normalizeLegacyMemorySpecific(values, server)
	normalizeLegacyDNSProviderMap(values["ssl"])
	normalizeLegacyDNSProviderMap(server["ssl"])
	if legacyLogs, exists := server["logs"]; exists {
		if _, canonicalExists := values["log"]; !canonicalExists {
			values["log"] = legacyLogs
			delete(server, "logs")
		}
	}
	if email, exists := server["email"]; exists {
		notifications, _ := server["notifications"].(map[string]any)
		if notifications == nil {
			notifications = map[string]any{}
			server["notifications"] = notifications
		}
		if current, exists := notifications["email"]; exists {
			notifications["email"] = mergeCanonicalValue(email, current)
		} else {
			notifications["email"] = email
		}
		delete(server, "email")
	}
	if legacy, ok := server["logging"].(map[string]any); ok {
		logValues, _ := values["log"].(map[string]any)
		if logValues == nil {
			logValues = map[string]any{}
			values["log"] = logValues
		}
		for key, value := range legacy {
			if key == "access_format" {
				access, _ := logValues["access"].(map[string]any)
				if access == nil {
					access = map[string]any{}
					logValues["access"] = access
				}
				if _, exists := access["type"]; !exists {
					access["type"] = value
				}
				continue
			}
			if _, exists := logValues[key]; !exists {
				logValues[key] = value
			}
		}
		delete(server, "logging")
	}
	normalizeLegacyMemoryServerSections(values, server)
	removeLegacyDeprecatedMapKeys(values)
}

func normalizeLegacyMemoryServerSections(values, server map[string]any) {
	identity := map[string]bool{
		"port": true, "address": true, "fqdn": true, "mode": true, "api_version": true,
		"baseurl": true, "pid": true, "daemonize": true, "token": true,
	}
	for key, value := range server {
		if identity[key] || key == "schedule" {
			continue
		}
		target := key
		if key == "pidfile" {
			target = "pid"
			setNestedValue(values, value, "server", target)
			delete(server, key)
			continue
		}
		if key == "cors" || key == "csrf" {
			target = "web"
			current, _ := values[target].(map[string]any)
			if current == nil {
				current = map[string]any{}
				values[target] = current
			}
			if existing, exists := current[key]; exists {
				current[key] = mergeCanonicalValue(value, existing)
			} else {
				current[key] = value
			}
			delete(server, key)
			continue
		}
		if renamed, ok := legacySectionNames[key]; ok {
			target = renamed
		}
		if canonical, exists := values[target]; exists {
			values[target] = mergeCanonicalValue(value, canonical)
		} else {
			values[target] = value
		}
		delete(server, key)
	}
}

func normalizeLegacyMemorySpecific(values, server map[string]any) bool {
	changed := false
	for _, pair := range [][2]string{{"title", "title"}, {"description", "description"}} {
		changed = moveLegacyMapValue(values, []string{"server", pair[0]}, []string{"branding", pair[1]}, false) || changed
	}
	for _, pair := range [][2]string{{"default_title", "title"}, {"default_description", "description"}} {
		changed = moveLegacyMapValue(values, []string{"server", "seo", pair[0]}, []string{"branding", pair[1]}, true) || changed
	}
	changed = moveLegacyMapValue(values, []string{"server", "seo", "opengraph", "image"}, []string{"seo", "og_image"}, true) || changed
	changed = deleteNestedValue(server, "seo", "opengraph", "description") || changed
	changed = moveLegacyMapValue(values, []string{"server", "seo", "twitter", "site"}, []string{"seo", "twitter_handle"}, true) || changed
	for _, pair := range [][2]string{{"logo_url", "logo"}, {"favicon_url", "favicon"}} {
		changed = moveLegacyMapValue(values, []string{"server", "branding", pair[0]}, []string{"branding", pair[1]}, false) || changed
	}
	changed = moveLegacyMapValue(values, []string{"server", "branding", "primary_color"}, []string{"web", "ui", "accent"}, false) || changed
	changed = moveLegacyMapValue(values, []string{"web", "favicon_url"}, []string{"branding", "favicon"}, false) || changed
	changed = moveLegacyMapValue(values, []string{"web", "ui", "favicon"}, []string{"branding", "favicon"}, false) || changed
	changed = moveLegacyMapValue(values, []string{"web", "ui", "logo"}, []string{"branding", "logo"}, false) || changed
	changed = moveLegacyMapValue(values, []string{"server", "admin", "email"}, []string{"contact", "admin", "email"}, false) || changed
	for _, page := range []string{"about", "privacy", "terms"} {
		if body, ok := nestedValue(server, "pages", page, "content"); ok {
			setNestedValue(values, map[string]any{"format": "md", "body": body}, "branding", "content", page)
			changed = deleteNestedValue(server, "pages", page, "content") || changed
		}
	}
	if footer, ok := nestedValue(server, "branding", "footer_text"); ok {
		setNestedValue(values, map[string]any{"format": "html", "body": "<p>" + html.EscapeString(stringValue(footer)) + "</p>"}, "branding", "content", "footer")
		changed = deleteNestedValue(server, "branding", "footer_text") || changed
	}
	if customHTML, ok := nestedValue(values, "web", "footer", "custom_html"); ok {
		setNestedValue(values, map[string]any{"format": "html", "body": customHTML}, "branding", "content", "footer")
		changed = deleteNestedValue(values, "web", "footer", "custom_html") || changed
	}
	for _, pair := range [][2]string{{"message", "message"}, {"policy_url", "policy_url"}} {
		changed = moveLegacyMapValue(values, []string{"server", "web", "cookie_consent", pair[0]}, []string{"privacy", "consent", pair[1]}, false) || changed
	}
	changed = deleteNestedValue(server, "web", "cookie_consent", "enabled") || changed
	changed = moveLegacyMapValue(values, []string{"server", "security_headers", "hsts"}, []string{"web", "hsts", "enabled"}, false) || changed
	changed = moveLegacyMapValue(values, []string{"server", "security_headers", "hsts_max_age"}, []string{"web", "hsts", "max_age_seconds"}, false) || changed
	changed = moveLegacyMapValue(values, []string{"server", "security", "hsts"}, []string{"web", "hsts"}, false) || changed
	changed = moveLegacyMapValue(values, []string{"server", "security", "csrf"}, []string{"web", "csrf"}, false) || changed
	if nel, ok := nestedValue(server, "security", "nel"); ok {
		if fields, ok := nel.(map[string]any); ok {
			for key, value := range fields {
				setNestedValue(values, value, "web", "headers", "nel_"+key)
			}
			changed = deleteNestedValue(server, "security", "nel") || changed
		}
	}
	if headers, ok := nestedValue(server, "security", "headers"); ok {
		if fields, ok := nestedValue(server, "security", "headers", "clear_site_data"); ok {
			if clearFields, ok := fields.(map[string]any); ok {
				for key, value := range clearFields {
					setNestedValue(values, value, "web", "headers", "clear_site_data_"+key)
				}
			}
		}
		_ = headers
		changed = deleteNestedValue(server, "security", "headers") || changed
	}
	_ = server
	return changed
}

func moveLegacyMapValue(values map[string]any, source, destination []string, onlyIfEmpty bool) bool {
	value, exists := nestedValue(values, source...)
	if !exists {
		return false
	}
	current, destinationExists := nestedValue(values, destination...)
	if destinationExists && onlyIfEmpty {
		text, isString := current.(string)
		if !isString || strings.TrimSpace(text) != "" {
			destinationExists = true
		} else {
			destinationExists = false
		}
	}
	if destinationExists {
		if oldMap, oldOK := current.(map[string]any); oldOK {
			if newMap, newOK := value.(map[string]any); newOK {
				setNestedValue(values, mergeCanonicalValue(newMap, oldMap), destination...)
			}
		}
		return deleteNestedValue(values, source...)
	}
	setNestedValue(values, value, destination...)
	return deleteNestedValue(values, source...)
}

func removeLegacyDeprecatedMapKeys(values map[string]any) {
	paths := [][]string{
		{"server", "maintenance_mode"}, {"server", "secret_key"}, {"server", "scheduler", "enabled"},
		{"server", "i18n", "auto_detect"}, {"server", "i18n", "rtl_languages"}, {"server", "i18n", "show_selector"},
		{"server", "i18n", "translations_dir"}, {"server", "geoip", "enabled"}, {"server", "geoip", "dir"},
		{"server", "geoip", "databases"}, {"server", "geoip", "country_mode"}, {"server", "metrics", "endpoint"},
		{"server", "notifications", "email_enabled"}, {"server", "notifications", "webhook_enabled"},
		{"security", "webhook_secret"},
		{"log", "include_debug"}, {"web", "llms", "enabled"}, {"privacy", "content"}, {"mcp"},
		{"limit", "enabled"}, {"limit", "requests"}, {"limit", "window"}, {"limit", "auth"},
		{"rate_limit", "enabled"}, {"rate_limit", "requests"}, {"rate_limit", "window"}, {"rate_limit", "auth"},
		{"scheduler", "enabled"}, {"i18n", "auto_detect"}, {"i18n", "rtl_languages"}, {"i18n", "show_selector"},
		{"i18n", "translations_dir"}, {"geoip", "enabled"}, {"geoip", "dir"}, {"geoip", "databases"}, {"geoip", "country_mode"},
		{"db", "sqlite"}, {"db", "cache", "enabled"}, {"db", "cache", "offline_mode"}, {"metrics", "endpoint"},
		{"notify", "email_enabled"}, {"notify", "webhook_enabled"}, {"web", "permissions_policy"}, {"web", "honor_dnt"},
	}
	for _, path := range paths {
		deleteNestedValue(values, path...)
	}
}

func normalizeLegacyDNSProviderMap(value any) {
	ssl, ok := value.(map[string]any)
	if !ok {
		return
	}
	letsencrypt, _ := ssl["letsencrypt"].(map[string]any)
	dns01, _ := ssl["dns01"].(map[string]any)
	_, canonicalExists := letsencrypt["dns_provider"]
	legacyDNS01, hasDNS01 := dns01["provider"]
	legacyLetsEncrypt, hasLetsEncrypt := letsencrypt["provider"]
	if canonicalExists {
		delete(dns01, "provider")
		delete(letsencrypt, "provider")
		return
	}
	if hasDNS01 && hasLetsEncrypt && legacyDNS01 != legacyLetsEncrypt {
		return
	}
	if hasDNS01 || hasLetsEncrypt {
		if letsencrypt == nil {
			letsencrypt = map[string]any{}
			ssl["letsencrypt"] = letsencrypt
		}
		if hasDNS01 {
			letsencrypt["dns_provider"] = legacyDNS01
		} else {
			letsencrypt["dns_provider"] = legacyLetsEncrypt
		}
		delete(dns01, "provider")
		delete(letsencrypt, "provider")
	}
	if len(dns01) == 0 {
		delete(ssl, "dns01")
	}
}

func normalizeCanonicalNotifyLayout(values map[string]any) {
	notify, _ := values["notify"].(map[string]any)
	email, _ := notify["email"].(map[string]any)
	for _, pair := range [][2]string{{"smtp_host", "host"}, {"smtp_port", "port"}, {"smtp_username", "username"}, {"smtp_tls", "tls"}, {"smtp_password", "password"}} {
		value, exists := email[pair[0]]
		if !exists {
			continue
		}
		smtp, ok := email["smtp"].(map[string]any)
		if !ok {
			smtp = map[string]any{}
			email["smtp"] = smtp
		}
		smtp[pair[1]] = value
		delete(email, pair[0])
	}
	from, _ := email["from"].(map[string]any)
	for _, pair := range [][2]string{{"from_name", "name"}, {"from_email", "email"}} {
		value, exists := email[pair[0]]
		if !exists {
			continue
		}
		if from == nil {
			from = map[string]any{}
			email["from"] = from
		}
		from[pair[1]] = value
		delete(email, pair[0])
	}
}

func normalizeCanonicalBackupLayout(values map[string]any) {
	backup, _ := values["backup"].(map[string]any)
	encryption, _ := backup["encryption"].(map[string]any)
	password, exists := encryption["password"]
	if exists {
		if _, canonicalExists := backup["encryption_password"]; !canonicalExists {
			backup["encryption_password"] = password
		}
		delete(backup, "encryption")
	}
}

func normalizeCanonicalMetricsTokens(values map[string]any) {
	metrics, _ := values["metrics"].(map[string]any)
	auth, _ := metrics["auth"].(map[string]any)
	if allow, exists := metrics["allow_unauthenticated"]; exists {
		if auth == nil {
			auth = map[string]any{}
		}
		if _, legacyExists := auth["allow_unauthenticated"]; !legacyExists {
			auth["allow_unauthenticated"] = allow
		}
		delete(metrics, "allow_unauthenticated")
		metrics["auth"] = auth
	}
	tokens, _ := auth["tokens"].(map[string]any)
	if tokens == nil {
		tokens = map[string]any{}
	}
	for _, service := range []string{"prometheus", "grafana"} {
		section, _ := metrics[service].(map[string]any)
		if token, exists := section["token"]; exists {
			tokens[service] = token
			delete(section, "token")
			if len(section) == 0 {
				delete(metrics, service)
			}
		}
	}
	loki, _ := metrics["loki"].(map[string]any)
	credential, _ := loki["token"].(map[string]any)
	if token, exists := credential["pull"]; exists {
		tokens["loki"] = token
		delete(credential, "pull")
		if len(credential) == 0 {
			delete(loki, "token")
		}
	}
	if len(tokens) > 0 {
		if auth == nil {
			auth = map[string]any{}
		}
		auth["tokens"] = tokens
		metrics["auth"] = auth
	}
}

func normalizeCanonicalContactWebhooks(values map[string]any) {
	contact, _ := values["contact"].(map[string]any)
	for _, role := range []string{"admin", "security", "abuse", "general"} {
		roleValues, _ := contact[role].(map[string]any)
		webhooks, _ := roleValues["webhooks"].(map[string]any)
		if webhooks == nil {
			webhooks = map[string]any{}
		}
		for key, value := range roleValues {
			if !strings.HasPrefix(key, "webhooks_") {
				continue
			}
			name := strings.TrimPrefix(key, "webhooks_")
			secret := strings.HasSuffix(name, "_secret")
			name = strings.TrimSuffix(name, "_secret")
			if secret {
				name += "_secret"
			}
			webhooks[name] = value
			delete(roleValues, key)
		}
		if len(webhooks) > 0 {
			roleValues["webhooks"] = webhooks
		}
	}
}

func normalizeCanonicalLogLayout(values map[string]any) {
	logging, ok := values["log"].(map[string]any)
	if !ok {
		return
	}
	defaults, _ := logging["defaults"].(map[string]any)
	if defaults == nil {
		defaults = map[string]any{}
	}
	for _, key := range []string{"rotate", "keep"} {
		if value, exists := logging[key]; exists {
			defaults[key] = value
			delete(logging, key)
		}
	}
	if len(defaults) > 0 {
		logging["defaults"] = defaults
	}
	for _, kind := range []string{"access", "server", "error", "app", "auth", "audit", "security", "debug"} {
		entry, ok := logging[kind].(map[string]any)
		if !ok {
			continue
		}
		if value, exists := entry["type"]; exists {
			if _, hasFormat := entry["format"]; !hasFormat {
				entry["format"] = value
			}
			delete(entry, "type")
		}
		if value, exists := entry["file"]; exists {
			if _, hasFilename := entry["filename"]; !hasFilename {
				entry["filename"] = value
			}
			delete(entry, "file")
		}
	}
}

func mergeCanonicalValue(legacy, canonical any) any {
	legacyMap, legacyIsMap := legacy.(map[string]any)
	canonicalMap, canonicalIsMap := canonical.(map[string]any)
	if !legacyIsMap || !canonicalIsMap {
		return canonical
	}
	merged := cloneConfigMap(legacyMap)
	mergeConfigMap(merged, canonicalMap)
	return merged
}

func normalizeConfigBooleans(values any, valueType reflect.Type, defaults reflect.Value, path string) {
	for valueType.Kind() == reflect.Pointer {
		valueType = valueType.Elem()
		if defaults.IsValid() && !defaults.IsNil() {
			defaults = defaults.Elem()
		} else {
			defaults = reflect.Value{}
		}
	}
	if valueType.Kind() == reflect.Struct {
		mapping, ok := values.(map[string]any)
		if !ok {
			return
		}
		for index := 0; index < valueType.NumField(); index++ {
			field := valueType.Field(index)
			if !field.IsExported() {
				continue
			}
			name := strings.Split(field.Tag.Get("yaml"), ",")[0]
			if name == "" {
				name = strings.ToLower(field.Name)
			}
			if name == "-" {
				continue
			}
			child, exists := mapping[name]
			if !exists {
				continue
			}
			var defaultChild reflect.Value
			if defaults.IsValid() && defaults.Kind() == reflect.Struct {
				defaultChild = defaults.Field(index)
			}
			childPath := name
			if path != "" {
				childPath = path + "." + name
			}
			if isBooleanConfigType(field.Type) {
				if child == nil {
					continue
				}
				value := fmt.Sprint(child)
				parsed, parseErr := ParseBool(value, false)
				if parseErr == nil {
					mapping[name] = parsed
					continue
				}
				defaultValue, hasDefault := booleanDefault(defaultChild)
				if !hasDefault {
					ParseBoolOrDefault(childPath, value, false)
					delete(mapping, name)
					continue
				}
				mapping[name] = ParseBoolOrDefault(childPath, value, defaultValue)
				continue
			}
			normalizeConfigBooleans(child, field.Type, defaultChild, childPath)
		}
		return
	}
	if valueType.Kind() == reflect.Slice {
		items, ok := values.([]any)
		if !ok {
			return
		}
		for index := range items {
			var defaultItem reflect.Value
			if defaults.IsValid() && defaults.Kind() == reflect.Slice && index < defaults.Len() {
				defaultItem = defaults.Index(index)
			}
			normalizeConfigBooleans(items[index], valueType.Elem(), defaultItem, fmt.Sprintf("%s.%d", path, index))
		}
		return
	}
	if valueType.Kind() == reflect.Map {
		mapping, ok := values.(map[string]any)
		if !ok {
			return
		}
		for key, child := range mapping {
			var defaultChild reflect.Value
			if defaults.IsValid() && defaults.Kind() == reflect.Map {
				defaultChild = defaults.MapIndex(reflect.ValueOf(key).Convert(defaults.Type().Key()))
			}
			if isBooleanConfigType(valueType.Elem()) && child != nil {
				value := fmt.Sprint(child)
				parsed, parseErr := ParseBool(value, false)
				if parseErr == nil {
					mapping[key] = parsed
					continue
				}
				defaultValue, hasDefault := booleanDefault(defaultChild)
				if !hasDefault {
					defaultValue = false
				}
				mapping[key] = ParseBoolOrDefault(strings.Trim(strings.Join([]string{path, key}, "."), "."), value, defaultValue)
				continue
			}
			normalizeConfigBooleans(child, valueType.Elem(), defaultChild, strings.Trim(strings.Join([]string{path, key}, "."), "."))
		}
	}
}

func isBooleanConfigType(valueType reflect.Type) bool {
	for valueType.Kind() == reflect.Pointer {
		valueType = valueType.Elem()
	}
	return valueType.Kind() == reflect.Bool
}

func booleanDefault(value reflect.Value) (bool, bool) {
	for value.IsValid() && value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return false, false
		}
		value = value.Elem()
	}
	if value.IsValid() && value.Kind() == reflect.Bool {
		return value.Bool(), true
	}
	return false, false
}

type configDropin struct {
	path string
	data []byte
}

func readDropins(directory string) ([]configDropin, error) {
	directoryInfo, err := os.Lstat(directory)
	if os.IsNotExist(err) {
		return nil, nil
	} else if err != nil {
		return nil, fmt.Errorf("inspect configuration drop-in directory: %w", err)
	}
	if !directoryInfo.IsDir() && directoryInfo.Mode()&os.ModeSymlink == 0 {
		return nil, fmt.Errorf("configuration drop-in path %s is not a directory", directory)
	}
	resolvedDirectory, err := filepath.EvalSymlinks(directory)
	if err != nil {
		return nil, fmt.Errorf("resolve configuration drop-in directory: %w", err)
	}
	if err := os.MkdirAll(resolvedDirectory, 0700); err != nil {
		return nil, fmt.Errorf("create configuration drop-in directory: %w", err)
	}
	if err := os.Chmod(resolvedDirectory, 0700); err != nil {
		info, statErr := os.Stat(resolvedDirectory)
		if statErr != nil || info.Mode().Perm()&0077 != 0 {
			return nil, fmt.Errorf("secure configuration drop-in directory: %w", err)
		}
	}
	entries, err := os.ReadDir(resolvedDirectory)
	if err != nil {
		return nil, fmt.Errorf("read configuration drop-in directory: %w", err)
	}
	selected := make([]string, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || (!strings.HasSuffix(name, ".yml") && !strings.HasSuffix(name, ".yaml")) {
			continue
		}
		candidate := filepath.Join(resolvedDirectory, name)
		resolved, err := filepath.EvalSymlinks(candidate)
		if err != nil {
			if !os.IsNotExist(err) {
				log.Printf("Ignoring configuration drop-in %s: %v", candidate, err)
			}
			continue
		}
		relative, err := filepath.Rel(resolvedDirectory, resolved)
		if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			log.Printf("Ignoring configuration drop-in outside server.d: %s", candidate)
			continue
		}
		info, err := os.Stat(resolved)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if err := os.Chmod(resolved, 0600); err != nil {
			if info.Mode().Perm()&0077 != 0 {
				log.Printf("Ignoring configuration drop-in with unsafe permissions %s: %v", candidate, err)
				continue
			}
		}
		selected = append(selected, candidate)
	}
	sort.Strings(selected)
	dropins := make([]configDropin, 0, len(selected))
	for _, candidate := range selected {
		resolved, err := filepath.EvalSymlinks(candidate)
		if err != nil {
			continue
		}
		data, err := os.ReadFile(resolved)
		if err != nil {
			log.Printf("Ignoring unreadable configuration drop-in %s: %v", candidate, err)
			continue
		}
		dropins = append(dropins, configDropin{path: candidate, data: data})
	}
	return dropins, nil
}

func decodeConfigMap(data []byte) (map[string]any, error) {
	values := map[string]any{}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&values); err != nil {
		return nil, err
	}
	return values, nil
}

func mergeConfigMap(destination, source map[string]any) {
	for key, value := range source {
		if value == nil {
			delete(destination, key)
			continue
		}
		sourceMap, sourceIsMap := value.(map[string]any)
		if !sourceIsMap {
			destination[key] = value
			continue
		}
		destinationMap, destinationIsMap := destination[key].(map[string]any)
		if !destinationIsMap {
			destinationMap = map[string]any{}
			destination[key] = destinationMap
		}
		mergeConfigMap(destinationMap, sourceMap)
	}
}

func cloneConfigMap(source map[string]any) map[string]any {
	clone := make(map[string]any, len(source))
	for key, value := range source {
		if nested, ok := value.(map[string]any); ok {
			clone[key] = cloneConfigMap(nested)
		} else {
			clone[key] = value
		}
	}
	return clone
}

func removeNullConfigValues(values map[string]any) {
	for key, value := range values {
		if value == nil {
			delete(values, key)
			continue
		}
		if nested, ok := value.(map[string]any); ok {
			removeNullConfigValues(nested)
		}
	}
}
