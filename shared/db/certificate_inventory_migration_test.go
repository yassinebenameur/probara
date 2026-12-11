package db_test

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// 000125 creates tables that reference monitors, so it holds a table lock on
// monitors until it commits; DML in the same file would deadlock with the
// ingest (see the file's closing comment). Backfills belong in a migration of
// their own.
func TestCertificateInventoryMigrationHasNoDML(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(file), "migrations", "000125_certificate_inventory.up.sql"))
	if err != nil {
		t.Fatal(err)
	}
	var code []string
	for _, line := range strings.Split(string(raw), "\n") {
		if i := strings.Index(line, "--"); i >= 0 {
			line = line[:i]
		}
		code = append(code, line)
	}
	sql := strings.ToUpper(strings.Join(code, " "))
	// Foreign-key actions are DDL.
	sql = regexp.MustCompile(`\bON\s+(DELETE|UPDATE)\b`).ReplaceAllString(sql, " ")
	for _, verb := range []string{"INSERT", "UPDATE", "DELETE", "MERGE", "COPY", "SELECT"} {
		if regexp.MustCompile(`\b` + verb + `\b`).MatchString(sql) {
			t.Errorf("000125 contains %s; keep it DDL only", verb)
		}
	}
	if !strings.Contains(sql, "CREATE TABLE MONITOR_CERTIFICATES") {
		t.Fatal("did not read the migration")
	}
}
