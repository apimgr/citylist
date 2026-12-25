package server

func apiObject(required []string, properties map[string]interface{}) map[string]interface{} {
	return map[string]interface{}{"type": "object", "required": required, "properties": properties}
}

func apiRef(name string) map[string]interface{} {
	return map[string]interface{}{"$ref": "#/components/schemas/" + name}
}

func apiArray(name string) map[string]interface{} {
	return map[string]interface{}{"type": "array", "items": apiRef(name)}
}

func apiResponseSchemas() map[string]interface{} {
	stringSchema := map[string]string{"type": "string"}
	int32Schema := map[string]string{"type": "integer", "format": "int32"}
	int64Schema := map[string]string{"type": "integer", "format": "int64"}
	floatSchema := map[string]string{"type": "number", "format": "double"}
	boolSchema := map[string]string{"type": "boolean"}
	return map[string]interface{}{
		"Coordinates": apiObject([]string{"lat", "lon"}, map[string]interface{}{"lat": floatSchema, "lon": floatSchema}),
		"City": apiObject([]string{"id", "name", "country", "coord"}, map[string]interface{}{"id": int64Schema, "name": stringSchema, "country": stringSchema, "coord": apiRef("Coordinates")}),
		"Pagination": apiObject([]string{"page", "limit", "total", "total_pages", "has_next", "has_prev"}, map[string]interface{}{"page": int32Schema, "limit": int32Schema, "total": int64Schema, "total_pages": int32Schema, "has_next": boolSchema, "has_prev": boolSchema}),
		"CityPage": apiObject([]string{"cities", "pagination"}, map[string]interface{}{"cities": apiArray("City"), "pagination": apiRef("Pagination")}),
		"CityList": apiArray("City"),
		"NearestCity": apiObject([]string{"city", "distance", "coordinates"}, map[string]interface{}{"city": apiRef("City"), "distance": floatSchema, "coordinates": apiObject([]string{"latitude", "longitude"}, map[string]interface{}{"latitude": floatSchema, "longitude": floatSchema})}),
		"NearbyCity": apiObject([]string{"id", "name", "country", "coord", "distance"}, map[string]interface{}{"id": int64Schema, "name": stringSchema, "country": stringSchema, "coord": apiRef("Coordinates"), "distance": floatSchema}),
		"NearbyCityList": apiArray("NearbyCity"),
		"Zipcode": apiObject([]string{"zip", "city", "state", "lat", "lon"}, map[string]interface{}{"zip": stringSchema, "city": stringSchema, "state": stringSchema, "lat": floatSchema, "lon": floatSchema}),
		"ZipcodeList": apiArray("Zipcode"),
		"ZipcodePage": apiArray("Zipcode"),
		"NearbyZipcode": apiObject([]string{"zip", "city", "state", "lat", "lon", "distance_km"}, map[string]interface{}{"zip": stringSchema, "city": stringSchema, "state": stringSchema, "lat": floatSchema, "lon": floatSchema, "distance_km": floatSchema}),
		"NearbyZipcodeList": apiArray("NearbyZipcode"),
		"Stats": apiObject([]string{"total_cities", "total_countries", "version", "data_source"}, map[string]interface{}{"total_cities": int64Schema, "total_countries": int64Schema, "version": stringSchema, "data_source": stringSchema}),
		"Count": apiObject([]string{"count"}, map[string]interface{}{"count": int64Schema}),
		"APIInfo": apiObject([]string{"name", "version", "description", "endpoints"}, map[string]interface{}{"name": stringSchema, "version": stringSchema, "description": stringSchema, "endpoints": map[string]interface{}{"type": "array", "items": stringSchema}}),
		"Build": apiObject([]string{"commit", "date"}, map[string]interface{}{"commit": stringSchema, "date": stringSchema}),
		"AutoDiscoverServer": apiObject([]string{"name", "version", "build", "api_version"}, map[string]interface{}{"name": stringSchema, "version": stringSchema, "build": apiRef("Build"), "api_version": stringSchema, "domain": stringSchema}),
		"CLIBinaryVersion": apiObject([]string{"version", "sha256"}, map[string]interface{}{"version": stringSchema, "sha256": stringSchema}),
		"AutoDiscover": apiObject([]string{"server", "cli_versions"}, map[string]interface{}{"server": apiRef("AutoDiscoverServer"), "cli_versions": map[string]interface{}{"type": "object", "additionalProperties": apiRef("CLIBinaryVersion")}, "cli_min_version": stringSchema}),
		"HealthProject": apiObject([]string{"name", "tagline", "description"}, map[string]interface{}{"name": stringSchema, "tagline": stringSchema, "description": stringSchema}),
		"HealthBuild": apiRef("Build"),
		"HealthCheckEntry": apiObject([]string{"name", "status", "message"}, map[string]interface{}{"name": stringSchema, "status": stringSchema, "message": stringSchema}),
		"HealthStatEntry": apiObject([]string{"name", "value"}, map[string]interface{}{"name": stringSchema, "value": int64Schema}),
		"Health": apiObject([]string{"project", "status", "version", "go_version", "build", "uptime", "mode", "timestamp", "features", "checks", "stats"}, map[string]interface{}{"project": apiRef("HealthProject"), "status": stringSchema, "pending_restart": boolSchema, "restart_reason": map[string]interface{}{"type": "array", "items": stringSchema}, "degraded_reasons": map[string]interface{}{"type": "array", "items": stringSchema}, "version": stringSchema, "go_version": stringSchema, "build": apiRef("HealthBuild"), "uptime": stringSchema, "mode": stringSchema, "timestamp": map[string]string{"type": "string", "format": "date-time"}, "features": apiRef("HealthFeatures"), "checks": map[string]interface{}{"type": "object", "additionalProperties": stringSchema}, "stats": map[string]interface{}{"type": "object", "additionalProperties": int64Schema}}),
		"HealthFeatures": apiObject([]string{"tor", "i2p", "geoip"}, map[string]interface{}{"tor": apiRef("OverlayFeature"), "i2p": apiRef("OverlayFeature"), "geoip": stringSchema, "database": apiObject([]string{"fallback"}, map[string]interface{}{"fallback": boolSchema})}),
		"OverlayFeature": apiObject([]string{"enabled", "running", "state", "status", "hostname"}, map[string]interface{}{"enabled": boolSchema, "running": boolSchema, "state": stringSchema, "status": stringSchema, "hostname": stringSchema, "provider": stringSchema}),
		"HomepageAction": apiObject([]string{"id", "label", "url", "primary"}, map[string]interface{}{"id": stringSchema, "label": stringSchema, "url": stringSchema, "primary": boolSchema}),
		"HomepageStat": apiObject([]string{"id", "label", "value"}, map[string]interface{}{"id": stringSchema, "label": stringSchema, "value": stringSchema}),
		"HomepageItem": apiObject([]string{"id", "label", "description"}, map[string]interface{}{"id": stringSchema, "label": stringSchema, "url": stringSchema, "description": stringSchema}),
		"HomepageCommand": apiObject([]string{"id", "lang", "command"}, map[string]interface{}{"id": stringSchema, "lang": stringSchema, "command": stringSchema}),
		"HomepageSection": apiObject([]string{"id", "title", "description"}, map[string]interface{}{"id": stringSchema, "title": stringSchema, "description": stringSchema, "items": apiArray("HomepageItem"), "commands": apiArray("HomepageCommand")}),
		"Homepage": apiObject([]string{"title", "description", "actions", "stats", "sections"}, map[string]interface{}{"title": stringSchema, "description": stringSchema, "badge": apiRef("HomepageBadge"), "lead_component": stringSchema, "actions": apiArray("HomepageAction"), "stats": apiArray("HomepageStat"), "sections": apiArray("HomepageSection")}),
		"HomepageBadge": apiObject([]string{"label", "status"}, map[string]interface{}{"label": stringSchema, "status": stringSchema}),
		"PageDocument": apiObject([]string{"title", "content", "format"}, map[string]interface{}{"title": stringSchema, "content": stringSchema, "format": stringSchema}),
		"HelpDocument": apiObject([]string{"title", "content", "format", "pages"}, map[string]interface{}{"title": stringSchema, "content": stringSchema, "format": stringSchema, "pages": apiArray("HelpPage")}),
		"HelpPage": apiObject([]string{"title", "path"}, map[string]interface{}{"title": stringSchema, "path": stringSchema}),
		"DPO": apiObject([]string{"name", "email", "privacy_url"}, map[string]interface{}{"name": stringSchema, "email": stringSchema, "privacy_url": stringSchema}),
		"SecurityPolicy": apiObject([]string{"policy"}, map[string]interface{}{"policy": stringSchema}),
		"SecurityThanks": apiObject([]string{"entries"}, map[string]interface{}{"entries": apiArray("SecurityThanksEntry")}),
		"SecurityThanksEntry": apiObject([]string{"credit", "date", "severity"}, map[string]interface{}{"credit": stringSchema, "date": stringSchema, "severity": stringSchema}),
		"SecurityDocument": apiObject([]string{"contacts", "expires", "pgp", "policy_url", "thanks_url"}, map[string]interface{}{"contacts": apiArray("SecurityContact"), "expires": stringSchema, "pgp": apiRef("PGPInfo"), "policy_url": stringSchema, "thanks_url": stringSchema, "report_url": stringSchema}),
		"SecurityContact": apiObject([]string{"type", "value", "href"}, map[string]interface{}{"type": stringSchema, "value": stringSchema, "href": stringSchema}),
		"PGPInfo": apiObject([]string{"available"}, map[string]interface{}{"available": boolSchema, "url": stringSchema, "fingerprint": stringSchema}),
	}
}
