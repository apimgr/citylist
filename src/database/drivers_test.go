package database

import (
	"testing"

	"github.com/go-sql-driver/mysql"
)

func TestRewriteDialectSQL(t *testing.T) {
	tests := []struct {
		name    string
		dialect string
		query   string
		want    string
	}{
		{name: "postgres placeholders skip quoted marks", dialect: "postgres", query: "SELECT '?' AS marker, value FROM items WHERE id = ? AND label = '?'", want: "SELECT '?' AS marker, value FROM items WHERE id = $1 AND label = '?'"},
		{name: "mssql placeholders", dialect: "mssql", query: "SELECT * FROM items WHERE first = ? AND second = ?", want: "SELECT * FROM items WHERE first = @p1 AND second = @p2"},
		{name: "mysql autoincrement", dialect: "mysql", query: "CREATE TABLE IF NOT EXISTS items (id INTEGER PRIMARY KEY AUTOINCREMENT)", want: "CREATE TABLE IF NOT EXISTS items (id BIGINT AUTO_INCREMENT PRIMARY KEY)"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := rewriteDialectSQL(test.query, test.dialect); got != test.want {
				t.Fatalf("rewriteDialectSQL() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestBuildSQLDSN(t *testing.T) {
	dsn, err := BuildSQLDSN("mysql", "mysql://app:p%40ss@db.example.test:3307/citylist?charset=utf8mb4")
	if err != nil {
		t.Fatalf("BuildSQLDSN() error = %v", err)
	}
	parsed, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatalf("mysql.ParseDSN() error = %v", err)
	}
	if parsed.User != "app" || parsed.Passwd != "p@ss" || parsed.Addr != "db.example.test:3307" || parsed.DBName != "citylist" {
		t.Fatalf("MySQL DSN fields = (%q, %q, %q, %q)", parsed.User, parsed.Passwd, parsed.Addr, parsed.DBName)
	}
}

func TestMSSQLSchemaDDLUsesGuardedQualifiedNames(t *testing.T) {
	query := prefixDatabaseSQL("CREATE TABLE IF NOT EXISTS owners (id INTEGER PRIMARY KEY AUTOINCREMENT)")
	query = rewriteDialectSQL(query, "mssql")
	query = qualifyMSSQLTables(query)
	want := "IF OBJECT_ID(N'dbo.srv_owners', N'U') IS NULL CREATE TABLE dbo.srv_owners (id BIGINT IDENTITY(1,1) PRIMARY KEY)"
	if query != want {
		t.Fatalf("MSSQL schema statement = %q, want %q", query, want)
	}
}
