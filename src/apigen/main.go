package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"

	"github.com/apimgr/citylist/src/cities"
	"github.com/apimgr/citylist/src/config"
	"github.com/apimgr/citylist/src/graphql"
	"github.com/apimgr/citylist/src/server"
)

func main() {
	if len(os.Args) != 2 {
		fail("usage: apigen <candidate-directory>")
	}
	dir := os.Args[1]
	if !filepath.IsAbs(dir) {
		fail("candidate directory must be absolute")
	}
	projectTemp := os.Getenv("PROJECT_TMP_DIR")
	if !filepath.IsAbs(projectTemp) {
		fail("PROJECT_TMP_DIR must be an absolute project-scoped temp path")
	}
	rel, err := filepath.Rel(projectTemp, dir)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		fail("candidate directory must be inside PROJECT_TMP_DIR")
	}
	if filepath.Base(dir) != "generated-api" || !strings.Contains(string(filepath.Separator)+rel+string(filepath.Separator), string(filepath.Separator)+"runs"+string(filepath.Separator)) {
		fail("candidate directory must be PROJECT_TMP_DIR/runs/{run-id}/generated-api")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		fail("create candidate directory: %v", err)
	}
	service, err := cities.NewService([]byte("[]"))
	if err != nil {
		fail("create empty city service: %v", err)
	}
	cfg := config.DefaultConfig()
	cfg.Server.APIVersion = "v1"
	srv := server.New(service, cfg, "127.0.0.1", "8080", "snapshot", "", "")
	request := httptest.NewRequest(http.MethodGet, "/api/v1/server/swagger", nil)
	response := httptest.NewRecorder()
	srv.WriteOpenAPISpec(response, request)
	if response.Code != http.StatusOK {
		fail("generate OpenAPI snapshot: HTTP %d", response.Code)
	}
	var document any
	if err := json.Unmarshal(response.Body.Bytes(), &document); err != nil {
		fail("parse generated OpenAPI document: %v", err)
	}
	if err := write(filepath.Join(dir, "openapi.json"), response.Body.Bytes()); err != nil {
		fail("write OpenAPI candidate: %v", err)
	}
	if err := write(filepath.Join(dir, "schema.graphql"), []byte(graphql.SchemaDocument())); err != nil {
		fail("write GraphQL candidate: %v", err)
	}
}

func write(path string, content []byte) error {
	content = append([]byte(strings.TrimRight(string(content), "\n")), '\n')
	return os.WriteFile(path, content, 0o600)
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}
