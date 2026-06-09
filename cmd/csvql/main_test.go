package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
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
	t.Helper()
	cmd := exec.Command(cliBinary, args...)
	if input != "" {
		cmd.Stdin = strings.NewReader(input)
	}
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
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
