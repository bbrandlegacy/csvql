package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testVersion = "0.1.0"

var cliBinary string

func TestMain(m *testing.M) {
	buildDir, err := os.MkdirTemp("", "csvql-integration")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(buildDir)

	cliBinary = filepath.Join(buildDir, "csvql")
	cmd := exec.Command("go", "build", "-o", cliBinary, ".")
	if output, err := cmd.CombinedOutput(); err != nil {
		panic(string(output))
	}

	os.Exit(m.Run())
}

func runCLITest(t *testing.T, args []string, input string) (string, string, error) {
	return runCLITestInDir(t, "", args, input)
}

func runCLITestInDir(t *testing.T, dir string, args []string, input string) (string, string, error) {
	t.Helper()
	cmd := exec.Command(cliBinary, args...)
	if dir == "" {
		dir = t.TempDir()
	}
	if dir != "" {
		cmd.Dir = dir
	}
	if input != "" {
		cmd.Stdin = strings.NewReader(input)
	}
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

type testQueryHistoryEntry struct {
	Timestamp string   `json:"timestamp"`
	SQL       string   `json:"sql"`
	Format    string   `json:"format"`
	Tables    []string `json:"tables"`
}

func TestCLIFileQuery(t *testing.T) {
	fixture := `id,name,age
1,Alice,34
2,Bob,28
3,Carol,42
`
	tempDir := t.TempDir()
	filePath := filepath.Join(tempDir, "data.csv")
	err := os.WriteFile(filePath, []byte(fixture), 0o644)
	if err != nil {
		t.Fatalf("create temp file: %v", err)
	}

	output, _, err := runCLITest(t, []string{"--file", filePath, "--format", "json", "SELECT name FROM data WHERE age > 30 ORDER BY name"}, "")
	if err != nil {
		t.Fatalf("csvql command failed: %v", err)
	}

	var rows []map[string]any
	if err := json.Unmarshal([]byte(output), &rows); err != nil {
		t.Fatalf("decode json output: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(rows))
	}
	if rows[0]["name"] != "Alice" || rows[1]["name"] != "Carol" {
		t.Fatalf("unexpected rows: %#v", rows)
	}
}

func TestCLIQueryBeforeFlags(t *testing.T) {
	fixture := `id,name,age
1,Alice,34
2,Bob,28
3,Carol,42
`
	tempDir := t.TempDir()
	filePath := filepath.Join(tempDir, "data.csv")
	err := os.WriteFile(filePath, []byte(fixture), 0o644)
	if err != nil {
		t.Fatalf("create temp file: %v", err)
	}

	output, _, err := runCLITest(t, []string{"SELECT name FROM data WHERE age > 30 ORDER BY name", "--file", filePath, "--format", "json"}, "")
	if err != nil {
		t.Fatalf("csvql command failed: %v", err)
	}

	var rows []map[string]any
	if err := json.Unmarshal([]byte(output), &rows); err != nil {
		t.Fatalf("decode json output: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(rows))
	}
	if rows[0]["name"] != "Alice" || rows[1]["name"] != "Carol" {
		t.Fatalf("unexpected rows: %#v", rows)
	}
}

func TestCLIStdinInput(t *testing.T) {
	inputData := "name\nAlice\nBob\nCarol\n"
	output, _, err := runCLITest(t, []string{"--format", "json", "SELECT count(*) AS count FROM stdin"}, inputData)
	if err != nil {
		t.Fatalf("csvql command failed: %v", err)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(output), &rows); err != nil {
		t.Fatalf("decode json output: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(rows))
	}
	count, ok := rows[0]["count"].(float64)
	if !ok || count != 3 {
		t.Fatalf("expected count 3, got %#v", rows[0]["count"])
	}
}

func TestCLINoInputError(t *testing.T) {
	_, stderr, err := runCLITest(t, []string{"SELECT 1"}, "")
	if err == nil {
		t.Fatal("expected failure when no input source is provided")
	}
	if !strings.Contains(strings.ToLower(stderr), "no input source") {
		t.Fatalf("expected input source error, got: %s", stderr)
	}
}

func TestCLIVersion(t *testing.T) {
	output, _, err := runCLITest(t, []string{"version"}, "")
	if err != nil {
		t.Fatalf("version command failed: %v", err)
	}
	if strings.TrimSpace(output) != "csvql "+testVersion {
		t.Fatalf("unexpected version output: %q", output)
	}
}

func TestCLIFlagVersion(t *testing.T) {
	output, _, err := runCLITest(t, []string{"--version"}, "")
	if err != nil {
		t.Fatalf("--version command failed: %v", err)
	}
	if strings.TrimSpace(output) != "csvql "+testVersion {
		t.Fatalf("unexpected --version output: %q", output)
	}
}

func TestCLIStoredQueryLifecycle(t *testing.T) {
	tempDir := t.TempDir()
	usersPath := writeTempCSV(t, tempDir, "users.csv", `id,name,age
1,Alice,34
2,Bob,28
3,Carol,42
`)

	output, stderr, err := runCLITestInDir(t, tempDir, []string{"list"}, "")
	if err != nil {
		t.Fatalf("list command should succeed with no file: %v", err)
	}
	if strings.TrimSpace(output) != "no saved queries" {
		t.Fatalf("unexpected list output when empty: output=%q stderr=%q", output, stderr)
	}

	_, _, err = runCLITestInDir(t, tempDir, []string{
		"save",
		"users-by-age",
		"SELECT name FROM users WHERE age > 30 ORDER BY name",
	}, "")
	if err != nil {
		t.Fatalf("save command failed: %v", err)
	}
	_, _, err = runCLITestInDir(t, tempDir, []string{
		"save",
		"all-users",
		"SELECT name FROM users ORDER BY name",
	}, "")
	if err != nil {
		t.Fatalf("save command failed: %v", err)
	}

	output, _, err = runCLITestInDir(t, tempDir, []string{"list"}, "")
	if err != nil {
		t.Fatalf("list command failed: %v", err)
	}
	names := strings.Split(strings.TrimSpace(output), "\n")
	if len(names) != 2 || names[0] != "all-users" || names[1] != "users-by-age" {
		t.Fatalf("expected deterministic sorted list, got %q", names)
	}

	output, _, err = runCLITestInDir(t, tempDir, []string{"show", "users-by-age"}, "")
	if err != nil {
		t.Fatalf("show command failed: %v", err)
	}
	expectedSavedSQL := "SELECT name FROM users WHERE age > 30 ORDER BY name"
	if strings.TrimSpace(output) != expectedSavedSQL {
		t.Fatalf("unexpected show output: %q", output)
	}

	output, _, err = runCLITestInDir(t, tempDir, []string{
		"run",
		"users-by-age",
		"--file", usersPath,
		"--format", "json",
	}, "")
	if err != nil {
		t.Fatalf("run command failed: %v", err)
	}
	rows, err := parseJSONRows(output)
	if err != nil {
		t.Fatalf("decode json output: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(rows))
	}
	if rows[0]["name"] != "Alice" || rows[1]["name"] != "Carol" {
		t.Fatalf("unexpected rows: %#v", rows)
	}

	_, stderr, err = runCLITestInDir(t, tempDir, []string{"show", "missing"}, "")
	if err == nil {
		t.Fatal("expected failure for missing saved query")
	}
	if !strings.Contains(strings.ToLower(stderr), "does not exist") {
		t.Fatalf("expected missing query error, got: %s", stderr)
	}
}

func TestCLIInvalidSavedQueryFile(t *testing.T) {
	tempDir := t.TempDir()
	invalidPath := filepath.Join(tempDir, ".csvql")
	if err := os.WriteFile(invalidPath, []byte(`{ this is not json`), 0o644); err != nil {
		t.Fatalf("create invalid .csvql file: %v", err)
	}

	_, stderr, err := runCLITestInDir(t, tempDir, []string{"list"}, "")
	if err == nil {
		t.Fatal("expected invalid .csvql to fail")
	}
	if !strings.Contains(strings.ToLower(stderr), "invalid .csvql") {
		t.Fatalf("expected invalid .csvql error, got: %s", stderr)
	}
}

func TestCLIHistoryFile(t *testing.T) {
	tempDir := t.TempDir()
	usersPath := writeTempCSV(t, tempDir, "users.csv", `id,name
1,Alice
2,Bob
3,Carol
`)
	query := "SELECT count(*) AS count FROM users"

	_, _, err := runCLITestInDir(t, tempDir, []string{
		"--file", usersPath,
		"--format", "json",
		query,
	}, "")
	if err != nil {
		t.Fatalf("query should succeed: %v", err)
	}

	historyFilePath := filepath.Join(tempDir, ".csvql_history")
	before, err := os.ReadFile(historyFilePath)
	if err != nil {
		t.Fatalf("read history file: %v", err)
	}

	if _, _, err := runCLITestInDir(t, tempDir, []string{
		"--no-history",
		"--file", usersPath,
		"--format", "json",
		"SELECT name FROM users WHERE name = 'Alice'",
	}, ""); err != nil {
		t.Fatalf("query with --no-history should succeed: %v", err)
	}

	afterNoHistory, err := os.ReadFile(historyFilePath)
	if err != nil {
		t.Fatalf("read history file: %v", err)
	}
	if len(before) != len(afterNoHistory) {
		t.Fatalf("expected no-history query to not append history")
	}

	_, _, err = runCLITestInDir(t, tempDir, []string{
		"save",
		"all-users",
		query,
	}, "")
	if err != nil {
		t.Fatalf("save command failed: %v", err)
	}
	_, _, err = runCLITestInDir(t, tempDir, []string{
		"run",
		"all-users",
		"--file", usersPath,
		"--format", "json",
	}, "")
	if err != nil {
		t.Fatalf("saved query run should not write history: %v", err)
	}

	afterRun, err := os.ReadFile(historyFilePath)
	if err != nil {
		t.Fatalf("read history file: %v", err)
	}
	if len(before) != len(afterRun) {
		t.Fatalf("expected saved query run to not append history")
	}

	lines := strings.Split(strings.TrimSpace(string(afterRun)), "\n")
	if len(lines) != 1 {
		t.Fatalf("expected 1 history entry, got %d", len(lines))
	}

	var entry testQueryHistoryEntry
	if err := json.Unmarshal([]byte(lines[0]), &entry); err != nil {
		t.Fatalf("decode history entry: %v", err)
	}
	if entry.SQL != query {
		t.Fatalf("unexpected history SQL: %q", entry.SQL)
	}
	if entry.Format != "json" {
		t.Fatalf("unexpected history format: %q", entry.Format)
	}
	if len(entry.Tables) != 1 || entry.Tables[0] != "users" {
		t.Fatalf("unexpected history tables: %#v", entry.Tables)
	}
	if _, err := time.Parse(time.RFC3339, entry.Timestamp); err != nil {
		t.Fatalf("expected RFC3339 timestamp, got %q", entry.Timestamp)
	}
}

func TestCLIRunsWithoutWritingHistoryInRepoRoot(t *testing.T) {
	tempDir := t.TempDir()
	usersPath := writeTempCSV(t, tempDir, "users.csv", `id,name
1,Alice
2,Bob
3,Carol
`)
	repoRoot, err := os.Getwd()
	if err != nil {
		t.Fatalf("get working directory: %v", err)
	}
	repoHistory := filepath.Join(repoRoot, ".csvql_history")
	_ = os.Remove(repoHistory)

	_, _, err = runCLITest(t, []string{
		"--file", usersPath,
		"--format", "json",
		"SELECT count(*) AS count FROM users",
	}, "")
	if err != nil {
		t.Fatalf("query should succeed: %v", err)
	}

	if _, err := os.Stat(repoHistory); err == nil {
		t.Fatalf("expected no repo-root %s", filepath.Base(repoHistory))
	} else if !os.IsNotExist(err) {
		t.Fatalf("check repo-root history file: %v", err)
	}
}

func TestCLISchemaCommandSingleFile(t *testing.T) {
	fixture := `id,name,score
1,Alice,34
2,Bob,28
3,Carol,42
`
	tempDir := t.TempDir()
	filePath := writeTempCSV(t, tempDir, "users.csv", fixture)

	output, _, err := runCLITest(t, []string{"schema", "--file", filePath}, "")
	if err != nil {
		t.Fatalf("schema command failed: %v", err)
	}

	if !strings.Contains(output, "table: users") {
		t.Fatalf("missing table name in output: %q", output)
	}
	if !strings.Contains(output, "row_count: 3") {
		t.Fatalf("missing row_count in output: %q", output)
	}
	if !strings.Contains(output, "delimiter: ,") {
		t.Fatalf("missing delimiter in output: %q", output)
	}
	if !strings.Contains(output, "columns:") {
		t.Fatalf("missing columns in output: %q", output)
	}
	if !strings.Contains(output, `  - id: INTEGER`) {
		t.Fatalf("missing inferred column type in output: %q", output)
	}
	if !strings.Contains(output, `  - [1,"Alice",34]`) {
		t.Fatalf("missing sample row in output: %q", output)
	}
	if !strings.Contains(output, "sample_rows:") {
		t.Fatalf("missing sample rows section in output: %q", output)
	}
}

func TestCLIMultiFileJoinImplicitTables(t *testing.T) {
	users := `id,name
1,Alice
2,Bob
`
	orders := `user_id,total
1,10
2,25
`
	tmp := t.TempDir()
	usersPath := writeTempCSV(t, tmp, "users.csv", users)
	ordersPath := writeTempCSV(t, tmp, "orders.csv", orders)

	output, _, err := runCLITest(t, []string{"--file", usersPath, "--file", ordersPath, "--format", "json", "SELECT users.name, orders.total FROM users JOIN orders ON users.id = orders.user_id ORDER BY users.name"}, "")
	if err != nil {
		t.Fatalf("csvql command failed: %v", err)
	}

	rows, err := parseJSONRows(output)
	if err != nil {
		t.Fatalf("decode json output: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(rows))
	}
	if rows[0]["name"] != "Alice" || rows[0]["total"] != 10.0 || rows[1]["name"] != "Bob" || rows[1]["total"] != 25.0 {
		t.Fatalf("unexpected rows: %#v", rows)
	}
}

func TestCLIMultiFileJoinExplicitTables(t *testing.T) {
	users := `id,name
1,Alice
2,Bob
`
	orders := `user_id,total
1,10
2,25
`
	tmp := t.TempDir()
	usersPath := writeTempCSV(t, tmp, "users.csv", users)
	ordersPath := writeTempCSV(t, tmp, "orders.csv", orders)

	output, _, err := runCLITest(t, []string{"--file", usersPath, "--table", "u", "--file", ordersPath, "--table", "o", "--format", "json", "SELECT u.name, o.total FROM u JOIN o ON u.id = o.user_id ORDER BY u.name"}, "")
	if err != nil {
		t.Fatalf("csvql command failed: %v", err)
	}

	rows, err := parseJSONRows(output)
	if err != nil {
		t.Fatalf("decode json output: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(rows))
	}
	if rows[0]["name"] != "Alice" || rows[0]["total"] != 10.0 || rows[1]["name"] != "Bob" || rows[1]["total"] != 25.0 {
		t.Fatalf("unexpected rows: %#v", rows)
	}
}

func TestCLIMultiFileJoinWithInlineTableNames(t *testing.T) {
	users := `id,name
1,Alice
2,Bob
`
	orders := `user_id,total
1,10
2,25
`
	tmp := t.TempDir()
	usersPath := writeTempCSV(t, tmp, "users.csv", users)
	ordersPath := writeTempCSV(t, tmp, "orders.csv", orders)

	output, _, err := runCLITest(t, []string{"--file", "users=" + usersPath, "--table", "orders", "--file", ordersPath, "--format", "json", "SELECT users.name, orders.total FROM users JOIN orders ON users.id = orders.user_id ORDER BY users.name"}, "")
	if err != nil {
		t.Fatalf("csvql command failed: %v", err)
	}

	rows, err := parseJSONRows(output)
	if err != nil {
		t.Fatalf("decode json output: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(rows))
	}
	if rows[0]["name"] != "Alice" || rows[0]["total"] != 10.0 || rows[1]["name"] != "Bob" || rows[1]["total"] != 25.0 {
		t.Fatalf("unexpected rows: %#v", rows)
	}
}

func TestCLISourcePathWithEqualsInFilename(t *testing.T) {
	fixture := `id,name
1,Alice
2,Bob
`
	tmp := t.TempDir()
	filePath := writeTempCSV(t, tmp, "users=staging.csv", fixture)

	output, _, err := runCLITest(t, []string{
		"--file", filePath,
		"--table", "users",
		"--format", "json",
		"SELECT name FROM users WHERE id > 1 ORDER BY name",
	}, "")
	if err != nil {
		t.Fatalf("csvql command failed: %v", err)
	}

	rows, err := parseJSONRows(output)
	if err != nil {
		t.Fatalf("decode json output: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(rows))
	}
	if rows[0]["name"] != "Bob" {
		t.Fatalf("unexpected rows: %#v", rows)
	}
}

func TestCLIMultiFileDuplicateTableName(t *testing.T) {
	data := `id,name
1,Alice
`
	tmp1 := t.TempDir()
	tmp2 := t.TempDir()
	fileOne := writeTempCSV(t, tmp1, "users.csv", data)
	fileTwo := writeTempCSV(t, tmp2, "users.csv", data)

	_, stderr, err := runCLITest(t, []string{"--file", fileOne, "--file", fileTwo, "--format", "json", "SELECT * FROM users"}, "")
	if err == nil {
		t.Fatal("expected failure for duplicate table names")
	}
	if !strings.Contains(strings.ToLower(stderr), "duplicate table name") {
		t.Fatalf("expected duplicate table error, got: %s", stderr)
	}
}

func TestParseFileSpecWithEqualsInExistingPath(t *testing.T) {
	tempDir := t.TempDir()
	path := writeTempCSV(t, tempDir, "users=staging.csv", `id,name
1,Alice
`)

	parsedPath, table, inline, err := parseFileSpec(path)
	if err != nil {
		t.Fatalf("parseFileSpec failed: %v", err)
	}
	if inline {
		t.Fatalf("expected path-style parsing for existing file with '=' in name")
	}
	if table != "" {
		t.Fatalf("expected empty inline table name, got %q", table)
	}
	if parsedPath != path {
		t.Fatalf("expected path %q, got %q", path, parsedPath)
	}
}

func TestParseFileSpecWithExistingPathEndingInEquals(t *testing.T) {
	tempDir := t.TempDir()
	path := writeTempCSV(t, tempDir, "users=", `id,name
1,Alice
`)

	parsedPath, table, inline, err := parseFileSpec(path)
	if err != nil {
		t.Fatalf("parseFileSpec failed: %v", err)
	}
	if inline {
		t.Fatalf("expected path-style parsing for existing file ending with '='")
	}
	if table != "" {
		t.Fatalf("expected empty inline table name, got %q", table)
	}
	if parsedPath != path {
		t.Fatalf("expected path %q, got %q", path, parsedPath)
	}
}

func TestParseFileSpecWithSimpleInlineTableAndPath(t *testing.T) {
	tempDir := t.TempDir()
	path := writeTempCSV(t, tempDir, "users.csv", `id,name
1,Alice
`)

	parsedPath, table, inline, err := parseFileSpec("users=" + path)
	if err != nil {
		t.Fatalf("parseFileSpec failed: %v", err)
	}
	if !inline {
		t.Fatalf("expected inline parsing")
	}
	if table != "users" {
		t.Fatalf("expected inline table users, got %q", table)
	}
	if parsedPath != path {
		t.Fatalf("expected path %q, got %q", path, parsedPath)
	}
}

func TestParseFileSpecRejectsNonExistentInlineTableNameWithoutPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "users=")
	_, _, _, err := parseFileSpec(path)
	if err == nil {
		t.Fatalf("expected failure for non-existent inline value with trailing '='")
	}
	if !strings.Contains(err.Error(), "missing path after '='") {
		t.Fatalf("expected missing path error, got: %v", err)
	}
}

func TestCLIMultiFilePlusStdinJoin(t *testing.T) {
	users := `id,name
1,Alice
2,Bob
`
	tmp := t.TempDir()
	usersPath := writeTempCSV(t, tmp, "users.csv", users)
	stdinInput := `id,region
1,NA
2,EU
`

	output, _, err := runCLITest(t, []string{
		"--file", usersPath,
		"--table", "u",
		"--table", "stream",
		"--format", "json",
		"SELECT u.name, stream.region FROM u JOIN stream ON u.id = stream.id ORDER BY u.id",
	}, stdinInput)
	if err != nil {
		t.Fatalf("csvql command failed: %v", err)
	}

	rows, err := parseJSONRows(output)
	if err != nil {
		t.Fatalf("decode json output: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(rows))
	}
	if rows[0]["name"] != "Alice" || rows[0]["region"] != "NA" || rows[1]["name"] != "Bob" || rows[1]["region"] != "EU" {
		t.Fatalf("unexpected rows: %#v", rows)
	}
}

type testSchemaSummary struct {
	TableName string `json:"table_name"`
	RowCount  int    `json:"row_count"`
	Delimiter string `json:"delimiter"`
	Columns   []struct {
		Name string `json:"name"`
		Type string `json:"type"`
	} `json:"columns"`
	SampleRows [][]any `json:"sample_rows"`
}

type rawSchemaSummary struct {
	TableName  string          `json:"table_name"`
	SampleRows json.RawMessage `json:"sample_rows"`
}

func TestCLISchemaCommandJSONAndMultiFileNaming(t *testing.T) {
	users := `id,name
1,Alice
2,Bob
`
	orders := `user_id,total
1,10
2,25
`
	tmp := t.TempDir()
	usersPath := writeTempCSV(t, tmp, "users.csv", users)
	ordersPath := writeTempCSV(t, tmp, "orders.csv", orders)

	output, _, err := runCLITest(t, []string{"schema", "--format", "json", "--file", usersPath, "--table", "u", "--file", "orders=" + ordersPath}, "")
	if err != nil {
		t.Fatalf("schema command failed: %v", err)
	}

	summaries, err := parseSchemaSummaries(output)
	if err != nil {
		t.Fatalf("decode schema json: %v", err)
	}
	if len(summaries) != 2 {
		t.Fatalf("expected 2 schemas, got %d", len(summaries))
	}
	if summaries[0].TableName != "u" || summaries[1].TableName != "orders" {
		t.Fatalf("unexpected table names: %#v", summaries)
	}
	if summaries[0].RowCount != 2 || summaries[1].RowCount != 2 {
		t.Fatalf("unexpected row counts: %#v", summaries)
	}
	if len(summaries[0].SampleRows) != 2 || len(summaries[1].SampleRows) != 2 {
		t.Fatalf("expected default sample size 2 for both tables, got %#v", summaries)
	}
	if summaries[0].Columns[0].Type != "INTEGER" || summaries[0].Columns[1].Type != "TEXT" {
		t.Fatalf("unexpected users columns: %#v", summaries[0].Columns)
	}
}

func TestCLISchemaCommandStdinDefaultName(t *testing.T) {
	output, _, err := runCLITest(t, []string{"schema", "--format", "json"}, "name\nAlice\nBob\n")
	if err != nil {
		t.Fatalf("schema command failed: %v", err)
	}

	summaries, err := parseSchemaSummaries(output)
	if err != nil {
		t.Fatalf("decode schema json: %v", err)
	}
	if len(summaries) != 1 {
		t.Fatalf("expected 1 schema, got %d", len(summaries))
	}
	if summaries[0].TableName != "stdin" {
		t.Fatalf("expected stdin table name, got %q", summaries[0].TableName)
	}
	if summaries[0].RowCount != 2 {
		t.Fatalf("unexpected row count: %d", summaries[0].RowCount)
	}
}

func TestCLISchemaCommandSampleAndSuppressRows(t *testing.T) {
	rows := []string{
		"1",
		"2",
		"3",
		"4",
		"5",
		"6",
	}
	var fixture strings.Builder
	fixture.WriteString("id\n")
	for _, row := range rows {
		fixture.WriteString(row)
		fixture.WriteString("\n")
	}

	tmp := t.TempDir()
	path := writeTempCSV(t, tmp, "numbers.csv", fixture.String())

	outputDefault, _, err := runCLITest(t, []string{"schema", "--format", "json", "--file", path}, "")
	if err != nil {
		t.Fatalf("schema command failed: %v", err)
	}
	defaultSummaries, err := parseSchemaSummaries(outputDefault)
	if err != nil {
		t.Fatalf("decode schema json: %v", err)
	}
	if defaultSummaries[0].RowCount != 6 {
		t.Fatalf("expected row_count 6, got %d", defaultSummaries[0].RowCount)
	}
	if len(defaultSummaries[0].SampleRows) != 5 {
		t.Fatalf("expected default sample 5, got %d", len(defaultSummaries[0].SampleRows))
	}

	outputThree, _, err := runCLITest(t, []string{"schema", "--format", "json", "--sample", "3", "--file", path}, "")
	if err != nil {
		t.Fatalf("schema command failed: %v", err)
	}
	samplesThree, err := parseSchemaSummaries(outputThree)
	if err != nil {
		t.Fatalf("decode schema json: %v", err)
	}
	if len(samplesThree[0].SampleRows) != 3 {
		t.Fatalf("expected sample 3, got %d", len(samplesThree[0].SampleRows))
	}

	outputSuppressed, _, err := runCLITest(t, []string{"schema", "--format", "json", "--sample", "0", "--file", path}, "")
	if err != nil {
		t.Fatalf("schema command failed: %v", err)
	}
	samplesSuppressed, err := parseSchemaSummaries(outputSuppressed)
	if err != nil {
		t.Fatalf("decode schema json: %v", err)
	}
	if len(samplesSuppressed[0].SampleRows) != 0 {
		t.Fatalf("expected no sample rows, got %d", len(samplesSuppressed[0].SampleRows))
	}
	samplesSuppressedRaw, err := parseSchemaSummariesRaw(outputSuppressed)
	if err != nil {
		t.Fatalf("decode schema json as raw: %v", err)
	}
	if got := strings.TrimSpace(string(samplesSuppressedRaw[0].SampleRows)); got != "[]" {
		t.Fatalf("expected sample_rows to be [], got %q", got)
	}
}

func TestCLISchemaCommandNegativeSampleError(t *testing.T) {
	fixture := `id,name
1,Alice
`
	tmp := t.TempDir()
	path := writeTempCSV(t, tmp, "users.csv", fixture)

	_, stderr, err := runCLITest(t, []string{"schema", "--sample", "-1", "--file", path}, "")
	if err == nil {
		t.Fatal("expected failure for negative sample value")
	}
	if !strings.Contains(strings.ToLower(stderr), "sample must be >= 0") {
		t.Fatalf("expected sample validation error, got: %s", stderr)
	}
}

func writeTempCSV(t *testing.T, dir, name, contents string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatalf("create temp file: %v", err)
	}
	return path
}

func parseJSONRows(output string) ([]map[string]any, error) {
	var rows []map[string]any
	if err := json.Unmarshal([]byte(output), &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

func parseSchemaSummaries(output string) ([]testSchemaSummary, error) {
	var summaries []testSchemaSummary
	if err := json.Unmarshal([]byte(output), &summaries); err != nil {
		return nil, err
	}
	return summaries, nil
}

func parseSchemaSummariesRaw(output string) ([]rawSchemaSummary, error) {
	var summaries []rawSchemaSummary
	if err := json.Unmarshal([]byte(output), &summaries); err != nil {
		return nil, err
	}
	return summaries, nil
}
