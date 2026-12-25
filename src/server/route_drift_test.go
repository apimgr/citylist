package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/apimgr/citylist/src/mode"
	graphqlschema "github.com/apimgr/citylist/src/graphql"
	swaggertheme "github.com/apimgr/citylist/src/swagger"
	"github.com/go-chi/chi/v5"
)

type routeInventory struct {
	routes   map[string]struct{}
	prefixes map[string]struct{}
}

var (
	markdownPathPattern = regexp.MustCompile("`([^`]+)`")
	methodListPattern   = regexp.MustCompile(`^(GET|POST|PUT|PATCH|DELETE)([ \t]*[/,][ \t]*(GET|POST|PUT|PATCH|DELETE))*$`)
	pathParameter       = regexp.MustCompile(`\{[^/}]+\}`)
	optionalPathPart    = regexp.MustCompile(`\[(/[^\]]+)\]`)
)

func TestRouteInventoryDrift(t *testing.T) {
	_, sourceFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate route drift test source")
	}
	projectRoot := filepath.Clean(filepath.Join(filepath.Dir(sourceFile), "../.."))
	aiContent, err := os.ReadFile(filepath.Join(projectRoot, "AI.md"))
	if err != nil {
		t.Fatalf("read AI.md route inventory: %v", err)
	}
	ideaContent, err := os.ReadFile(filepath.Join(projectRoot, "IDEA.md"))
	if err != nil {
		t.Fatalf("read IDEA.md route inventory: %v", err)
	}
	templateInventory, templateIssues := parseRouteInventory(string(aiContent), "AI.md", 0, true)
	if len(templateIssues) > 0 {
		t.Fatalf("malformed AI.md route inventory: %s", strings.Join(templateIssues, "; "))
	}
	ideaSection, ideaLine, found := parseIDEARouteInventory(string(ideaContent))
	if !found {
		t.Fatal("IDEA.md is missing its ### API routes inventory")
	}
	ideaPageSection, pageLine, found := parseIDEAPageInventory(string(ideaContent))
	if !found {
		t.Fatal("IDEA.md is missing its ### Page routes inventory")
	}
	if issues := validateIDEAPageInventory(string(ideaContent), pageLine); len(issues) > 0 {
		t.Fatalf("malformed IDEA.md page inventory: %s", strings.Join(issues, "; "))
	}
	ideaInventory, ideaIssues := parseRouteInventory(ideaSection, "IDEA.md", ideaLine, false)
	if len(ideaIssues) > 0 {
		t.Fatalf("malformed IDEA.md API inventory: %s", strings.Join(ideaIssues, "; "))
	}
	ideaPageInventory, pageIssues := parseRouteInventory(ideaPageSection, "IDEA.md", pageLine, false)
	if len(pageIssues) > 0 {
		t.Fatalf("malformed IDEA.md page inventory: %s", strings.Join(pageIssues, "; "))
	}
	contract := mergeRouteInventories(templateInventory, ideaInventory, ideaPageInventory)
	if len(contract.routes) == 0 {
		t.Fatal("AI.md and IDEA.md route inventories contain no methoded routes")
	}
	for key := range ideaPageInventory.routes {
		if !routeSetContains(contract.routes, key) {
			t.Errorf("IDEA.md page route %s is missing from the merged route inventory", key)
		}
	}

	srv := testServer(t)
	operationIDs := make(map[string]string)
	for _, route := range srv.apiRoutes {
		if previous, exists := operationIDs[route.OperationID]; exists {
			t.Errorf("API route %s %s and %s share operationId %q", previous, route.Method, route.Path, route.OperationID)
		}
		operationIDs[route.OperationID] = route.Path
	}
	registered := routeInventory{routes: make(map[string]struct{}), prefixes: make(map[string]struct{})}
	if err := chi.Walk(srv.router, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if method == "ALL" {
			registered.prefixes[normalizeRoutePath(route)] = struct{}{}
			return nil
		}
		registered.routes[routeKey(method, route)] = struct{}{}
		return nil
	}); err != nil {
		t.Fatalf("walk router: %v", err)
	}
	for _, page := range serverPageRegistry {
		key := routeKey(http.MethodGet, page.Path)
		if !routeSetContains(registered.routes, key) {
			t.Errorf("registered page %s is missing its GET router route", page.Path)
		}
	}
	for prefix := range contract.prefixes {
		count := 0
		for key := range registered.routes {
			_, route := splitRouteKey(key)
			if strings.HasPrefix(route, strings.TrimSuffix(prefix, "*")) {
				count++
				matched := false
				for expected := range contract.routes {
					if routeKeyMatches(expected, key) {
						matched = true
						break
					}
				}
				if !matched {
					t.Errorf("%s is registered under prefix %s but missing from the explicit route inventory", key, prefix)
				}
			}
		}
		if count == 0 {
			t.Errorf("route prefix %s is declared in AI.md but has no registered routes", prefix)
		}
	}

	for key := range contract.routes {
		method, route := splitRouteKey(key)
		if isRegistryMatchedRoute(method, route) {
			continue
		}
		if isOptionalUnconfiguredRoute(route, srv) {
			continue
		}
		if !routeSetContains(registered.routes, key) {
			t.Errorf("%s %s is in the AI.md/IDEA.md inventory but missing from the router", method, route)
		}
	}
	for key := range registered.routes {
		method, route := splitRouteKey(key)
		if method == http.MethodHead || isUntrackedSupportingRoute(route) {
			continue
		}
		if !routeSetContains(contract.routes, key) {
			t.Errorf("%s %s is registered in the router but missing from AI.md and IDEA.md inventories", method, route)
		}
	}

	openAPI := openAPIPathsFromRegistry(srv.apiRoutes, "/api/v1", "en", srv.cfg.CLI.BinaryDownload.RequireAuth)
	openAPIRoutes := make(map[string]struct{})
	for route, rawOperations := range openAPI {
		if strings.HasSuffix(route, ".txt") && !strings.HasSuffix(route, "/server/healthz.txt") {
			t.Errorf("OpenAPI representation path %s must not be inventoried separately", route)
		}
		operations, ok := rawOperations.(map[string]interface{})
		if !ok {
			t.Errorf("OpenAPI route %s has invalid operation data %T", route, rawOperations)
			continue
		}
		for method := range operations {
			if method == strings.ToLower(http.MethodHead) || method == strings.ToLower(http.MethodOptions) {
				t.Errorf("OpenAPI route %s includes implicit method %s", route, strings.ToUpper(method))
			}
			openAPIRoutes[routeKey(strings.ToUpper(method), route)] = struct{}{}
		}
	}
	for key := range contract.routes {
		method, route := splitRouteKey(key)
		if !isAPIRoute(route) || isInternalRoute(route) || isOptionalUnconfiguredRoute(route, srv) {
			continue
		}
		if !routeSetContains(openAPIRoutes, key) {
			t.Errorf("%s %s is an API route in the AI.md/IDEA.md inventory but missing from OpenAPI", method, route)
		}
	}
	for key := range openAPIRoutes {
		method, route := splitRouteKey(key)
		if isInternalRoute(route) {
			t.Errorf("internal route %s %s must not appear in OpenAPI", method, route)
			continue
		}
		if !isAPIRoute(route) {
			t.Errorf("page route %s %s must not appear in OpenAPI", method, route)
			continue
		}
		if !routeSetContains(contract.routes, key) {
			t.Errorf("OpenAPI route %s %s is missing from AI.md and IDEA.md inventories", method, route)
		}
	}
}

func TestServeOpenAPISnapshotAppliesRuntimeFilters(t *testing.T) {
	snapshot := []byte(`{"openapi":"3.0.0","info":{"title":"snapshot","version":"snapshot"},"paths":{"/api/v1/public":{"get":{"operationId":"getPublic"}},"/api/v1/operator":{"get":{"operationId":"getOperator","x-listed":false}},"/api/v1/optional":{"get":{"operationId":"getOptional","x-mounted-when":"feature.enabled"}}}}`)
	served, err := serveOpenAPISnapshot(snapshot, "v3", "https://example.test", "1.2.3", "API", "Description", map[string]bool{"feature.enabled": false})
	if err != nil {
		t.Fatalf("serve embedded OpenAPI snapshot: %v", err)
	}
	var document struct {
		Info struct {
			Title   string `json:"title"`
			Version string `json:"version"`
		} `json:"info"`
		Paths map[string]map[string]map[string]any `json:"paths"`
	}
	if err := json.Unmarshal(served, &document); err != nil {
		t.Fatalf("decode served OpenAPI snapshot: %v", err)
	}
	if document.Info.Title != "API" || document.Info.Version != "1.2.3" {
		t.Fatalf("served info = %#v", document.Info)
	}
	if _, exists := document.Paths["/api/v3/public"]; !exists {
		t.Fatal("versioned public route was not retained and remapped")
	}
	if _, exists := document.Paths["/api/v3/operator"]; exists {
		t.Fatal("operator-only route was included in the served document")
	}
	if _, exists := document.Paths["/api/v3/optional"]; exists {
		t.Fatal("disabled optional route was included in the served document")
	}
}

func TestCommittedOpenAPISnapshotMatchesRegistry(t *testing.T) {
	srv := testServer(t)
	var snapshot struct {
		Paths map[string]map[string]struct {
			OperationID string `json:"operationId"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(swaggertheme.OpenAPISnapshot(), &snapshot); err != nil {
		t.Fatalf("decode committed OpenAPI snapshot: %v", err)
	}
	generated := openAPIPathsFromRegistry(srv.apiRoutes, "/api/v1", "en", srv.cfg.CLI.BinaryDownload.RequireAuth)
	if len(snapshot.Paths) != len(generated) {
		t.Fatalf("snapshot has %d paths, registry has %d", len(snapshot.Paths), len(generated))
	}
	for path, rawMethods := range generated {
		methods, exists := snapshot.Paths[path]
		if !exists {
			t.Errorf("OpenAPI snapshot is missing registry path %s", path)
			continue
		}
		generatedMethods, ok := rawMethods.(map[string]interface{})
		if !ok {
			t.Errorf("registry path %s has invalid method data %T", path, rawMethods)
			continue
		}
		if len(methods) != len(generatedMethods) {
			t.Errorf("snapshot path %s has %d methods, registry has %d", path, len(methods), len(generatedMethods))
		}
		for method, rawOperation := range generatedMethods {
			operation, ok := rawOperation.(map[string]interface{})
			if !ok {
				t.Errorf("registry operation %s %s has invalid data %T", method, path, rawOperation)
				continue
			}
			want, _ := operation["operationId"].(string)
			got, exists := methods[method]
			if !exists {
				t.Errorf("OpenAPI snapshot is missing %s %s", strings.ToUpper(method), path)
			} else if got.OperationID != want {
				t.Errorf("OpenAPI snapshot %s %s operationId = %q, registry has %q", strings.ToUpper(method), path, got.OperationID, want)
			}
		}
	}
}

func TestGraphQLSnapshotMatchesRegisteredReadFields(t *testing.T) {
	srv := testServer(t)
	queryStart := strings.Index(graphqlschema.EmbeddedSchemaDocument(), "type Query {")
	if queryStart < 0 {
		t.Fatal("embedded GraphQL snapshot has no Query type")
	}
	queryBody := graphqlschema.EmbeddedSchemaDocument()[queryStart+len("type Query {"):]
	if queryEnd := strings.Index(queryBody, "\n}"); queryEnd >= 0 {
		queryBody = queryBody[:queryEnd]
	}
	fieldPattern := regexp.MustCompile(`^\s{2}([a-z][A-Za-z0-9]*)\s*(?:\([^)]*\))?:`)
	snapshotFields := make(map[string]struct{})
	for _, line := range strings.Split(queryBody, "\n") {
		match := fieldPattern.FindStringSubmatch(line)
		if len(match) == 2 {
			snapshotFields[match[1]] = struct{}{}
		}
	}
	registeredFields := make(map[string]struct{})
	for _, route := range srv.apiRoutes {
		if route.GraphQL != "" {
			registeredFields[route.GraphQL] = struct{}{}
		}
	}
	for field := range registeredFields {
		if _, exists := snapshotFields[field]; !exists {
			t.Errorf("registered GraphQL field %q is missing from the embedded schema", field)
		}
	}
	for field := range snapshotFields {
		if _, exists := registeredFields[field]; !exists {
			t.Errorf("embedded GraphQL field %q has no registered public read", field)
		}
	}
}

func isRegistryMatchedRoute(method, route string) bool {
	return method == http.MethodGet && route == "/sitemap-{param}.xml"
}

func routeSetContains(routes map[string]struct{}, key string) bool {
	if _, exists := routes[key]; exists {
		return true
	}
	for candidate := range routes {
		if routeKeyMatches(candidate, key) {
			return true
		}
	}
	return false
}

func parseIDEARouteInventory(document string) (string, int, bool) {
	return parseIDEAInventorySection(document, "### API routes")
}

func parseIDEAPageInventory(document string) (string, int, bool) {
	return parseIDEAInventorySection(document, "### Page routes")
}

func parseIDEAInventorySection(document, heading string) (string, int, bool) {
	start := strings.Index(document, heading)
	if start < 0 {
		return "", 0, false
	}
	remaining := document[start+len(heading):]
	line := strings.Count(document[:start], "\n") + 1
	if next := strings.Index(remaining, "\n### "); next >= 0 {
		remaining = remaining[:next]
	}
	return remaining, line, true
}

func validateIDEAPageInventory(document string, lineOffset int) []string {
	section, _, found := parseIDEAPageInventory(document)
	if !found {
		return []string{"IDEA.md is missing its ### Page routes inventory"}
	}
	lines := strings.Split(section, "\n")
	for index, line := range lines {
		if !strings.HasPrefix(strings.TrimSpace(line), "|") || index+1 >= len(lines) {
			continue
		}
		cells := markdownTableCells(strings.TrimSpace(line))
		if len(cells) == 0 || !isMarkdownTableDivider(lines[index+1]) {
			continue
		}
		foundHeaders := make(map[string]bool)
		for _, cell := range cells {
			header := strings.ToLower(strings.TrimSpace(strings.NewReplacer("*", "", "`", "").Replace(cell)))
			foundHeaders[header] = true
		}
		for _, required := range []string{"path", "method", "page or action", "auth", "purpose", "form fields", "paired api route"} {
			if !foundHeaders[required] {
				return []string{fmt.Sprintf("IDEA.md:%d page inventory header is missing %q", lineOffset+index, required)}
			}
		}
		return nil
	}
	return []string{fmt.Sprintf("IDEA.md:%d has no methoded page inventory table", lineOffset)}
}

func parseRouteInventory(document, source string, lineOffset int, template bool) (routeInventory, []string) {
	inventory := routeInventory{routes: make(map[string]struct{}), prefixes: make(map[string]struct{})}
	var issues []string
	lines := strings.Split(document, "\n")
	inCodeBlock := false
	for index := 0; index < len(lines); index++ {
		line := strings.TrimSpace(lines[index])
		if strings.HasPrefix(line, "```") {
			inCodeBlock = !inCodeBlock
			continue
		}
		if inCodeBlock || !strings.HasPrefix(line, "|") {
			continue
		}
		cells := markdownTableCells(line)
		if len(cells) == 0 {
			continue
		}
		methodColumn, pathColumn := -1, -1
		for column, cell := range cells {
			header := strings.ToLower(strings.NewReplacer("*", "", "`", "", "_", " ").Replace(strings.TrimSpace(cell)))
			switch header {
			case "method", "methods":
				methodColumn = column
			case "path", "endpoint", "route", "api route":
				pathColumn = column
			}
		}
		if methodColumn < 0 || pathColumn < 0 || index+1 >= len(lines) || !isMarkdownTableDivider(lines[index+1]) {
			continue
		}
		if introducedAsIllustration(lines, index) {
			for index++; index < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[index]), "|"); index++ {
			}
			index--
			continue
		}
		index += 2
		for ; index < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[index]), "|"); index++ {
			row := markdownTableCells(strings.TrimSpace(lines[index]))
			lineNumber := lineOffset + index + 1
			if len(row) <= methodColumn || len(row) <= pathColumn {
				issues = append(issues, fmt.Sprintf("%s:%d route row has too few cells", source, lineNumber))
				continue
			}
			methods, validMethods := parseHTTPMethods(row[methodColumn])
			if !validMethods {
				issues = append(issues, fmt.Sprintf("%s:%d method cell %q is malformed", source, lineNumber, row[methodColumn]))
				continue
			}
			paths, validPaths := inventoryPaths(row[pathColumn], template)
			if !validPaths {
				issues = append(issues, fmt.Sprintf("%s:%d path cell %q is malformed", source, lineNumber, row[pathColumn]))
				continue
			}
			for _, sourcePath := range paths {
				if len(methods) == 1 && methods[0] == "ALL" && !strings.HasSuffix(sourcePath, "/*") {
					issues = append(issues, fmt.Sprintf("%s:%d ALL is only valid on a prefix path ending in /*", source, lineNumber))
					continue
				}
				if len(methods) == 1 && methods[0] == "ALL" && !strings.HasSuffix(sourcePath, "/*") {
					issues = append(issues, fmt.Sprintf("%s:%d ALL is only valid on a prefix path ending in /*", source, lineNumber))
					continue
				}
				for _, path := range expandInventoryPath(sourcePath) {
					for _, method := range methods {
						if method == "ALL" && strings.HasSuffix(path, "/*") {
							inventory.prefixes[path] = struct{}{}
							continue
						}
						if method == "ALL" {
							continue
						}
						inventory.routes[routeKey(method, path)] = struct{}{}
					}
				}
			}
		}
		index--
	}
	return inventory, issues
}

func markdownTableCells(line string) []string {
	line = strings.TrimSpace(strings.Trim(line, "|"))
	cells := strings.Split(line, "|")
	for index := range cells {
		cells[index] = strings.TrimSpace(cells[index])
	}
	return cells
}

func isMarkdownTableDivider(line string) bool {
	trimmed := strings.TrimSpace(strings.Trim(line, "|"))
	return trimmed != "" && strings.Trim(trimmed, "-|: ") == ""
}

func introducedAsIllustration(lines []string, tableStart int) bool {
	for previous := tableStart - 1; previous >= 0 && previous >= tableStart-20; previous-- {
		line := strings.ToLower(strings.TrimSpace(lines[previous]))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#") {
			return false
		}
		if strings.HasPrefix(line, "|") {
			continue
		}
		return strings.Contains(line, "illustrative example") || strings.Contains(line, "illustrative table") ||
			strings.Contains(line, "example table") || strings.Contains(line, "following example") ||
			strings.Contains(line, "example route") || strings.Contains(line, "for example")
	}
	return false
}

func inventoryPaths(cell string, template bool) ([]string, bool) {
	cell = strings.TrimSpace(cell)
	match := markdownPathPattern.FindStringSubmatch(cell)
	if len(match) != 2 || "`"+match[1]+"`" != cell || (!strings.HasPrefix(match[1], "/") && !(template && strings.HasPrefix(match[1], "{base}"))) {
		return nil, false
	}
	if strings.Contains(match[1], "{resource}") {
		return nil, false
	}
	return []string{match[1]}, true
}

func parseHTTPMethods(cell string) ([]string, bool) {
	cell = strings.ToUpper(strings.TrimSpace(cell))
	if cell == "ALL" {
		return []string{"ALL"}, true
	}
	if !methodListPattern.MatchString(cell) {
		return nil, false
	}
	methods := strings.FieldsFunc(cell, func(r rune) bool { return r == '/' || r == ',' })
	if len(methods) == 0 {
		return nil, false
	}
	for index, method := range methods {
		method = strings.TrimSpace(method)
		switch method {
		case "GET", "POST", "PUT", "PATCH", "DELETE":
			methods[index] = method
		default:
			return nil, false
		}
	}
	return methods, true
}

func TestParseRouteInventoryRejectsMalformedRows(t *testing.T) {
	tests := []struct {
		name string
		row  string
	}{
		{name: "multiple paths", row: "| GET | `/first`, `/second` |"},
		{name: "implied method", row: "| GET, HEAD | `/first` |"},
		{name: "empty method", row: "| | `/first` |"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			document := "| Method | Path |\n|--------|------|\n" + test.row + "\n"
			_, issues := parseRouteInventory(document, "IDEA.md", 0, false)
			if len(issues) != 1 {
				t.Fatalf("parseRouteInventory issues = %v, want one malformed-row error", issues)
			}
		})
	}
}

func expandInventoryPath(path string) []string {
	path = strings.ReplaceAll(path, "{api_version}", "v1")
	path = strings.ReplaceAll(path, "{admin_path}", "admin")
	path = strings.ReplaceAll(path, "{project_name}", "citylist")
	if strings.HasPrefix(path, "/api/") {
		path = strings.TrimSuffix(path, ".txt")
	}
	match := optionalPathPart.FindStringSubmatch(path)
	if len(match) > 0 {
		withoutOptional := strings.Replace(path, match[0], "", 1)
		withOptional := strings.Replace(path, match[0], match[1], 1)
		return append(expandInventoryPath(withoutOptional), expandInventoryPath(withOptional)...)
	}
	if strings.Contains(path, "{service}") && strings.Contains(path, "metrics") {
		var expanded []string
		for _, service := range []string{"prometheus", "grafana", "loki"} {
			expanded = append(expanded, normalizeRoutePath(strings.ReplaceAll(path, "{service}", service)))
		}
		return expanded
	}
	return []string{normalizeRoutePath(path)}
}

func normalizeRoutePath(path string) string {
	if strings.HasPrefix(path, "/api/") {
		path = strings.TrimSuffix(path, ".txt")
	}
	path = pathParameter.ReplaceAllString(path, "{param}")
	return path
}

func routeKey(method, path string) string {
	return strings.ToUpper(method) + " " + normalizeRoutePath(path)
}

func routeKeyMatches(pattern, registered string) bool {
	patternMethod, patternPath := splitRouteKey(pattern)
	registeredMethod, registeredPath := splitRouteKey(registered)
	if patternMethod != registeredMethod {
		return false
	}
	patternSegments := strings.Split(strings.Trim(patternPath, "/"), "/")
	registeredSegments := strings.Split(strings.Trim(registeredPath, "/"), "/")
	wildcard := len(patternSegments) > 0 && patternSegments[len(patternSegments)-1] == "*"
	if wildcard {
		patternSegments = patternSegments[:len(patternSegments)-1]
		if len(registeredSegments) < len(patternSegments) {
			return false
		}
	} else if len(patternSegments) != len(registeredSegments) {
		return false
	}
	for index, segment := range patternSegments {
		if strings.HasPrefix(segment, "{") && strings.HasSuffix(segment, "}") {
			continue
		}
		if segment != registeredSegments[index] {
			return false
		}
	}
	return true
}

func splitRouteKey(key string) (string, string) {
	method, route, _ := strings.Cut(key, " ")
	return method, route
}

func mergeRouteInventories(inventories ...routeInventory) routeInventory {
	merged := routeInventory{routes: make(map[string]struct{}), prefixes: make(map[string]struct{})}
	for _, inventory := range inventories {
		for key := range inventory.routes {
			merged.routes[key] = struct{}{}
		}
		for prefix := range inventory.prefixes {
			merged.prefixes[prefix] = struct{}{}
		}
	}
	return merged
}

func isAPIRoute(path string) bool {
	return strings.HasPrefix(path, "/api/") || path == "/mcp"
}

func isInternalRoute(path string) bool {
	return strings.Contains(path, "/metrics") || strings.HasPrefix(path, "/debug/") || strings.Contains(path, "/server/tor/")
}

func isOptionalUnconfiguredRoute(path string, srv *Server) bool {
	return path == "/healthz" && !srv.cfg.Server.Healthz.Root.Enabled ||
		strings.HasPrefix(path, "/debug/") && !mode.IsDebugEnabled()
}

func isUntrackedSupportingRoute(path string) bool {
	return path == "/favicon.ico" || path == "/sitemap.xml" || path == "/feed.xml" || path == "/rss.xml" ||
		path == "/.well-known/pgp-key.asc" || path == "/.well-known/security.txt" || path == "/.well-known/llms.txt" ||
		path == "/server/tracking.js" || path == "/manifest.json" || path == "/sw.js" || path == "/robots.txt" ||
		path == "/llms.txt" || strings.HasPrefix(path, "/static/") || strings.HasPrefix(path, "/locales/") ||
		strings.HasPrefix(path, "/branding/") || path == "/announcements/dismiss"
}
