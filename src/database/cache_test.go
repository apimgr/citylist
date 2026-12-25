package database

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCacheTablesIncludeEveryApplicationTable(t *testing.T) {
	got := cacheTables()
	if len(got) != 13 {
		t.Fatalf("cache table count = %d, want 13: %v", len(got), got)
	}
	for _, required := range []string{"owners", "api_tokens", "health_write_probe", "security_reports", "security_thanks", "project_pgp_key"} {
		found := false
		for _, name := range got {
			if name == required {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("cache table list is missing %q", required)
		}
	}
	for _, excluded := range []string{"rate_limits"} {
		for _, name := range got {
			if name == excluded {
				t.Errorf("cache table list must exclude %q", excluded)
			}
		}
	}
}

func prepareCacheTestStore(t *testing.T, store *Store) {
	t.Helper()
	err := store.Write(context.Background(), func(tx *sql.Tx) error {
		for _, statement := range []string{
			`CREATE TABLE IF NOT EXISTS citylist_cache_state (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
			`CREATE TABLE IF NOT EXISTS cache_meta (table_name TEXT PRIMARY KEY, synced_at TEXT NOT NULL, watermark TEXT NOT NULL DEFAULT '')`,
			`CREATE TABLE IF NOT EXISTS mirror_journal (seq INTEGER PRIMARY KEY AUTOINCREMENT, table_name TEXT NOT NULL, row_key TEXT NOT NULL, op TEXT NOT NULL CHECK(op IN ('insert','update','delete')), row_data TEXT NOT NULL, base_updated_at TEXT, base_row TEXT, new_row TEXT, written_at TEXT NOT NULL)`,
			`CREATE TABLE IF NOT EXISTS mirror_control (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
			`INSERT INTO mirror_control(key,value) VALUES('journal_enabled','1') ON CONFLICT(key) DO NOTHING`,
		} {
			if _, err := tx.ExecContext(context.Background(), statement); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := installMirrorJournal(context.Background(), store); err != nil {
		t.Fatal(err)
	}
}

func TestConfigureLocalCacheValidatesRemoteSettings(t *testing.T) {
	if err := (*Store)(nil).ConfigureLocalCache("cache.db", time.Second, time.Minute, false); err == nil {
		t.Fatal("nil store must be rejected")
	}
	if err := (&Store{}).ConfigureLocalCache("cache.db", time.Second, time.Minute, false); err == nil {
		t.Fatal("local database must be rejected")
	}
	remote := &Store{remote: true}
	for _, settings := range []struct {
		path      string
		syncEvery time.Duration
		maxAge    time.Duration
	}{{"", time.Second, time.Minute}, {"cache.db", 0, time.Minute}, {"cache.db", time.Second, 0}} {
		if err := remote.ConfigureLocalCache(settings.path, settings.syncEvery, settings.maxAge, false); err == nil {
			t.Errorf("invalid cache settings accepted: %+v", settings)
		}
	}
	dir := projectTempDir(t)
	if err := remote.ConfigureLocalCache(filepath.Join(dir, "configured-cache.db"), time.Second, time.Minute, true); err != nil {
		t.Fatalf("configure valid cache: %v", err)
	}
	if remote.cache == nil || remote.cache.store == nil || !remote.cache.offlineMode {
		t.Fatal("configured cache did not retain its store and offline setting")
	}
	if err := remote.cache.store.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestConfigureLocalCacheRemovesExcludedRowsAndMigratesSnapshotMetadata(t *testing.T) {
	path := filepath.Join(projectTempDir(t), "legacy-cache.db")
	legacy, err := OpenSQLite(path, DefaultPoolConfig())
	if err != nil {
		t.Fatal(err)
	}
	if err := legacy.EnsureSchema(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.writeDB.ExecContext(context.Background(), `INSERT INTO app_secrets(name,value,updated_at) VALUES('cookie_signing_key','private-secret','2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.writeDB.ExecContext(context.Background(), `INSERT INTO audit_log(category,action) VALUES('test','legacy')`); err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.writeDB.ExecContext(context.Background(), `INSERT INTO rate_limits(key) VALUES('192.0.2.1')`); err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.writeDB.ExecContext(context.Background(), `CREATE TABLE citylist_cache_state (key TEXT PRIMARY KEY, value TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	legacyStamp := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := legacy.writeDB.ExecContext(context.Background(), `INSERT INTO citylist_cache_state(key,value) VALUES('last_sync',?)`, legacyStamp); err != nil {
		t.Fatal(err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}

	remote := &Store{remote: true}
	if err := remote.ConfigureLocalCache(path, time.Minute, time.Hour, true); err != nil {
		t.Fatalf("configure migrated cache: %v", err)
	}
	t.Cleanup(func() { _ = remote.cache.store.Close() })
	for _, mirrored := range []string{"app_secrets", "audit_log"} {
		var count int
		if err := remote.cache.store.readDB.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, mirrored).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 1 {
			t.Errorf("required mirrored table %q is missing", mirrored)
		}
	}
	var rateLimitCount int
	if err := remote.cache.store.readDB.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='rate_limits'`).Scan(&rateLimitCount); err != nil {
		t.Fatal(err)
	}
	if rateLimitCount != 0 {
		t.Fatal("rate-limit counters were copied into the remote database mirror")
	}
	var metadataRows int
	if err := remote.cache.store.readDB.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM cache_meta`).Scan(&metadataRows); err != nil {
		t.Fatal(err)
	}
	if metadataRows != len(cacheTables()) || !remote.cache.hasSnapshot() {
		t.Fatalf("migrated cache metadata rows = %d, want %d complete snapshot rows", metadataRows, len(cacheTables()))
	}
	var secureDelete int
	if err := remote.cache.store.writeDB.QueryRowContext(context.Background(), `PRAGMA secure_delete`).Scan(&secureDelete); err != nil || secureDelete != 1 {
		t.Fatalf("cache secure_delete = %d, error = %v, want 1", secureDelete, err)
	}
}

func TestCacheWatermarkRoundTripsDriverValues(t *testing.T) {
	values := []any{int64(42), float64(3.5), "2026-01-01T00:00:00Z", []byte("binary-time"), time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	for _, value := range values {
		encoded, err := encodeCacheWatermark(value)
		if err != nil {
			t.Fatalf("encode %T watermark: %v", value, err)
		}
		decoded, err := decodeCacheWatermark(encoded)
		if err != nil {
			t.Fatalf("decode %T watermark: %v", value, err)
		}
		switch original := value.(type) {
		case []byte:
			if !bytes.Equal(decoded.([]byte), original) {
				t.Errorf("decoded byte watermark = %q, want %q", decoded, original)
			}
		case time.Time:
			if !decoded.(time.Time).Equal(original) {
				t.Errorf("decoded time watermark = %v, want %v", decoded, original)
			}
		default:
			if decoded != value {
				t.Errorf("decoded %T watermark = %#v, want %#v", value, decoded, value)
			}
		}
	}
}

func TestRemoteEmptinessCheckIncludesRemoteOnlyTables(t *testing.T) {
	dir := projectTempDir(t)
	remote, err := OpenSQLite(filepath.Join(dir, "remote-empty-check.db"), DefaultPoolConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = remote.Close() }()
	if err := remote.EnsureSchema(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, statement := range schemaStatements {
		if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(statement)), "CREATE INDEX") {
			continue
		}
		if _, err := remote.writeDB.ExecContext(context.Background(), prefixDatabaseSQL(statement)); err != nil {
			t.Fatalf("create remote schema: %v", err)
		}
	}
	remote.remote = true
	remote.dialect = "libsql"
	if _, err := remote.writeDB.ExecContext(context.Background(), `INSERT INTO srv_app_secrets(name,value,updated_at) VALUES('cookie_signing_key','remote-only','2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}

	cacheStore, err := OpenSQLite(filepath.Join(dir, "empty-check-cache.db"), DefaultPoolConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cacheStore.Close() }()
	if err := cacheStore.EnsureSchema(context.Background()); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	metadata := make(map[string]cacheTableMetadata, len(cacheTables()))
	for _, table := range cacheTables() {
		metadata[table] = cacheTableMetadata{syncedAt: now}
	}
	remote.cache = &localCache{store: cacheStore, maxAge: time.Hour, lastSync: now, metadata: metadata}

	empty, err := remote.IsEmpty(context.Background())
	if err != nil {
		t.Fatalf("check remote database emptiness: %v", err)
	}
	if empty {
		t.Fatal("remote-only app_secrets data was hidden by the local cache")
	}
}

func TestRemoteHasColumnBypassesLocalCacheSchema(t *testing.T) {
	dir := projectTempDir(t)
	remote, err := OpenSQLite(filepath.Join(dir, "remote-column-check.db"), DefaultPoolConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = remote.Close() }()
	if err := remote.EnsureSchema(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, statement := range schemaStatements {
		if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(statement)), "CREATE INDEX") {
			continue
		}
		if _, err := remote.writeDB.ExecContext(context.Background(), prefixDatabaseSQL(statement)); err != nil {
			t.Fatalf("create remote schema: %v", err)
		}
	}
	if _, err := remote.writeDB.ExecContext(context.Background(), `ALTER TABLE srv_security_reports ADD COLUMN security_id TEXT`); err != nil {
		t.Fatal(err)
	}
	remote.remote = true
	remote.dialect = "libsql"

	cacheStore, err := OpenSQLite(filepath.Join(dir, "column-check-cache.db"), DefaultPoolConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cacheStore.Close() }()
	if err := cacheStore.EnsureSchema(context.Background()); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	metadata := make(map[string]cacheTableMetadata, len(cacheTables()))
	for _, table := range cacheTables() {
		metadata[table] = cacheTableMetadata{syncedAt: now}
	}
	remote.cache = &localCache{store: cacheStore, maxAge: time.Hour, lastSync: now, metadata: metadata}

	found, err := remote.HasColumn(context.Background(), "security_reports", "security_id")
	if err != nil {
		t.Fatalf("query remote column: %v", err)
	}
	if !found {
		t.Fatal("remote-only security_id column was hidden by the local cache schema")
	}
}

func TestLocalCacheStateAndAvailabilityHelpers(t *testing.T) {
	dir := projectTempDir(t)
	store, err := OpenSQLite(filepath.Join(dir, "cache-state.db"), DefaultPoolConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	if err := store.EnsureSchema(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := store.writeDB.ExecContext(context.Background(), `CREATE TABLE citylist_cache_state (key TEXT PRIMARY KEY, value TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.writeDB.ExecContext(context.Background(), `CREATE TABLE cache_meta (table_name TEXT PRIMARY KEY, synced_at TEXT NOT NULL, watermark TEXT NOT NULL DEFAULT '')`); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	metadata := make(map[string]cacheTableMetadata, len(cacheTables()))
	for _, table := range cacheTables() {
		metadata[table] = cacheTableMetadata{syncedAt: now}
		if _, err := store.writeDB.ExecContext(context.Background(), `INSERT INTO cache_meta(table_name,synced_at,watermark) VALUES(?,?, '')`, table, now.Format(time.RFC3339Nano)); err != nil {
			t.Fatal(err)
		}
	}
	cache := &localCache{store: store, maxAge: time.Hour, lastSync: now, metadata: metadata, offline: true}
	owner := &Store{cache: cache}
	if !cache.usable(now) || !cache.hasSnapshot() || !owner.UsingOfflineCache() {
		t.Fatal("fresh synchronized offline cache should be usable")
	}
	ownerMetadata := cache.metadata["owners"]
	cache.metadata["owners"] = cacheTableMetadata{syncedAt: now.Add(-2 * time.Hour)}
	if cache.usable(now) {
		t.Fatal("a cache with one table older than max_age should not be served while online")
	}
	cache.metadata["owners"] = ownerMetadata
	cache.setDirty(true)
	if cache.usable(now) || cache.hasSnapshot() || owner.UsingOfflineCache() {
		t.Fatal("dirty cache should not be usable as an offline snapshot")
	}
	var dirty string
	if err := store.readDB.QueryRowContext(context.Background(), `SELECT value FROM citylist_cache_state WHERE key='dirty'`).Scan(&dirty); err != nil || dirty != "1" {
		t.Fatalf("persisted dirty state = %q, error = %v", dirty, err)
	}
	cache.setDirty(false)
	cache.setStale()
	if cache.usable(now) || cache.hasSnapshot() || owner.UsingOfflineCache() {
		t.Fatal("stale cache should not be usable")
	}
	var stamp string
	if err := store.readDB.QueryRowContext(context.Background(), `SELECT value FROM citylist_cache_state WHERE key='last_sync'`).Scan(&stamp); err != nil || stamp != "" {
		t.Fatalf("persisted sync timestamp = %q, error = %v", stamp, err)
	}
	if (&Store{}).UsingOfflineCache() {
		t.Fatal("store without cache must not claim offline-cache mode")
	}
}

func TestRemoteUnavailableClassifier(t *testing.T) {
	for _, message := range []string{"connection refused", "Connection reset", "network is unreachable", "no such host", "i/o timeout", "deadline exceeded", "temporarily unavailable", "server misbehaving", "status 503"} {
		if !isRemoteUnavailable(errors.New(message)) {
			t.Errorf("remote failure %q was not recognized", message)
		}
	}
	if isRemoteUnavailable(nil) || isRemoteUnavailable(errors.New("invalid query")) {
		t.Fatal("non-connectivity error was classified as remote unavailable")
	}
}

func TestLocalCacheDeleteRowRemovesOnlyAffectedRow(t *testing.T) {
	dir := projectTempDir(t)
	store, err := OpenSQLite(filepath.Join(dir, "cache-delete.db"), DefaultPoolConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	if err := store.EnsureSchema(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := store.writeDB.ExecContext(context.Background(), `INSERT INTO owners(id) VALUES('affected'),('unrelated')`); err != nil {
		t.Fatal(err)
	}
	cache := &localCache{store: store}
	if err := cache.deleteRow(context.Background(), "owners", []string{"id"}, []any{"affected"}); err != nil {
		t.Fatalf("delete affected row: %v", err)
	}
	var count int
	if err := store.readDB.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM owners WHERE id='affected'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("affected row count = %d, error = %v", count, err)
	}
	if err := store.readDB.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM owners WHERE id='unrelated'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("unrelated row count = %d, error = %v", count, err)
	}
	if err := cache.deleteRow(context.Background(), "owners; DROP TABLE owners", []string{"id"}, []any{"unrelated"}); err == nil {
		t.Fatal("unsafe table name must be rejected")
	}
}

func TestRemoteWriteSurvivesCacheRowFailureAndInvalidatesAffectedRow(t *testing.T) {
	dir := projectTempDir(t)
	remote, err := OpenSQLite(filepath.Join(dir, "remote-cache-write.db"), DefaultPoolConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = remote.Close() }()
	for _, statement := range schemaStatements {
		if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(statement)), "CREATE INDEX") {
			continue
		}
		if _, err := remote.writeDB.ExecContext(context.Background(), prefixDatabaseSQL(statement)); err != nil {
			t.Fatalf("create remote schema: %v", err)
		}
	}
	remote.remote = true
	remote.dialect = "libsql"
	if _, err := remote.writeDB.ExecContext(context.Background(), `INSERT INTO srv_owners(id,last_seen_at) VALUES('affected',0)`); err != nil {
		t.Fatal(err)
	}
	cacheStore, err := OpenSQLite(filepath.Join(dir, "write-cache.db"), DefaultPoolConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cacheStore.Close() }()
	if err := cacheStore.EnsureSchema(context.Background()); err != nil {
		t.Fatal(err)
	}
	prepareCacheTestStore(t, cacheStore)
	if _, err := cacheStore.writeDB.ExecContext(context.Background(), `INSERT INTO owners(id) VALUES('affected'),('unrelated')`); err != nil {
		t.Fatal(err)
	}
	if _, err := cacheStore.writeDB.ExecContext(context.Background(), `CREATE TRIGGER reject_owner_cache BEFORE INSERT ON owners BEGIN SELECT RAISE(ABORT, 'cache write blocked'); END`); err != nil {
		t.Fatal(err)
	}
	cache := &localCache{store: cacheStore, maxAge: time.Hour, lastSync: time.Now().UTC()}
	remote.cache = cache
	if err := remote.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(context.Background(), `UPDATE srv_owners SET last_seen_at=1 WHERE id='affected'`)
		return err
	}); err != nil {
		t.Fatalf("remote write should remain successful when cache reconciliation fails: %v", err)
	}
	var count int
	if err := cacheStore.readDB.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM owners WHERE id='affected'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("affected cached row count = %d, error = %v", count, err)
	}
	if err := cacheStore.readDB.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM owners WHERE id='unrelated'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("unrelated cached row count = %d, error = %v", count, err)
	}
	if cache.dirty {
		t.Fatal("successful targeted cache deletion should not mark the cache dirty")
	}
	if err := remote.readDB.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM srv_owners WHERE id='affected'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("remote write was not committed: count=%d error=%v", count, err)
	}
	if _, err := cacheStore.writeDB.ExecContext(context.Background(), `DROP TRIGGER reject_owner_cache`); err != nil {
		t.Fatal(err)
	}
	if _, err := cacheStore.writeDB.ExecContext(context.Background(), `INSERT INTO owners(id) VALUES('affected')`); err != nil {
		t.Fatal(err)
	}
	if _, err := cacheStore.writeDB.ExecContext(context.Background(), `CREATE TRIGGER reject_owner_cache BEFORE INSERT ON owners BEGIN SELECT RAISE(ABORT, 'cache write blocked'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := cacheStore.writeDB.ExecContext(context.Background(), `CREATE TRIGGER reject_owner_delete BEFORE DELETE ON owners BEGIN SELECT RAISE(ABORT, 'cache delete blocked'); END`); err != nil {
		t.Fatal(err)
	}
	if err := remote.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(context.Background(), `UPDATE srv_owners SET last_seen_at=2 WHERE id='affected'`)
		return err
	}); err != nil {
		t.Fatalf("second remote write should remain successful: %v", err)
	}
	if !cache.dirty || cache.usable(time.Now().UTC()) {
		t.Fatal("failed affected-row cleanup must leave the cache dirty and bypassable")
	}
}

func TestOfflineCacheServesReadsAndRejectsWrites(t *testing.T) {
	dir := projectTempDir(t)
	remote, err := OpenSQLite(filepath.Join(dir, "remote-offline.db"), DefaultPoolConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = remote.Close() }()
	if err := remote.EnsureSchema(context.Background()); err != nil {
		t.Fatal(err)
	}
	remote.remote = true
	cacheStore, err := OpenSQLite(filepath.Join(dir, "offline-cache.db"), DefaultPoolConfig())
	if err != nil {
		t.Fatal(err)
	}
	if err := cacheStore.EnsureSchema(context.Background()); err != nil {
		t.Fatal(err)
	}
	prepareCacheTestStore(t, cacheStore)
	if _, err := cacheStore.writeDB.ExecContext(context.Background(), `INSERT INTO owners(id) VALUES('cached-owner')`); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	metadata := make(map[string]cacheTableMetadata, len(cacheTables()))
	for _, table := range cacheTables() {
		metadata[table] = cacheTableMetadata{syncedAt: now}
		if _, err := cacheStore.writeDB.ExecContext(context.Background(), `INSERT INTO cache_meta(table_name,synced_at,watermark) VALUES(?,?, '')`, table, now.Format(time.RFC3339Nano)); err != nil {
			t.Fatal(err)
		}
	}
	cache := &localCache{store: cacheStore, maxAge: time.Hour, offlineMode: true, lastSync: now, metadata: metadata, offline: true}
	remote.cache = cache
	if err := remote.Read(context.Background(), func(ctx context.Context, reader Reader) error {
		var count int
		if err := reader.QueryRowContext(ctx, `SELECT COUNT(*) FROM owners WHERE id='cached-owner'`).Scan(&count); err != nil {
			return err
		}
		if count != 1 {
			return errors.New("offline read did not use the cached owner row")
		}
		return nil
	}); err != nil {
		t.Fatalf("offline cache read failed: %v", err)
	}
	if err := remote.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(context.Background(), `UPDATE owners SET last_seen_at=1 WHERE id='cached-owner'`)
		return err
	}); err != nil {
		t.Fatalf("offline cache write failed: %v", err)
	}
	var lastSeen int64
	if err := cacheStore.readDB.QueryRowContext(context.Background(), `SELECT last_seen_at FROM owners WHERE id='cached-owner'`).Scan(&lastSeen); err != nil || lastSeen != 1 {
		t.Fatalf("offline cached write last_seen_at = %d, error = %v", lastSeen, err)
	}
	var journalEntries int
	if err := cacheStore.readDB.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM mirror_journal`).Scan(&journalEntries); err != nil || journalEntries != 2 {
		t.Fatalf("offline mirror journal entries = %d, error = %v, want the initial row and offline update", journalEntries, err)
	}
}

func TestLocalCacheSyncIsAtomicAndRemoteWins(t *testing.T) {
	dir := projectTempDir(t)
	remote, err := OpenSQLite(filepath.Join(dir, "remote.db"), DefaultPoolConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = remote.Close() }()
	if err := remote.EnsureSchema(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, statement := range schemaStatements {
		if len(statement) >= 12 && statement[:12] == "CREATE INDEX" {
			continue
		}
		if _, err := remote.writeDB.ExecContext(context.Background(), prefixDatabaseSQL(statement)); err != nil {
			t.Fatalf("create prefixed remote schema: %v", err)
		}
	}
	remote.remote = true
	remote.dialect = "libsql"
	if _, err := remote.writeDB.ExecContext(context.Background(), `INSERT INTO srv_owners(id) VALUES('remote-owner')`); err != nil {
		t.Fatal(err)
	}
	if _, err := remote.writeDB.ExecContext(context.Background(), `INSERT INTO srv_security_reports(tracking_id,severity,component,body_enc,body_alg,token_hash,updated_at) VALUES('report-1','low','original',x'01','aes-256-gcm','hash-1','2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	cacheStore, err := OpenSQLite(filepath.Join(dir, "cache.db"), DefaultPoolConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cacheStore.Close() }()
	if err := cacheStore.EnsureSchema(context.Background()); err != nil {
		t.Fatal(err)
	}
	prepareCacheTestStore(t, cacheStore)
	if _, err := cacheStore.writeDB.ExecContext(context.Background(), `INSERT INTO owners(id) VALUES('stale-owner')`); err != nil {
		t.Fatal(err)
	}
	cache := &localCache{store: cacheStore}
	if err := cache.sync(context.Background(), remote); err != nil {
		t.Fatal(err)
	}
	var ownerCount int
	if err := cacheStore.readDB.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM owners WHERE id='remote-owner'`).Scan(&ownerCount); err != nil {
		t.Fatal(err)
	}
	if ownerCount != 1 {
		t.Fatalf("cached owner count = %d, want 1", ownerCount)
	}
	if err := cacheStore.readDB.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM owners WHERE id='stale-owner'`).Scan(&ownerCount); err != nil {
		t.Fatal(err)
	}
	if ownerCount != 0 {
		t.Fatalf("stale cached owner count = %d, want 0", ownerCount)
	}
	var cachedComponent string
	if err := cacheStore.readDB.QueryRowContext(context.Background(), `SELECT component FROM security_reports WHERE tracking_id='report-1'`).Scan(&cachedComponent); err != nil || cachedComponent != "original" {
		t.Fatalf("initial cached report component = %q, error = %v", cachedComponent, err)
	}
	var metadataRows int
	if err := cacheStore.readDB.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM cache_meta`).Scan(&metadataRows); err != nil || metadataRows != len(cacheTables()) {
		t.Fatalf("cache metadata rows = %d, error = %v, want %d", metadataRows, err, len(cacheTables()))
	}
	var encodedWatermark string
	if err := cacheStore.readDB.QueryRowContext(context.Background(), `SELECT watermark FROM cache_meta WHERE table_name='security_reports'`).Scan(&encodedWatermark); err != nil || encodedWatermark == "" {
		t.Fatalf("security report watermark = %q, error = %v", encodedWatermark, err)
	}
	if _, err := remote.writeDB.ExecContext(context.Background(), `UPDATE srv_security_reports SET component='updated',updated_at='2026-01-02T00:00:00Z' WHERE tracking_id='report-1'`); err != nil {
		t.Fatal(err)
	}
	if err := cache.sync(context.Background(), remote); err != nil {
		t.Fatalf("incremental cache sync: %v", err)
	}
	if err := cacheStore.readDB.QueryRowContext(context.Background(), `SELECT component FROM security_reports WHERE tracking_id='report-1'`).Scan(&cachedComponent); err != nil || cachedComponent != "updated" {
		t.Fatalf("incrementally updated cached report component = %q, error = %v", cachedComponent, err)
	}
	if _, err := remote.writeDB.ExecContext(context.Background(), `DELETE FROM srv_security_reports WHERE tracking_id='report-1'`); err != nil {
		t.Fatal(err)
	}
	if err := cache.sync(context.Background(), remote); err != nil {
		t.Fatalf("cache sync after remote delete: %v", err)
	}
	if err := cacheStore.readDB.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM security_reports WHERE tracking_id='report-1'`).Scan(&ownerCount); err != nil || ownerCount != 0 {
		t.Fatalf("deleted report cache count = %d, error = %v", ownerCount, err)
	}
	if _, err := remote.writeDB.ExecContext(context.Background(), `DROP TABLE srv_project_pgp_key`); err != nil {
		t.Fatal(err)
	}
	if _, err := remote.writeDB.ExecContext(context.Background(), `INSERT INTO srv_owners(id) VALUES('second-owner')`); err != nil {
		t.Fatal(err)
	}
	if err := cache.sync(context.Background(), remote); err == nil {
		t.Fatal("expected failed reconciliation after a remote table disappeared")
	}
	if err := cacheStore.readDB.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM owners WHERE id='remote-owner'`).Scan(&ownerCount); err != nil {
		t.Fatal(err)
	}
	if ownerCount != 1 {
		t.Fatalf("failed sync changed prior cache snapshot: owner count = %d", ownerCount)
	}
	if err := cacheStore.readDB.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM owners WHERE id='second-owner'`).Scan(&ownerCount); err != nil {
		t.Fatal(err)
	}
	if ownerCount != 0 {
		t.Fatalf("failed sync committed new cache rows: count = %d", ownerCount)
	}
	if err := cache.syncFull(context.Background(), remote); err == nil {
		t.Fatal("expected failed per-table full sync after a remote table disappeared")
	}
	if err := cacheStore.readDB.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM owners WHERE id='second-owner'`).Scan(&ownerCount); err != nil {
		t.Fatal(err)
	}
	if ownerCount != 1 {
		t.Fatalf("full sync did not commit the completed owners table before a later table failed: count = %d", ownerCount)
	}
}
