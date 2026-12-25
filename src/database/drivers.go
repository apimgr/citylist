package database

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/stdlib"
	mssql "github.com/microsoft/go-mssqldb"
)

const (
	postgresDriver = "citylist-postgres"
	mysqlDriver    = "citylist-mysql"
	mssqlDriver    = "citylist-mssql"
)

func init() {
	sql.Register(postgresDriver, dialectDriver{base: stdlib.GetDefaultDriver(), dialect: "postgres", prefix: true})
	sql.Register(mysqlDriver, dialectDriver{base: mysql.MySQLDriver{}, dialect: "mysql", prefix: true})
	sql.Register(mssqlDriver, dialectDriver{base: &mssql.Driver{}, dialect: "mssql", prefix: true})
}

type dialectDriver struct {
	base    driver.Driver
	dialect string
	prefix  bool
}

func (d dialectDriver) Open(name string) (driver.Conn, error) {
	conn, err := d.base.Open(name)
	if err != nil {
		return nil, err
	}
	return dialectConn{Conn: conn, dialect: d.dialect, prefix: d.prefix}, nil
}

type dialectConn struct {
	driver.Conn
	dialect string
	prefix  bool
}

func (c dialectConn) Prepare(query string) (driver.Stmt, error) {
	stmt, err := c.Conn.Prepare(c.rewrite(query))
	if err != nil {
		return nil, err
	}
	return stmt, nil
}

func (c dialectConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	query = c.rewrite(query)
	if conn, ok := c.Conn.(driver.ConnPrepareContext); ok {
		return conn.PrepareContext(ctx, query)
	}
	return c.Conn.Prepare(query)
}

func (c dialectConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	query = c.rewrite(query)
	if conn, ok := c.Conn.(driver.ExecerContext); ok {
		return conn.ExecContext(ctx, query, args)
	}
	stmt, err := c.Conn.Prepare(query)
	if err != nil {
		return nil, err
	}
	defer stmt.Close()
	if exec, ok := stmt.(driver.StmtExecContext); ok {
		return exec.ExecContext(ctx, args)
	}
	values, err := namedValues(args)
	if err != nil {
		return nil, err
	}
	//lint:ignore SA1019 Keep compatibility with drivers that expose only the legacy statement interface.
	return stmt.Exec(values)
}

func (c dialectConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	query = c.rewrite(query)
	if conn, ok := c.Conn.(driver.QueryerContext); ok {
		return conn.QueryContext(ctx, query, args)
	}
	stmt, err := c.Conn.Prepare(query)
	if err != nil {
		return nil, err
	}
	if queryer, ok := stmt.(driver.StmtQueryContext); ok {
		return queryer.QueryContext(ctx, args)
	}
	values, err := namedValues(args)
	if err != nil {
		_ = stmt.Close()
		return nil, err
	}
	//lint:ignore SA1019 Keep compatibility with drivers that expose only the legacy statement interface.
	return stmt.Query(values)
}

func (c dialectConn) rewrite(query string) string {
	if c.prefix {
		query = prefixDatabaseSQL(query)
		if c.dialect == "mssql" {
			query = qualifyMSSQLTables(query)
		}
	}
	return rewriteDialectSQL(query, c.dialect)
}

func (c dialectConn) Ping(ctx context.Context) error {
	if conn, ok := c.Conn.(driver.Pinger); ok {
		return conn.Ping(ctx)
	}
	_, err := c.QueryContext(ctx, "SELECT 1", nil)
	return err
}

func namedValues(values []driver.NamedValue) ([]driver.Value, error) {
	out := make([]driver.Value, len(values))
	for index, value := range values {
		if value.Name != "" {
			return nil, errors.New("named database parameters are not supported")
		}
		out[index] = value.Value
	}
	return out, nil
}

var mssqlTableNames = func() map[string]struct{} {
	names := make(map[string]struct{})
	for name := range databaseObjects {
		if strings.HasPrefix(name, "idx_") {
			continue
		}
		names["srv_"+name] = struct{}{}
	}
	return names
}()

func qualifyMSSQLTables(query string) string {
	var out strings.Builder
	out.Grow(len(query) + 32)
	for index := 0; index < len(query); {
		if query[index] == '\'' || query[index] == '"' || query[index] == '`' {
			quote := query[index]
			start := index
			index++
			for index < len(query) {
				if query[index] == quote {
					index++
					if index < len(query) && query[index] == quote {
						index++
						continue
					}
					break
				}
				index++
			}
			out.WriteString(query[start:index])
			continue
		}
		if index+1 < len(query) && ((query[index] == '-' && query[index+1] == '-') || (query[index] == '/' && query[index+1] == '*')) {
			start := index
			if query[index] == '-' {
				for index < len(query) && query[index] != '\n' { index++ }
			} else {
				index += 2
				for index+1 < len(query) && query[index:index+2] != "*/" { index++ }
				if index+1 < len(query) { index += 2 }
			}
			out.WriteString(query[start:index])
			continue
		}
		if isIdentifierStart(rune(query[index])) {
			start := index
			index++
			for index < len(query) && isIdentifierPart(rune(query[index])) { index++ }
			word := query[start:index]
			qualified := start >= len("dbo.") && strings.EqualFold(query[start-len("dbo."):start], "dbo.")
			if !qualified {
				if _, ok := mssqlTableNames[strings.ToLower(word)]; ok {
					out.WriteString("dbo.")
				}
			}
			out.WriteString(word)
			continue
		}
		out.WriteByte(query[index])
		index++
	}
	return out.String()
}

func rewriteDialectSQL(query, dialect string) string {
	if dialect == "" || dialect == "sqlite" || dialect == "libsql" {
		return query
	}
	var out strings.Builder
	out.Grow(len(query) + 16)
	quote := byte(0)
	arg := 0
	for index := 0; index < len(query); index++ {
		value := query[index]
		if quote != 0 {
			out.WriteByte(value)
			if value == quote {
				if index+1 < len(query) && query[index+1] == quote {
					index++
					out.WriteByte(query[index])
				} else {
					quote = 0
				}
			}
			continue
		}
		if value == '\'' || value == '"' || value == '`' {
			quote = value
			out.WriteByte(value)
			continue
		}
		if value == '-' && index+1 < len(query) && query[index+1] == '-' {
			end := strings.IndexByte(query[index:], '\n')
			if end < 0 {
				out.WriteString(query[index:])
				break
			}
			out.WriteString(query[index : index+end])
			index += end - 1
			continue
		}
		if value == '?' {
			arg++
			switch dialect {
			case "postgres":
				fmt.Fprintf(&out, "$%d", arg)
			case "mssql":
				fmt.Fprintf(&out, "@p%d", arg)
			default:
				out.WriteByte(value)
			}
			continue
		}
		out.WriteByte(value)
	}
	return rewriteDialectDDL(out.String(), dialect)
}

func rewriteDialectDDL(query, dialect string) string {
	upper := strings.ToUpper(query)
	switch dialect {
	case "postgres":
		query = strings.ReplaceAll(query, "INTEGER PRIMARY KEY AUTOINCREMENT", "BIGSERIAL PRIMARY KEY")
		query = integerTypePattern.ReplaceAllString(query, "BIGINT")
		query = strings.ReplaceAll(query, "strftime('%s', 'now')", "EXTRACT(EPOCH FROM NOW())::bigint")
		query = strings.ReplaceAll(query, "INSERT OR IGNORE INTO", "INSERT INTO")
		if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(query)), "INSERT INTO HEALTH_WRITE_PROBE") {
			query += " ON CONFLICT (id) DO NOTHING"
		}
	case "mysql":
		query = strings.ReplaceAll(query, "INTEGER PRIMARY KEY AUTOINCREMENT", "BIGINT AUTO_INCREMENT PRIMARY KEY")
		query = integerTypePattern.ReplaceAllString(query, "BIGINT")
		query = strings.ReplaceAll(query, "strftime('%s', 'now')", "UNIX_TIMESTAMP()")
		query = strings.ReplaceAll(query, "CREATE INDEX IF NOT EXISTS", "CREATE INDEX")
		query = strings.ReplaceAll(query, "CREATE UNIQUE INDEX IF NOT EXISTS", "CREATE UNIQUE INDEX")
		query = strings.ReplaceAll(query, "INSERT OR IGNORE INTO", "INSERT IGNORE INTO")
		if strings.Contains(upper, "CREATE INDEX") || strings.Contains(upper, "CREATE UNIQUE INDEX") {
			if where := strings.Index(strings.ToUpper(query), " WHERE "); where >= 0 {
				query = query[:where]
			}
		}
	case "mssql":
		query = strings.ReplaceAll(query, "INTEGER PRIMARY KEY AUTOINCREMENT", "BIGINT IDENTITY(1,1) PRIMARY KEY")
		query = integerTypePattern.ReplaceAllString(query, "BIGINT")
		query = strings.ReplaceAll(query, "strftime('%s', 'now')", "DATEDIFF_BIG(SECOND, '1970-01-01', SYSUTCDATETIME())")
		query = rewriteMSSQLCreateTable(query)
		query = rewriteMSSQLCreateIndex(query)
		query = mssqlAlterAddPattern.ReplaceAllString(query, "ALTER TABLE $1 ADD ")
		query = mssqlRenameColumnPattern.ReplaceAllString(query, "EXEC sp_rename '$1.$2', '$3', 'COLUMN'")
		query = strings.ReplaceAll(query, "INSERT OR IGNORE INTO", "INSERT INTO")
		if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(query)), "INSERT INTO HEALTH_WRITE_PROBE") {
			query = "IF NOT EXISTS (SELECT 1 FROM health_write_probe WHERE id=1) " + query
		}
	}
	return query
}

func sqlDriverName(driver string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(driver)) {
	case "postgres", "pgsql", "postgresql", "pgx":
		return postgresDriver, nil
	case "mysql", "mariadb":
		return mysqlDriver, nil
	case "mssql", "sqlserver":
		return mssqlDriver, nil
	default:
		return "", fmt.Errorf("unsupported SQL driver %q", driver)
	}
}

var (
	integerTypePattern       = regexp.MustCompile(`\bINTEGER\b`)
	mssqlCreateTablePattern = regexp.MustCompile(`(?is)^\s*CREATE TABLE IF NOT EXISTS ([A-Za-z0-9_]+)`)
	mssqlCreateIndexPattern = regexp.MustCompile(`(?is)^\s*CREATE (UNIQUE )?INDEX IF NOT EXISTS ([A-Za-z0-9_]+) ON ([A-Za-z0-9_]+)`)
	mssqlAlterAddPattern = regexp.MustCompile(`(?is)ALTER TABLE ([A-Za-z0-9_]+) ADD COLUMN `)
	mssqlRenameColumnPattern = regexp.MustCompile(`(?is)ALTER TABLE ([A-Za-z0-9_]+) RENAME COLUMN ([A-Za-z0-9_]+) TO ([A-Za-z0-9_]+)`)
)

func rewriteMSSQLCreateTable(query string) string {
	matches := mssqlCreateTablePattern.FindStringSubmatch(query)
	if len(matches) != 2 {
		return query
	}
	return mssqlCreateTablePattern.ReplaceAllString(query, "IF OBJECT_ID(N'dbo.$1', N'U') IS NULL CREATE TABLE dbo.$1")
}

func rewriteMSSQLCreateIndex(query string) string {
	matches := mssqlCreateIndexPattern.FindStringSubmatch(query)
	if len(matches) != 4 {
		return query
	}
	return mssqlCreateIndexPattern.ReplaceAllString(query, "IF NOT EXISTS (SELECT 1 FROM sys.indexes WHERE name = N'$2' AND object_id = OBJECT_ID(N'dbo.$3')) CREATE ${1}INDEX $2 ON dbo.$3")
}

// BuildSQLDSN normalizes the documented connection URL to the driver form.
func BuildSQLDSN(driverName, raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", errors.New("database connection URL is required")
	}
	driverName = strings.ToLower(strings.TrimSpace(driverName))
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", errors.New("database connection URL is invalid")
	}
	switch driverName {
	case "postgres", "pgsql", "postgresql", "pgx":
		if parsed.Scheme == "" && strings.Contains(raw, "=") {
			return raw, nil
		}
		return raw, nil
	case "mssql", "sqlserver":
		if parsed.Scheme == "" && strings.Contains(raw, "=") {
			return raw, nil
		}
		if strings.EqualFold(parsed.Scheme, "mssql") {
			parsed.Scheme = "sqlserver"
		}
		return parsed.String(), nil
	case "mysql", "mariadb":
		if !strings.EqualFold(parsed.Scheme, "mysql") && !strings.EqualFold(parsed.Scheme, "mariadb") {
			return "", errors.New("MySQL connection URL must use mysql:// or mariadb://")
		}
		cfg := mysql.NewConfig()
		cfg.Net = "tcp"
		cfg.Addr = parsed.Host
		cfg.DBName = strings.TrimPrefix(parsed.Path, "/")
		if socket := parsed.Query().Get("socket"); socket != "" {
			cfg.Net = "unix"
			cfg.Addr = socket
		}
		if parsed.User != nil {
			cfg.User = parsed.User.Username()
			cfg.Passwd, _ = parsed.User.Password()
		}
		if strings.HasPrefix(parsed.Host, "/") {
			cfg.Net = "unix"
			cfg.Addr = parsed.Host
		}
		cfg.Params = make(map[string]string)
		for key, values := range parsed.Query() {
			if len(values) > 0 && key != "ssl" {
				cfg.Params[key] = values[len(values)-1]
			}
		}
		if ssl := parsed.Query().Get("ssl"); ssl != "" {
			cfg.TLSConfig = ssl
		}
		return cfg.FormatDSN(), nil
	default:
		return "", fmt.Errorf("unsupported SQL driver %q", driverName)
	}
}
