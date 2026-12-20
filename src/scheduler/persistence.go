package scheduler

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/apimgr/citylist/src/database"
)

var errTaskLeaseHeld = errors.New("task is locked by another process")

// NewPersistent creates a scheduler backed by the application's scheduler tables.
func NewPersistent(store *database.Store, catchUpWindow time.Duration) (*Scheduler, error) {
	if store == nil {
		return nil, errors.New("scheduler database is required")
	}
	if catchUpWindow < 0 {
		return nil, errors.New("scheduler catch-up window must not be negative")
	}
	s := New()
	s.store = store
	s.catchUpWindow = catchUpWindow
	hostname, err := os.Hostname()
	if err != nil || hostname == "" {
		hostname = "unknown"
	}
	s.lockOwner = "node:" + hostname
	return s, nil
}

func (s *Scheduler) restoreTask(task *Task) error {
	if s.store == nil {
		return nil
	}
	var storedSchedule string
	var lastRun, nextRun sql.NullInt64
	var status, lastError sql.NullString
	var lockOwner sql.NullString
	var lockAt sql.NullInt64
	var runCount, failCount uint64
	err := s.store.Read(context.Background(), func(ctx context.Context, reader database.Reader) error {
		return reader.QueryRowContext(ctx, `SELECT schedule, last_run, next_run, last_status, last_error, run_count, fail_count, locked_by, locked_at FROM scheduler_tasks WHERE id = ?`, task.Name).
			Scan(&storedSchedule, &lastRun, &nextRun, &status, &lastError, &runCount, &failCount, &lockOwner, &lockAt)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return s.store.Write(context.Background(), func(tx *sql.Tx) error {
			_, err := tx.ExecContext(context.Background(), `INSERT INTO scheduler_tasks (id, name, enabled, schedule, next_run) VALUES (?, ?, ?, ?, ?)`, task.Name, task.Name, task.Enabled, task.Schedule, task.NextRun.Unix())
			return err
		})
	}
	if err != nil {
		return fmt.Errorf("load scheduler task %q: %w", task.Name, err)
	}
	now := time.Now().In(task.Location)
	configuredSchedule := task.Schedule
	task.Schedule = storedSchedule
	task.LastRun = timeFromUnix(lastRun)
	task.LastStatus = status.String
	task.LastError = lastError.String
	task.RunCount = runCount
	task.FailCount = failCount
	if nextRun.Valid {
		task.NextRun = time.Unix(nextRun.Int64, 0).In(task.Location)
	}
	if configuredSchedule != storedSchedule {
		task.Schedule = configuredSchedule
		task.NextRun = nextTaskRun(task, now)
	}
	if task.LastStatus == "running" {
		lease := task.Timeout * 2
		if lease < 10*time.Minute {
			lease = 10 * time.Minute
		}
		stale := !lockAt.Valid || now.Unix()-lockAt.Int64 >= int64(lease/time.Second)
		interruptedHere := lockOwner.Valid && lockOwner.String == s.lockOwner
		deadCLI := lockOwner.Valid && isDeadCLILease(lockOwner.String)
		if !lockOwner.Valid || stale || interruptedHere || deadCLI {
			task.LastStatus = "interrupted"
			task.LastError = ""
			task.NextRun = now
			if err := s.store.Write(context.Background(), func(tx *sql.Tx) error {
				if _, err := tx.ExecContext(context.Background(), `UPDATE scheduler_tasks SET last_status = 'interrupted', last_error = NULL, locked_by = NULL, locked_at = NULL WHERE id = ?`, task.Name); err != nil {
					return err
				}
				_, err := tx.ExecContext(context.Background(), `UPDATE scheduler_history SET status = 'interrupted', finished_at = ?, error = NULL WHERE id = (SELECT id FROM scheduler_history WHERE task_id = ? AND status = 'running' AND finished_at IS NULL ORDER BY started_at DESC, id DESC LIMIT 1)`, now.Unix(), task.Name)
				return err
			}); err != nil {
				return fmt.Errorf("recover interrupted scheduler task %q: %w", task.Name, err)
			}
		}
	}
	if task.LastStatus == "interrupted" {
		task.NextRun = now
	}
	if task.LastStatus != "interrupted" && !task.NextRun.IsZero() && now.After(task.NextRun) && now.Sub(task.NextRun) > s.catchUpWindow {
		task.NextRun = nextTaskRun(task, now)
	}
	return s.store.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(context.Background(), `UPDATE scheduler_tasks SET name = ?, enabled = ?, schedule = ?, next_run = ?, last_status = ?, last_error = ?, run_count = ?, fail_count = ? WHERE id = ?`, task.Name, task.Enabled, task.Schedule, nullableUnix(task.NextRun), nullableString(task.LastStatus), nullableString(task.LastError), task.RunCount, task.FailCount, task.Name)
		return err
	})
}

func (s *Scheduler) recordTaskStart(task *Task, started time.Time) (int64, error) {
	if s.store == nil {
		return 0, nil
	}
	var historyID int64
	err := s.store.Write(context.Background(), func(tx *sql.Tx) error {
		var previousOwner, previousStatus sql.NullString
		var previousAt sql.NullInt64
		if err := tx.QueryRowContext(context.Background(), `SELECT locked_by, locked_at, last_status FROM scheduler_tasks WHERE id = ?`, task.Name).Scan(&previousOwner, &previousAt, &previousStatus); err != nil {
			return err
		}
		lease := task.Timeout * 2
		if lease < 10*time.Minute {
			lease = 10 * time.Minute
		}
		lockOwner := s.lockOwner
		if lockOwner == "" {
			lockOwner = "node:unknown"
		}
		staleBefore := started.Unix() - int64(lease/time.Second)
		result, err := tx.ExecContext(context.Background(), `UPDATE scheduler_tasks SET locked_by = ?, locked_at = ? WHERE id = ? AND (locked_by IS NULL OR locked_at < ?)`, lockOwner, started.Unix(), task.Name, staleBefore)
		if err != nil {
			return err
		}
		changed, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if changed != 1 {
			return errTaskLeaseHeld
		}
		if previousAt.Valid && previousAt.Int64 < staleBefore && previousStatus.String == "running" {
			if _, err := tx.ExecContext(context.Background(), `UPDATE scheduler_history SET status = 'interrupted', finished_at = ?, error = NULL WHERE id = (SELECT id FROM scheduler_history WHERE task_id = ? AND status = 'running' AND finished_at IS NULL ORDER BY started_at DESC, id DESC LIMIT 1)`, started.Unix(), task.Name); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(context.Background(), `UPDATE scheduler_tasks SET last_status = 'running', last_error = NULL WHERE id = ?`, task.Name); err != nil {
			return err
		}
		result, err = tx.ExecContext(context.Background(), `INSERT INTO scheduler_history (task_id, started_at, status) VALUES (?, ?, 'running')`, task.Name, started.Unix())
		if err != nil {
			return err
		}
		historyID, err = result.LastInsertId()
		return err
	})
	return historyID, err
}

func (s *Scheduler) recordTaskFinish(task *Task, historyID int64, started, finished, nextRun time.Time, runErr error) error {
	if s.store == nil {
		return nil
	}
	status := "success"
	var errorValue any
	var runIncrement, failIncrement uint64 = 1, 0
	if runErr != nil {
		status = "failed"
		errorValue = runErr.Error()
		runIncrement, failIncrement = 0, 1
	}
	return s.store.Write(context.Background(), func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(context.Background(), `UPDATE scheduler_tasks SET last_run = ?, next_run = ?, last_status = ?, last_error = ?, run_count = run_count + ?, fail_count = fail_count + ?, locked_by = NULL, locked_at = NULL WHERE id = ?`, finished.Unix(), nullableUnix(nextRun), status, errorValue, runIncrement, failIncrement, task.Name); err != nil {
			return err
		}
		if _, err := tx.ExecContext(context.Background(), `UPDATE scheduler_history SET finished_at = ?, status = ?, error = ?, duration_ms = ? WHERE id = ?`, finished.Unix(), status, errorValue, finished.Sub(started).Milliseconds(), historyID); err != nil {
			return err
		}
		_, err := tx.ExecContext(context.Background(), `DELETE FROM scheduler_history WHERE task_id = ? AND id NOT IN (SELECT id FROM scheduler_history WHERE task_id = ? ORDER BY started_at DESC, id DESC LIMIT 100)`, task.Name, task.Name)
		return err
	})
}

func (s *Scheduler) persistEnabled(task *Task) error {
	if s.store == nil {
		return nil
	}
	return s.store.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(context.Background(), `UPDATE scheduler_tasks SET enabled = ?, next_run = ? WHERE id = ?`, task.Enabled, nullableUnix(task.NextRun), task.Name)
		return err
	})
}

func timeFromUnix(value sql.NullInt64) time.Time {
	if !value.Valid {
		return time.Time{}
	}
	return time.Unix(value.Int64, 0).UTC()
}

func nullableUnix(value time.Time) any {
	if value.IsZero() {
		return nil
	}
	return value.Unix()
}

func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}
