package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"math/rand"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	_ "modernc.org/sqlite"
)

const (
	defaultReadTimeout  = 5 * time.Second
	defaultWriteTimeout = 10 * time.Second
	maxWriteAttempts    = 5
)

// Store owns the read-only and single-writer SQLite pools for one database.
type Store struct {
	dbMu    sync.RWMutex
	writeDB *sql.DB
	readDB  *sql.DB
	remote  bool
	dialect string
	memory  bool
	cache   *localCache
	tokenIDColumn string
	rateMu sync.Mutex
	rateCounters map[string]rateCounterState
	rateCancel context.CancelFunc
	rateDone chan struct{}
}

type rateCounterState struct {
	count int64
	previous int64
	start int64
	updated int64
}

// OpenLibSQL opens bounded read and single-writer pools for a remote libSQL URL.
func OpenLibSQL(rawURL, token string, pool PoolConfig) (*Store, error) {
	if pool.MaxOpen < 1 {
		pool.MaxOpen = 25
	}
	if pool.MaxIdle < 0 {
		return nil, errors.New("database pool max_idle must not be negative")
	}
	maxLifetime, err := parseDuration(pool.MaxLifetime, 5*time.Minute)
	if err != nil {
		return nil, fmt.Errorf("invalid database pool max_lifetime: %w", err)
	}
	maxIdleTime, err := parseDuration(pool.MaxIdleTime, time.Minute)
	if err != nil {
		return nil, fmt.Errorf("invalid database pool max_idle_time: %w", err)
	}
	writeDB, err := openLibSQLPool(rawURL, token, 1, 1, maxLifetime, maxIdleTime)
	if err != nil {
		return nil, err
	}
	readDB, err := openLibSQLPool(rawURL, token, pool.MaxOpen, pool.MaxIdle, maxLifetime, maxIdleTime)
	if err != nil {
		_ = writeDB.Close()
		return nil, err
	}
	return &Store{writeDB: writeDB, readDB: readDB, remote: true, dialect: "libsql"}, nil
}


// OpenSQL opens a pooled PostgreSQL, MySQL/MariaDB, or MSSQL store.
func OpenSQL(driverName, dsn string, pool PoolConfig) (*Store, error) {
	name, err := sqlDriverName(driverName)
	if err != nil {
		return nil, err
	}
	if pool.MaxOpen < 1 {
		pool.MaxOpen = 25
	}
	if pool.MaxIdle < 0 {
		return nil, errors.New("database pool max_idle must not be negative")
	}
	maxLifetime, err := parseDuration(pool.MaxLifetime, 5*time.Minute)
	if err != nil {
		return nil, fmt.Errorf("invalid database pool max_lifetime: %w", err)
	}
	maxIdleTime, err := parseDuration(pool.MaxIdleTime, time.Minute)
	if err != nil {
		return nil, fmt.Errorf("invalid database pool max_idle_time: %w", err)
	}
	writer, err := sql.Open(name, dsn)
	if err != nil {
		return nil, fmt.Errorf("open %s writer: %w", driverName, err)
	}
	reader, err := sql.Open(name, dsn)
	if err != nil {
		_ = writer.Close()
		return nil, fmt.Errorf("open %s reader: %w", driverName, err)
	}
	for _, handle := range []*sql.DB{writer, reader} {
		handle.SetMaxOpenConns(pool.MaxOpen)
		handle.SetMaxIdleConns(min(pool.MaxOpen, pool.MaxIdle))
		handle.SetConnMaxLifetime(maxLifetime)
		handle.SetConnMaxIdleTime(maxIdleTime)
	}
	store := &Store{writeDB: writer, readDB: reader, remote: true, dialect: strings.ToLower(driverName)}
	return store, nil
}

// Reader exposes query operations without exposing write-capable handles.
type Reader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// PoolConfig controls the bounded reader pool.
type PoolConfig struct {
	MaxOpen     int
	MaxIdle     int
	MaxLifetime string
	MaxIdleTime string
}

// DefaultPoolConfig returns the database pool defaults from AI.md PART 10.
func DefaultPoolConfig() PoolConfig {
	return PoolConfig{MaxOpen: 25, MaxIdle: 5, MaxLifetime: "5m", MaxIdleTime: "1m"}
}

// OpenSQLite opens a local SQLite database with separate read and write pools.
func OpenSQLite(path string, pool PoolConfig) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("database path is required")
	}
	if pool.MaxOpen < 1 {
		pool.MaxOpen = 25
	}
	if pool.MaxIdle < 0 {
		return nil, errors.New("database pool max_idle must not be negative")
	}
	maxLifetime, err := parseDuration(pool.MaxLifetime, 5*time.Minute)
	if err != nil {
		return nil, fmt.Errorf("invalid database pool max_lifetime: %w", err)
	}
	maxIdleTime, err := parseDuration(pool.MaxIdleTime, time.Minute)
	if err != nil {
		return nil, fmt.Errorf("invalid database pool max_idle_time: %w", err)
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve database path: %w", err)
	}
	if err := prepareDatabaseFile(absPath); err != nil {
		return nil, err
	}

	writeDSN := sqliteDSN(absPath, false)
	writeDB, err := sql.Open("sqlite", writeDSN)
	if err != nil {
		return nil, fmt.Errorf("open SQLite writer: %w", err)
	}
	writeDB.SetMaxOpenConns(1)
	writeDB.SetMaxIdleConns(1)
	writeDB.SetConnMaxLifetime(0)

	readDB, err := sql.Open("sqlite", sqliteDSN(absPath, true))
	if err != nil {
		_ = writeDB.Close()
		return nil, fmt.Errorf("open SQLite reader: %w", err)
	}
	readDB.SetMaxOpenConns(pool.MaxOpen)
	readDB.SetMaxIdleConns(min(pool.MaxOpen, pool.MaxIdle))
	readDB.SetConnMaxLifetime(maxLifetime)
	readDB.SetConnMaxIdleTime(maxIdleTime)

	store := &Store{writeDB: writeDB, readDB: readDB, dialect: "sqlite"}
	if err := store.ping(); err != nil {
		_ = readDB.Close()
		_ = writeDB.Close()
		return nil, err
	}
	if err := store.verifyWAL(); err != nil {
		_ = readDB.Close()
		_ = writeDB.Close()
		return nil, err
	}
	return store, nil
}

// OpenSQLiteMemory creates a private in-process database for read-only startup fallback.
func OpenSQLiteMemory(pool PoolConfig) (*Store, error) {
	if pool.MaxOpen < 1 {
		pool.MaxOpen = 25
	}
	if pool.MaxIdle < 0 {
		return nil, errors.New("database pool max_idle must not be negative")
	}
	maxLifetime, err := parseDuration(pool.MaxLifetime, 5*time.Minute)
	if err != nil {
		return nil, fmt.Errorf("invalid database pool max_lifetime: %w", err)
	}
	maxIdleTime, err := parseDuration(pool.MaxIdleTime, time.Minute)
	if err != nil {
		return nil, fmt.Errorf("invalid database pool max_idle_time: %w", err)
	}
	name := "citylist-fallback-" + uuid.NewString()
	writeDB, err := sql.Open("sqlite", sqliteMemoryDSN(name, false))
	if err != nil {
		return nil, fmt.Errorf("open fallback SQLite writer: %w", err)
	}
	writeDB.SetMaxOpenConns(1)
	writeDB.SetMaxIdleConns(1)
	readDB, err := sql.Open("sqlite", sqliteMemoryDSN(name, true))
	if err != nil {
		_ = writeDB.Close()
		return nil, fmt.Errorf("open fallback SQLite reader: %w", err)
	}
	readDB.SetMaxOpenConns(pool.MaxOpen)
	readDB.SetMaxIdleConns(min(pool.MaxOpen, pool.MaxIdle))
	readDB.SetConnMaxLifetime(maxLifetime)
	readDB.SetConnMaxIdleTime(maxIdleTime)
	store := &Store{writeDB: writeDB, readDB: readDB, memory: true, dialect: "sqlite"}
	if err := store.ping(); err != nil {
		_ = readDB.Close()
		_ = writeDB.Close()
		return nil, err
	}
	return store, nil
}

func sqliteMemoryDSN(name string, readOnly bool) string {
	query := url.Values{}
	query.Set("mode", "memory")
	query.Set("cache", "shared")
	query.Add("_pragma", "busy_timeout(10000)")
	query.Add("_pragma", "foreign_keys(1)")
	if readOnly {
		query.Add("_pragma", "query_only(1)")
	} else {
		query.Set("_txlock", "immediate")
	}
	return "file:" + name + "?" + query.Encode()
}

func parseDuration(value string, fallback time.Duration) (time.Duration, error) {
	if strings.TrimSpace(value) == "" {
		return fallback, nil
	}
	duration, err := time.ParseDuration(value)
	if err != nil || duration < 0 {
		return 0, fmt.Errorf("must be a non-negative duration")
	}
	return duration, nil
}

func prepareDatabaseFile(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return fmt.Errorf("create database directory: %w", err)
	}
	if err := os.Chmod(filepath.Dir(path), 0700); err != nil {
		return fmt.Errorf("secure database directory: %w", err)
	}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		file, createErr := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if createErr != nil && !os.IsExist(createErr) {
			return fmt.Errorf("create database file: %w", createErr)
		}
		if createErr == nil {
			if closeErr := file.Close(); closeErr != nil {
				return fmt.Errorf("close new database file: %w", closeErr)
			}
		}
		info, err = os.Lstat(path)
	}
	if err != nil {
		return fmt.Errorf("inspect database file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return errors.New("database path must be a regular file")
	}
	if err := os.Chmod(path, 0600); err != nil {
		return fmt.Errorf("secure database file: %w", err)
	}
	return nil
}

func sqliteDSN(path string, readOnly bool) string {
	fileURL := url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	query := url.Values{}
	query.Add("_pragma", "busy_timeout(10000)")
	query.Add("_pragma", "journal_mode(WAL)")
	query.Add("_pragma", "synchronous(NORMAL)")
	query.Add("_pragma", "foreign_keys(1)")
	if readOnly {
		query.Add("_pragma", "query_only(1)")
	}
	fileURL.RawQuery = query.Encode()
	if !readOnly {
		return fileURL.String() + "&_txlock=immediate"
	}
	return fileURL.String()
}

func (s *Store) ping() error {
	ctx, cancel := context.WithTimeout(context.Background(), defaultReadTimeout)
	defer cancel()
	if err := s.writeDB.PingContext(ctx); err != nil {
		return fmt.Errorf("database writer ping failed: %w", err)
	}
	if err := s.readDB.PingContext(ctx); err != nil {
		return fmt.Errorf("database reader ping failed: %w", err)
	}
	return nil
}

func (s *Store) verifyWAL() error {
	ctx, cancel := context.WithTimeout(context.Background(), defaultReadTimeout)
	defer cancel()
	var mode string
	if err := s.writeDB.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); err != nil {
		return fmt.Errorf("check SQLite journal mode: %w", err)
	}
	if !strings.EqualFold(mode, "wal") {
		return fmt.Errorf("SQLite database refused WAL mode: %s", mode)
	}
	return nil
}

// Read runs a bounded read-only operation against the reader pool.
func (s *Store) Read(ctx context.Context, fn func(context.Context, Reader) error) error {
	if fn == nil {
		return errors.New("database read callback is required")
	}
	s.dbMu.RLock()
	defer s.dbMu.RUnlock()
	ctx, cancel := context.WithTimeout(ctx, defaultReadTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.cache != nil {
		if s.cache.usable(time.Now()) {
			if err := fn(ctx, s.cache.store.readDB); err == nil {
				return nil
			}
		}
		err := fn(ctx, s.readDB)
		if err == nil || !s.cache.offlineMode || !isRemoteUnavailable(err) || !s.cache.hasSnapshot() {
			return err
		}
		cacheErr := fn(ctx, s.cache.store.readDB)
		if cacheErr != nil && strings.Contains(strings.ToLower(cacheErr.Error()), "no such table") {
			return err
		}
		return cacheErr
	}
	return fn(ctx, s.readDB)
}

// HasColumn reports whether an application table contains a column.
func (s *Store) HasColumn(ctx context.Context, table, column string) (bool, error) {
	if !simpleIdentifier(table) || !simpleIdentifier(column) {
		return false, errors.New("database table and column names must be simple identifiers")
	}
	s.dbMu.RLock()
	remote := s.remote
	if remote {
		defer s.dbMu.RUnlock()
		ctx, cancel := context.WithTimeout(ctx, defaultReadTimeout)
		defer cancel()
		return hasDatabaseColumn(ctx, s.readDB, DatabaseObjectName(table, map[bool]string{true: "libsql", false: "sqlite"}[remote]), s.dialect, column)
	}
	s.dbMu.RUnlock()
	found := false
	err := s.Read(ctx, func(ctx context.Context, reader Reader) (retErr error) {
		var err error
		found, err = hasDatabaseColumn(ctx, reader, table, s.dialect, column)
		return err
	})
	return found, err
}

func hasDatabaseColumn(ctx context.Context, reader Reader, table, dialect, column string) (bool, error) {
	rows, err := columnInfoRows(ctx, reader, table, dialect)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var ordinal, notNull, primaryKey int
		var name, columnType string
		var defaultValue any
		if err := rows.Scan(&ordinal, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	return false, nil
}

func columnInfoRows(ctx context.Context, queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, table, dialect string) (*sql.Rows, error) {
	if !simpleIdentifier(table) {
		return nil, fmt.Errorf("database table name is invalid")
	}
	switch dialect {
	case "postgres":
		query := `SELECT ordinal_position - 1, column_name, data_type, CASE WHEN is_nullable = 'NO' THEN 1 ELSE 0 END, column_default, CASE WHEN EXISTS (SELECT 1 FROM information_schema.table_constraints tc JOIN information_schema.key_column_usage ku ON tc.constraint_name = ku.constraint_name AND tc.table_schema = ku.table_schema WHERE tc.constraint_type = 'PRIMARY KEY' AND tc.table_schema = c.table_schema AND tc.table_name = c.table_name AND ku.column_name = c.column_name) THEN 1 ELSE 0 END FROM information_schema.columns c WHERE table_schema = current_schema() AND table_name = ? ORDER BY ordinal_position`
		return queryer.QueryContext(ctx, query, table)
	case "mysql":
		query := `SELECT ordinal_position - 1, column_name, column_type, CASE WHEN is_nullable = 'NO' THEN 1 ELSE 0 END, column_default, CASE WHEN column_key = 'PRI' THEN 1 ELSE 0 END FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = ? ORDER BY ordinal_position`
		return queryer.QueryContext(ctx, query, table)
	case "mssql":
		query := `SELECT c.column_id - 1, c.name, TYPE_NAME(c.user_type_id), CASE WHEN c.is_nullable = 0 THEN 1 ELSE 0 END, dc.definition, CASE WHEN EXISTS (SELECT 1 FROM sys.indexes i JOIN sys.index_columns ic ON i.object_id = ic.object_id AND i.index_id = ic.index_id WHERE i.is_primary_key = 1 AND i.object_id = c.object_id AND ic.column_id = c.column_id) THEN 1 ELSE 0 END FROM sys.columns c LEFT JOIN sys.default_constraints dc ON dc.parent_object_id = c.object_id AND dc.parent_column_id = c.column_id WHERE c.object_id = OBJECT_ID(?) ORDER BY c.column_id`
		return queryer.QueryContext(ctx, query, table)
	default:
		return queryer.QueryContext(ctx, "PRAGMA table_info("+table+")")
	}
}

func simpleIdentifier(value string) bool {
	if value == "" {
		return false
	}
	for _, character := range value {
		if character != '_' && (character < 'a' || character > 'z') && (character < 'A' || character > 'Z') && (character < '0' || character > '9') {
			return false
		}
	}
	return true
}

// Write runs a bounded write transaction and retries SQLite busy errors.
func (s *Store) Write(ctx context.Context, fn func(*sql.Tx) error) error {
	return s.write(ctx, fn, true)
}

// WriteExcluded writes only to tables that are excluded from the local cache.
// Callers must not use it for application data, because it skips cache sync.
func (s *Store) WriteExcluded(ctx context.Context, fn func(*sql.Tx) error) error {
	return s.write(ctx, fn, false)
}

func (s *Store) writeRemoteExcluded(ctx context.Context, fn func(*sql.Tx) error) error {
	if s == nil || !s.remote || fn == nil {
		return errors.New("remote excluded write requires a remote database and callback")
	}
	s.dbMu.RLock()
	defer s.dbMu.RUnlock()
	writeCtx, cancel := context.WithTimeout(ctx, defaultWriteTimeout)
	defer cancel()
	return s.writeOnce(writeCtx, fn)
}

func (s *Store) write(ctx context.Context, fn func(*sql.Tx) error, syncCache bool) error {
	if fn == nil {
		return errors.New("database write callback is required")
	}
	s.dbMu.RLock()
	defer s.dbMu.RUnlock()
	if s.cache != nil {
		s.cache.mu.RLock()
		offline, recovering := s.cache.offline, s.cache.recovering
		if recovering {
			s.cache.mu.RUnlock()
			return errors.New("database mirror is synchronizing with the remote primary")
		}
		if offline {
			hasSnapshot := !s.cache.dirty && len(s.cache.metadata) == len(cacheTables())
			for _, table := range cacheTables() {
				if metadata, ok := s.cache.metadata[table]; !ok || metadata.syncedAt.IsZero() {
					hasSnapshot = false
					break
				}
			}
			if s.remote && hasSnapshot {
				err := s.cache.store.Write(ctx, fn)
				s.cache.mu.RUnlock()
				return err
			}
			s.cache.mu.RUnlock()
			return errors.New("database is in offline cache mode without a writable mirror")
		}
		s.cache.mu.RUnlock()
	}
	ctx, cancel := context.WithTimeout(ctx, defaultWriteTimeout)
	defer cancel()
	var err error
	for attempt := 0; attempt < maxWriteAttempts; attempt++ {
		started := time.Now()
		err = s.writeOnce(ctx, fn)
		waited := time.Since(started)
		if waited > time.Second {
			slog.Warn("db.busy", "wait_ms", waited.Milliseconds(), "caller", "database.Write")
		}
		if s.remote && err != nil && s.cache != nil && s.cache.offlineMode && isRemoteUnavailable(err) && s.cache.hasSnapshot() {
			s.cache.markOffline(ctx, err)
			return s.writeOfflineCache(ctx, fn)
		}
		if s.remote || !isBusy(err) {
			if err != nil && s.cache != nil && s.cache.offlineMode && isRemoteUnavailable(err) && s.cache.hasSnapshot() {
				s.cache.markOffline(ctx, err)
			}
			if err == nil && syncCache && s.cache != nil {
				if syncErr := s.cache.sync(ctx, s); syncErr != nil {
					var rowErr *cacheRowSyncError
					var cleanupErr error
					if errors.As(syncErr, &rowErr) {
						cleanupErr = s.cache.deleteRow(ctx, rowErr.table, rowErr.primaryKey, rowErr.keyValues)
						if cleanupErr != nil {
							s.cache.setDirty(true)
						}
					} else {
						cleanupErr = s.cache.clear(ctx)
						if cleanupErr == nil {
							s.cache.setStale()
						} else {
							s.cache.setDirty(true)
						}
					}
					slog.Warn("database cache update failed after remote write", "error", syncErr, "cache_cleanup_error", cleanupErr)
				}
			}
			return err
		}
		if attempt == maxWriteAttempts-1 {
			break
		}
		wait := time.Duration(25<<attempt)*time.Millisecond + jitter(attempt)
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return err
}

func (s *Store) writeOfflineCache(ctx context.Context, fn func(*sql.Tx) error) error {
	if s == nil || s.cache == nil {
		return errors.New("database has no local mirror")
	}
	s.cache.mu.RLock()
	defer s.cache.mu.RUnlock()
	if s.cache.recovering {
		return errors.New("database mirror is synchronizing with the remote primary")
	}
	if !s.cache.offline || s.cache.dirty || len(s.cache.metadata) != len(cacheTables()) {
		return errors.New("database is in offline cache mode without a writable mirror")
	}
	return s.cache.store.Write(ctx, fn)
}

// ProbeWrite updates the dedicated health metadata row to verify writes work.
func (s *Store) ProbeWrite(ctx context.Context) error {
	return s.Write(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `UPDATE health_write_probe SET checked_at = ? WHERE id = 1`, time.Now().UnixNano())
		if err != nil {
			return err
		}
		changed, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if changed != 1 {
			return errors.New("health write probe row is missing")
		}
		return nil
	})
}

// ReplaceWith atomically switches this store to a recovered database connection.
func (s *Store) ReplaceWith(replacement *Store) error {
	if s == nil || replacement == nil || s == replacement {
		return errors.New("database replacement requires two distinct stores")
	}
	s.dbMu.Lock()
	replacement.dbMu.Lock()
	if s.cache != nil {
		replacement.dbMu.Unlock()
		s.dbMu.Unlock()
		return errors.New("cannot replace a store while its cache is active")
	}
	oldRead, oldWrite := s.readDB, s.writeDB
	s.readDB, s.writeDB, s.remote, s.memory, s.cache = replacement.readDB, replacement.writeDB, replacement.remote, replacement.memory, replacement.cache
	replacement.readDB, replacement.writeDB, replacement.remote, replacement.memory, replacement.cache = nil, nil, false, false, nil
	replacement.dbMu.Unlock()
	s.dbMu.Unlock()
	return errors.Join(closeDatabase(oldRead), closeDatabase(oldWrite))
}

func closeDatabase(db *sql.DB) error {
	if db == nil {
		return nil
	}
	return db.Close()
}

// Snapshot creates a consistent SQLite snapshot through the serialized write
// handle. Remote databases cannot be snapshotted through this local file API.
func (s *Store) Snapshot(ctx context.Context, destination string) error {
	if s == nil {
		return errors.New("SQLite snapshot requires a local database")
	}
	s.dbMu.RLock()
	defer s.dbMu.RUnlock()
	if s.remote {
		return errors.New("remote database cache is a derived replica and cannot be used as a backup snapshot")
	}
	if s.writeDB == nil {
		return errors.New("SQLite snapshot requires a local database")
	}
	if strings.TrimSpace(destination) == "" {
		return errors.New("SQLite snapshot destination is required")
	}
	destination, err := filepath.Abs(destination)
	if err != nil {
		return fmt.Errorf("resolve SQLite snapshot destination: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0700); err != nil {
		return fmt.Errorf("create SQLite snapshot directory: %w", err)
	}
	if err := os.Chmod(filepath.Dir(destination), 0700); err != nil {
		return fmt.Errorf("secure SQLite snapshot directory: %w", err)
	}
	if _, err := os.Lstat(destination); err == nil {
		return errors.New("SQLite snapshot destination already exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect SQLite snapshot destination: %w", err)
	}
	quotedPath := strings.ReplaceAll(destination, "'", "''")
	if _, err := s.writeDB.ExecContext(ctx, "VACUUM INTO '"+quotedPath+"'"); err != nil {
		return fmt.Errorf("create SQLite online snapshot: %w", err)
	}
	info, err := os.Lstat(destination)
	if err != nil {
		return fmt.Errorf("inspect SQLite snapshot: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("SQLite snapshot is not a regular file")
	}
	if err := os.Chmod(destination, 0600); err != nil {
		return fmt.Errorf("secure SQLite snapshot: %w", err)
	}
	return nil
}

// HasLocalSnapshot reports whether this store has a local SQLite database that can be backed up.
func (s *Store) HasLocalSnapshot() bool {
	if s == nil {
		return false
	}
	s.dbMu.RLock()
	defer s.dbMu.RUnlock()
	return !s.remote && s.writeDB != nil
}

func (s *Store) writeOnce(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

func jitter(attempt int) time.Duration {
	limit := time.Duration(25<<attempt) * time.Millisecond
	return time.Duration(rand.Int63n(int64(limit)))
}

func isIndexExistsError(err error, dialect string) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	switch dialect {
	case "mysql":
		return strings.Contains(message, "duplicate key name") || strings.Contains(message, "error 1061")
	case "mssql":
		return strings.Contains(message, "already an object named") || strings.Contains(message, "already exists")
	case "postgres":
		return strings.Contains(message, "already exists")
	default:
		return strings.Contains(message, "already exists")
	}
}

func isBusy(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToUpper(err.Error())
	return strings.Contains(message, "SQLITE_BUSY") || strings.Contains(message, "SQLITE_LOCKED") || strings.Contains(message, "DATABASE IS LOCKED")
}

// schemaExecutor is either the transactional handle used by SQLite, libSQL,
// PostgreSQL and MSSQL or the pooled connection used for MySQL DDL, which
// commits implicitly on that server.
type schemaExecutor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// EnsureSchema creates the shared application tables and indexes idempotently.
func (s *Store) EnsureSchema(ctx context.Context) error {
	if s.remote {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
	}
	legacyTokenKey := false
	var err error
	applySchema := func(tx schemaExecutor) error {
		for _, statement := range schemaStatements {
			if !strings.HasPrefix(strings.ToUpper(strings.TrimSpace(statement)), "CREATE TABLE") {
				continue
			}
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return fmt.Errorf("apply schema statement: %w", err)
			}
		}
		if err := applyCanonicalColumnRenames(ctx, tx, s.remote, s.dialect); err != nil {
			return err
		}
		legacyTokenKey, err = ensureSchemaColumns(ctx, tx, s.remote, s.dialect)
		if err != nil {
			return err
		}
		if err := migrateSchemaData(ctx, tx, s.remote, s.dialect, legacyTokenKey); err != nil {
			return err
		}
		for _, statement := range schemaStatements {
			upper := strings.ToUpper(strings.TrimSpace(statement))
			if !strings.HasPrefix(upper, "CREATE INDEX") && !strings.HasPrefix(upper, "CREATE UNIQUE INDEX") {
				continue
			}
			if _, err := tx.ExecContext(ctx, statement); err != nil && !isIndexExistsError(err, s.dialect) {
				return fmt.Errorf("apply schema index: %w", err)
			}
		}
		if legacyTokenKey {
			if _, err := tx.ExecContext(ctx, `CREATE UNIQUE INDEX IF NOT EXISTS idx_api_tokens_public_id ON api_tokens(public_id)`); err != nil && !isIndexExistsError(err, s.dialect) {
				return fmt.Errorf("create api_tokens.public_id unique index: %w", err)
			}
		}
		return nil
	}
	if s.dialect == "mysql" {
		err = applySchema(s.writeDB)
	} else if s.remote {
		err = s.writeOnce(ctx, func(tx *sql.Tx) error { return applySchema(tx) })
	} else {
		err = s.Write(ctx, func(tx *sql.Tx) error { return applySchema(tx) })
	}
	if err == nil {
		if legacyTokenKey {
			s.tokenIDColumn = "public_id"
		} else {
			s.tokenIDColumn = "id"
		}
	}
	return err
}


func (s *Store) TokenIDColumn() string {
	if s != nil && s.tokenIDColumn == "public_id" {
		return "public_id"
	}
	return "id"
}

// AllowWeightedRate counts the current request before evaluating a fixed-window
// approximation weighted by traffic in the immediately previous window.
func (s *Store) AllowWeightedRate(ctx context.Context, key string, now time.Time, window time.Duration, limit int) (bool, error) {
	if key == "" || window <= 0 || limit <= 0 {
		return false, errors.New("weighted rate limit requires a key, positive window, and positive limit")
	}
	windowSeconds := int64(window / time.Second)
	if windowSeconds < 1 {
		return false, errors.New("weighted rate limit window must be at least one second")
	}
	if s.rateCounters != nil && !s.remote && s.dialect == "sqlite" {
		return s.allowBufferedWeightedRate(key, now, windowSeconds, limit)
	}
	currentStart := now.UTC().Unix() / windowSeconds * windowSeconds
	allowed := false
	err := s.WriteExcluded(ctx, func(tx *sql.Tx) error {
		var count, previous, start int64
		err := tx.QueryRowContext(ctx, `SELECT count, prev_count, window_start FROM rate_limits WHERE key = ?`, key).Scan(&count, &previous, &start)
		if errors.Is(err, sql.ErrNoRows) {
			count, previous, start = 1, 0, currentStart
			_, err = tx.ExecContext(ctx, `INSERT INTO rate_limits (key, count, prev_count, window_start, updated_at) VALUES (?, ?, ?, ?, ?)`, key, count, previous, start, now.UTC().Unix())
			if err != nil {
				return err
			}
		} else if err != nil {
			return err
		} else if currentStart > start {
			if currentStart-start == windowSeconds {
				previous = count
			} else {
				previous = 0
			}
			count, start = 1, currentStart
			_, err = tx.ExecContext(ctx, `UPDATE rate_limits SET count = ?, prev_count = ?, window_start = ?, updated_at = ? WHERE key = ?`, count, previous, start, now.UTC().Unix(), key)
			if err != nil {
				return err
			}
		} else {
			count++
			_, err = tx.ExecContext(ctx, `UPDATE rate_limits SET count = ?, updated_at = ? WHERE key = ?`, count, now.UTC().Unix(), key)
			if err != nil {
				return err
			}
		}
		elapsed := now.UTC().Unix() - start
		if elapsed < 0 {
			elapsed = 0
		}
		if elapsed > windowSeconds {
			elapsed = windowSeconds
		}
		weighted := float64(previous)*(1-float64(elapsed)/float64(windowSeconds)) + float64(count)
		allowed = weighted <= float64(limit)
		return nil
	})
	return allowed, err
}

// StartRateCounterFlush restores durable SQLite counters and starts the
// 30-second batch writer used by the default local database.
func (s *Store) StartRateCounterFlush(ctx context.Context) error {
	if s == nil || s.remote || s.dialect != "sqlite" {
		return nil
	}
	s.rateMu.Lock()
	if s.rateCounters != nil {
		s.rateMu.Unlock()
		return nil
	}
	s.rateCounters = make(map[string]rateCounterState)
	s.rateMu.Unlock()
	if err := s.Read(ctx, func(readCtx context.Context, reader Reader) error {
		rows, err := reader.QueryContext(readCtx, `SELECT key, count, prev_count, window_start, updated_at FROM rate_limits`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var key string
			var state rateCounterState
			if err := rows.Scan(&key, &state.count, &state.previous, &state.start, &state.updated); err != nil {
				return err
			}
			s.rateMu.Lock()
			s.rateCounters[key] = state
			s.rateMu.Unlock()
		}
		return rows.Err()
	}); err != nil {
		s.rateMu.Lock()
		s.rateCounters = nil
		s.rateMu.Unlock()
		return fmt.Errorf("restore rate-limit counters: %w", err)
	}
	workerCtx, cancel := context.WithCancel(context.Background())
	s.rateMu.Lock()
	s.rateCancel = cancel
	s.rateDone = make(chan struct{})
	done := s.rateDone
	s.rateMu.Unlock()
	go func() {
		defer close(done)
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-workerCtx.Done():
				return
			case <-ticker.C:
				flushCtx, stop := context.WithTimeout(workerCtx, defaultWriteTimeout)
				if err := s.flushRateCounters(flushCtx); err != nil {
					slog.Error("database.rate_counter_flush_failed", "error", err)
				}
				stop()
			}
		}
	}()
	return nil
}

// StopRateCounterFlush stops the batch writer and persists its final snapshot.
func (s *Store) StopRateCounterFlush(ctx context.Context) error {
	if s == nil {
		return nil
	}
	s.rateMu.Lock()
	cancel, done := s.rateCancel, s.rateDone
	s.rateCancel, s.rateDone = nil, nil
	s.rateMu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
	return s.flushRateCounters(ctx)
}

func (s *Store) flushRateCounters(ctx context.Context) error {
	s.rateMu.Lock()
	if len(s.rateCounters) == 0 {
		s.rateMu.Unlock()
		return nil
	}
	snapshot := make(map[string]rateCounterState, len(s.rateCounters))
	for key, state := range s.rateCounters {
		snapshot[key] = state
	}
	s.rateMu.Unlock()
	return s.WriteExcluded(ctx, func(tx *sql.Tx) error {
		for key, state := range snapshot {
			if _, err := tx.ExecContext(ctx, `INSERT INTO rate_limits (key, count, prev_count, window_start, updated_at) VALUES (?, ?, ?, ?, ?) ON CONFLICT(key) DO UPDATE SET count=excluded.count, prev_count=excluded.prev_count, window_start=excluded.window_start, updated_at=excluded.updated_at`, key, state.count, state.previous, state.start, state.updated); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) allowBufferedWeightedRate(key string, now time.Time, windowSeconds int64, limit int) (bool, error) {
	currentStart := now.UTC().Unix() / windowSeconds * windowSeconds
	s.rateMu.Lock()
	defer s.rateMu.Unlock()
	state := s.rateCounters[key]
	if state.start == 0 {
		state = rateCounterState{count: 1, start: currentStart, updated: now.UTC().Unix()}
	} else if currentStart > state.start {
		if currentStart-state.start == windowSeconds {
			state.previous = state.count
		} else {
			state.previous = 0
		}
		state.count, state.start = 1, currentStart
		state.updated = now.UTC().Unix()
	} else {
		state.count++
		state.updated = now.UTC().Unix()
	}
	s.rateCounters[key] = state
	if len(s.rateCounters) > 100000 {
		for candidate, item := range s.rateCounters {
			if now.UTC().Unix()-item.updated > 2*windowSeconds {
				delete(s.rateCounters, candidate)
			}
		}
	}
	elapsed := now.UTC().Unix() - state.start
	if elapsed < 0 {
		elapsed = 0
	}
	if elapsed > windowSeconds {
		elapsed = windowSeconds
	}
	weighted := float64(state.count) + float64(state.previous)*(1-float64(elapsed)/float64(windowSeconds))
	return weighted <= float64(limit), nil
}

type schemaColumnRename struct {
	table string
	old   string
	new   string
}

// Canonical renames are the scheduler column names defined by AI.md PART 10.
var canonicalSchemaRenames = []schemaColumnRename{
	{table: "scheduler_tasks", old: "task_id", new: "id"},
	{table: "scheduler_tasks", old: "task_name", new: "name"},
	{table: "scheduler_history", old: "ran_at", new: "started_at"},
}

// ensureSchemaColumns adds nullable fields introduced after the initial schema.
func ensureSchemaColumns(ctx context.Context, tx schemaExecutor, remote bool, dialect string) (bool, error) {
	for _, column := range []struct{ table, name, definition string }{
		{"rate_limits", "prev_count", "INTEGER NOT NULL DEFAULT 0"},
		{"scheduler_tasks", "locked_by", "TEXT"},
		{"scheduler_tasks", "locked_at", "INTEGER"},
	} {
		columns, err := tableColumnNames(ctx, tx, column.table, remote, dialect)
		if err != nil {
			return false, err
		}
		if !columns[column.name] {
			table := DatabaseObjectName(column.table, map[bool]string{true: "libsql", false: "sqlite"}[remote])
			if _, err := tx.ExecContext(ctx, "ALTER TABLE "+table+" ADD COLUMN "+column.name+" "+column.definition); err != nil {
				return false, fmt.Errorf("add %s.%s: %w", column.table, column.name, err)
			}
		}
	}
	tokenColumns, err := tableColumnNames(ctx, tx, "api_tokens", remote, dialect)
	if err != nil {
		return false, err
	}
	if !tokenColumns["token_last4"] {
		if _, err := tx.ExecContext(ctx, "ALTER TABLE api_tokens ADD COLUMN token_last4 TEXT NOT NULL DEFAULT ''"); err != nil {
			return false, fmt.Errorf("add api_tokens.token_last4: %w", err)
		}
	}
	if !tokenColumns["scope"] {
		if _, err := tx.ExecContext(ctx, "ALTER TABLE api_tokens ADD COLUMN scope TEXT NOT NULL DEFAULT 'read-write' CHECK (scope IN ('read', 'read-write', 'global'))"); err != nil {
			return false, fmt.Errorf("add api_tokens.scope: %w", err)
		}
	}
	legacyTokenKey, err := legacyIntegerTokenKey(ctx, tx, remote, dialect)
	if err != nil {
		return false, err
	}
	if legacyTokenKey && !tokenColumns["public_id"] {
		if _, err := tx.ExecContext(ctx, "ALTER TABLE api_tokens ADD COLUMN public_id TEXT"); err != nil {
			return false, fmt.Errorf("add api_tokens.public_id: %w", err)
		}
	}
	for _, column := range []struct{ table, name, definition string }{
		{"security_reports", "id_window", "BIGINT"},
		{"scheduler_history", "finished_at", "INTEGER"},
	} {
		columns, err := tableColumnNames(ctx, tx, column.table, remote, dialect)
		if err != nil {
			return false, err
		}
		if !columns[column.name] {
			if _, err := tx.ExecContext(ctx, "ALTER TABLE "+column.table+" ADD COLUMN "+column.name+" "+column.definition); err != nil {
				return false, fmt.Errorf("add %s.%s: %w", column.table, column.name, err)
			}
		}
	}
	return legacyTokenKey, nil
}

func legacyIntegerTokenKey(ctx context.Context, tx schemaExecutor, remote bool, dialect string) (legacy bool, retErr error) {
	table := DatabaseObjectName("api_tokens", map[bool]string{true: "libsql", false: "sqlite"}[remote])
	rows, err := columnInfoRows(ctx, tx, table, dialect)
	if err != nil {
		return false, fmt.Errorf("inspect api_tokens key type: %w", err)
	}
	defer func() { retErr = errors.Join(retErr, rows.Close()) }()
	for rows.Next() {
		var ordinal, notNull, primaryKey int
		var name, columnType string
		var defaultValue any
		if err := rows.Scan(&ordinal, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			return false, fmt.Errorf("read api_tokens key type: %w", err)
		}
		if name == "id" {
			return strings.Contains(strings.ToUpper(columnType), "INT"), nil
		}
	}
	return false, fmt.Errorf("api_tokens.id is missing")
}

func migrateSchemaData(ctx context.Context, tx schemaExecutor, remote bool, dialect string, legacyTokenKey bool) error {
	if legacyTokenKey {
		rows, err := tx.QueryContext(ctx, `SELECT id FROM api_tokens WHERE public_id IS NULL OR public_id = ''`)
		if err != nil {
			return fmt.Errorf("read legacy api token IDs: %w", err)
		}
		var ids []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				_ = rows.Close()
				return fmt.Errorf("read legacy api token ID: %w", err)
			}
			ids = append(ids, id)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return fmt.Errorf("read legacy api token IDs: %w", err)
		}
		if err := rows.Close(); err != nil {
			return fmt.Errorf("close legacy api token IDs: %w", err)
		}
		for _, id := range ids {
			publicID, err := uuid.NewV7()
			if err != nil {
				return fmt.Errorf("generate public API token ID: %w", err)
			}
			if _, err := tx.ExecContext(ctx, `UPDATE api_tokens SET public_id = ? WHERE id = ? AND (public_id IS NULL OR public_id = '')`, publicID.String(), id); err != nil {
				return fmt.Errorf("backfill api_tokens.public_id: %w", err)
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE api_tokens SET scope = 'global' WHERE kind = 'primary' AND scope <> 'global'`); err != nil {
		return fmt.Errorf("backfill primary token scopes: %w", err)
	}
	if err := backfillLegacyReportWindows(ctx, tx, remote); err != nil {
		return err
	}
	reportColumns, err := tableColumnNames(ctx, tx, "security_reports", remote, dialect)
	if err != nil {
		return err
	}
	if reportColumns["security_id"] {
		if _, err := tx.ExecContext(ctx, `UPDATE security_reports SET security_id = '' WHERE security_id <> ''`); err != nil {
			return fmt.Errorf("redact legacy security report ids: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO health_write_probe (id, checked_at) VALUES (1, 0)`); err != nil {
		return fmt.Errorf("seed health write probe: %w", err)
	}
	return nil
}

func backfillLegacyReportWindows(ctx context.Context, tx schemaExecutor, remote bool) error {
	table := DatabaseObjectName("security_reports", map[bool]string{true: "libsql", false: "sqlite"}[remote])
	rows, err := tx.QueryContext(ctx, "SELECT tracking_id, created_at FROM "+table+" WHERE id_window IS NULL OR id_window = 0")
	if err != nil {
		return fmt.Errorf("read legacy security report timestamps: %w", err)
	}
	type legacyReport struct {
		id     string
		window int64
	}
	var pending []legacyReport
	for rows.Next() {
		var item legacyReport
		var raw any
		if err := rows.Scan(&item.id, &raw); err != nil {
			_ = rows.Close()
			return fmt.Errorf("read legacy security report timestamp: %w", err)
		}
		var created time.Time
		switch value := raw.(type) {
		case time.Time:
			created = value
		case []byte:
			created, err = parseDatabaseTimestamp(string(value))
		case string:
			created, err = parseDatabaseTimestamp(value)
		default:
			created, err = parseDatabaseTimestamp(fmt.Sprint(value))
		}
		if err != nil {
			_ = rows.Close()
			return fmt.Errorf("legacy security report %q has unparseable created_at: %w", item.id, err)
		}
		item.window = created.UTC().Unix() / 172800
		pending = append(pending, item)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("read legacy security report timestamps: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("close legacy security report timestamps: %w", err)
	}
	for _, item := range pending {
		if _, err := tx.ExecContext(ctx, "UPDATE "+table+" SET id_window = ? WHERE tracking_id = ? AND (id_window IS NULL OR id_window = 0)", item.window, item.id); err != nil {
			return fmt.Errorf("backfill security_reports.id_window: %w", err)
		}
	}
	return nil
}

func parseDatabaseTimestamp(value string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999-07:00", "2006-01-02 15:04:05.999999999", "2006-01-02 15:04:05", "2006-01-02"} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed, nil
		}
	}
	return time.Time{}, fmt.Errorf("unsupported timestamp %q", value)
}

func applyCanonicalColumnRenames(ctx context.Context, tx schemaExecutor, remote bool, dialect string) error {
	for _, rename := range canonicalSchemaRenames {
		columns, err := tableColumnNames(ctx, tx, rename.table, remote, dialect)
		if err != nil {
			return err
		}
		if !columns[rename.old] || columns[rename.new] {
			continue
		}
		statement := fmt.Sprintf("ALTER TABLE %s RENAME COLUMN %s TO %s", rename.table, rename.old, rename.new)
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("rename %s.%s to %s: %w", rename.table, rename.old, rename.new, err)
		}
	}
	return nil
}

func tableColumnNames(ctx context.Context, tx schemaExecutor, table string, remote bool, dialect string) (columns map[string]bool, retErr error) {
	name := table
	if remote {
		name = DatabaseObjectName(table, "libsql")
	}
	rows, err := columnInfoRows(ctx, tx, name, dialect)
	if err != nil {
		return nil, fmt.Errorf("inspect %s columns: %w", table, err)
	}
	defer func() { retErr = errors.Join(retErr, rows.Close()) }()
	columns = make(map[string]bool)
	for rows.Next() {
		var ordinal, notNull, primaryKey int
		var column, columnType string
		var defaultValue interface{}
		if err := rows.Scan(&ordinal, &column, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			return nil, fmt.Errorf("read %s columns: %w", table, err)
		}
		columns[column] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read %s columns: %w", table, err)
	}
	return columns, nil
}

// Close checkpoints the WAL and closes the reader before the writer.
func (s *Store) Close() error {
	rateFlushErr := s.StopRateCounterFlush(context.Background())
	ctx, cancel := context.WithTimeout(context.Background(), defaultWriteTimeout)
	defer cancel()
	if s.cache != nil {
		s.cache.mu.RLock()
		stopCache, done := s.cache.cancel, s.cache.done
		s.cache.mu.RUnlock()
		if stopCache != nil {
			stopCache()
			<-done
		}
	}
	s.dbMu.Lock()
	defer s.dbMu.Unlock()
	var checkpointErr error
	if !s.remote && !s.memory && s.writeDB != nil {
		_, checkpointErr = s.writeDB.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
	}
	var cacheErr error
	if s.cache != nil {
		cacheErr = s.cache.store.Close()
	}
	readErr := closeDatabase(s.readDB)
	writeErr := closeDatabase(s.writeDB)
	return errors.Join(rateFlushErr, checkpointErr, cacheErr, readErr, writeErr)
}

// PoolStats reports open and in-use database connections across the read and write pools.
func (s *Store) PoolStats() (open, inUse int) {
	if s == nil {
		return 0, 0
	}
	s.dbMu.RLock()
	defer s.dbMu.RUnlock()
	if s.readDB == nil || s.writeDB == nil {
		return 0, 0
	}
	readStats := s.readDB.Stats()
	writeStats := s.writeDB.Stats()
	return readStats.OpenConnections + writeStats.OpenConnections, readStats.InUse + writeStats.InUse
}
