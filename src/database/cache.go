package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

const cacheSyncTimeout = 2 * time.Minute

type localCache struct {
	store       *Store
	maxAge      time.Duration
	syncEvery   time.Duration
	offlineMode bool
	mu          sync.RWMutex
	lastSync    time.Time
	metadata    map[string]cacheTableMetadata
	dirty       bool
	offline     bool
	recovering  bool
	recoveryID  string
	recoveryConflicts int64
	lastRecoveryConflicts int64
	degradedAudited bool
	offlineError string
	cancel      context.CancelFunc
	done        chan struct{}
}

type cacheTableMetadata struct {
	syncedAt  time.Time
	watermark string
}

type cacheRowSyncError struct {
	table      string
	primaryKey []string
	keyValues  []any
	cause      error
}

func (e *cacheRowSyncError) Error() string { return e.cause.Error() }

func (e *cacheRowSyncError) Unwrap() error { return e.cause }

type mirrorJournalEntry struct {
	seq          int64
	table        string
	rowKey       string
	operation    string
	rowData      string
	baseUpdated  sql.NullString
	baseRow      sql.NullString
	newRow       sql.NullString
}

// ConfigureLocalCache opens a private SQLite read replica for a remote libSQL store.
func (s *Store) ConfigureLocalCache(path string, syncEvery, maxAge time.Duration, offlineMode bool) error {
	if s == nil || !s.remote {
		return errors.New("local database cache requires a remote libSQL store")
	}
	if strings.TrimSpace(path) == "" || syncEvery <= 0 || maxAge <= 0 {
		return errors.New("local database cache requires a path and positive sync and max-age intervals")
	}
	cacheStore, err := OpenSQLite(path, DefaultPoolConfig())
	if err != nil {
		return fmt.Errorf("open local database cache: %w", err)
	}
	if _, err := cacheStore.writeDB.ExecContext(context.Background(), `PRAGMA secure_delete=ON`); err != nil {
		_ = cacheStore.Close()
		return fmt.Errorf("secure local database cache deletions: %w", err)
	}
	if err := cacheStore.EnsureSchema(context.Background()); err != nil {
		_ = cacheStore.Close()
		return fmt.Errorf("initialize local database cache schema: %w", err)
	}
	if err := cacheStore.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(context.Background(), `CREATE TABLE IF NOT EXISTS citylist_cache_state (key TEXT PRIMARY KEY, value TEXT NOT NULL)`)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(context.Background(), `CREATE TABLE IF NOT EXISTS cache_meta (table_name TEXT PRIMARY KEY, synced_at TEXT NOT NULL, watermark TEXT NOT NULL DEFAULT '')`)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(context.Background(), `CREATE TABLE IF NOT EXISTS mirror_journal (seq INTEGER PRIMARY KEY AUTOINCREMENT, table_name TEXT NOT NULL, row_key TEXT NOT NULL, op TEXT NOT NULL CHECK(op IN ('insert','update','delete')), row_data TEXT NOT NULL, base_updated_at TEXT, base_row TEXT, new_row TEXT, written_at TEXT NOT NULL)`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(context.Background(), `CREATE TABLE IF NOT EXISTS mirror_control (key TEXT PRIMARY KEY, value TEXT NOT NULL)`); err != nil {
			return err
		}
		_, err = tx.ExecContext(context.Background(), `INSERT INTO mirror_control(key,value) VALUES('journal_enabled','1') ON CONFLICT(key) DO NOTHING`)
		return err
	}); err != nil {
		_ = cacheStore.Close()
		return fmt.Errorf("initialize local database cache state: %w", err)
	}
	if err := installMirrorJournal(context.Background(), cacheStore); err != nil {
		_ = cacheStore.Close()
		return fmt.Errorf("initialize local database mirror journal: %w", err)
	}
	cache := &localCache{store: cacheStore, maxAge: maxAge, syncEvery: syncEvery, offlineMode: offlineMode, done: make(chan struct{}), metadata: make(map[string]cacheTableMetadata)}
	_ = cacheStore.Read(context.Background(), func(ctx context.Context, reader Reader) error {
		return reader.QueryRowContext(ctx, `SELECT value FROM mirror_control WHERE key='recovery_id'`).Scan(&cache.recoveryID)
	})
	var recoveryConflicts string
	_ = cacheStore.Read(context.Background(), func(ctx context.Context, reader Reader) error {
		return reader.QueryRowContext(ctx, `SELECT value FROM mirror_control WHERE key='recovery_conflicts'`).Scan(&recoveryConflicts)
	})
	cache.recoveryConflicts, _ = strconv.ParseInt(recoveryConflicts, 10, 64)
	cache.degradedAudited = cache.recoveryID != ""
	var synced string
	var dirty string
	_ = cacheStore.Read(context.Background(), func(ctx context.Context, reader Reader) error {
		return reader.QueryRowContext(ctx, `SELECT value FROM citylist_cache_state WHERE key='last_sync'`).Scan(&synced)
	})
	_ = cacheStore.Read(context.Background(), func(ctx context.Context, reader Reader) error {
		return reader.QueryRowContext(ctx, `SELECT value FROM citylist_cache_state WHERE key='dirty'`).Scan(&dirty)
	})
	if timestamp, parseErr := time.Parse(time.RFC3339Nano, synced); parseErr == nil {
		cache.lastSync = timestamp
	}
	cache.dirty = dirty == "1"
	if err := cache.loadMetadata(context.Background()); err != nil {
		_ = cacheStore.Close()
		return fmt.Errorf("load local database cache metadata: %w", err)
	}
	if err := cache.prepareSchema(context.Background(), synced); err != nil {
		_ = cacheStore.Close()
		return fmt.Errorf("prepare local database cache tables: %w", err)
	}
	var busy, logFrames, checkpointedFrames int
	if err := cacheStore.writeDB.QueryRowContext(context.Background(), `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logFrames, &checkpointedFrames); err != nil {
		_ = cacheStore.Close()
		return fmt.Errorf("checkpoint local database cache after table cleanup: %w", err)
	}
	if busy != 0 {
		_ = cacheStore.Close()
		return errors.New("local database cache cleanup could not truncate its write-ahead log")
	}
	s.cache = cache
	return nil
}

func installMirrorJournal(ctx context.Context, store *Store) error {
	return store.Write(ctx, func(tx *sql.Tx) error {
		for _, table := range cacheTables() {
			if !simpleIdentifier(table) {
				return fmt.Errorf("mirror journal table name is invalid")
			}
			columns, err := databaseTableColumns(ctx, tx, table)
			if err != nil {
				return err
			}
			primaryKey, err := cachePrimaryKeyColumns(ctx, tx, table)
			if err != nil {
				return err
			}
			if len(primaryKey) == 0 {
				return fmt.Errorf("mirror journal table %s has no primary key", table)
			}
			newRow := mirrorJSONRow(columns, "NEW")
			oldRow := mirrorJSONRow(columns, "OLD")
			newKey := mirrorJSONRow(primaryKey, "NEW")
			oldKey := mirrorJSONRow(primaryKey, "OLD")
			baseUpdatedAt := "NULL"
			for _, column := range columns {
				if column == "updated_at" {
					baseUpdatedAt = "CAST(OLD.updated_at AS TEXT)"
					break
				}
			}
			for _, operation := range []string{"insert", "update", "delete"} {
				trigger := "mirror_journal_" + table + "_" + operation
				if _, err := tx.ExecContext(ctx, `DROP TRIGGER IF EXISTS `+trigger); err != nil {
					return err
				}
				keyExpr, dataExpr := newKey, newRow
				baseUpdatedExpr, baseRowExpr, newExpr := "NULL", "NULL", newRow
				if operation == "update" {
					baseUpdatedExpr, baseRowExpr = baseUpdatedAt, oldRow
				}
				if operation == "delete" {
					keyExpr, dataExpr = oldKey, oldRow
					baseUpdatedExpr, baseRowExpr, newExpr = baseUpdatedAt, oldRow, "NULL"
				}
				query := `CREATE TRIGGER ` + trigger + ` AFTER ` + strings.ToUpper(operation) + ` ON ` + table + ` WHEN COALESCE((SELECT value FROM mirror_control WHERE key='journal_enabled'),'1')='1' BEGIN INSERT INTO mirror_journal(table_name,row_key,op,row_data,base_updated_at,base_row,new_row,written_at) VALUES ('` + table + `',` + keyExpr + `,'` + operation + `',` + dataExpr + `,` + baseUpdatedExpr + `,` + baseRowExpr + `,` + newExpr + `,strftime('%Y-%m-%dT%H:%M:%fZ','now')); END`
				if _, err := tx.ExecContext(ctx, query); err != nil {
					return fmt.Errorf("create %s mirror journal trigger: %w", operation, err)
				}
			}
		}
		return nil
	})
}

func mirrorJSONRow(columns []string, row string) string {
	parts := make([]string, 0, len(columns)*2)
	for _, column := range columns {
		parts = append(parts, "'"+column+"'", row+"."+column)
	}
	return "json_object(" + strings.Join(parts, ",") + ")"
}

func (c *localCache) loadMetadata(ctx context.Context) error {
	rows, err := c.store.readDB.QueryContext(ctx, `SELECT table_name, synced_at, watermark FROM cache_meta`)
	if err != nil {
		return err
	}
	allowed := make(map[string]struct{}, len(cacheTables()))
	for _, table := range cacheTables() {
		allowed[table] = struct{}{}
	}
	metadata := make(map[string]cacheTableMetadata, len(allowed))
	for rows.Next() {
		var table, stamp, watermark string
		if err := rows.Scan(&table, &stamp, &watermark); err != nil {
			_ = rows.Close()
			return err
		}
		if _, ok := allowed[table]; !ok {
			continue
		}
		syncedAt, err := time.Parse(time.RFC3339Nano, stamp)
		if err != nil {
			continue
		}
		metadata[table] = cacheTableMetadata{syncedAt: syncedAt.UTC(), watermark: watermark}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	c.mu.Lock()
	c.metadata = metadata
	c.mu.Unlock()
	return nil
}

func (c *localCache) prepareSchema(ctx context.Context, legacySync string) error {
	timestamp, legacyValid := time.Time{}, false
	if parsed, err := time.Parse(time.RFC3339Nano, legacySync); err == nil {
		timestamp, legacyValid = parsed.UTC(), true
	}
	err := c.store.Write(ctx, func(tx *sql.Tx) error {
		for _, table := range []string{"rate_limits"} {
			if _, err := tx.ExecContext(ctx, `DROP TABLE IF EXISTS `+table); err != nil {
				return fmt.Errorf("remove excluded cache table %s: %w", table, err)
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM cache_meta WHERE table_name=?`, table); err != nil {
				return err
			}
		}
		if len(c.metadata) != 0 || !legacyValid {
			return nil
		}
		stamp := timestamp.Format(time.RFC3339Nano)
		for _, table := range cacheTables() {
			if _, err := tx.ExecContext(ctx, `INSERT INTO cache_meta(table_name,synced_at,watermark) VALUES(?,?, '') ON CONFLICT(table_name) DO NOTHING`, table, stamp); err != nil {
				return fmt.Errorf("migrate cache metadata for %s: %w", table, err)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return c.loadMetadata(ctx)
}

// StartCacheSync performs an initial replica sync and keeps it fresh in the background.
func (s *Store) StartCacheSync(ctx context.Context) error {
	if s == nil || s.cache == nil {
		return nil
	}
	initialCtx, cancelInitial := context.WithTimeout(ctx, cacheSyncTimeout)
	s.dbMu.RLock()
	initialErr := s.cache.recoverOrSync(initialCtx, s)
	s.dbMu.RUnlock()
	cancelInitial()
	if initialErr != nil {
		if !s.cache.offlineMode || !s.cache.hasSnapshot() {
			return fmt.Errorf("initial database cache sync: %w", initialErr)
		}
		s.cache.markOffline(ctx, initialErr)
		slog.Warn("remote database unavailable; using existing local read cache", "error", initialErr)
	} else {
		s.cache.mu.Lock()
		s.cache.offline = false
		s.cache.mu.Unlock()
	}
	workerCtx, cancel := context.WithCancel(ctx)
	s.cache.mu.Lock()
	s.cache.cancel = cancel
	s.cache.done = make(chan struct{})
	done := s.cache.done
	s.cache.mu.Unlock()
	go func() {
		defer close(done)
		ticker := time.NewTicker(s.cache.syncEvery)
		defer ticker.Stop()
		for {
			select {
			case <-workerCtx.Done():
				return
			case <-ticker.C:
				syncCtx, stop := context.WithTimeout(workerCtx, cacheSyncTimeout)
				s.dbMu.RLock()
				if err := s.cache.recoverOrSync(syncCtx, s); err != nil {
					slog.Warn("background database cache sync failed", "error", err)
					if s.cache.offlineMode && isRemoteUnavailable(err) && s.cache.hasSnapshot() {
						s.cache.markOffline(syncCtx, err)
					}
				}
				s.dbMu.RUnlock()
				stop()
			}
		}
	}()
	return nil
}

// SyncCache reconciles a local replica once before an operation that needs a current snapshot.
func (s *Store) SyncCache(ctx context.Context) error {
	if s == nil || s.cache == nil {
		return nil
	}
	s.dbMu.RLock()
	defer s.dbMu.RUnlock()
	return s.cache.recoverOrSync(ctx, s)
}

func (c *localCache) markOffline(ctx context.Context, cause error) {
	c.mu.Lock()
	if !c.offline {
		c.offline = true
	}
	if c.recoveryID == "" {
		c.recoveryID = uuid.NewString()
	}
	if cause != nil {
		c.offlineError = cause.Error()
	}
	recoveryID := c.recoveryID
	needsAudit := !c.degradedAudited
	c.mu.Unlock()
	if !needsAudit {
		return
	}
	details, _ := json.Marshal(map[string]string{"recovery_id": recoveryID, "reason": "remote_unavailable"})
	err := c.store.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO mirror_control(key,value) VALUES('recovery_id',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, recoveryID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO mirror_control(key,value) VALUES('recovery_conflicts','0') ON CONFLICT(key) DO UPDATE SET value='0'`); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO audit_log(level,category,action,target_type,target_id,details,success) VALUES('error','database','db.degraded','database','remote',?,0)`, string(details))
		return err
	})
	if err != nil {
		slog.Error("db.degraded_audit_failed", "error", err)
		return
	}
	c.mu.Lock()
	c.degradedAudited = true
	c.mu.Unlock()
}

func (c *localCache) recoverOrSync(ctx context.Context, remote *Store) error {
	if c == nil || remote == nil || !remote.remote {
		return errors.New("cache recovery requires a remote database")
	}
	c.mu.RLock()
	wasOffline := c.offline || c.recoveryID != ""
	c.mu.RUnlock()
	count, err := c.journalCount(ctx)
	if err != nil {
		return err
	}
	wasOffline = wasOffline || count > 0
	if count > 0 || wasOffline {
		if err := c.replayMirrorJournal(ctx, remote); err != nil {
			c.mu.Lock()
			c.offline = true
			c.recovering = false
			c.mu.Unlock()
			return err
		}
		if err := c.resetMirrorWatermarks(ctx); err != nil {
			c.mu.Lock()
			c.offline = true
			c.recovering = false
			c.mu.Unlock()
			return err
		}
	}
	if err := c.syncFull(ctx, remote); err != nil {
		c.mu.Lock()
		c.recovering = false
		c.mu.Unlock()
		return err
	}
	if wasOffline {
		c.mu.RLock()
		recoveryID, conflicts := c.recoveryID, c.recoveryConflicts
		c.mu.RUnlock()
		if recoveryID != "" {
			if err := recordMirrorRecovered(ctx, remote, recoveryID, conflicts); err != nil {
				return fmt.Errorf("record database mirror recovery: %w", err)
			}
			if err := c.sync(ctx, remote); err != nil {
				return fmt.Errorf("mirror database recovery audit event: %w", err)
			}
		}
		if err := c.clearRecoveryState(ctx); err != nil {
			return fmt.Errorf("clear database mirror recovery state: %w", err)
		}
	}
	c.mu.Lock()
	c.offline = false
	c.recovering = false
	c.lastRecoveryConflicts = c.recoveryConflicts
	c.recoveryID = ""
	c.recoveryConflicts = 0
	c.degradedAudited = false
	c.offlineError = ""
	c.mu.Unlock()
	return nil
}

func (c *localCache) clearRecoveryState(ctx context.Context) error {
	return c.store.WriteExcluded(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE mirror_control SET value='' WHERE key='recovery_id'`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE mirror_control SET value='0' WHERE key='recovery_conflicts'`); err != nil {
			return err
		}
		return nil
	})
}

// LastMirrorRecoveryConflicts reports conflicts from the most recent completed recovery.
func (s *Store) LastMirrorRecoveryConflicts() int64 {
	if s == nil || s.cache == nil {
		return 0
	}
	s.cache.mu.RLock()
	defer s.cache.mu.RUnlock()
	return s.cache.lastRecoveryConflicts
}

// DatabaseSyncing reports whether writes are gated during mirror full synchronization.
func (s *Store) DatabaseSyncing() bool {
	if s == nil || s.cache == nil {
		return false
	}
	s.cache.mu.RLock()
	defer s.cache.mu.RUnlock()
	return s.cache.recovering
}

// MirrorFailure reports the last remote connection failure that activated fallback.
func (s *Store) MirrorFailure() error {
	if s == nil || s.cache == nil {
		return nil
	}
	s.cache.mu.RLock()
	defer s.cache.mu.RUnlock()
	if s.cache.offlineError == "" {
		return errors.New("remote database unavailable")
	}
	return errors.New(s.cache.offlineError)
}

func (c *localCache) journalCount(ctx context.Context) (int64, error) {
	var count int64
	err := c.store.Read(ctx, func(readCtx context.Context, reader Reader) error {
		return reader.QueryRowContext(readCtx, `SELECT COUNT(*) FROM mirror_journal`).Scan(&count)
	})
	return count, err
}

func (c *localCache) replayMirrorJournal(ctx context.Context, remote *Store) error {
	for {
		entry, found, err := c.nextJournalEntry(ctx)
		if err != nil {
			return err
		}
		if !found {
			c.mu.Lock()
			count, countErr := c.journalCount(ctx)
			if countErr != nil {
				c.mu.Unlock()
				return countErr
			}
			if count > 0 {
				c.mu.Unlock()
				continue
			}
			c.recovering = true
			c.mu.Unlock()
			return nil
		}
		if err := replayMirrorJournalEntry(ctx, c, remote, entry); err != nil {
			return fmt.Errorf("replay mirror journal entry %d: %w", entry.seq, err)
		}
	}
}

func (c *localCache) nextJournalEntry(ctx context.Context) (mirrorJournalEntry, bool, error) {
	var entry mirrorJournalEntry
	err := c.store.Read(ctx, func(readCtx context.Context, reader Reader) error {
		return reader.QueryRowContext(readCtx, `SELECT seq,table_name,row_key,op,row_data,base_updated_at,base_row,new_row FROM mirror_journal ORDER BY seq LIMIT 1`).Scan(&entry.seq, &entry.table, &entry.rowKey, &entry.operation, &entry.rowData, &entry.baseUpdated, &entry.baseRow, &entry.newRow)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return mirrorJournalEntry{}, false, nil
	}
	return entry, err == nil, err
}

func replayMirrorJournalEntry(ctx context.Context, cache *localCache, remote *Store, entry mirrorJournalEntry) error {
	if !simpleIdentifier(entry.table) || entry.operation != "insert" && entry.operation != "update" && entry.operation != "delete" {
		return errors.New("journal entry has an invalid table or operation")
	}
	key, err := decodeMirrorObject(entry.rowKey)
	if err != nil || len(key) == 0 {
		return errors.New("journal entry has an invalid row key")
	}
	data, err := decodeMirrorObject(entry.rowData)
	if err != nil || len(data) == 0 {
		return errors.New("journal entry has invalid row data")
	}
	var base map[string]any
	if entry.baseRow.Valid {
		base, err = decodeMirrorObject(entry.baseRow.String)
		if err != nil {
			return errors.New("journal entry has an invalid base row")
		}
	}
	var updated map[string]any
	if entry.newRow.Valid {
		updated, err = decodeMirrorObject(entry.newRow.String)
		if err != nil {
			return errors.New("journal entry has an invalid new row")
		}
	}
	keyColumns := sortedMirrorKeys(key)
	columns := sortedMirrorKeys(data)
	for _, name := range append(append([]string(nil), keyColumns...), columns...) {
		if !simpleIdentifier(name) {
			return errors.New("journal entry contains an invalid column name")
		}
	}
	query := `SELECT ` + strings.Join(columns, ",") + ` FROM ` + DatabaseObjectName(entry.table, remote.dialect) + ` WHERE ` + mirrorWhere(keyColumns)
	arguments := mirrorValues(key, keyColumns)
	var remoteRow map[string]any
	readCtx, stopRead := context.WithTimeout(ctx, defaultReadTimeout)
	rows, err := remote.readDB.QueryContext(readCtx, query, arguments...)
	if err == nil {
		if rows.Next() {
			values := make([]any, len(columns))
			destinations := make([]any, len(columns))
			for index := range values {
				destinations[index] = &values[index]
			}
			if scanErr := rows.Scan(destinations...); scanErr != nil {
				err = scanErr
			} else {
				remoteRow = make(map[string]any, len(columns))
				for index, column := range columns {
					remoteRow[column] = values[index]
				}
			}
		} else {
			err = rows.Err()
		}
		if closeErr := rows.Close(); err == nil {
			err = closeErr
		}
	}
	stopRead()
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	if err != nil {
		return err
	}
	alreadyApplied := entry.operation == "delete" && remoteRow == nil || remoteRow != nil && mirrorRowsEqual(remoteRow, updated)
	if alreadyApplied {
		return cache.deleteJournalEntry(ctx, entry.seq)
	}
	baseMatches := remoteRow == nil && entry.operation == "insert"
	if remoteRow != nil {
		if entry.baseUpdated.Valid {
			baseMatches = strings.TrimSpace(fmt.Sprint(remoteRow["updated_at"])) == strings.TrimSpace(entry.baseUpdated.String)
		} else if base != nil {
			baseMatches = mirrorRowsEqual(remoteRow, base)
		}
	}
	if !baseMatches {
		if err := recordMirrorConflict(ctx, remote, entry, mirrorUpdatedAt(remoteRow)); err != nil {
			return fmt.Errorf("record mirror conflict: %w", err)
		}
		slog.Warn("db.sync_conflict", "table", entry.table, "row_key", entry.rowKey, "local_updated_at", entry.baseUpdated.String, "remote_updated_at", mirrorUpdatedAt(remoteRow))
		if err := cache.deleteJournalEntry(ctx, entry.seq); err != nil {
			return err
		}
		return cache.recordConflictAndDelete(ctx, entry.seq)
	}
	if err := remote.writeRemoteExcluded(ctx, func(tx *sql.Tx) error {
		table := DatabaseObjectName(entry.table, remote.dialect)
		switch entry.operation {
		case "insert":
			return mirrorInsert(ctx, tx, table, columns, data)
		case "update":
			return mirrorUpdate(ctx, tx, table, columns, keyColumns, key, data)
		case "delete":
			_, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE `+mirrorWhere(keyColumns), arguments...)
			return err
		default:
			return errors.New("journal operation is invalid")
		}
	}); err != nil {
		return err
	}
	return cache.deleteJournalEntry(ctx, entry.seq)
}

func recordMirrorConflict(ctx context.Context, remote *Store, entry mirrorJournalEntry, remoteUpdatedAt string) error {
	details, err := json.Marshal(map[string]any{
		"journal_seq": entry.seq,
		"table": entry.table,
		"row_key": entry.rowKey,
		"local_updated_at": entry.baseUpdated.String,
		"remote_updated_at": remoteUpdatedAt,
	})
	if err != nil {
		return err
	}
	return remote.writeRemoteExcluded(ctx, func(tx *sql.Tx) error {
		var count int64
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_log WHERE action=? AND details=?`, "db.sync_conflict", string(details)).Scan(&count); err != nil {
			return err
		}
		if count > 0 {
			return nil
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO audit_log(level,category,action,target_type,target_id,details,success) VALUES('warning','database','db.sync_conflict',?,?,?,0)`, entry.table, entry.rowKey, string(details))
		return err
	})
}

func recordMirrorRecovered(ctx context.Context, remote *Store, recoveryID string, conflicts int64) error {
	details, err := json.Marshal(map[string]any{"recovery_id": recoveryID, "conflicts": conflicts})
	if err != nil {
		return err
	}
	return remote.writeRemoteExcluded(ctx, func(tx *sql.Tx) error {
		var count int64
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_log WHERE action=? AND details=?`, "db.recovered", string(details)).Scan(&count); err != nil {
			return err
		}
		if count > 0 {
			return nil
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO audit_log(level,category,action,target_type,target_id,details,success) VALUES('info','database','db.recovered','database','remote',?,1)`, string(details))
		return err
	})
}

func (c *localCache) deleteJournalEntry(ctx context.Context, sequence int64) error {
	return c.store.WriteExcluded(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM mirror_journal WHERE seq=?`, sequence)
		return err
	})
}

func (c *localCache) recordConflictAndDelete(ctx context.Context, sequence int64) error {
	if err := c.store.WriteExcluded(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM mirror_journal WHERE seq=?`, sequence); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE mirror_control SET value=CAST(value AS INTEGER)+1 WHERE key='recovery_conflicts'`)
		return err
	}); err != nil {
		return err
	}
	c.mu.Lock()
	c.recoveryConflicts++
	c.mu.Unlock()
	return nil
}

func (c *localCache) resetMirrorWatermarks(ctx context.Context) error {
	if err := c.store.WriteExcluded(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE mirror_control SET value='0' WHERE key='journal_enabled'`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM cache_meta`); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE mirror_control SET value='1' WHERE key='journal_enabled'`)
		return err
	}); err != nil {
		return err
	}
	c.mu.Lock()
	c.metadata = make(map[string]cacheTableMetadata)
	c.mu.Unlock()
	return nil
}

func decodeMirrorObject(raw string) (map[string]any, error) {
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	var values map[string]any
	err := decoder.Decode(&values)
	return values, err
}

func sortedMirrorKeys(values map[string]any) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func mirrorValues(values map[string]any, keys []string) []any {
	result := make([]any, len(keys))
	for index, key := range keys {
		value := values[key]
		if number, ok := value.(json.Number); ok {
			if integer, err := number.Int64(); err == nil {
				value = integer
			} else if decimal, err := number.Float64(); err == nil {
				value = decimal
			}
		}
		result[index] = value
	}
	return result
}

func mirrorWhere(keys []string) string {
	parts := make([]string, len(keys))
	for index, key := range keys {
		parts[index] = key + " = ?"
	}
	return strings.Join(parts, " AND ")
}

func mirrorRowsEqual(first, second map[string]any) bool {
	if second == nil || len(first) != len(second) {
		return false
	}
	for key, value := range first {
		other, ok := second[key]
		if !ok || strings.TrimSpace(fmt.Sprint(value)) != strings.TrimSpace(fmt.Sprint(other)) {
			return false
		}
	}
	return true
}

func mirrorUpdatedAt(row map[string]any) string {
	if row == nil {
		return ""
	}
	return fmt.Sprint(row["updated_at"])
}

func mirrorInsert(ctx context.Context, tx *sql.Tx, table string, columns []string, row map[string]any) error {
	placeholders := make([]string, len(columns))
	for index := range placeholders {
		placeholders[index] = "?"
	}
	query := `INSERT INTO ` + table + ` (` + strings.Join(columns, ",") + `) VALUES (` + strings.Join(placeholders, ",") + `)`
	_, err := tx.ExecContext(ctx, query, mirrorValues(row, columns)...)
	return err
}

func mirrorUpdate(ctx context.Context, tx *sql.Tx, table string, columns, keyColumns []string, key, row map[string]any) error {
	setColumns := make([]string, 0, len(columns))
	for _, column := range columns {
		if _, primary := key[column]; !primary {
			setColumns = append(setColumns, column)
		}
	}
	if len(setColumns) == 0 {
		return nil
	}
	assignments := make([]string, len(setColumns))
	for index, column := range setColumns {
		assignments[index] = column + " = ?"
	}
	arguments := append(mirrorValues(row, setColumns), mirrorValues(key, keyColumns)...)
	_, err := tx.ExecContext(ctx, `UPDATE `+table+` SET `+strings.Join(assignments, ",")+` WHERE `+mirrorWhere(keyColumns), arguments...)
	return err
}

// RetryRemote reruns schema setup and replica synchronization after an offline start.
func (s *Store) RetryRemote(ctx context.Context) error {
	if s == nil || s.cache == nil || !s.remote {
		return errors.New("remote database cache is not configured")
	}
	cache := s.cache
	cache.mu.Lock()
	wasOffline := cache.offline
	cache.offline = false
	cache.mu.Unlock()
	if err := s.EnsureSchema(ctx); err != nil {
		cache.mu.Lock()
		cache.offline = wasOffline
		cache.mu.Unlock()
		return err
	}
	if err := cache.recoverOrSync(ctx, s); err != nil {
		cache.mu.Lock()
		cache.offline = wasOffline
		cache.mu.Unlock()
		return err
	}
	cache.mu.Lock()
	cache.offline = false
	cache.mu.Unlock()
	return nil
}

// IsEmpty reports whether every application table in the remote database has no rows.
func (s *Store) IsEmpty(ctx context.Context) (bool, error) {
	if s == nil || !s.remote {
		return false, errors.New("remote database emptiness check requires a remote database")
	}
	s.dbMu.RLock()
	defer s.dbMu.RUnlock()
	ctx, cancel := context.WithTimeout(ctx, defaultReadTimeout)
	defer cancel()
	empty := true
	for _, table := range schemaTables() {
		var count int64
		if err := s.readDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+DatabaseObjectName(table, s.dialect)).Scan(&count); err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "no such table") {
				continue
			}
			return false, fmt.Errorf("count remote table %s: %w", table, err)
		}
		if count != 0 {
			empty = false
			break
		}
	}
	return empty, nil
}

// SeedFromSQLite copies an extracted server.db into an empty remote database only.
func (s *Store) SeedFromSQLite(ctx context.Context, path string) (bool, error) {
	if s == nil || !s.remote {
		return false, errors.New("remote database seeding requires libSQL")
	}
	source, err := OpenSQLite(path, DefaultPoolConfig())
	if err != nil {
		return false, fmt.Errorf("open restored SQLite database: %w", err)
	}
	defer func() { _ = source.Close() }()
	if err := source.EnsureSchema(ctx); err != nil {
		return false, fmt.Errorf("migrate restored SQLite database: %w", err)
	}
	seeded := false
	err = s.Write(ctx, func(tx *sql.Tx) error {
		for _, table := range schemaTables() {
			var count int64
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&count); err != nil {
				return fmt.Errorf("count remote table %s: %w", table, err)
			}
			if count != 0 {
				return nil
			}
		}
		for _, table := range schemaTables() {
			columns, err := databaseTableColumns(ctx, source.readDB, table)
			if err != nil {
				return err
			}
			rows, err := source.readDB.QueryContext(ctx, `SELECT `+strings.Join(columns, ",")+` FROM `+table)
			if err != nil {
				return fmt.Errorf("read restored table %s: %w", table, err)
			}
			placeholders := make([]string, len(columns))
			for index := range placeholders {
				placeholders[index] = "?"
			}
			insert := `INSERT INTO ` + table + ` (` + strings.Join(columns, ",") + `) VALUES (` + strings.Join(placeholders, ",") + `)`
			for rows.Next() {
				values := make([]any, len(columns))
				destinations := make([]any, len(columns))
				for index := range values {
					destinations[index] = &values[index]
				}
				if err := rows.Scan(destinations...); err != nil {
					_ = rows.Close()
					return err
				}
				if _, err := tx.ExecContext(ctx, insert, values...); err != nil {
					_ = rows.Close()
					return fmt.Errorf("seed remote table %s: %w", table, err)
				}
			}
			if err := rows.Err(); err != nil {
				_ = rows.Close()
				return err
			}
			if err := rows.Close(); err != nil {
				return err
			}
		}
		seeded = true
		return nil
	})
	return seeded, err
}

func (c *localCache) usable(now time.Time) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.dirty || len(c.metadata) != len(cacheTables()) {
		return false
	}
	for _, table := range cacheTables() {
		metadata, ok := c.metadata[table]
		if !ok || metadata.syncedAt.IsZero() || now.Sub(metadata.syncedAt) > c.maxAge {
			return false
		}
	}
	return true
}

func (c *localCache) hasSnapshot() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.dirty || len(c.metadata) != len(cacheTables()) {
		return false
	}
	for _, table := range cacheTables() {
		if metadata, ok := c.metadata[table]; !ok || metadata.syncedAt.IsZero() {
			return false
		}
	}
	return true
}

// UsingOfflineCache reports whether startup accepted an existing cache while libSQL was unavailable.
func (s *Store) UsingOfflineCache() bool {
	if s == nil {
		return false
	}
	s.dbMu.RLock()
	defer s.dbMu.RUnlock()
	if s.cache == nil {
		return false
	}
	s.cache.mu.RLock()
	offline := s.cache.offline && !s.cache.dirty
	s.cache.mu.RUnlock()
	return offline && s.cache.hasSnapshot()
}

// HasLocalCache reports whether this store owns a configured SQLite replica.
func (s *Store) HasLocalCache() bool {
	if s == nil {
		return false
	}
	s.dbMu.RLock()
	defer s.dbMu.RUnlock()
	return s.cache != nil
}

func (c *localCache) setDirty(dirty bool) {
	c.mu.Lock()
	c.dirty = dirty
	c.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), defaultWriteTimeout)
	defer cancel()
	value := "0"
	if dirty {
		value = "1"
	}
	if err := c.store.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO citylist_cache_state(key,value) VALUES('dirty',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, value)
		return err
	}); err != nil {
		slog.Warn("persist local cache dirty state failed", "error", err)
	}
}

func (c *localCache) setStale() {
	c.mu.Lock()
	c.lastSync = time.Time{}
	c.metadata = make(map[string]cacheTableMetadata)
	c.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), defaultWriteTimeout)
	defer cancel()
	if err := c.store.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO citylist_cache_state(key,value) VALUES('last_sync','') ON CONFLICT(key) DO UPDATE SET value=''`); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM cache_meta`)
		return err
	}); err != nil {
		slog.Warn("persist local cache stale state failed", "error", err)
	}
}

func (c *localCache) sync(ctx context.Context, remote *Store) error {
	return c.syncMode(ctx, remote, false)
}

func (c *localCache) syncFull(ctx context.Context, remote *Store) error {
	return c.syncMode(ctx, remote, true)
}

func (c *localCache) syncMode(ctx context.Context, remote *Store, full bool) error {
	if c == nil || remote == nil || !remote.remote {
		return errors.New("cache sync requires a remote database")
	}
	tables := cacheTables()
	if len(tables) == 0 {
		return errors.New("cache sync has no eligible schema tables")
	}
	c.mu.RLock()
	previous := make(map[string]cacheTableMetadata, len(c.metadata))
	for table, metadata := range c.metadata {
		previous[table] = metadata
	}
	c.mu.RUnlock()
	syncedAt := time.Now().UTC()
	stamp := syncedAt.Format(time.RFC3339Nano)
	nextMetadata := make(map[string]cacheTableMetadata, len(tables))
	groups := [][]string{tables}
	if full {
		groups = make([][]string, 0, len(tables))
		for _, table := range tables {
			groups = append(groups, []string{table})
		}
	}
	for groupIndex, group := range groups {
		err := c.store.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE mirror_control SET value='0' WHERE key='journal_enabled'`); err != nil {
			return err
		}
		for _, table := range group {
			primaryKey, err := cachePrimaryKeyColumns(ctx, tx, table)
			if err != nil {
				return err
			}
			columns, err := databaseTableColumns(ctx, tx, table)
			if err != nil {
				return err
			}
			remoteTable := DatabaseObjectName(table, remote.dialect)
			columnRows, err := remote.readDB.QueryContext(ctx, `SELECT `+strings.Join(columns, ",")+` FROM `+remoteTable+` WHERE 1=0`)
			if err != nil {
				return fmt.Errorf("read remote table %s: %w", table, err)
			}
			remoteColumns, err := columnRows.Columns()
			if err != nil {
				_ = columnRows.Close()
				return fmt.Errorf("read remote columns for %s: %w", table, err)
			}
			if err := columnRows.Close(); err != nil {
				return fmt.Errorf("close remote column check for %s: %w", table, err)
			}
			if strings.Join(remoteColumns, ",") != strings.Join(columns, ",") {
				return fmt.Errorf("remote table %s has a different column set than the local cache", table)
			}
			for _, column := range remoteColumns {
				if !simpleIdentifier(column) {
					return fmt.Errorf("remote table %s has an invalid column name", table)
				}
			}

			remoteKeys := make(map[string][]any)
			keyRows, err := remote.readDB.QueryContext(ctx, `SELECT `+strings.Join(primaryKey, ",")+` FROM `+remoteTable)
			if err != nil {
				return fmt.Errorf("read remote keys for %s: %w", table, err)
			}
			for keyRows.Next() {
				values := make([]any, len(primaryKey))
				destinations := make([]any, len(values))
				for index := range values {
					destinations[index] = &values[index]
				}
				if err := keyRows.Scan(destinations...); err != nil {
					_ = keyRows.Close()
					return fmt.Errorf("scan remote keys for %s: %w", table, err)
				}
				remoteKeys[cacheKey(values)] = values
			}
			if err := keyRows.Err(); err != nil {
				_ = keyRows.Close()
				return fmt.Errorf("iterate remote keys for %s: %w", table, err)
			}
			if err := keyRows.Close(); err != nil {
				return fmt.Errorf("close remote keys for %s: %w", table, err)
			}

			updatedAt := false
			for _, column := range columns {
				if column == "updated_at" {
					updatedAt = true
					break
				}
			}
			watermark := previous[table].watermark
			if full {
				watermark = ""
			}
			query := `SELECT ` + strings.Join(columns, ",") + ` FROM ` + remoteTable
			var args []any
			if updatedAt && watermark != "" {
				value, err := decodeCacheWatermark(watermark)
				if err != nil {
					return fmt.Errorf("decode cache watermark for %s: %w", table, err)
				}
				query += ` WHERE updated_at >= ?`
				args = append(args, value)
			}
			rows, err := remote.readDB.QueryContext(ctx, query, args...)
			if err != nil {
				return fmt.Errorf("read remote table %s: %w", table, err)
			}
			placeholders := make([]string, len(columns))
			for i := range placeholders {
				placeholders[i] = "?"
			}
			insertQuery := `INSERT OR REPLACE INTO ` + table + ` (` + strings.Join(columns, ",") + `) VALUES (` + strings.Join(placeholders, ",") + `)`
			for rows.Next() {
				values := make([]any, len(columns))
				destinations := make([]any, len(columns))
				for i := range values {
					destinations[i] = &values[i]
				}
				if err := rows.Scan(destinations...); err != nil {
					_ = rows.Close()
					return fmt.Errorf("scan remote table %s: %w", table, err)
				}
				keyValues := cacheKeyValues(columns, primaryKey, values)
				if _, err := tx.ExecContext(ctx, insertQuery, values...); err != nil {
					_ = rows.Close()
					return &cacheRowSyncError{table: table, primaryKey: primaryKey, keyValues: keyValues, cause: fmt.Errorf("write cached table %s: %w", table, err)}
				}
			}
			if err := rows.Err(); err != nil {
				_ = rows.Close()
				return fmt.Errorf("iterate remote table %s: %w", table, err)
			}
			if err := rows.Close(); err != nil {
				return fmt.Errorf("close remote table %s: %w", table, err)
			}
			if updatedAt {
				var latest any
				if err := remote.readDB.QueryRowContext(ctx, `SELECT MAX(updated_at) FROM `+remoteTable).Scan(&latest); err != nil {
					return fmt.Errorf("read update watermark for %s: %w", table, err)
				}
				watermark = ""
				if latest != nil {
					watermark, err = encodeCacheWatermark(latest)
					if err != nil {
						return fmt.Errorf("encode update watermark for %s: %w", table, err)
					}
				}
			}

			selection := `SELECT ` + strings.Join(primaryKey, ",") + ` FROM ` + table
			localRows, err := tx.QueryContext(ctx, selection)
			if err != nil {
				return fmt.Errorf("read cached keys for %s: %w", table, err)
			}
			var stale [][]any
			for localRows.Next() {
				values := make([]any, len(primaryKey))
				destinations := make([]any, len(primaryKey))
				for index := range values {
					destinations[index] = &values[index]
				}
				if err := localRows.Scan(destinations...); err != nil {
					_ = localRows.Close()
					return fmt.Errorf("scan cached keys for %s: %w", table, err)
				}
				if _, exists := remoteKeys[cacheKey(values)]; !exists {
					stale = append(stale, values)
				}
			}
			if err := localRows.Err(); err != nil {
				_ = localRows.Close()
				return fmt.Errorf("iterate cached keys for %s: %w", table, err)
			}
			if err := localRows.Close(); err != nil {
				return fmt.Errorf("close cached keys for %s: %w", table, err)
			}
			conditions := make([]string, len(primaryKey))
			for index, column := range primaryKey {
				conditions[index] = column + " IS ?"
			}
			deleteQuery := `DELETE FROM ` + table + ` WHERE ` + strings.Join(conditions, " AND ")
			for _, values := range stale {
				if _, err := tx.ExecContext(ctx, deleteQuery, values...); err != nil {
					return fmt.Errorf("delete stale cached row from %s: %w", table, err)
				}
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO cache_meta(table_name,synced_at,watermark) VALUES(?,?,?) ON CONFLICT(table_name) DO UPDATE SET synced_at=excluded.synced_at, watermark=excluded.watermark`, table, stamp, watermark); err != nil {
				return fmt.Errorf("save cache metadata for %s: %w", table, err)
			}
			nextMetadata[table] = cacheTableMetadata{syncedAt: syncedAt, watermark: watermark}
		}
		if groupIndex == len(groups)-1 {
			if _, err := tx.ExecContext(ctx, `INSERT INTO citylist_cache_state(key,value) VALUES('last_sync',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, stamp); err != nil {
				return fmt.Errorf("save cache sync timestamp: %w", err)
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO citylist_cache_state(key,value) VALUES('dirty','0') ON CONFLICT(key) DO UPDATE SET value='0'`); err != nil {
				return fmt.Errorf("clear cache dirty mark: %w", err)
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE mirror_control SET value='1' WHERE key='journal_enabled'`); err != nil {
			return err
		}
		return nil
		})
		if err != nil {
			return err
		}
	}
	c.mu.Lock()
	c.lastSync = syncedAt
	c.metadata = nextMetadata
	c.dirty = false
	c.mu.Unlock()
	return nil
}

type queryContexter interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func databaseTableColumns(ctx context.Context, queryer queryContexter, table string) ([]string, error) {
	if !simpleIdentifier(table) {
		return nil, fmt.Errorf("invalid database table name %q", table)
	}
	rows, err := queryer.QueryContext(ctx, `PRAGMA table_info(`+table+")")
	if err != nil {
		return nil, fmt.Errorf("inspect database table %s: %w", table, err)
	}
	var columns []string
	for rows.Next() {
		var ordinal, notNull, primaryKey int
		var name, columnType string
		var defaultValue any
		if err := rows.Scan(&ordinal, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if !simpleIdentifier(name) {
			_ = rows.Close()
			return nil, fmt.Errorf("database table %s has an invalid column name", table)
		}
		columns = append(columns, name)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if len(columns) == 0 {
		return nil, fmt.Errorf("database table %s has no columns", table)
	}
	return columns, nil
}

func cachePrimaryKeyColumns(ctx context.Context, tx *sql.Tx, table string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `PRAGMA table_info(`+table+")")
	if err != nil {
		return nil, fmt.Errorf("inspect cache table %s: %w", table, err)
	}
	type keyColumn struct {
		order int
		name  string
	}
	var keys []keyColumn
	for rows.Next() {
		var ordinal, notNull, primary int
		var name, columnType string
		var defaultValue any
		if err := rows.Scan(&ordinal, &name, &columnType, &notNull, &defaultValue, &primary); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if primary > 0 {
			keys = append(keys, keyColumn{order: primary, name: name})
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].order < keys[j].order })
	if len(keys) == 0 {
		return nil, fmt.Errorf("cache table %s has no primary key", table)
	}
	columns := make([]string, len(keys))
	for i := range keys {
		columns[i] = keys[i].name
	}
	return columns, nil
}

func cacheKeyValues(columns, primaryKey []string, values []any) []any {
	positions := make(map[string]int, len(columns))
	for index, column := range columns {
		positions[column] = index
	}
	keys := make([]any, len(primaryKey))
	for index, column := range primaryKey {
		keys[index] = values[positions[column]]
	}
	return keys
}

func cacheKey(values []any) string {
	var key strings.Builder
	for _, value := range values {
		fmt.Fprintf(&key, "%T:%v\x00", value, value)
	}
	return key.String()
}

func (c *localCache) clear(ctx context.Context) error {
	tables := cacheTables()
	err := c.store.Write(ctx, func(tx *sql.Tx) error {
		for i := len(tables) - 1; i >= 0; i-- {
			if _, err := tx.ExecContext(ctx, `DELETE FROM `+tables[i]); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM cache_meta`)
		return err
	})
	if err == nil {
		c.mu.Lock()
		c.metadata = make(map[string]cacheTableMetadata)
		c.mu.Unlock()
	}
	return err
}

func (c *localCache) deleteRow(ctx context.Context, table string, primaryKey []string, keyValues []any) error {
	if !simpleIdentifier(table) || len(primaryKey) == 0 || len(primaryKey) != len(keyValues) {
		return errors.New("invalid cached row identity")
	}
	conditions := make([]string, len(primaryKey))
	for index, column := range primaryKey {
		if !simpleIdentifier(column) {
			return errors.New("invalid cached row primary key")
		}
		conditions[index] = column + " IS ?"
	}
	return c.store.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE `+strings.Join(conditions, " AND "), keyValues...)
		return err
	})
}

func schemaTables() []string {
	tables := make([]string, 0, len(schemaStatements))
	for _, statement := range schemaStatements {
		upper := strings.ToUpper(strings.TrimSpace(statement))
		if !strings.HasPrefix(upper, "CREATE TABLE") {
			continue
		}
		fields := strings.Fields(statement)
		if len(fields) < 6 {
			continue
		}
		name := strings.Trim(fields[5], "(`\" ")
		if name != "" {
			tables = append(tables, name)
		}
	}
	return tables
}

func cacheTables() []string {
	excluded := map[string]struct{}{
		"rate_limits": {},
	}
	var tables []string
	for _, table := range schemaTables() {
		if _, skip := excluded[table]; !skip {
			tables = append(tables, table)
		}
	}
	return tables
}

type encodedCacheWatermark struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

func encodeCacheWatermark(value any) (string, error) {
	encoded := encodedCacheWatermark{}
	switch typed := value.(type) {
	case int64:
		encoded.Kind, encoded.Value = "int64", strconv.FormatInt(typed, 10)
	case int:
		encoded.Kind, encoded.Value = "int64", strconv.Itoa(typed)
	case float64:
		encoded.Kind, encoded.Value = "float64", strconv.FormatFloat(typed, 'g', -1, 64)
	case string:
		encoded.Kind, encoded.Value = "string", typed
	case []byte:
		encoded.Kind, encoded.Value = "bytes", string(typed)
	case time.Time:
		encoded.Kind, encoded.Value = "time", typed.UTC().Format(time.RFC3339Nano)
	default:
		return "", fmt.Errorf("unsupported updated_at value type %T", value)
	}
	data, err := json.Marshal(encoded)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func decodeCacheWatermark(value string) (any, error) {
	var encoded encodedCacheWatermark
	if err := json.Unmarshal([]byte(value), &encoded); err != nil {
		return nil, err
	}
	switch encoded.Kind {
	case "int64":
		return strconv.ParseInt(encoded.Value, 10, 64)
	case "float64":
		return strconv.ParseFloat(encoded.Value, 64)
	case "string":
		return encoded.Value, nil
	case "bytes":
		return []byte(encoded.Value), nil
	case "time":
		return time.Parse(time.RFC3339Nano, encoded.Value)
	default:
		return nil, fmt.Errorf("unknown watermark value type %q", encoded.Kind)
	}
}

func isRemoteUnavailable(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	for _, marker := range []string{"connection refused", "connection reset", "network is unreachable", "no such host", "i/o timeout", "deadline exceeded", "temporarily unavailable", "server misbehaving", "status 5"} {
		if strings.Contains(message, marker) {
			return true
		}
	}
	return false
}
