package app

import (
	"context"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/apimgr/citylist/src/cities"
	"github.com/apimgr/citylist/src/config"
	"github.com/apimgr/citylist/src/database"
	"github.com/apimgr/citylist/src/server"
)

func TestRunHelp(t *testing.T) {
	previous := []string{Version, CommitID, BuildEpoch, OfficialSite, projectName, internalName}
	t.Cleanup(func() {
		Version, CommitID, BuildEpoch, OfficialSite = previous[0], previous[1], previous[2], previous[3]
		projectName, internalName = previous[4], previous[5]
	})
	cfg := config.ServerConfig{
		HelpRequested: true,
		ProjectName:   "test-citylist",
		InternalName:  "test-citylist",
		BuildVersion:  "1.2.3",
		BuildCommitID: "abcdef012345",
		BuildEpoch:    "1763596800",
		OfficialSite:  "https://citylist.test.invalid",
	}
	if err := Run(context.Background(), cfg); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if Version != cfg.BuildVersion || CommitID != cfg.BuildCommitID || OfficialSite != cfg.OfficialSite || projectName != cfg.ProjectName || internalName != cfg.InternalName {
		t.Fatalf("Run() did not propagate build metadata and project identity")
	}
	if _, err := time.Parse(time.RFC3339, BuildDate); err != nil {
		t.Fatalf("Run() build date = %q, want RFC 3339: %v", BuildDate, err)
	}
}

func TestRunServesRequestAndShutsDown(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = listener.Close() }()

	configDir := mainProjectTempDir(t)
	cfg := config.DefaultConfig()
	cfg.Server.Port = "8080"
	cfg.Server.Address = "127.0.0.1"
	cfg.Server.Metrics.Enabled = false
	store, err := database.OpenSQLite(filepath.Join(configDir, "db", "server.db"), database.DefaultPoolConfig())
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.EnsureSchema(context.Background()); err != nil {
		t.Fatalf("initialize test database: %v", err)
	}
	if err := server.InitializeInstallationSecret(context.Background(), store); err != nil {
		t.Fatalf("initialize test secret: %v", err)
	}
	cityData := []byte(`[{"id":1,"name":"London","country":"GB","coord":{"lon":-0.1257,"lat":51.5085}}]`)
	cityService, err := cities.NewService(cityData)
	if err != nil {
		t.Fatalf("create city service: %v", err)
	}
	srv := server.NewWithDatabase(cityService, nil, cfg, "127.0.0.1", "8080", "test", "2026-01-01T00:00:00Z", "test", store)
	srv.SetConfigDir(configDir)
	srv.SetDataDir(filepath.Join(configDir, "data"))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ready := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		result <- run(ctx, srv, listener.Addr().String(), []net.Listener{listener}, ready)
	}()
	<-ready
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+listener.Addr().String()+"/server/healthz", nil)
	if err != nil {
		t.Fatalf("create request: %v", err)
	}
	response, err := (&http.Client{Timeout: 5 * time.Second}).Do(request)
	if err != nil {
		t.Fatalf("health request: %v", err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("health status = %d, want %d", response.StatusCode, http.StatusOK)
	}
	cancel()
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("run() error after cancellation: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run() did not stop after context cancellation")
	}
}
