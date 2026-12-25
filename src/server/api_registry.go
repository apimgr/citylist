package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"unicode"

	"github.com/go-chi/chi/v5"
)

func serveOpenAPISnapshot(snapshot []byte, apiVersion, baseURL, version, title, description string, conditions map[string]bool) ([]byte, error) {
	var document map[string]interface{}
	if err := json.Unmarshal(snapshot, &document); err != nil {
		return nil, err
	}
	info, _ := document["info"].(map[string]interface{})
	info["title"] = title
	info["description"] = description
	info["version"] = version
	document["servers"] = []map[string]string{{"url": strings.TrimSuffix(baseURL, "/") + "/"}}
	paths, _ := document["paths"].(map[string]interface{})
	filtered := make(map[string]interface{}, len(paths))
	for path, value := range paths {
		if path == "/api/v1" || strings.HasPrefix(path, "/api/v1/") {
			path = "/api/" + apiVersion + strings.TrimPrefix(path, "/api/v1")
		}
		operations, ok := value.(map[string]interface{})
		if !ok {
			continue
		}
		kept := make(map[string]interface{}, len(operations))
		for method, rawOperation := range operations {
			operation, ok := rawOperation.(map[string]interface{})
			if !ok {
				continue
			}
			if listed, exists := operation["x-listed"].(bool); exists && !listed {
				continue
			}
			if condition, exists := operation["x-mounted-when"].(string); exists && !conditions[condition] {
				continue
			}
			kept[method] = operation
		}
		if len(kept) > 0 {
			filtered[path] = kept
		}
	}
	document["paths"] = filtered
	encoded, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(encoded, '\n'), nil
}

func openAPIPathsFromRegistry(routes []Route, apiPrefix, lang string, cliBinaryAuth bool) map[string]interface{} {
	router := chi.NewRouter()
	for _, route := range routes {
		if route.Internal || route.Auth == "representation" {
			continue
		}
		router.Method(route.Method, route.Path, route.Handler)
	}
	paths := openAPIPaths(router, apiPrefix, lang, cliBinaryAuth)
	for _, route := range routes {
		if route.Internal || route.Auth == "representation" {
			continue
		}
		path := route.Path
		if strings.HasPrefix(path, "/api/v1") {
			path = apiPrefix + strings.TrimPrefix(path, "/api/v1")
		}
		operations, ok := paths[path].(map[string]interface{})
		if !ok {
			continue
		}
		operation, ok := operations[strings.ToLower(route.Method)].(map[string]interface{})
		if !ok {
			continue
		}
		operation["operationId"] = route.OperationID
		operation["summary"] = route.Summary
		operation["description"] = route.Summary
		if route.Auth != "" {
			operation["x-auth"] = route.Auth
		}
		if route.Auth == "owner" || route.Auth == "bearer" || route.Auth == "operator" || route.Auth == "service" {
			operation["security"] = []map[string][]string{{"BearerAuth": {}}}
		}
		if route.Auth == "operator" || route.Auth == "service" {
			operation["x-listed"] = false
		}
		if route.MountedWhen != "" {
			operation["x-mounted-when"] = route.MountedWhen
		}
		if route.ResponseModel != "" {
			operation["x-response-model"] = route.ResponseModel
		}
		if route.GraphQL != "" {
			operation["x-graphql-field"] = route.GraphQL
		}
		if route.ResponseModel != "" {
			model := apiRef(route.ResponseModel)
			if !route.BareResponse {
				model = apiObject([]string{"ok", "data"}, map[string]interface{}{"ok": map[string]string{"type": "boolean"}, "data": model, "count": map[string]string{"type": "integer", "format": "int64"}})
			}
			responses, _ := operation["responses"].(map[string]interface{})
			responses["200"] = map[string]interface{}{
				"description": route.Summary,
				"content": map[string]interface{}{"application/json": map[string]interface{}{"schema": model}},
			}
		}
		if route.GraphQL != "" {
			operation["x-graphql-field"] = route.GraphQL
		}
	}
	return paths
}

// Route is the canonical description used for API publication and router
// conformance. Handler is intentionally kept with the metadata so mounting and
// discovery cannot silently describe different behavior.
type Route struct {
	Method      string
	Path        string
	OperationID string
	Summary     string
	Auth        string
	Internal    bool
	GraphQL     string
	MountedWhen string
	ResponseModel string
	BareResponse bool
	Handler     http.HandlerFunc
}

func (s *Server) registerRoute(router *chi.Mux, route Route) {
	if route.OperationID == "" {
		route.OperationID = operationID(route.Method, route.Path)
	}
	if route.Summary == "" {
		route.Summary = route.OperationID
	}
	route.Method = strings.ToUpper(route.Method)
	s.apiRoutes = append(s.apiRoutes, route)
	router.Method(route.Method, route.Path, route.Handler)
}

func operationID(method, path string) string {
	if strings.HasPrefix(path, "/api/") {
		parts := strings.SplitN(strings.TrimPrefix(path, "/api/"), "/", 2)
		if len(parts) == 2 && strings.HasPrefix(parts[0], "v") {
			path = "/" + parts[1]
		}
	}
	if strings.HasSuffix(path, "/server/healthz") {
		return "getHealth"
	}
	var b strings.Builder
	upper := true
	for _, r := range strings.Trim(path, "/") {
		if r == '{' || r == '}' || r == '.' {
			upper = true
			continue
		}
		if r == '/' || r == '-' || r == '_' {
			upper = true
			continue
		}
		if upper {
			b.WriteRune(unicode.ToUpper(r))
			upper = false
		} else {
			b.WriteRune(r)
		}
	}
	name := strings.ToLower(method) + b.String()
	if name == strings.ToLower(method) {
		return name + "Root"
	}
	return name
}
