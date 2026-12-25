package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/go-chi/chi/v5"
)

type graphQLRouteError struct {
	message string
	code    string
	status  int
}

func (e graphQLRouteError) Error() string { return e.message }

func (e graphQLRouteError) Extensions() map[string]any {
	return map[string]any{"code": e.code, "status": e.status}
}

// ExecuteGraphQLRoute executes the canonical public GET handler and returns its
// typed data payload. Only registry routes explicitly marked for GraphQL qualify.
func (s *Server) ExecuteGraphQLRoute(ctx context.Context, operationID string, args map[string]any) (json.RawMessage, error) {
	var route *Route
	for index := range s.apiRoutes {
		candidate := &s.apiRoutes[index]
		if candidate.OperationID == operationID && candidate.GraphQL != "" {
			route = candidate
			break
		}
	}
	if route == nil || route.Method != http.MethodGet || route.Internal || route.Auth != "" && route.Auth != "public" {
		return nil, graphQLRouteError{message: "Public read is unavailable", code: "NOT_FOUND", status: http.StatusNotFound}
	}
	path := route.Path
	query := url.Values{}
	requestContext := chi.NewRouteContext()
	for key, value := range args {
		name := snakeCase(key)
		text := graphQLArgumentString(value)
		if strings.Contains(path, "{"+name+"}") {
			path = strings.ReplaceAll(path, "{"+name+"}", url.PathEscape(text))
			requestContext.URLParams.Add(name, text)
		} else {
			query.Set(name, text)
		}
	}
	request, err := http.NewRequestWithContext(context.WithValue(ctx, chi.RouteCtxKey, requestContext), http.MethodGet, path, nil)
	if err != nil {
		return nil, graphQLRouteError{message: "Invalid query arguments", code: "VALIDATION_FAILED", status: http.StatusUnprocessableEntity}
	}
	request.URL.RawQuery = query.Encode()
	request.Header.Set("Accept", "application/json")
	response := httptest.NewRecorder()
	route.Handler.ServeHTTP(response, request)
	if response.Code < http.StatusOK || response.Code >= http.StatusMultipleChoices {
		var body struct {
			Error   string `json:"error"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(response.Body.Bytes(), &body)
		if body.Error == "" {
			body.Error = http.StatusText(response.Code)
		}
		if body.Message == "" {
			body.Message = body.Error
		}
		return nil, graphQLRouteError{message: body.Message, code: body.Error, status: response.Code}
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		return nil, fmt.Errorf("decode public API response: %w", err)
	}
	if success, exists := body["ok"]; exists {
		var ok bool
		if err := json.Unmarshal(success, &ok); err == nil && ok {
			if data, exists := body["data"]; exists {
				return normalizeGraphQLData(route.OperationID, data)
			}
		}
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	return normalizeGraphQLData(route.OperationID, encoded)
}

func normalizeGraphQLData(operationID string, source json.RawMessage) (json.RawMessage, error) {
	if operationID != "getApiAutodiscover" && operationID != "getHealth" {
		return source, nil
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(source, &object); err != nil {
		return nil, err
	}
	if operationID == "getApiAutodiscover" {
		var versions map[string]json.RawMessage
		if err := json.Unmarshal(object["cli_versions"], &versions); err != nil {
			return nil, err
		}
		keys := make([]string, 0, len(versions))
		for key := range versions {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		entries := make([]map[string]json.RawMessage, 0, len(keys))
		for _, key := range keys {
			encodedKey, _ := json.Marshal(key)
			entries = append(entries, map[string]json.RawMessage{"key": encodedKey, "value": versions[key]})
		}
		encodedEntries, err := json.Marshal(entries)
		if err != nil {
			return nil, err
		}
		object["cli_versions"] = encodedEntries
		return json.Marshal(object)
	}
	var checks map[string]string
	if err := json.Unmarshal(object["checks"], &checks); err != nil {
		return nil, err
	}
	checkNames := make([]string, 0, len(checks))
	for name := range checks {
		checkNames = append(checkNames, name)
	}
	sort.Strings(checkNames)
	checkEntries := make([]map[string]string, 0, len(checkNames))
	for _, name := range checkNames {
		checkEntries = append(checkEntries, map[string]string{"name": name, "status": checks[name], "message": ""})
	}
	encodedChecks, err := json.Marshal(checkEntries)
	if err != nil {
		return nil, err
	}
	object["checks"] = encodedChecks
	var stats map[string]json.RawMessage
	if err := json.Unmarshal(object["stats"], &stats); err != nil {
		return nil, err
	}
	statNames := make([]string, 0, len(stats))
	for name := range stats {
		statNames = append(statNames, name)
	}
	sort.Strings(statNames)
	statEntries := make([]map[string]any, 0, len(statNames))
	for _, name := range statNames {
		value, err := strconv.ParseInt(string(stats[name]), 10, 64)
		if err != nil {
			return nil, err
		}
		statEntries = append(statEntries, map[string]any{"name": name, "value": value})
	}
	encodedStats, err := json.Marshal(statEntries)
	if err != nil {
		return nil, err
	}
	object["stats"] = encodedStats
	return json.Marshal(object)
}

func snakeCase(value string) string {
	var result strings.Builder
	for index, r := range value {
		if unicode.IsUpper(r) && index > 0 {
			result.WriteByte('_')
		}
		result.WriteRune(unicode.ToLower(r))
	}
	return result.String()
}

func graphQLArgumentString(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case *string:
		if typed == nil {
			return ""
		}
		return *typed
	case int32:
		return strconv.FormatInt(int64(typed), 10)
	case *int32:
		if typed == nil {
			return ""
		}
		return strconv.FormatInt(int64(*typed), 10)
	case int64:
		return strconv.FormatInt(typed, 10)
	case *int64:
		if typed == nil {
			return ""
		}
		return strconv.FormatInt(*typed, 10)
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case *float64:
		if typed == nil {
			return ""
		}
		return strconv.FormatFloat(*typed, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(typed)
	case *bool:
		if typed == nil {
			return ""
		}
		return strconv.FormatBool(*typed)
	default:
		return fmt.Sprint(typed)
	}
}
