package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestOpenSQLiteEnsuresPrivateFileAndSchema(t *testing.T) {
	dir := projectTempDir(t)
	databasePath := filepath.Join(dir, "db", "server.db")
	store, err := OpenSQLite(databasePath, DefaultPoolConfig())
	if err != nil {
		t.Fatal(err)
	}
	if store.memory {
		t.Fatal("file-backed SQLite store was marked as an in-memory fallback")
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})

	info, err := os.Stat(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0600 {
		t.Fatalf("database mode = %04o, want 0600", got)
	}

	ctx := context.Background()
	if err := store.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureSchema(ctx); err != nil {
		t.Fatalf("second schema pass: %v", err)
	}
	if err := store.Read(ctx, func(ctx context.Context, db Reader) (retErr error) {
		var count int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'audit_log'`).Scan(&count); err != nil {
			return err
		}
		if count != 1 {
			return errors.New("audit_log table was not created")
		}
		columns, err := db.QueryContext(ctx, `PRAGMA table_info(security_reports)`)
		if err != nil {
			return err
		}
		defer func() { retErr = errors.Join(retErr, columns.Close()) }()
		hasWindow, hasSecurityID := false, false
		for columns.Next() {
			var ordinal, notNull, primaryKey int
			var name, columnType string
			var defaultValue interface{}
			if err := columns.Scan(&ordinal, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
				return err
			}
			hasWindow = hasWindow || name == "id_window"
			hasSecurityID = hasSecurityID || name == "security_id"
		}
		if err := columns.Err(); err != nil {
			return err
		}
		if !hasWindow || hasSecurityID {
			return errors.New("security_reports must store the validated window without the rotating security ID")
		}
		legacyID, err := store.HasColumn(ctx, "security_reports", "security_id")
		if err != nil {
			return err
		}
		if legacyID {
			return errors.New("fresh security_reports schema must not include the legacy security_id column")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestProbeWriteUpdatesHealthMetadata(t *testing.T) {
	store, err := OpenSQLite(filepath.Join(projectTempDir(t), "probe.db"), DefaultPoolConfig())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx := context.Background()
	if err := store.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	var before int64
	if err := store.Read(ctx, func(ctx context.Context, reader Reader) error {
		return reader.QueryRowContext(ctx, `SELECT checked_at FROM health_write_probe WHERE id = 1`).Scan(&before)
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.ProbeWrite(ctx); err != nil {
		t.Fatalf("ProbeWrite() error: %v", err)
	}
	var after int64
	if err := store.Read(ctx, func(ctx context.Context, reader Reader) error {
		return reader.QueryRowContext(ctx, `SELECT checked_at FROM health_write_probe WHERE id = 1`).Scan(&after)
	}); err != nil {
		t.Fatal(err)
	}
	if after <= before {
		t.Fatalf("health probe timestamp did not advance: before=%d after=%d", before, after)
	}
}

func TestMemoryStoreCanBeReplacedAfterDatabaseRecovery(t *testing.T) {
	ctx := context.Background()
	store, err := OpenSQLiteMemory(DefaultPoolConfig())
	if err != nil {
		t.Fatal(err)
	}
	if !store.memory {
		t.Fatal("in-memory fallback store was not marked as such")
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.EnsureSchema(ctx); err != nil {
		t.Fatalf("memory EnsureSchema() error: %v", err)
	}
	recovered, err := OpenSQLite(filepath.Join(projectTempDir(t), "recovered.db"), DefaultPoolConfig())
	if err != nil {
		t.Fatal(err)
	}
	if err := recovered.EnsureSchema(ctx); err != nil {
		_ = recovered.Close()
		t.Fatal(err)
	}
	if err := store.ReplaceWith(recovered); err != nil {
		_ = recovered.Close()
		t.Fatalf("ReplaceWith() error: %v", err)
	}
	if err := store.ProbeWrite(ctx); err != nil {
		t.Fatalf("recovered store ProbeWrite() error: %v", err)
	}
	if err := recovered.Close(); err != nil {
		t.Fatalf("close transferred store: %v", err)
	}
}

func TestSnapshotCreatesConsistentPrivateSQLiteFile(t *testing.T) {
	root := projectTempDir(t)
	databasePath := filepath.Join(root, "server.db")
	store, err := OpenSQLite(databasePath, DefaultPoolConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	ctx := context.Background()
	if err := store.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `CREATE TABLE snapshot_data (value TEXT NOT NULL)`); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO snapshot_data(value) VALUES('preserved')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	snapshotPath := filepath.Join(root, "snapshot'server.db")
	if err := store.Snapshot(ctx, snapshotPath); err != nil {
		t.Fatalf("Snapshot() error: %v", err)
	}
	info, err := os.Stat(snapshotPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("snapshot mode = %04o, want 0600", info.Mode().Perm())
	}
	snapshot, err := sql.Open("sqlite", snapshotPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = snapshot.Close() }()
	var value string
	if err := snapshot.QueryRowContext(ctx, `SELECT value FROM snapshot_data`).Scan(&value); err != nil {
		t.Fatal(err)
	}
	if value != "preserved" {
		t.Fatalf("snapshot value = %q, want preserved", value)
	}
	if err := store.Snapshot(ctx, snapshotPath); err == nil {
		t.Fatal("Snapshot() accepted a pre-existing destination")
	}
}

func TestSnapshotRejectsRemoteCacheReplica(t *testing.T) {
	remote := &Store{remote: true, cache: &localCache{}}
	if remote.HasLocalSnapshot() {
		t.Fatal("remote cache was reported as a backupable local snapshot")
	}
	destination := filepath.Join(projectTempDir(t), "remote-cache.db")
	err := remote.Snapshot(context.Background(), destination)
	if err == nil || !strings.Contains(err.Error(), "derived replica") {
		t.Fatalf("remote cache snapshot error = %v, want derived-replica rejection", err)
	}
	if _, err := os.Stat(destination); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("remote cache snapshot created a backup file: stat error = %v", err)
	}
}

func TestHasLocalSnapshotRequiresPrimarySQLiteWriter(t *testing.T) {
	if (&Store{}).HasLocalSnapshot() {
		t.Fatal("store without a primary database was reported as snapshotable")
	}
	store, err := OpenSQLite(filepath.Join(projectTempDir(t), "snapshot-check.db"), DefaultPoolConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	if !store.HasLocalSnapshot() {
		t.Fatal("local SQLite primary database was not reported as snapshotable")
	}
}

func TestEnsureSchemaAppliesCanonicalSchedulerColumnUpdates(t *testing.T) {
	store, err := OpenSQLite(filepath.Join(projectTempDir(t), "legacy.db"), DefaultPoolConfig())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx := context.Background()
	if err := store.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `CREATE TABLE scheduler_tasks (task_id TEXT PRIMARY KEY, task_name TEXT NOT NULL)`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `CREATE TABLE scheduler_history (id INTEGER PRIMARY KEY, task_id TEXT NOT NULL, ran_at INTEGER NOT NULL, status TEXT NOT NULL)`); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO scheduler_tasks(task_id,task_name) VALUES('cleanup','Cleanup')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureSchema(ctx); err != nil {
		t.Fatalf("EnsureSchema() legacy upgrade error: %v", err)
	}
	if err := store.Read(ctx, func(ctx context.Context, reader Reader) (retErr error) {
		var id, name string
		if err := reader.QueryRowContext(ctx, `SELECT id,name FROM scheduler_tasks WHERE id='cleanup'`).Scan(&id, &name); err != nil {
			return err
		}
		if id != "cleanup" || name != "Cleanup" {
			return errors.New("canonical scheduler task data was not preserved")
		}
		rows, err := reader.QueryContext(ctx, `PRAGMA table_info(scheduler_history)`)
		if err != nil {
			return err
		}
		defer func() { retErr = errors.Join(retErr, rows.Close()) }()
		columns := map[string]bool{}
		for rows.Next() {
			var ordinal, notNull, primaryKey int
			var column, columnType string
			var defaultValue interface{}
			if err := rows.Scan(&ordinal, &column, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
				return err
			}
			columns[column] = true
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if !columns["started_at"] || !columns["finished_at"] || columns["ran_at"] {
			return errors.New("canonical scheduler history columns were not applied")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestEnsureSchemaPreservesIntegerTokenIDsAndAddsPublicUUIDv7(t *testing.T) {
	store, err := OpenSQLite(filepath.Join(projectTempDir(t), "legacy-tokens.db"), DefaultPoolConfig())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx := context.Background()
	if err := store.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `CREATE TABLE owners (id TEXT PRIMARY KEY, created_at INTEGER NOT NULL DEFAULT 1, last_seen_at INTEGER NOT NULL DEFAULT 1)`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `CREATE TABLE api_tokens (id INTEGER PRIMARY KEY AUTOINCREMENT, owner_id TEXT NOT NULL REFERENCES owners(id) ON DELETE CASCADE, kind TEXT NOT NULL, name TEXT, token_hash TEXT NOT NULL UNIQUE, token_prefix TEXT NOT NULL, token_enc TEXT NOT NULL, created_at INTEGER NOT NULL DEFAULT 1, rotated_at INTEGER, expires_at INTEGER, last_used_at INTEGER, revoked_at INTEGER, revoked_reason TEXT)`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO owners(id) VALUES('legacy-owner')`); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO api_tokens(owner_id,kind,name,token_hash,token_prefix,token_enc) VALUES('legacy-owner','linked','migration','hash','own_legacyxx','encrypted')`)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO api_tokens(owner_id,kind,name,token_hash,token_prefix,token_enc) VALUES('legacy-owner','primary',NULL,'primary-hash','own_primaryx','primary-encrypted')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureSchema(ctx); err != nil {
		t.Fatalf("EnsureSchema() migration error: %v", err)
	}
	if err := store.EnsureSchema(ctx); err != nil {
		t.Fatalf("EnsureSchema() second migration error: %v", err)
	}
	var id, publicID, ownerID, kind, name, scope, hash, prefix, last4, encrypted string
	if err := store.Read(ctx, func(ctx context.Context, reader Reader) error {
		return reader.QueryRowContext(ctx, `SELECT CAST(id AS TEXT),public_id,owner_id,kind,name,scope,token_hash,token_prefix,token_last4,token_enc FROM api_tokens WHERE kind = 'linked'`).Scan(&id, &publicID, &ownerID, &kind, &name, &scope, &hash, &prefix, &last4, &encrypted)
	}); err != nil {
		t.Fatal(err)
	}
	parsed, err := uuid.Parse(publicID)
	if err != nil || parsed.Version() != 7 {
		t.Fatalf("migrated token public ID = %q, want UUID v7 (parse error %v)", publicID, err)
	}
	if id != "1" || ownerID != "legacy-owner" || kind != "linked" || name != "migration" || scope != "read-write" || hash != "hash" || prefix != "own_legacyxx" || last4 != "" || encrypted != "encrypted" {
		t.Fatalf("migrated token fields were not preserved: owner=%q kind=%q name=%q hash=%q prefix=%q last4=%q", ownerID, kind, name, hash, prefix, last4)
	}
	if store.TokenIDColumn() != "public_id" {
		t.Fatalf("TokenIDColumn() = %q, want public_id", store.TokenIDColumn())
	}
	if err := store.Read(ctx, func(ctx context.Context, reader Reader) error {
		var count int
		if err := reader.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = 'idx_api_tokens_public_id' AND sql LIKE '%UNIQUE%'`).Scan(&count); err != nil {
			return err
		}
		if count != 1 {
			return errors.New("api_tokens.public_id unique index was not created")
		}
		if err := reader.QueryRowContext(ctx, `SELECT scope FROM api_tokens WHERE kind = 'primary'`).Scan(&scope); err != nil {
			return err
		}
		if scope != "global" {
			return fmt.Errorf("migrated primary scope = %q, want global", scope)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestEnsureSchemaRedactsLegacySecurityIDs(t *testing.T) {
	store, err := OpenSQLite(filepath.Join(projectTempDir(t), "legacy-security.db"), DefaultPoolConfig())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx := context.Background()
	createdAt := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	if err := store.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `CREATE TABLE security_reports (tracking_id TEXT PRIMARY KEY, security_id TEXT NOT NULL, status TEXT NOT NULL, created_at TEXT NOT NULL)`); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO security_reports (tracking_id, security_id, status, created_at) VALUES ('legacy-report', '0123456789abcdef', 'received', ?)`, createdAt.Format("2006-01-02 15:04:05"))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureSchema(ctx); err != nil {
		t.Fatalf("EnsureSchema() legacy security schema error: %v", err)
	}
	if err := store.Read(ctx, func(ctx context.Context, reader Reader) error {
		var window int64
		var secret string
		if err := reader.QueryRowContext(ctx, `SELECT id_window, security_id FROM security_reports WHERE tracking_id = 'legacy-report'`).Scan(&window, &secret); err != nil {
			return err
		}
		if window != createdAt.Unix()/172800 || secret != "" {
			return fmt.Errorf("legacy security report migration = (window %d, secret %q), want (%d, empty)", window, secret, createdAt.Unix()/172800)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	legacyID, err := store.HasColumn(ctx, "security_reports", "security_id")
	if err != nil {
		t.Fatal(err)
	}
	if !legacyID {
		t.Fatal("legacy security_id column must remain for additive compatibility")
	}
}

func TestRemoteDatabaseObjectMapping(t *testing.T) {
	if got := DatabaseObjectName("audit_log", "libsql"); got != "srv_audit_log" {
		t.Fatalf("remote table name = %q, want srv_audit_log", got)
	}
	if got := DatabaseObjectName("idx_audit_timestamp", "turso"); got != "srv_idx_audit_timestamp" {
		t.Fatalf("remote index name = %q, want srv_idx_audit_timestamp", got)
	}
	if got := DatabaseObjectName("audit_log", "sqlite"); got != "audit_log" {
		t.Fatalf("SQLite table name = %q, want audit_log", got)
	}
	query := `CREATE INDEX idx_audit_timestamp ON audit_log(timestamp) WHERE category = 'audit_log' -- audit_log\n`
	want := `CREATE INDEX srv_idx_audit_timestamp ON srv_audit_log(timestamp) WHERE category = 'audit_log' -- audit_log\n`
	if got := prefixDatabaseSQL(query); got != want {
		t.Fatalf("mapped SQL = %q, want %q", got, want)
	}
}

func TestReaderPoolRejectsWrites(t *testing.T) {
	dir := projectTempDir(t)
	pool := DefaultPoolConfig()
	pool.MaxOpen = 2
	store, err := OpenSQLite(filepath.Join(dir, "server.db"), pool)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	if _, err := store.readDB.ExecContext(context.Background(), `CREATE TABLE should_not_exist (id INTEGER)`); err == nil {
		t.Fatal("read pool accepted a schema write")
	}
}

func TestConcurrentSQLiteReadersAndWriters(t *testing.T) {
	dir := projectTempDir(t)
	pool := DefaultPoolConfig()
	pool.MaxOpen = 20
	store, err := OpenSQLite(filepath.Join(dir, "server.db"), pool)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	ctx := context.Background()
	if err := store.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `CREATE TABLE counter (id INTEGER PRIMARY KEY, value INTEGER NOT NULL)`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO counter (id, value) VALUES (1, 0)`)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	errCh := make(chan error, 40)
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				err := store.Write(ctx, func(tx *sql.Tx) error {
					_, err := tx.ExecContext(ctx, `UPDATE counter SET value = value + 1 WHERE id = 1`)
					return err
				})
				if err != nil && ctx.Err() == nil {
					errCh <- err
					return
				}
			}
		}()
	}
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				err := store.Read(ctx, func(readCtx context.Context, db Reader) error {
					var value int
					return db.QueryRowContext(readCtx, `SELECT value FROM counter WHERE id = 1`).Scan(&value)
				})
				if err != nil && ctx.Err() == nil {
					errCh <- err
					return
				}
			}
		}()
	}
	<-ctx.Done()
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Errorf("concurrent operation: %v", err)
	}
}

func projectTempDir(t *testing.T) string {
	t.Helper()
	root := filepath.Clean(filepath.Join("..", ".."))
	data, err := os.ReadFile(filepath.Join(root, "IDEA.md"))
	if err != nil {
		t.Fatal(err)
	}
	lookup := func(key string) string {
		pattern := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(key) + `:\s*([^\s#]+)\s*$`)
		match := pattern.FindSubmatch(data)
		if len(match) != 2 {
			t.Fatalf("IDEA.md is missing %s", key)
		}
		return string(match[1])
	}
	base := filepath.Join(os.TempDir(), lookup("project_org"))
	if err := os.MkdirAll(base, 0755); err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(base, lookup("internal_name")+"-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func TestIsBusyRecognizesSQLiteBusyCodes(t *testing.T) {
	for _, message := range []string{"SQLITE_BUSY: busy", "SQLITE_LOCKED", "database is locked"} {
		if isBusy(errors.New(message)) {
			continue
		}
		t.Errorf("busy message %q was not recognized", message)
	}
	if isBusy(nil) || isBusy(sql.ErrNoRows) {
		t.Fatal("non-busy errors were recognized as busy")
	}
}

func TestAllowWeightedRateCountsRejectedAttemptsAndWeightsPreviousWindow(t *testing.T) {
	store, err := OpenSQLite(filepath.Join(projectTempDir(t), "weighted-rate.db"), DefaultPoolConfig())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.EnsureSchema(context.Background()); err != nil {
		t.Fatal(err)
	}
	start := time.Unix(1_800_000_000, 0).UTC()
	for index, want := range []bool{true, true, true, false} {
		got, err := store.AllowWeightedRate(context.Background(), "hmac-key", start, time.Minute, 3)
		if err != nil || got != want {
			t.Fatalf("request %d = %t, %v; want %t", index+1, got, err, want)
		}
	}
	got, err := store.AllowWeightedRate(context.Background(), "hmac-key", start.Add(time.Minute), time.Minute, 3)
	if err != nil || got {
		t.Fatalf("first request after rollover = %t, %v; want blocked by previous window", got, err)
	}
	got, err = store.AllowWeightedRate(context.Background(), "hmac-key", start.Add(2*time.Minute), time.Minute, 3)
	if err != nil || !got {
		t.Fatalf("request after weighted history elapsed = %t, %v; want allowed", got, err)
	}
}

func TestSQLiteRateCountersFlushAndRestore(t *testing.T) {
	path := filepath.Join(projectTempDir(t), "weighted-rate-flush.db")
	store, err := OpenSQLite(path, DefaultPoolConfig())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureSchema(context.Background()); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	if err := store.StartRateCounterFlush(context.Background()); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	start := time.Unix(1_800_000_000, 0).UTC()
	for index := 0; index < 4; index++ {
		_, err := store.AllowWeightedRate(context.Background(), "restore-key", start, time.Minute, 3)
		if err != nil {
			_ = store.Close()
			t.Fatal(err)
		}
	}
	if err := store.StopRateCounterFlush(context.Background()); err != nil {
		_ = store.Close()
		t.Fatalf("flush counters: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := OpenSQLite(path, DefaultPoolConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if err := reopened.EnsureSchema(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := reopened.StartRateCounterFlush(context.Background()); err != nil {
		t.Fatal(err)
	}
	allowed, err := reopened.AllowWeightedRate(context.Background(), "restore-key", start, time.Minute, 3)
	if err != nil || allowed {
		t.Fatalf("restored counter request = %t, %v; want blocked", allowed, err)
	}
}

func TestWriteExcludedSkipsLocalCacheReconciliation(t *testing.T) {
	root := projectTempDir(t)
	store, err := OpenSQLite(filepath.Join(root, "excluded-write.db"), DefaultPoolConfig())
	if err != nil {
		t.Fatal(err)
	}
	cacheStore, err := OpenSQLite(filepath.Join(root, "excluded-write-cache.db"), DefaultPoolConfig())
	if err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	if err := store.EnsureSchema(context.Background()); err != nil {
		_ = cacheStore.Close()
		_ = store.Close()
		t.Fatal(err)
	}
	if err := cacheStore.EnsureSchema(context.Background()); err != nil {
		_ = cacheStore.Close()
		_ = store.Close()
		t.Fatal(err)
	}
	store.cache = &localCache{store: cacheStore, metadata: make(map[string]cacheTableMetadata), done: make(chan struct{})}
	t.Cleanup(func() { _ = store.Close() })

	err = store.WriteExcluded(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(context.Background(), `INSERT INTO rate_limits(key, count, prev_count, window_start, updated_at) VALUES('hmac-key', 1, 0, 100, 100)`)
		return err
	})
	if err != nil {
		t.Fatalf("WriteExcluded() error: %v", err)
	}
	if len(store.cache.metadata) != 0 {
		t.Fatalf("excluded write reconciled cache metadata: %d tables", len(store.cache.metadata))
	}
}
