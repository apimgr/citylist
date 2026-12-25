package config

import (
	"bytes"
	"fmt"
	"html"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/apimgr/citylist/src/scheduler"
	"gopkg.in/yaml.v3"
)

var legacySecretPaths = [][]string{
	{"server", "token"},
	{"server", "security", "encryption_key"},
	{"server", "security", "encryption_key_version"},
	{"server", "notifications", "email", "smtp", "password"},
	{"server", "cache", "password"},
	{"server", "database", "token"},
	{"server", "pages", "contact", "captcha_secret_key"},
	{"server", "ssl", "letsencrypt", "dns_credentials"},
	{"data", "cve", "api_key"},
	{"server", "backup", "encryption_password"},
	{"server", "backup", "encryption", "password"},
	{"server", "database", "password"},
}

var legacySectionNames = map[string]string{
	"logs": "log", "database": "db", "rate_limit": "limit", "limits": "limit",
	"notifications": "notify", "users": "user", "orgs": "org", "pages": "page",
	"tokens": "token", "trusted_proxies": "proxy",
}

func migrateLegacyConfigFiles(configPath string) error {
	_, err := migrateLegacyConfigFilesWithStatus(configPath)
	return err
}

func migrateLegacyConfigFilesWithStatus(configPath string) (bool, error) {
	paths := []string{configPath}
	dropins, err := readDropins(resolveServerDropinDir(filepath.Dir(configPath)))
	if err != nil {
		return false, err
	}
	for _, dropin := range dropins {
		paths = append(paths, dropin.path)
	}
	dnsConflict, dnsCanonicalExists, conflictingFiles, err := detectLegacyDNSProviderConflict(paths)
	if err != nil {
		return false, err
	}
	if dnsConflict {
		for _, path := range conflictingFiles {
			data, readErr := os.ReadFile(path)
			if readErr == nil {
				if backupErr := writePrivateFileAtomically(path+".bak", data); backupErr != nil {
					log.Printf("WARN could not back up conflicting legacy DNS provider aliases in %s: %v", path, backupErr)
				}
			}
		}
		log.Printf("ERROR conflicting legacy DNS provider aliases across configuration files; leaving all aliases unchanged")
	}
	warnedReadOnly := false
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return dnsConflict, fmt.Errorf("read %s for legacy configuration migration: %w", path, err)
		}
		var document yaml.Node
		if err := yaml.Unmarshal(data, &document); err != nil {
			return dnsConflict, fmt.Errorf("parse %s for legacy configuration migration: %w", path, err)
		}
		if len(document.Content) == 0 {
			continue
		}
		changed := migrateLegacyRootNode(document.Content[0], dnsConflict, dnsCanonicalExists)
		changed = migrateLegacyServerNode(document.Content[0], dnsConflict, dnsCanonicalExists) || changed
		changed = removeLegacyDeprecatedKeys(document.Content[0]) || changed
		if !changed {
			continue
		}
		var output bytes.Buffer
		encoder := yaml.NewEncoder(&output)
		encoder.SetIndent(2)
		err = encoder.Encode(&document)
		closeErr := encoder.Close()
		if err == nil {
			err = closeErr
		}
		if err != nil {
			return dnsConflict, fmt.Errorf("marshal migrated %s: %w", path, err)
		}
		if err := writePrivateFileAtomically(path+".bak", data); err != nil {
			if !warnedReadOnly {
				log.Printf("WARN configuration file is not writable; legacy keys remain active for this start: %s", path)
				warnedReadOnly = true
			}
			continue
		}
		if err := writePrivateFileAtomically(path, output.Bytes()); err != nil {
			if !warnedReadOnly {
				log.Printf("WARN configuration file is not writable; legacy keys remain active for this start: %s", path)
				warnedReadOnly = true
			}
		}
	}
	return dnsConflict, nil
}

func migrateLegacyRootNode(root *yaml.Node, dnsConflict, dnsCanonicalExists bool) bool {
	changed := migrateLegacyRootSpecificNode(root, dnsConflict, dnsCanonicalExists)
	changed = removeLegacyDeprecatedKeys(root) || changed
	database := yamlNodeAt(root, "db")
	if database != nil && database.Kind == yaml.MappingNode {
		if legacy := yamlNodeAt(database, "type"); legacy != nil {
			setYAMLNodeValue(database, []string{"driver"}, legacy)
			changed = deleteYAMLNodePath(database, "type") || changed
		}
		if primary := yamlNodeAt(database, "primary"); primary != nil && primary.Kind == yaml.MappingNode {
			mergeYAMLNodeMappings(database, primary)
			changed = deleteYAMLNodePath(database, "primary") || changed
		}
	}
	if logs := yamlNodeAt(root, "logs"); logs != nil && logs.Kind == yaml.MappingNode {
		normalizeLegacyLogKindsNode(logs)
		setYAMLNodeValue(root, []string{"log"}, logs)
		deleteYAMLNodePath(root, "logs")
		changed = true
	}
	if logs := yamlNodeAt(root, "log"); logs != nil {
		changed = normalizeLegacyLogKindsNode(logs) || changed
	}
	return changed
}

func removeLegacyDeprecatedKeys(root *yaml.Node) bool {
	paths := [][]string{
		{"server", "maintenance_mode"}, {"server", "secret_key"},
		{"log", "include_debug"}, {"web", "llms", "enabled"}, {"privacy", "content"}, {"mcp"},
		{"limit", "enabled"}, {"limit", "requests"}, {"limit", "window"},
		{"rate_limit", "enabled"}, {"rate_limit", "requests"}, {"rate_limit", "window"}, {"rate_limit", "auth"},
		{"limits", "enabled"}, {"limits", "requests"}, {"limits", "window"}, {"limits", "auth"},
		{"scheduler", "enabled"}, {"i18n", "auto_detect"}, {"i18n", "rtl_languages"},
		{"i18n", "show_selector"}, {"i18n", "translations_dir"}, {"geoip", "enabled"},
		{"geoip", "dir"}, {"geoip", "databases"}, {"geoip", "country_mode"},
		{"db", "sqlite"}, {"db", "cache", "enabled"}, {"db", "cache", "offline_mode"},
		{"metrics", "endpoint"}, {"notify", "email_enabled"}, {"notify", "webhook_enabled"},
		{"web", "permissions_policy"}, {"web", "honor_dnt"},
		{"server", "scheduler", "enabled"}, {"server", "i18n", "auto_detect"},
		{"server", "i18n", "rtl_languages"}, {"server", "i18n", "show_selector"},
		{"server", "i18n", "translations_dir"}, {"server", "geoip", "enabled"},
		{"server", "geoip", "dir"}, {"server", "geoip", "databases"}, {"server", "geoip", "country_mode"},
		{"server", "metrics", "endpoint"}, {"server", "notifications", "email_enabled"},
		{"server", "notifications", "webhook_enabled"},
		{"server", "security", "webhook_secret"}, {"security", "webhook_secret"},
	}
	changed := false
	for _, path := range paths {
		changed = deleteYAMLNodePath(root, path...) || changed
	}
	for _, path := range [][]string{{"web", "llms"}, {"scheduler"}} {
		parent := yamlNodeAt(root, path...)
		if parent != nil && parent.Kind == yaml.MappingNode && len(parent.Content) == 0 {
			changed = deleteYAMLNodePath(root, path...) || changed
		}
	}
	return changed
}

func detectLegacyDNSProviderConflict(paths []string) (bool, bool, []string, error) {
	canonicalExists := false
	providers := map[string]struct{}{}
	files := map[string]struct{}{}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return false, false, nil, fmt.Errorf("read %s while checking DNS provider aliases: %w", path, err)
		}
		var document yaml.Node
		if err := yaml.Unmarshal(data, &document); err != nil {
			return false, false, nil, fmt.Errorf("parse %s while checking DNS provider aliases: %w", path, err)
		}
		if len(document.Content) == 0 {
			continue
		}
		root := document.Content[0]
		for _, base := range [][]string{{"ssl"}, {"server", "ssl"}} {
			if yamlNodeAt(root, append(append([]string{}, base...), "letsencrypt", "dns_provider")...) != nil {
				canonicalExists = true
			}
			for _, alias := range [][]string{{"dns01", "provider"}, {"letsencrypt", "provider"}} {
				value := yamlNodeAt(root, append(append([]string{}, base...), alias...)...)
				if value == nil {
					continue
				}
				providers[value.Value] = struct{}{}
				files[path] = struct{}{}
			}
		}
	}
	if canonicalExists || len(providers) < 2 {
		return false, canonicalExists, nil, nil
	}
	conflictingFiles := make([]string, 0, len(files))
	for path := range files {
		conflictingFiles = append(conflictingFiles, path)
	}
	slices.Sort(conflictingFiles)
	return true, false, conflictingFiles, nil
}

func migrateLegacyRootSpecificNode(root *yaml.Node, dnsConflict, dnsCanonicalExists bool) bool {
	changed := false
	if ssl := yamlNodeAt(root, "ssl"); ssl != nil && !dnsConflict {
		changed = normalizeLegacyDNSProviderNode(root, ssl, dnsCanonicalExists) || changed
	}
	if compress := yamlNodeAt(root, "scheduler", "log_rotation", "compress"); compress != nil {
		if yamlNodeAt(root, "log", "compress") == nil && yamlNodeAt(root, "log", "audit", "compress") == nil {
			changed = setYAMLNodeValue(root, []string{"log", "compress"}, compress) || changed
		}
		changed = deleteYAMLNodePath(root, "scheduler", "log_rotation", "compress") || changed
		if task := yamlNodeAt(root, "scheduler", "log_rotation"); task != nil && len(task.Content) == 0 {
			changed = deleteYAMLNodePath(root, "scheduler", "log_rotation") || changed
		}
	}
	if customHTML := yamlNodeAt(root, "web", "footer", "custom_html"); customHTML != nil {
		changed = setYAMLNodeValue(root, []string{"branding", "content", "footer"}, legacyContentNode("html", cloneYAMLNode(customHTML))) || changed
		changed = deleteYAMLNodePath(root, "web", "footer", "custom_html") || changed
	}
	for _, pair := range [][2]string{{"favicon_url", "favicon"}} {
		if yamlNodeAt(root, "web", pair[0]) != nil {
			changed = moveYAMLNodeValue(root, root, []string{"web", pair[0]}, []string{"branding", pair[1]}) || changed
		}
	}
	for _, pair := range [][2]string{{"favicon", "favicon"}, {"logo", "logo"}} {
		if yamlNodeAt(root, "web", "ui", pair[0]) != nil {
			changed = moveYAMLNodeValue(root, root, []string{"web", "ui", pair[0]}, []string{"branding", pair[1]}) || changed
		}
	}
	return changed
}

func migrateLegacyServerNode(root *yaml.Node, dnsConflict, dnsCanonicalExists bool) bool {
	server := yamlNodeAt(root, "server")
	if server == nil || server.Kind != yaml.MappingNode {
		return false
	}
	changed := false
	changed = migrateLegacySpecificServerNode(root, server) || changed
	identity := map[string]bool{
		"port": true, "address": true, "fqdn": true, "mode": true, "api_version": true,
		"baseurl": true, "pid": true, "daemonize": true, "token": true,
	}
	for index := len(server.Content) - 2; index >= 0; index -= 2 {
		key := server.Content[index].Value
		if identity[key] {
			continue
		}
		value := server.Content[index+1]
		if key == "schedule" {
			changed = migrateLegacySchedules(root, value) || changed
			if value.Kind == yaml.MappingNode && len(value.Content) == 0 {
				server.Content = append(server.Content[:index], server.Content[index+2:]...)
			}
			continue
		}
		if key == "pidfile" {
			setYAMLNodeValue(root, []string{"server", "pid"}, value)
		} else if key == "cors" || key == "csrf" {
			setYAMLNodeValue(root, []string{"web", key}, value)
		} else if key == "email" {
			normalizeLegacyNotifyEmailNode(value)
			setYAMLNodeValue(root, []string{"notify", "email"}, value)
		} else {
			target := key
			if renamed, ok := legacySectionNames[key]; ok {
				target = renamed
			}
			if key == "notifications" {
				normalizeLegacyNotifyNode(value)
			}
			if key == "logging" {
				target = "log"
				normalizeLegacyLoggingNode(value)
			}
			if key == "logs" {
				target = "log"
				normalizeLegacyLogsNode(root, value)
				normalizeLegacyLogKindsNode(value)
			}
			if key == "metrics" {
				normalizeLegacyMetricsNode(root, value)
			}
			if key == "ssl" {
				if dnsConflict {
					continue
				}
				normalizeLegacyDNSProviderNode(root, value, dnsCanonicalExists)
			}
			setYAMLNodeValue(root, []string{target}, value)
		}
		server.Content = append(server.Content[:index], server.Content[index+2:]...)
		changed = true
	}
	if len(server.Content) == 0 {
		deleteYAMLNodePath(root, "server")
	}
	return changed
}

func normalizeLegacyDNSProviderNode(root, ssl *yaml.Node, canonicalExistsElsewhere bool) bool {
	if ssl == nil || ssl.Kind != yaml.MappingNode {
		return false
	}
	dns01 := yamlNodeAt(ssl, "dns01", "provider")
	letsencrypt := yamlNodeAt(ssl, "letsencrypt", "provider")
	if dns01 == nil && letsencrypt == nil {
		return false
	}
	canonical := yamlNodeAt(ssl, "letsencrypt", "dns_provider")
	if canonical != nil || canonicalExistsElsewhere {
		changed := deleteYAMLNodePath(ssl, "dns01", "provider")
		changed = deleteYAMLNodePath(ssl, "letsencrypt", "provider") || changed
		return changed
	}
	if dns01 != nil && letsencrypt != nil && dns01.Value != letsencrypt.Value {
		log.Printf("ERROR conflicting legacy DNS provider aliases; preserving both values for configuration health review")
		return false
	}
	provider := dns01
	if provider == nil {
		provider = letsencrypt
	}
	changed := setYAMLNodeValue(root, []string{"ssl", "letsencrypt", "dns_provider"}, provider)
	changed = deleteYAMLNodePath(ssl, "dns01", "provider") || changed
	changed = deleteYAMLNodePath(ssl, "letsencrypt", "provider") || changed
	return changed
}

func migrateLegacySchedules(root, schedules *yaml.Node) bool {
	if schedules == nil || schedules.Kind != yaml.MappingNode {
		log.Printf("WARN legacy server.schedule value is malformed and remains in its source file")
		return false
	}
	knownTasks := DefaultConfig().Server.Scheduler.Tasks
	changed := false
	for index := len(schedules.Content) - 2; index >= 0; index -= 2 {
		id := schedules.Content[index].Value
		value := schedules.Content[index+1]
		if _, known := knownTasks[id]; !known || value.Kind != yaml.ScalarNode || value.Tag != "!!str" || scheduler.ValidateSchedule(strings.TrimSpace(value.Value)) != nil {
			log.Printf("WARN legacy server.schedule.%s is unknown or malformed and remains in its source file", id)
			continue
		}
		setYAMLNodeValue(root, []string{"scheduler", id, "schedule"}, value)
		schedules.Content = append(schedules.Content[:index], schedules.Content[index+2:]...)
		changed = true
	}
	return changed
}

func migrateLegacySpecificServerNode(root, server *yaml.Node) bool {
	changed := false
	for _, pair := range [][2]string{{"message", "message"}, {"policy_url", "policy_url"}} {
		if yamlNodeAt(server, "web", "cookie_consent", pair[0]) != nil {
			changed = moveYAMLNodeValue(root, server, []string{"web", "cookie_consent", pair[0]}, []string{"privacy", "consent", pair[1]}) || changed
		}
		if yamlNodeAt(server, "web", "cookie_consent", "enabled") != nil {
			changed = deleteYAMLNodePath(server, "web", "cookie_consent", "enabled") || changed
		}
	}
	if cookieConsent := yamlNodeAt(server, "web", "cookie_consent"); cookieConsent != nil && len(cookieConsent.Content) == 0 {
		changed = deleteYAMLNodePath(server, "web", "cookie_consent") || changed
	}
	changed = migrateLegacySecurityNode(root, server) || changed
	for _, page := range []string{"about", "privacy", "terms"} {
		if content := yamlNodeAt(server, "pages", page, "content"); content != nil {
			changed = moveLegacyPageContent(root, server, page, content) || changed
		}
	}
	if footer := yamlNodeAt(server, "branding", "footer_text"); footer != nil {
		body := cloneYAMLNode(footer)
		if body.Kind == yaml.ScalarNode {
			body.Value = "<p>" + html.EscapeString(body.Value) + "</p>"
			body.Tag = "!!str"
		}
		changed = setYAMLNodeValue(root, []string{"branding", "content", "footer"}, legacyContentNode("html", body)) || changed
		changed = deleteYAMLNodePath(server, "branding", "footer_text") || changed
	}
	if customHTML := yamlNodeAt(server, "web", "footer", "custom_html"); customHTML != nil {
		changed = setYAMLNodeValue(root, []string{"branding", "content", "footer"}, legacyContentNode("html", cloneYAMLNode(customHTML))) || changed
		changed = deleteYAMLNodePath(server, "web", "footer", "custom_html") || changed
	}
	if yamlNodeAt(server, "web", "favicon_url") != nil {
		changed = moveYAMLNodeValue(root, server, []string{"web", "favicon_url"}, []string{"branding", "favicon"}) || changed
	}
	for _, pair := range [][2]string{{"favicon", "favicon"}, {"logo", "logo"}} {
		if yamlNodeAt(server, "web", "ui", pair[0]) != nil {
			changed = moveYAMLNodeValue(root, server, []string{"web", "ui", pair[0]}, []string{"branding", pair[1]}) || changed
		}
	}
	for _, pair := range [][2]string{{"title", "title"}, {"description", "description"}} {
		if value := yamlNodeAt(server, pair[0]); value != nil {
			changed = moveYAMLNodeValue(root, server, []string{pair[0]}, []string{"branding", pair[1]}) || changed
		}
	}
	for _, pair := range [][2]string{{"default_title", "title"}, {"default_description", "description"}} {
		if value := yamlNodeAt(server, "seo", pair[0]); value != nil {
			changed = moveYAMLNodeValue(root, server, []string{"seo", pair[0]}, []string{"branding", pair[1]}) || changed
		}
	}
	for _, pair := range [][2]string{{"image", "og_image"}, {"description", "opengraph_description"}} {
		if value := yamlNodeAt(server, "seo", "opengraph", pair[0]); value != nil {
			if pair[1] == "og_image" {
				changed = moveYAMLNodeValue(root, server, []string{"seo", "opengraph", pair[0]}, []string{"seo", "og_image"}) || changed
			} else {
				changed = deleteYAMLNodePath(server, "seo", "opengraph", pair[0]) || changed
			}
		}
	}
	if value := yamlNodeAt(server, "seo", "twitter", "site"); value != nil {
		changed = moveYAMLNodeValue(root, server, []string{"seo", "twitter", "site"}, []string{"seo", "twitter_handle"}) || changed
	}
	for _, path := range [][]string{{"seo", "enabled"}, {"seo", "sitemap", "enabled"}, {"seo", "feed", "enabled"}, {"admin", "path"}, {"admin", "password"}, {"admin", "token"}, {"admin", "username"}, {"admin", "two_factor"}, {"branding", "theme_color"}, {"branding", "source_code_url"}} {
		changed = deleteYAMLNodePath(server, path...) || changed
	}
	for _, pair := range [][2]string{{"logo_url", "logo"}, {"favicon_url", "favicon"}, {"primary_color", "accent"}} {
		if yamlNodeAt(server, "branding", pair[0]) != nil {
			destination := []string{"branding", pair[1]}
			if pair[1] == "accent" {
				destination = []string{"web", "ui", "accent"}
			}
			changed = moveYAMLNodeValue(root, server, []string{"branding", pair[0]}, destination) || changed
		}
	}
	if yamlNodeAt(server, "admin", "email") != nil {
		changed = moveYAMLNodeValue(root, server, []string{"admin", "email"}, []string{"contact", "admin", "email"}) || changed
	}
	if yamlNodeAt(server, "https_port") != nil {
		port := yamlNodeAt(server, "port")
		https := yamlNodeAt(server, "https_port")
		if port != nil && port.Kind == yaml.ScalarNode && https.Kind == yaml.ScalarNode {
			if portNumber, portErr := strconv.Atoi(strings.TrimSpace(port.Value)); portErr == nil {
				if httpsNumber, httpsErr := strconv.Atoi(strings.TrimSpace(https.Value)); httpsErr == nil && httpsNumber > 0 {
					port.Value = strconv.Itoa(portNumber) + "," + strconv.Itoa(httpsNumber)
					port.Tag = "!!str"
					port.Style = yaml.DoubleQuotedStyle
				}
			}
		}
		changed = deleteYAMLNodePath(server, "https_port") || changed
	}
	return changed
}

func moveLegacyPageContent(root, server *yaml.Node, page string, body *yaml.Node) bool {
	content := legacyContentNode("md", cloneYAMLNode(body))
	changed := setYAMLNodeValue(root, []string{"branding", "content", page}, content)
	return deleteYAMLNodePath(server, "pages", page, "content") || changed
}

func legacyContentNode(format string, body *yaml.Node) *yaml.Node {
	return &yaml.Node{
		Kind: yaml.MappingNode,
		Tag:  "!!map",
		Content: []*yaml.Node{
			{Kind: yaml.ScalarNode, Tag: "!!str", Value: "format"},
			{Kind: yaml.ScalarNode, Tag: "!!str", Value: format},
			{Kind: yaml.ScalarNode, Tag: "!!str", Value: "body"},
			body,
		},
	}
}

func cloneYAMLNode(node *yaml.Node) *yaml.Node {
	if node == nil {
		return nil
	}
	clone := *node
	clone.Content = make([]*yaml.Node, len(node.Content))
	for index, child := range node.Content {
		clone.Content[index] = cloneYAMLNode(child)
	}
	return &clone
}

func migrateLegacySecurityNode(root, server *yaml.Node) bool {
	changed := false
	for _, pair := range [][2]string{{"hsts", "enabled"}, {"hsts_max_age", "max_age_seconds"}} {
		if yamlNodeAt(server, "security_headers", pair[0]) != nil {
			changed = moveYAMLNodeValue(root, server, []string{"security_headers", pair[0]}, []string{"web", "hsts", pair[1]}) || changed
		}
	}
	if headers := yamlNodeAt(server, "security_headers"); headers != nil && headers.Kind == yaml.MappingNode {
		for index := len(headers.Content) - 2; index >= 0; index -= 2 {
			if headers.Content[index].Value != "hsts" && headers.Content[index].Value != "hsts_max_age" {
				headers.Content = append(headers.Content[:index], headers.Content[index+2:]...)
				changed = true
			}
		}
	}
	if csrf := yamlNodeAt(server, "security", "csrf"); csrf != nil {
		changed = moveYAMLNodeValue(root, server, []string{"security", "csrf"}, []string{"web", "csrf"}) || changed
	}
	if hsts := yamlNodeAt(server, "security", "hsts"); hsts != nil {
		changed = moveYAMLNodeValue(root, server, []string{"security", "hsts"}, []string{"web", "hsts"}) || changed
	}
	if nel := yamlNodeAt(server, "security", "nel"); nel != nil && nel.Kind == yaml.MappingNode {
		for index := len(nel.Content) - 2; index >= 0; index -= 2 {
			key := nel.Content[index].Value
			changed = moveYAMLNodeValue(root, server, []string{"security", "nel", key}, []string{"web", "headers", "nel_" + key}) || changed
		}
	}
	if headers := yamlNodeAt(server, "security", "headers"); headers != nil && headers.Kind == yaml.MappingNode {
		clearSiteData := yamlNodeAt(headers, "clear_site_data")
		if clearSiteData != nil && clearSiteData.Kind == yaml.MappingNode {
			for index := len(clearSiteData.Content) - 2; index >= 0; index -= 2 {
				key := clearSiteData.Content[index].Value
				changed = moveYAMLNodeValue(root, server, []string{"security", "headers", "clear_site_data", key}, []string{"web", "headers", "clear_site_data_" + key}) || changed
			}
		}
		changed = deleteYAMLNodePath(server, "security", "headers") || changed
	}
	return changed
}

func moveYAMLNodeValue(root, source *yaml.Node, sourcePath, destinationPath []string) bool {
	value := yamlNodeAt(source, sourcePath...)
	if value == nil {
		return false
	}
	setYAMLNodeValue(root, destinationPath, value)
	return deleteYAMLNodePath(source, sourcePath...)
}

func normalizeLegacyLogsNode(root, logs *yaml.Node) {
	if logs == nil || logs.Kind != yaml.MappingNode {
		return
	}
	if loki := yamlNodeAt(logs, "loki"); loki != nil {
		normalizeLegacyLokiNode(loki)
		setYAMLNodeValue(root, []string{"metrics", "loki"}, loki)
		deleteYAMLNodePath(logs, "loki")
	}
}

func normalizeLegacyMetricsNode(root, metrics *yaml.Node) {
	if metrics == nil || metrics.Kind != yaml.MappingNode {
		return
	}
	auth := yamlNodeAt(metrics, "auth")
	tokens := yamlNodeAt(auth, "tokens")
	if tokens != nil && tokens.Kind == yaml.MappingNode {
		for _, service := range []string{"prometheus", "grafana", "loki"} {
			if token := yamlNodeAt(tokens, service); token != nil {
				path := []string{"metrics", service, "token"}
				if service == "loki" {
					path = []string{"metrics", "loki", "token", "pull"}
				}
				setYAMLNodeValue(root, path, token)
				deleteYAMLNodePath(tokens, service)
			}
		}
		if len(tokens.Content) == 0 {
			deleteYAMLNodePath(auth, "tokens")
		}
		if auth != nil && len(auth.Content) == 0 {
			deleteYAMLNodePath(metrics, "auth")
		}
	}
	if loki := yamlNodeAt(metrics, "loki"); loki != nil {
		normalizeLegacyLokiNode(loki)
	}
}

func normalizeLegacyLokiNode(loki *yaml.Node) {
	if loki == nil || loki.Kind != yaml.MappingNode {
		return
	}
	for _, pair := range [][2]string{{"push_url", "url"}, {"tenant_id", "tenant"}, {"auth_bearer_token", "token.push"}} {
		value := yamlNodeAt(loki, pair[0])
		if value == nil {
			continue
		}
		path := strings.Split(pair[1], ".")
		setYAMLNodeValue(loki, path, value)
		deleteYAMLNodePath(loki, pair[0])
	}
	if token := yamlNodeAt(loki, "token"); token != nil && token.Kind == yaml.ScalarNode {
		setYAMLNodeValue(loki, []string{"token", "push"}, token)
		deleteYAMLNodePath(loki, "token")
	}
}

func normalizeLegacyNotifyNode(notify *yaml.Node) {
	if notify == nil || notify.Kind != yaml.MappingNode {
		return
	}
	if email := yamlNodeAt(notify, "email"); email != nil {
		normalizeLegacyNotifyEmailNode(email)
	}
}

func normalizeLegacyNotifyEmailNode(email *yaml.Node) {
	if email == nil || email.Kind != yaml.MappingNode {
		return
	}
	if smtp := yamlNodeAt(email, "smtp"); smtp != nil && smtp.Kind == yaml.MappingNode {
		for _, pair := range [][2]string{{"host", "smtp_host"}, {"port", "smtp_port"}, {"username", "smtp_username"}, {"tls", "smtp_tls"}, {"password", "smtp_password"}} {
			if value := yamlNodeAt(smtp, pair[0]); value != nil {
				setYAMLNodeValue(email, []string{pair[1]}, value)
			}
		}
		deleteYAMLNodePath(email, "smtp")
	}
	if from := yamlNodeAt(email, "from"); from != nil && from.Kind == yaml.MappingNode {
		for _, pair := range [][2]string{{"name", "from_name"}, {"email", "from_email"}} {
			if value := yamlNodeAt(from, pair[0]); value != nil {
				setYAMLNodeValue(email, []string{pair[1]}, value)
			}
		}
		deleteYAMLNodePath(email, "from")
	}
}

func setYAMLNodeValue(root *yaml.Node, path []string, value *yaml.Node) bool {
	if len(path) == 0 {
		return false
	}
	parent := root
	for _, key := range path[:len(path)-1] {
		child := yamlNodeAt(parent, key)
		if child == nil {
			child = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			parent.Content = append(parent.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, child)
		}
		if child.Kind != yaml.MappingNode {
			return false
		}
		parent = child
	}
	key := path[len(path)-1]
	for index := 0; index+1 < len(parent.Content); index += 2 {
		if parent.Content[index].Value == key {
			if parent.Content[index+1].Kind == yaml.MappingNode && value.Kind == yaml.MappingNode {
				mergeYAMLNodeMappings(parent.Content[index+1], value)
			}
			return false
		}
	}
	parent.Content = append(parent.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, value)
	return true
}

func mergeYAMLNodeMappings(destination, source *yaml.Node) {
	for index := 0; index+1 < len(source.Content); index += 2 {
		key := source.Content[index].Value
		current := yamlNodeAt(destination, key)
		if current == nil {
			destination.Content = append(destination.Content, source.Content[index], source.Content[index+1])
		} else if current.Kind == yaml.MappingNode && source.Content[index+1].Kind == yaml.MappingNode {
			mergeYAMLNodeMappings(current, source.Content[index+1])
		}
	}
}

func normalizeLegacyLoggingNode(logging *yaml.Node) {
	if logging == nil || logging.Kind != yaml.MappingNode {
		return
	}
	for index := len(logging.Content) - 2; index >= 0; index -= 2 {
		if logging.Content[index].Value != "access_format" {
			continue
		}
		setYAMLNodeValue(logging, []string{"access", "type"}, logging.Content[index+1])
		logging.Content = append(logging.Content[:index], logging.Content[index+2:]...)
	}
	for index := 0; index+1 < len(logging.Content); index += 2 {
		entry := logging.Content[index+1]
		if entry.Kind != yaml.MappingNode {
			continue
		}
		for fieldIndex := len(entry.Content) - 2; fieldIndex >= 0; fieldIndex -= 2 {
			field := entry.Content[fieldIndex].Value
			if field == "format" || field == "filename" {
				newName := "type"
				if field == "filename" {
					newName = "file"
				}
				setYAMLNodeValue(entry, []string{newName}, entry.Content[fieldIndex+1])
				entry.Content = append(entry.Content[:fieldIndex], entry.Content[fieldIndex+2:]...)
			}
		}
	}
}

func normalizeLegacyLogKindsNode(logging *yaml.Node) bool {
	if logging == nil || logging.Kind != yaml.MappingNode {
		return false
	}
	changed := false
	for index := 0; index+1 < len(logging.Content); index += 2 {
		kind := logging.Content[index].Value
		if kind == "defaults" || kind == "level" || kind == "rotate" || kind == "keep" {
			continue
		}
		entry := logging.Content[index+1]
		if entry.Kind != yaml.MappingNode {
			continue
		}
		for fieldIndex := len(entry.Content) - 2; fieldIndex >= 0; fieldIndex -= 2 {
			field := entry.Content[fieldIndex].Value
			if field != "format" && field != "filename" {
				continue
			}
			newName := "type"
			if field == "filename" {
				newName = "file"
			}
			setYAMLNodeValue(entry, []string{newName}, entry.Content[fieldIndex+1])
			entry.Content = append(entry.Content[:fieldIndex], entry.Content[fieldIndex+2:]...)
			changed = true
		}
	}
	return changed
}

func extractLegacySecrets(data []byte) (map[string]any, error) {
	root := map[string]any{}
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, err
	}
	if root == nil {
		return map[string]any{}, nil
	}
	// Canonical top-level sections are translated to the runtime layout before
	// secrets are collected, so both layouts use the same extraction rules.
	normalizeCanonicalConfigLayout(root)
	secrets := map[string]any{}
	for _, path := range legacySecretPaths {
		value, exists := nestedValue(root, path...)
		if strings.Join(path, ".") == "server.ssl.letsencrypt.dns_credentials" {
			credentials, ok := value.(map[string]any)
			if ok {
				filtered := make(map[string]any, len(credentials))
				for name, credential := range credentials {
					if name != dnsUpdateTSIGFileKey {
						filtered[name] = credential
					}
				}
				value = filtered
			}
		}
		if !exists || !hasSecretValue(value) {
			continue
		}
		setNestedValue(secrets, value, path...)
	}
	for _, path := range [][]string{{"server", "database", "url"}, {"server", "cache", "url"}} {
		value, exists := nestedValue(root, path...)
		url, ok := value.(string)
		if exists && ok && databaseURLHasCredential(url) {
			setNestedValue(secrets, url, path...)
		}
	}
	if tokens, exists := nestedValue(root, "server", "metrics", "auth", "tokens"); exists && hasSecretValue(tokens) {
		setNestedValue(secrets, tokens, "server", "metrics", "auth", "tokens")
	}
	if contacts, ok := nestedValue(root, "server", "contact"); ok {
		if roles, ok := contacts.(map[string]any); ok {
			for role, value := range roles {
				contact, ok := value.(map[string]any)
				if !ok {
					continue
				}
				webhooks, exists := contact["webhooks"]
				if exists && hasSecretValue(webhooks) {
					setNestedValue(secrets, webhooks, "server", "contact", role, "webhooks")
				}
			}
		}
	}
	return secrets, nil
}

func configFilesContainLegacySecrets(configPath string) (bool, error) {
	paths := []string{configPath}
	dropins, err := readDropins(resolveServerDropinDir(filepath.Dir(configPath)))
	if err != nil {
		return false, err
	}
	for _, dropin := range dropins {
		paths = append(paths, dropin.path)
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return false, fmt.Errorf("read %s while checking legacy credentials: %w", path, err)
		}
		secrets, err := extractLegacySecrets(data)
		if err != nil {
			return false, fmt.Errorf("parse %s while checking legacy credentials: %w", path, err)
		}
		if len(secrets) > 0 {
			return true, nil
		}
	}
	return false, nil
}

func removeLegacySecretsFromConfigFiles(configPath string) error {
	paths := []string{configPath}
	dropins, err := readDropins(resolveServerDropinDir(filepath.Dir(configPath)))
	if err != nil {
		return err
	}
	for _, dropin := range dropins {
		paths = append(paths, dropin.path)
	}
	warnedReadOnly := false
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read %s: %w", path, err)
		}
		var document yaml.Node
		if err := yaml.Unmarshal(data, &document); err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
		if len(document.Content) == 0 || !deleteLegacySecretNodes(document.Content[0]) {
			continue
		}
		backupPath := path + ".bak"
		if err := writePrivateFileAtomically(backupPath, data); err != nil {
			if !warnedReadOnly {
				log.Printf("WARN configuration file is not writable; legacy credentials remain in place for this start: %s", path)
				warnedReadOnly = true
			}
			continue
		}
		var output bytes.Buffer
		encoder := yaml.NewEncoder(&output)
		encoder.SetIndent(2)
		err = encoder.Encode(&document)
		closeErr := encoder.Close()
		if err == nil {
			err = closeErr
		}
		if err != nil {
			return fmt.Errorf("marshal %s: %w", path, err)
		}
		if err := writePrivateFileAtomically(path, output.Bytes()); err != nil {
			if !warnedReadOnly {
				log.Printf("WARN configuration file is not writable; legacy credentials remain in place for this start: %s", path)
				warnedReadOnly = true
			}
			continue
		}
	}
	return nil
}

func deleteLegacySecretNodes(root *yaml.Node) bool {
	changed := false
	paths := append([][]string{}, legacySecretPaths...)
	paths = append(paths,
		[]string{"security", "encryption_key"}, []string{"security", "encryption_key_version"},
		[]string{"cache", "password"}, []string{"page", "contact", "captcha_secret_key"},
		[]string{"db", "password"}, []string{"db", "token"},
		[]string{"notify", "email", "smtp_password"},
		[]string{"backup", "encryption", "password"},
		[]string{"page", "contact", "captcha_secret_key"},
		[]string{"metrics", "auth", "tokens"},
		[]string{"server", "metrics", "auth", "tokens"},
	)
	paths = slices.DeleteFunc(paths, func(path []string) bool {
		return strings.Join(path, ".") == "server.ssl.letsencrypt.dns_credentials"
	})
	for _, path := range paths {
		changed = deleteYAMLNodePath(root, path...) || changed
	}
	for _, path := range [][]string{{"server", "database", "url"}, {"server", "cache", "url"}, {"db", "url"}, {"cache", "url"}} {
		value := yamlNodeAt(root, path...)
		if value != nil && value.Kind == yaml.ScalarNode && databaseURLHasCredential(value.Value) {
			changed = deleteYAMLNodePath(root, path...) || changed
		}
	}
	for _, service := range []string{"prometheus", "grafana"} {
		changed = deleteYAMLNodePath(root, "metrics", service, "token") || changed
	}
	changed = deleteYAMLNodePath(root, "metrics", "loki", "token", "pull") || changed
	changed = deleteYAMLMapExcept(root, []string{"server", "ssl", "letsencrypt", "dns_credentials"}, dnsUpdateTSIGFileKey) || changed
	changed = deleteYAMLMapExcept(root, []string{"ssl", "letsencrypt", "dns_credentials"}, dnsUpdateTSIGFileKey) || changed
	for _, role := range []string{"admin", "security", "abuse", "general"} {
		changed = deleteYAMLNodePath(root, "contact", role, "webhooks") || changed
		changed = deleteYAMLNodePath(root, "server", "contact", role, "webhooks") || changed
		roleNode := yamlNodeAt(root, "contact", role)
		changed = deleteYAMLWebhookFields(roleNode) || changed
	}
	return changed
}

func deleteYAMLMapExcept(root *yaml.Node, path []string, keep string) bool {
	value := yamlNodeAt(root, path...)
	if value == nil || value.Kind != yaml.MappingNode {
		return false
	}
	changed := false
	for index := len(value.Content) - 2; index >= 0; index -= 2 {
		if value.Content[index].Value != keep {
			value.Content = append(value.Content[:index], value.Content[index+2:]...)
			changed = true
		}
	}
	return changed
}

func yamlNodeAt(root *yaml.Node, path ...string) *yaml.Node {
	current := root
	for _, key := range path {
		if current == nil || current.Kind != yaml.MappingNode {
			return nil
		}
		var next *yaml.Node
		for index := 0; index+1 < len(current.Content); index += 2 {
			if current.Content[index].Value == key {
				next = current.Content[index+1]
				break
			}
		}
		current = next
	}
	return current
}

func deleteYAMLNodePath(root *yaml.Node, path ...string) bool {
	if len(path) == 0 || root == nil || root.Kind != yaml.MappingNode {
		return false
	}
	parent := yamlNodeAt(root, path[:len(path)-1]...)
	if parent == nil || parent.Kind != yaml.MappingNode {
		return false
	}
	for index := 0; index+1 < len(parent.Content); index += 2 {
		if parent.Content[index].Value == path[len(path)-1] {
			parent.Content = append(parent.Content[:index], parent.Content[index+2:]...)
			return true
		}
	}
	return false
}

func deleteYAMLWebhookFields(role *yaml.Node) bool {
	if role == nil || role.Kind != yaml.MappingNode {
		return false
	}
	changed := false
	for index := len(role.Content) - 2; index >= 0; index -= 2 {
		if strings.HasPrefix(role.Content[index].Value, "webhooks_") {
			role.Content = append(role.Content[:index], role.Content[index+2:]...)
			changed = true
		}
	}
	return changed
}

func nestedValue(root map[string]any, path ...string) (any, bool) {
	var value any = root
	for _, key := range path {
		current, ok := value.(map[string]any)
		if !ok {
			return nil, false
		}
		value, ok = current[key]
		if !ok {
			return nil, false
		}
	}
	return value, true
}

func setNestedValue(root map[string]any, value any, path ...string) {
	current := root
	for _, key := range path[:len(path)-1] {
		nested, ok := current[key].(map[string]any)
		if !ok {
			nested = map[string]any{}
			current[key] = nested
		}
		current = nested
	}
	current[path[len(path)-1]] = value
}

func deleteNestedValue(root map[string]any, path ...string) bool {
	if len(path) == 0 {
		return false
	}
	current := root
	for _, key := range path[:len(path)-1] {
		nested, ok := current[key].(map[string]any)
		if !ok {
			return false
		}
		current = nested
	}
	if _, exists := current[path[len(path)-1]]; !exists {
		return false
	}
	delete(current, path[len(path)-1])
	return true
}

func hasSecretValue(value any) bool {
	switch value := value.(type) {
	case string:
		return strings.TrimSpace(value) != ""
	case map[string]any:
		for _, nested := range value {
			if hasSecretValue(nested) {
				return true
			}
		}
	case []any:
		for _, nested := range value {
			if hasSecretValue(nested) {
				return true
			}
		}
	default:
		return value != nil && !reflect.ValueOf(value).IsZero()
	}
	return false
}
