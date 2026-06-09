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
