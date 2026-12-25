package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/apimgr/citylist/src/common/i18n"
	"github.com/apimgr/citylist/src/config"
	"github.com/apimgr/citylist/src/database"
	"github.com/apimgr/citylist/src/paths"
	"github.com/apimgr/citylist/src/scheduler"
	"gopkg.in/yaml.v3"
)

type schedulerHistoryEntry struct {
	startedAt  int64
	finishedAt sql.NullInt64
	status     string
	errText    sql.NullString
	durationMS sql.NullInt64
}

func runSchedulerCommand(args []string, stdout io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "help" {
		if _, err := fmt.Fprintln(stdout, schedulerFormat("scheduler_help", "Usage: {binary} --maintenance scheduler {list|show <id>|run <id>|enable <id>|disable <id>|history <id>}", map[string]string{"binary": filepath.Base(os.Args[0])})); err != nil {
			return err
		}
		return nil
	}
	configDir, dataDir, logsDir := paths.GetDefaultDirs(projectName)
	if envConfig := os.Getenv("CONFIG_DIR"); envConfig != "" {
		configDir = envConfig
	}
	if envData := os.Getenv("DATA_DIR"); envData != "" {
		dataDir = envData
	}
	if envLogs := os.Getenv("LOG_DIR"); envLogs != "" {
		logsDir = envLogs
	}
	for _, directory := range []string{configDir, dataDir, logsDir} {
		if err := paths.EnsurePrivateDir(directory); err != nil {
			return fmt.Errorf("%s", schedulerFormat("scheduler_directory_error", "could not secure runtime directory {path}: {error}", map[string]string{"path": directory, "error": err.Error()}))
		}
	}
	backupDir := paths.GetBackupDirFor(projectName, dataDir, "")
	configPath := filepath.Join(configDir, "server.yml")
	if _, err := os.Stat(configPath); err != nil {
		if os.IsNotExist(err) {
			return errors.New(schedulerFormat("scheduler_config_missing", "configuration file not found: {path}", map[string]string{"path": configPath}))
		}
		return err
	}
	cfg, err := config.LoadFile(configPath)
	if err != nil {
		return fmt.Errorf("%s", schedulerFormat("scheduler_config_error", "could not load configuration: {error}", map[string]string{"error": err.Error()}))
	}
	if err := configureLogs(logsDir, cfg.Server.Mode, cfg.Server.Logs, configDir); err != nil {
		return fmt.Errorf("%s", schedulerFormat("scheduler_logging_error", "could not configure task logging: {error}", map[string]string{"error": err.Error()}))
	}
	store, err := openConfiguredDatabase(cfg, dataDir)
	if err != nil {
		return fmt.Errorf("%s", schedulerFormat("scheduler_database_error", "could not open database: {error}", map[string]string{"error": err.Error()}))
	}
	defer func() { _ = store.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := store.EnsureSchema(ctx); err != nil {
		return fmt.Errorf("%s", schedulerFormat("scheduler_schema_error", "could not initialize database schema: {error}", map[string]string{"error": err.Error()}))
	}
	appScheduler, err := newApplicationScheduler(cfg, configDir, dataDir, logsDir, backupDir, store, ctx, nil, nil)
	if err != nil {
		return fmt.Errorf("%s", schedulerFormat("scheduler_init_error", "could not initialize scheduler: {error}", map[string]string{"error": err.Error()}))
	}
	appScheduler.SetLockOwner(fmt.Sprintf("cli:%d", os.Getpid()))
	return executeSchedulerCommand(args, stdout, appScheduler, store, filepath.Join(configDir, "server.d", "maintenance.yml"))
}

func executeSchedulerCommand(args []string, stdout io.Writer, appScheduler *scheduler.Scheduler, store *database.Store, configPath string) error {
	if len(args) == 0 {
		return errors.New(schedulerFormat("scheduler_usage", "scheduler command is required; run '{binary} scheduler --help'", map[string]string{"binary": filepath.Base(os.Args[0])}))
	}
	action := args[0]
	if action == "--help" || action == "help" {
		if _, err := fmt.Fprintln(stdout, schedulerFormat("scheduler_help", "Usage: {binary} --maintenance scheduler {list|show <id>|run <id>|enable <id>|disable <id>|history <id>}", map[string]string{"binary": filepath.Base(os.Args[0])})); err != nil {
			return err
		}
		return nil
	}
	if action == "list" {
		if len(args) != 1 {
			return errors.New(schedulerMessage("scheduler_list_usage", "usage: citylist --maintenance scheduler list"))
		}
		return printSchedulerList(stdout, appScheduler.GetTasks())
	}
	if action != "show" && action != "history" && action != "run" && action != "enable" && action != "disable" {
		return fmt.Errorf("%s", schedulerFormat("scheduler_unknown_command", "unknown scheduler command {command}", map[string]string{"command": action}))
	}
	if len(args) != 2 || strings.TrimSpace(args[1]) == "" {
		return errors.New(schedulerMessage("scheduler_task_usage", "a task ID is required"))
	}
	id := args[1]
	var task *scheduler.Task
	for _, current := range appScheduler.GetTasks() {
		if current.Name == id {
			copy := current
			task = &copy
			break
		}
	}
	if task == nil {
		return fmt.Errorf("%s", schedulerFormat("scheduler_unknown_task", "task {id} is not registered", map[string]string{"id": id}))
	}
	switch action {
	case "show":
		return printSchedulerDetails(stdout, *task)
	case "history":
		return printSchedulerHistory(stdout, store, id)
	case "run":
		if err := appScheduler.RunNow(id); err != nil {
			return fmt.Errorf("%s", schedulerFormat("scheduler_run_error", "could not run {id}: {error}", map[string]string{"id": id, "error": err.Error()}))
		}
		if err := writeAuditEvent("scheduler.task_manual_run", "info", "success", "cli", maintenanceOperatorIP(), map[string]string{"type": "task", "id": id}, map[string]any{"source": "cli"}); err != nil {
			return fmt.Errorf("audit scheduler run: %w", err)
		}
		_, err := fmt.Fprintln(stdout, schedulerFormat("scheduler_run_complete", "task {id} completed successfully", map[string]string{"id": id}))
		return err
	case "enable":
		if err := setSchedulerTaskEnabled(configPath, id, true); err != nil {
			return err
		}
		if err := appScheduler.EnableTask(id); err != nil {
			return err
		}
		if err := writeAuditEvent("scheduler.task_enabled", "info", "success", "cli", maintenanceOperatorIP(), map[string]string{"type": "task", "id": id}, map[string]any{"source": "cli", "old_enabled": task.Enabled, "new_enabled": true}); err != nil {
			return fmt.Errorf("audit scheduler enable: %w", err)
		}
		_, err := fmt.Fprintln(stdout, schedulerFormat("scheduler_enabled", "enabled task {id}", map[string]string{"id": id}))
		return err
	case "disable":
		if err := setSchedulerTaskEnabled(configPath, id, false); err != nil {
			return err
		}
		if err := appScheduler.DisableTask(id); err != nil {
			return err
		}
		if err := writeAuditEvent("scheduler.task_disabled", "info", "success", "cli", maintenanceOperatorIP(), map[string]string{"type": "task", "id": id}, map[string]any{"source": "cli", "old_enabled": task.Enabled, "new_enabled": false}); err != nil {
			return fmt.Errorf("audit scheduler disable: %w", err)
		}
		_, err := fmt.Fprintln(stdout, schedulerFormat("scheduler_disabled", "disabled task {id}", map[string]string{"id": id}))
		return err
	}
	return nil
}

func setSchedulerTaskEnabled(path, taskID string, enabled bool) error {
	directory := filepath.Dir(path)
	if err := paths.EnsurePrivateDir(directory); err != nil {
		return fmt.Errorf("secure scheduler configuration directory: %w", err)
	}
	document := &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}}
	if data, err := os.ReadFile(path); err == nil {
		if err := yaml.Unmarshal(data, document); err != nil {
			return fmt.Errorf("parse scheduler configuration: %w", err)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	root := document.Content[0]
	server, err := yamlMappingChild(root, "server")
	if err != nil {
		return err
	}
	schedulerNode, err := yamlMappingChild(server, "scheduler")
	if err != nil {
		return err
	}
	tasks, err := yamlMappingChild(schedulerNode, "tasks")
	if err != nil {
		return err
	}
	task, err := yamlMappingChild(tasks, taskID)
	if err != nil {
		return err
	}
	key, value := yamlMappingPair(task, "enabled")
	if key == nil {
		key = &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "enabled"}
		task.Content = append(task.Content, key)
		value = &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool"}
		task.Content = append(task.Content, value)
	}
	value.Kind, value.Tag, value.Value = yaml.ScalarNode, "!!bool", strconv.FormatBool(enabled)
	return writeSchedulerConfig(path, document)
}

func yamlMappingChild(parent *yaml.Node, name string) (*yaml.Node, error) {
	if parent.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("scheduler configuration path %q is not a mapping", name)
	}
	if _, value := yamlMappingPair(parent, name); value != nil {
		if value.Kind != yaml.MappingNode {
			return nil, fmt.Errorf("scheduler configuration path %q is not a mapping", name)
		}
		return value, nil
	}
	key := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: name}
	value := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	parent.Content = append(parent.Content, key, value)
	return value, nil
}

func yamlMappingPair(parent *yaml.Node, name string) (*yaml.Node, *yaml.Node) {
	for index := 0; index+1 < len(parent.Content); index += 2 {
		if parent.Content[index].Value == name {
			return parent.Content[index], parent.Content[index+1]
		}
	}
	return nil, nil
}

func writeSchedulerConfig(path string, document *yaml.Node) error {
	directory := filepath.Dir(path)
	temporary, err := os.CreateTemp(directory, ".maintenance-*.tmp")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer func() { _ = os.Remove(temporaryPath) }()
	if err := temporary.Chmod(0600); err != nil {
		_ = temporary.Close()
		return err
	}
	encoder := yaml.NewEncoder(temporary)
	encoder.SetIndent(2)
	if err := encoder.Encode(document); err != nil {
		_ = encoder.Close()
		_ = temporary.Close()
		return err
	}
	if err := encoder.Close(); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	if err := os.Rename(temporaryPath, path); err != nil {
		return err
	}
	return os.Chmod(path, 0600)
}

func printSchedulerList(stdout io.Writer, tasks []scheduler.Task) error {
	sort.Slice(tasks, func(i, j int) bool { return tasks[i].Name < tasks[j].Name })
	if _, err := fmt.Fprintf(stdout, "%s\t%s\t%s\t%s\t%s\n", schedulerMessage("scheduler_column_task", "TASK"), schedulerMessage("scheduler_column_enabled", "ENABLED"), schedulerMessage("scheduler_column_schedule", "SCHEDULE"), schedulerMessage("scheduler_column_last_run", "LAST RUN"), schedulerMessage("scheduler_column_next_run", "NEXT RUN")); err != nil {
		return err
	}
	for _, task := range tasks {
		enabled := schedulerMessage("common_no", "no")
		if task.Enabled {
			enabled = schedulerMessage("common_yes", "yes")
		}
		if _, err := fmt.Fprintf(stdout, "%s\t%s\t%s\t%s\t%s\n", task.Name, enabled, task.Schedule, schedulerTime(task.LastRun), schedulerTime(task.NextRun)); err != nil {
			return err
		}
	}
	return nil
}

func printSchedulerDetails(stdout io.Writer, task scheduler.Task) error {
	status := task.LastStatus
	if status == "" {
		status = schedulerMessage("scheduler_status_pending", "pending")
	}
	enabled := schedulerMessage("common_no", "no")
	if task.Enabled {
		enabled = schedulerMessage("common_yes", "yes")
	}
	_, err := fmt.Fprintf(stdout, "%s\n%s\n%s\n%s\n%s\n%s\n%s\n%s\n%s\n",
		schedulerFormat("scheduler_detail_title", "TASK: {id}", map[string]string{"id": task.Name}),
		schedulerFormat("scheduler_detail_enabled", "Enabled: {value}", map[string]string{"value": enabled}),
		schedulerFormat("scheduler_detail_status", "Status: {value}", map[string]string{"value": status}),
		schedulerFormat("scheduler_detail_schedule", "Schedule: {value}", map[string]string{"value": task.Schedule}),
		schedulerFormat("scheduler_detail_last_run", "Last run: {value}", map[string]string{"value": schedulerTime(task.LastRun)}),
		schedulerFormat("scheduler_detail_next_run", "Next run: {value}", map[string]string{"value": schedulerTime(task.NextRun)}),
		schedulerFormat("scheduler_detail_run_count", "Successful runs: {value}", map[string]string{"value": fmt.Sprint(task.RunCount)}),
		schedulerFormat("scheduler_detail_fail_count", "Failed runs: {value}", map[string]string{"value": fmt.Sprint(task.FailCount)}),
		schedulerFormat("scheduler_detail_last_error", "Last error: {value}", map[string]string{"value": task.LastError}),
	)
	return err
}

func printSchedulerHistory(stdout io.Writer, store *database.Store, taskID string) error {
	var history []schedulerHistoryEntry
	if err := store.Read(context.Background(), func(ctx context.Context, reader database.Reader) (retErr error) {
		rows, err := reader.QueryContext(ctx, `SELECT started_at, finished_at, status, error, duration_ms FROM scheduler_history WHERE task_id = ? ORDER BY started_at DESC, id DESC LIMIT 100`, taskID)
		if err != nil {
			return err
		}
		defer func() { retErr = errors.Join(retErr, rows.Close()) }()
		for rows.Next() {
			var item schedulerHistoryEntry
			if err := rows.Scan(&item.startedAt, &item.finishedAt, &item.status, &item.errText, &item.durationMS); err != nil {
				return err
			}
			history = append(history, item)
		}
		return rows.Err()
	}); err != nil {
		return fmt.Errorf("%s", schedulerFormat("scheduler_history_error", "could not read history: {error}", map[string]string{"error": err.Error()}))
	}
	if _, err := fmt.Fprintf(stdout, "%s\t%s\t%s\t%s\n", schedulerMessage("scheduler_column_started", "STARTED"), schedulerMessage("scheduler_column_duration", "DURATION"), schedulerMessage("scheduler_column_status", "STATUS"), schedulerMessage("scheduler_column_error", "ERROR")); err != nil {
		return err
	}
	for _, item := range history {
		started := i18n.FormatTimeInZone(time.Unix(item.startedAt, 0), serverOutputLanguage, i18n.ConfiguredTimeZone())
		duration := "-"
		if item.durationMS.Valid {
			duration = (time.Duration(item.durationMS.Int64) * time.Millisecond).String()
		}
		errorText := item.errText.String
		if _, err := fmt.Fprintf(stdout, "%s\t%s\t%s\t%s\n", started, duration, item.status, errorText); err != nil {
			return err
		}
	}
	return nil
}

func schedulerTime(value time.Time) string {
	if value.IsZero() {
		return "-"
	}
	return i18n.FormatTimeInZone(value, serverOutputLanguage, i18n.ConfiguredTimeZone())
}

func schedulerMessage(key, fallback string) string {
	return serverOutputText(key, fallback)
}

func schedulerFormat(key, fallback string, values map[string]string) string {
	return serverOutputFormat(key, fallback, values)
}
