package config

const nodeConfigHeader = "# Base configuration. Files in server.d/ override it, credentials are in secrets.yml; see docs/configuration.md.\n"

var nodeServerKeys = map[string]bool{
	"port": true, "address": true, "fqdn": true, "mode": true, "api_version": true,
	"baseurl": true, "pidfile": true, "daemonize": true, "debug": true, "database": true,
	"cache": true, "branding": true, "notifications": true, "ssl": true, "trusted_proxies": true, "i2p": true,
}

var nodeRootKeys = map[string]bool{
	"branding": true, "notify": true, "db": true, "cache": true, "i2p": true,
}

func mergeMissingConfigMap(destination, source map[string]any) {
	for key, value := range source {
		sourceMap, sourceIsMap := value.(map[string]any)
		if !sourceIsMap {
			if _, exists := destination[key]; !exists {
				destination[key] = value
			}
			continue
		}
		destinationMap, destinationIsMap := destination[key].(map[string]any)
		if !destinationIsMap {
			if _, exists := destination[key]; exists {
				continue
			}
			destinationMap = map[string]any{}
			destination[key] = destinationMap
		}
		mergeMissingConfigMap(destinationMap, sourceMap)
	}
}

func normalizeRuntimeConfigLayout(values map[string]any) {
	server, ok := values["server"].(map[string]any)
	if !ok {
		return
	}
	sections := map[string]string{
		"cache": "cache", "ssl": "ssl", "database": "db", "rate_limit": "limit",
		"logs": "log", "update": "update", "scheduler": "scheduler", "backup": "backup",
		"restore": "restore", "tor": "tor", "i2p": "i2p", "healthz": "healthz",
		"metrics": "metrics", "compliance": "compliance", "maintenance": "maintenance",
		"security": "security", "i18n": "i18n", "privacy": "privacy", "contact": "contact",
		"notifications": "notify", "pages": "page", "trusted_proxies": "proxy",
		"tokens": "token", "branding": "branding", "tracking": "tracking", "seo": "seo",
		"geoip": "geoip",
	}
	for nestedName, canonicalName := range sections {
		nested, exists := server[nestedName]
		if !exists {
			continue
		}
		canonical, ok := values[canonicalName].(map[string]any)
		if !ok {
			canonical = map[string]any{}
			values[canonicalName] = canonical
		}
		if nestedMap, ok := nested.(map[string]any); ok {
			mergeConfigMap(canonical, nestedMap)
		} else {
			values[canonicalName] = nested
		}
		delete(server, nestedName)
	}
	if proxy, ok := values["proxy"].(map[string]any); ok {
		for _, pair := range [][2]string{{"additional", "trusted"}, {"client_ip_header", "ip_header"}} {
			if value, exists := proxy[pair[0]]; exists {
				if _, canonicalExists := proxy[pair[1]]; !canonicalExists {
					proxy[pair[1]] = value
				}
				delete(proxy, pair[0])
			}
		}
	}
	for _, key := range []string{"cors", "csrf"} {
		value, exists := server[key]
		if !exists {
			continue
		}
		web, ok := values["web"].(map[string]any)
		if !ok {
			web = map[string]any{}
			values["web"] = web
		}
		web[key] = value
		delete(server, key)
	}
	if legacy, ok := server["logging"].(map[string]any); ok {
		logging, ok := values["log"].(map[string]any)
		if !ok {
			logging = map[string]any{}
			values["log"] = logging
		}
		if value, exists := legacy["level"]; exists {
			if current, ok := logging["level"].(string); !ok || current == "" {
				logging["level"] = value
			}
		}
		if value, exists := legacy["access_format"]; exists {
			access, ok := logging["access"].(map[string]any)
			if !ok {
				access = map[string]any{}
				logging["access"] = access
			}
			if current, ok := access["type"].(string); !ok || current == "" {
				access["type"] = value
			}
		}
		delete(server, "logging")
	}
	if logging, ok := values["log"].(map[string]any); ok {
		for _, kind := range []string{"access", "server", "error", "app", "auth", "audit", "security", "debug"} {
			entry, ok := logging[kind].(map[string]any)
			if !ok {
				continue
			}
			if value, exists := entry["format"]; exists {
				entry["type"] = value
				delete(entry, "format")
			}
			if value, exists := entry["filename"]; exists {
				entry["file"] = value
				delete(entry, "filename")
			}
		}
	}
	normalizeRuntimeNotifyLayout(values)
	normalizeRuntimeBackupLayout(values)
	normalizeRuntimeMetricsTokens(values)
	normalizeRuntimeContactWebhooks(values)
	if metrics, ok := values["metrics"].(map[string]any); ok {
		if auth, ok := metrics["auth"].(map[string]any); ok {
			delete(auth, "tokens")
		}
	}
}

func normalizeRuntimeNotifyLayout(values map[string]any) {
	notify, _ := values["notify"].(map[string]any)
	email, _ := notify["email"].(map[string]any)
	smtp, _ := email["smtp"].(map[string]any)
	for _, pair := range [][2]string{{"host", "smtp_host"}, {"port", "smtp_port"}, {"username", "smtp_username"}, {"tls", "smtp_tls"}, {"password", "smtp_password"}} {
		if value, exists := smtp[pair[0]]; exists {
			email[pair[1]] = value
			delete(smtp, pair[0])
		}
	}
	if len(smtp) == 0 {
		delete(email, "smtp")
	}
	from, _ := email["from"].(map[string]any)
	for _, pair := range [][2]string{{"name", "from_name"}, {"email", "from_email"}} {
		if value, exists := from[pair[0]]; exists {
			email[pair[1]] = value
			delete(from, pair[0])
		}
	}
	if len(from) == 0 {
		delete(email, "from")
	}
}

func normalizeRuntimeBackupLayout(values map[string]any) {
	backup, _ := values["backup"].(map[string]any)
	if password, exists := backup["encryption_password"]; exists {
		encryption, _ := backup["encryption"].(map[string]any)
		if encryption == nil {
			encryption = map[string]any{}
			backup["encryption"] = encryption
		}
		encryption["password"] = password
		delete(backup, "encryption_password")
	}
}

func normalizeRuntimeMetricsTokens(values map[string]any) {
	metrics, _ := values["metrics"].(map[string]any)
	auth, _ := metrics["auth"].(map[string]any)
	if allowed, exists := auth["allow_unauthenticated"]; exists {
		metrics["allow_unauthenticated"] = allowed
		delete(auth, "allow_unauthenticated")
	}
	tokens, _ := auth["tokens"].(map[string]any)
	for _, service := range []string{"prometheus", "grafana"} {
		if value, exists := tokens[service]; exists {
			section, _ := metrics[service].(map[string]any)
			if section == nil {
				section = map[string]any{}
				metrics[service] = section
			}
			section["token"] = value
		}
	}
	if value, exists := tokens["loki"]; exists {
		loki, _ := metrics["loki"].(map[string]any)
		if loki == nil {
			loki = map[string]any{}
			metrics["loki"] = loki
		}
		credential, _ := loki["token"].(map[string]any)
		if credential == nil {
			credential = map[string]any{}
			loki["token"] = credential
		}
		credential["pull"] = value
	}
	delete(auth, "tokens")
}

func normalizeRuntimeContactWebhooks(values map[string]any) {
	contact, _ := values["contact"].(map[string]any)
	for _, role := range []string{"admin", "security", "abuse", "general"} {
		roleValues, _ := contact[role].(map[string]any)
		webhooks, _ := roleValues["webhooks"].(map[string]any)
		for transport, value := range webhooks {
			roleValues["webhooks_"+transport] = value
		}
		delete(roleValues, "webhooks")
	}
}
