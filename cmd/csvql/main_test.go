package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const testVersion = "0.1.1"

var cliBinary string

type testMCPResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *testMCPError   `json:"error"`
}

type testMCPError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type testMCPToolsResult struct {
	Tools []struct {
		Name string `json:"name"`
	} `json:"tools"`
}

type testMCPInitializeResult struct {
	ProtocolVersion string `json:"protocolVersion"`
}

type testMCPCallResult struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
}

type testMCPSchemaSummary struct {
	TableName  string  `json:"table_name"`
	SampleRows [][]any `json:"sample_rows"`
}

func parseMCPResponse(t *testing.T, raw string) testMCPResponse {
	t.Helper()
	var response testMCPResponse
	if err := json.Unmarshal([]byte(raw), &response); err != nil {
		t.Fatalf("decode MCP response: %v", err)
	}
	return response
}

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
	return runCLITestInDirWithEnv(t, "", args, input, nil)
}

func runCLITestInDir(t *testing.T, dir string, args []string, input string) (string, string, error) {
	return runCLITestInDirWithEnv(t, dir, args, input, nil)
}

func runCLITestWithEnv(t *testing.T, args []string, input string, env map[string]string) (string, string, error) {
	return runCLITestInDirWithEnv(t, "", args, input, env)
}

func runCLITestInDirWithEnv(t *testing.T, dir string, args []string, input string, env map[string]string) (string, string, error) {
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
	if len(env) > 0 {
		cmd.Env = mergeEnv(env)
	}
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

func mergeEnv(overrides map[string]string) []string {
	base := os.Environ()
	if len(overrides) == 0 {
		return base
	}
	out := make([]string, 0, len(base)+len(overrides))
	for _, raw := range base {
		sep := strings.IndexByte(raw, '=')
		if sep < 0 {
			out = append(out, raw)
			continue
		}
		key := raw[:sep]
		if val, ok := overrides[key]; ok {
			out = append(out, key+"="+val)
			delete(overrides, key)
			continue
		}
		out = append(out, raw)
	}
	for key, val := range overrides {
		out = append(out, key+"="+val)
	}
	return out
}

type synchronizedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (sb *synchronizedBuffer) Write(data []byte) (int, error) {
	sb.mu.Lock()
	defer sb.mu.Unlock()
	return sb.b.Write(data)
}

func (sb *synchronizedBuffer) String() string {
	sb.mu.Lock()
	defer sb.mu.Unlock()
	return sb.b.String()
}

func (sb *synchronizedBuffer) Len() int {
	sb.mu.Lock()
	defer sb.mu.Unlock()
	return sb.b.Len()
}

type testQueryHistoryEntry struct {
	Timestamp string   `json:"timestamp"`
	SQL       string   `json:"sql"`
	Format    string   `json:"format"`
	Tables    []string `json:"tables"`
}

func TestCLIAskMissingQuestion(t *testing.T) {
	tmp := t.TempDir()
	usersPath := writeTempCSV(t, tmp, "users.csv", `id,name
1,Alice
2,Bob
`)

	_, stderr, err := runCLITestInDirWithEnv(t, tmp, []string{"ask", "--file", usersPath}, "", nil)
	if err == nil {
		t.Fatal("expected failure when --question is missing")
	}
	if !strings.Contains(strings.ToLower(stderr), "ask requires --question") {
		t.Fatalf("expected missing-question error, got: %s", stderr)
	}
}

func TestCLIAskMissingFile(t *testing.T) {
	_, stderr, err := runCLITestInDirWithEnv(t, t.TempDir(), []string{"ask", "--question", "active users"}, "", nil)
	if err == nil {
		t.Fatal("expected failure when --file is missing")
	}
	if !strings.Contains(strings.ToLower(stderr), "ask requires --file") {
		t.Fatalf("expected missing-file error, got: %s", stderr)
	}
}

func TestCLIAskFlagsOnlyValidForAsk(t *testing.T) {
	tmp := t.TempDir()
	usersPath := writeTempCSV(t, tmp, "users.csv", `id,name
1,Alice
`)

	_, stderr, err := runCLITestInDir(t, tmp, []string{"--file", usersPath, "--question", "names", "SELECT name FROM users"}, "")
	if err == nil {
		t.Fatal("expected query mode to reject ask-only --question")
	}
	if !strings.Contains(stderr, "invalid ask flag") || !strings.Contains(stderr, "--question") {
		t.Fatalf("expected ask flag scope error, got: %q", stderr)
	}

	_, stderr, err = runCLITestInDir(t, tmp, []string{"--file", usersPath, "--dry-run", "SELECT name FROM users"}, "")
	if err == nil {
		t.Fatal("expected query mode to reject ask-only --dry-run")
	}
	if !strings.Contains(stderr, "invalid ask flag") || !strings.Contains(stderr, "--dry-run") {
		t.Fatalf("expected dry-run scope error, got: %q", stderr)
	}
}

func TestCLIAskRequiresAIConfig(t *testing.T) {
	tmp := t.TempDir()
	usersPath := writeTempCSV(t, tmp, "users.csv", `id,name
1,Alice
2,Bob
`)

	_, stderr, err := runCLITestInDirWithEnv(t, tmp, []string{"ask", "--file", usersPath, "--question", "active users"}, "", map[string]string{
		"CSVQL_AI_API_KEY":  "",
		"CSVQL_AI_ENDPOINT": "",
		"CSVQL_AI_MODEL":    "",
	})
	if err == nil {
		t.Fatal("expected failure when CSVQL_AI_API_KEY is missing")
	}
	if !strings.Contains(strings.ToLower(stderr), "csvql_ai_api_key is required for ask mode") {
		t.Fatalf("expected API config error, got: %s", stderr)
	}
}

func TestCLIAskDryRunUsesSchemaOnlyPromptAndNoPersistence(t *testing.T) {
	tmp := t.TempDir()
	usersPath := writeTempCSV(t, tmp, "users.csv", `id,name,score
1,Alice,10
2,Bob,5
`)

	const sqlOutput = "SELECT name FROM users WHERE score > 7 ORDER BY name"
	requestMu := sync.Mutex{}
	requestError := ""

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			requestMu.Lock()
			requestError = "request method was not POST"
			requestMu.Unlock()
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}

		raw, err := io.ReadAll(r.Body)
		if err != nil {
			requestMu.Lock()
			requestError = "failed to read AI request"
			requestMu.Unlock()
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		var req chatCompletionRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			requestMu.Lock()
			requestError = "invalid AI JSON request"
			requestMu.Unlock()
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if len(req.Messages) != 2 {
			requestMu.Lock()
			requestError = "expected two request messages"
			requestMu.Unlock()
		}
		prompt := req.Messages[1].Content
		if !strings.Contains(prompt, "row_count") || !strings.Contains(prompt, "columns") {
			requestMu.Lock()
			requestError = "prompt missing schema metadata"
			requestMu.Unlock()
		}
		if strings.Contains(string(raw), "Alice") || strings.Contains(string(raw), "Bob") || strings.Contains(string(raw), ".csvql") || strings.Contains(string(raw), ".csvql_history") {
			requestMu.Lock()
			requestError = "prompt leaked row values or local artifacts"
			requestMu.Unlock()
		}

		resp := chatCompletionResponse{
			Choices: []chatCompletionChoice{{
				Message: chatMessage{Role: "assistant", Content: sqlOutput},
			}},
		}
		payload, _ := json.Marshal(resp)
		_, _ = w.Write(payload)
	}))
	defer server.Close()

	output, _, err := runCLITestInDirWithEnv(t, tmp, []string{
		"ask",
		"--file", usersPath,
		"--question", "high scoring users",
		"--dry-run",
		"--format", "table",
	}, "", map[string]string{
		"CSVQL_AI_API_KEY":  "secret-key",
		"CSVQL_AI_ENDPOINT": server.URL + "/v1/chat/completions",
		"CSVQL_AI_MODEL":    "test-model",
	})
	if err != nil {
		t.Fatalf("dry-run ask failed: %v", err)
	}
	if strings.TrimSpace(output) != sqlOutput {
		t.Fatalf("expected generated SQL output %q, got %q", sqlOutput, output)
	}

	requestMu.Lock()
	requestFailure := requestError
	requestMu.Unlock()
	if requestFailure != "" {
		t.Fatalf("AI request validation failed: %s", requestFailure)
	}

	if _, err := os.Stat(filepath.Join(tmp, ".csvql")); err == nil {
		t.Fatalf("expected ask dry-run to avoid creating .csvql")
	} else if !os.IsNotExist(err) {
		t.Fatalf("unexpected .csvql stat error: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tmp, ".csvql_history")); err == nil {
		t.Fatalf("expected ask dry-run to avoid creating .csvql_history")
	} else if !os.IsNotExist(err) {
		t.Fatalf("unexpected .csvql_history stat error: %v", err)
	}

}

func TestCLIAskExecutesGeneratedSQL(t *testing.T) {
	tmp := t.TempDir()
	usersPath := writeTempCSV(t, tmp, "users.csv", `id,name,active
1,Alice,1
2,Bob,0
3,Carol,1
`)

	sqlOutput := "SELECT name FROM users WHERE active = 1 ORDER BY id"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := chatCompletionResponse{
			Choices: []chatCompletionChoice{{
				Message: chatMessage{Role: "assistant", Content: sqlOutput},
			}},
		}
		payload, _ := json.Marshal(resp)
		_, _ = w.Write(payload)
	}))
	defer server.Close()

	output, _, err := runCLITestInDirWithEnv(t, tmp, []string{
		"ask",
		"--file", usersPath,
		"--question", "active users",
		"--format", "json",
	}, "", map[string]string{
		"CSVQL_AI_API_KEY":  "secret-key",
		"CSVQL_AI_ENDPOINT": server.URL + "/v1/chat/completions",
		"CSVQL_AI_MODEL":    "test-model",
	})
	if err != nil {
		t.Fatalf("ask execution failed: %v", err)
	}

	rows, err := parseJSONRows(output)
	if err != nil {
		t.Fatalf("decode ask output: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(rows))
	}
	if rows[0]["name"] != "Alice" || rows[1]["name"] != "Carol" {
		t.Fatalf("unexpected rows: %#v", rows)
	}

	if _, err := os.Stat(filepath.Join(tmp, ".csvql")); err == nil {
		t.Fatalf("expected ask execution to avoid writing .csvql")
	} else if !os.IsNotExist(err) {
		t.Fatalf("unexpected .csvql stat error: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tmp, ".csvql_history")); err == nil {
		t.Fatalf("expected ask execution to avoid writing history")
	} else if !os.IsNotExist(err) {
		t.Fatalf("unexpected .csvql_history stat error: %v", err)
	}
}

func TestCLIAskRejectsUnsafeGeneratedSQL(t *testing.T) {
	tmp := t.TempDir()
	usersPath := writeTempCSV(t, tmp, "users.csv", `id,name
1,Alice
2,Bob
`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := chatCompletionResponse{
			Choices: []chatCompletionChoice{{
				Message: chatMessage{Role: "assistant", Content: "DROP TABLE users;"},
			}},
		}
		payload, _ := json.Marshal(resp)
		_, _ = w.Write(payload)
	}))
	defer server.Close()

	_, stderr, err := runCLITestInDirWithEnv(t, tmp, []string{
		"ask",
		"--file", usersPath,
		"--question", "do something bad",
	}, "", map[string]string{
		"CSVQL_AI_API_KEY":  "secret-key",
		"CSVQL_AI_ENDPOINT": server.URL + "/v1/chat/completions",
		"CSVQL_AI_MODEL":    "test-model",
	})
	if err == nil {
		t.Fatal("expected unsafe generated SQL to fail")
	}
	if !strings.Contains(strings.ToLower(stderr), "disallowed") && !strings.Contains(strings.ToLower(stderr), "only select") {
		t.Fatalf("expected unsafe SQL validation error, got: %s", stderr)
	}
}

func TestCLIMCPInitializeAndToolsList(t *testing.T) {
	tmp := t.TempDir()
	_ = writeTempCSV(t, tmp, "users.csv", `id,name
1,Alice
2,Bob
`)

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
	}, "\n")

	output, stderr, err := runCLITestInDir(t, tmp, []string{"mcp"}, input)
	if err != nil {
		t.Fatalf("mcp command failed: %v", err)
	}
	if stderr != "" {
		t.Fatalf("expected no stderr, got: %q", stderr)
	}

	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 responses, got %d", len(lines))
	}

	initResponse := parseMCPResponse(t, lines[0])
	if initResponse.Error != nil {
		t.Fatalf("initialize returned error: %#v", initResponse.Error)
	}
	var initialize testMCPInitializeResult
	if err := json.Unmarshal(initResponse.Result, &initialize); err != nil {
		t.Fatalf("decode initialize result: %v", err)
	}
	if initialize.ProtocolVersion == "" {
		t.Fatalf("missing protocol version: %#v", initialize)
	}

	toolsResponse := parseMCPResponse(t, lines[1])
	if toolsResponse.Error != nil {
		t.Fatalf("tools/list returned error: %#v", toolsResponse.Error)
	}
	var tools testMCPToolsResult
	if err := json.Unmarshal(toolsResponse.Result, &tools); err != nil {
		t.Fatalf("decode tools/list result: %v", err)
	}
	if len(tools.Tools) != 2 {
		t.Fatalf("expected 2 tools, got %d", len(tools.Tools))
	}
	if strings.Contains(output, `"enum":["table","json","csv"`) {
		t.Fatalf("schema tool advertised unsupported csv format: %s", output)
	}
}

func TestCLIMCPIgnoresInitializedNotification(t *testing.T) {
	tmp := t.TempDir()
	_ = writeTempCSV(t, tmp, "users.csv", `id,name
1,Alice
`)

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
	}, "\n")

	output, stderr, err := runCLITestInDir(t, tmp, []string{"mcp"}, input)
	if err != nil {
		t.Fatalf("mcp command failed: %v", err)
	}
	if stderr != "" {
		t.Fatalf("expected no stderr, got: %q", stderr)
	}
	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected notification to produce no response and 2 total responses, got %d: %q", len(lines), output)
	}
	if parseMCPResponse(t, lines[0]).Error != nil || parseMCPResponse(t, lines[1]).Error != nil {
		t.Fatalf("expected successful initialize/tools responses: %q", output)
	}
}

func TestCLIMCPToolSchemaNoSamplesByDefault(t *testing.T) {
	tmp := t.TempDir()
	usersPath := writeTempCSV(t, tmp, "users.csv", `id,name,score
1,Alice,34
2,Bob,28
3,Carol,42
`)

	input := fmt.Sprintf(`{"jsonrpc":"2.0","id":"schema","method":"tools/call","params":{"name":"csvql_schema","arguments":{"path":%q,"table":"users","format":"json"}}}`, usersPath)

	output, _, err := runCLITestInDir(t, tmp, []string{"mcp"}, input+"\n")
	if err != nil {
		t.Fatalf("mcp schema tool failed: %v", err)
	}

	line := strings.TrimSpace(output)
	response := parseMCPResponse(t, line)
	if response.Error != nil {
		t.Fatalf("schema tool returned error: %#v", response.Error)
	}
	var call testMCPCallResult
	if err := json.Unmarshal(response.Result, &call); err != nil {
		t.Fatalf("decode schema call result: %v", err)
	}
	if len(call.Content) == 0 {
		t.Fatal("expected schema tool content")
	}

	var summaries []testMCPSchemaSummary
	if err := json.Unmarshal([]byte(call.Content[0].Text), &summaries); err != nil {
		t.Fatalf("decode schema payload: %v", err)
	}
	if len(summaries) != 1 {
		t.Fatalf("expected 1 schema summary, got %d", len(summaries))
	}
	if len(summaries[0].SampleRows) != 0 {
		t.Fatalf("expected schema default sample rows 0, got %d", len(summaries[0].SampleRows))
	}
}

func TestCLIMCPToolQueryAndUnsafeValidation(t *testing.T) {
	tmp := t.TempDir()
	usersPath := writeTempCSV(t, tmp, "users.csv", `id,name
1,Alice
2,Bob
3,Carol
`)

	query := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"csvql_query","arguments":{"path":%q,"sql":"SELECT name FROM users ORDER BY name","format":"json"}}}`, usersPath)
	output, _, err := runCLITestInDir(t, tmp, []string{"mcp"}, query+"\n")
	if err != nil {
		t.Fatalf("mcp query tool failed: %v", err)
	}
	response := parseMCPResponse(t, strings.TrimSpace(output))
	if response.Error != nil {
		t.Fatalf("query tool returned error: %#v", response.Error)
	}
	var call testMCPCallResult
	if err := json.Unmarshal(response.Result, &call); err != nil {
		t.Fatalf("decode query call result: %v", err)
	}
	if len(call.Content) == 0 {
		t.Fatalf("expected query content")
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(call.Content[0].Text), &rows); err != nil {
		t.Fatalf("decode query result rows: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(rows))
	}

	unsafe := fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"csvql_query","arguments":{"path":%q,"sql":"DROP TABLE users;"}}}`, usersPath)
	unsafeOutput, _, err := runCLITestInDir(t, tmp, []string{"mcp"}, unsafe+"\n")
	if err != nil {
		t.Fatalf("mcp unsafe query tool call failed: %v", err)
	}
	unsafeResponse := parseMCPResponse(t, strings.TrimSpace(unsafeOutput))
	if unsafeResponse.Error == nil {
		t.Fatal("expected unsafe query error response")
	}
	if !strings.Contains(strings.ToLower(unsafeResponse.Error.Message), "disallowed") && !strings.Contains(strings.ToLower(unsafeResponse.Error.Message), "only select") {
		t.Fatalf("expected unsafe SQL error message, got: %q", unsafeResponse.Error.Message)
	}
}

func TestCLIMCPNoPersistence(t *testing.T) {
	tmp := t.TempDir()
	usersPath := writeTempCSV(t, tmp, "users.csv", `id,name
1,Alice
2,Bob
`)

	query := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"csvql_query","arguments":{"path":%q,"sql":"SELECT * FROM users ORDER BY id","format":"json"}}}`, usersPath)
	_, _, err := runCLITestInDir(t, tmp, []string{"mcp"}, query+"\n")
	if err != nil {
		t.Fatalf("mcp query tool failed: %v", err)
	}

	if _, err := os.Stat(filepath.Join(tmp, ".csvql")); err == nil {
		t.Fatalf("expected MCP to avoid creating %s", filepath.Join(".", ".csvql"))
	} else if !os.IsNotExist(err) {
		t.Fatalf("unexpected %s stat error: %v", filepath.Join(".", ".csvql"), err)
	}
	if _, err := os.Stat(filepath.Join(tmp, ".csvql_history")); err == nil {
		t.Fatalf("expected MCP to avoid creating %s", filepath.Join(".", ".csvql_history"))
	} else if !os.IsNotExist(err) {
		t.Fatalf("unexpected %s stat error: %v", filepath.Join(".", ".csvql_history"), err)
	}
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

func TestCLIHelpExitsSuccessfully(t *testing.T) {
	for _, args := range [][]string{{"help"}, {"--help"}, {"-h"}} {
		t.Run(strings.Join(args, "_"), func(t *testing.T) {
			output, stderr, err := runCLITest(t, args, "")
			if err != nil {
				t.Fatalf("help command failed: %v stderr=%q", err, stderr)
			}
			if stderr != "" {
				t.Fatalf("expected help on stdout only, got stderr=%q", stderr)
			}
			if !strings.Contains(output, "Usage:") || !strings.Contains(output, "csvql mcp") || !strings.Contains(output, "csvql tui") {
				t.Fatalf("help output missing expected usage: %q", output)
			}
		})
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
	info, err := os.Stat(historyFilePath)
	if err != nil {
		t.Fatalf("stat history file: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("expected private history permissions 0600, got %o", got)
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

func TestCLIHeaderOnlyFileSupportsSchemaAndCount(t *testing.T) {
	tmp := t.TempDir()
	path := writeTempCSV(t, tmp, "empty.tsv", "id	name	active\n")

	schemaOutput, _, err := runCLITest(t, []string{"schema", "--file", path, "--format", "json"}, "")
	if err != nil {
		t.Fatalf("schema header-only file failed: %v", err)
	}
	summaries, err := parseSchemaSummaries(schemaOutput)
	if err != nil {
		t.Fatalf("decode schema json: %v", err)
	}
	if len(summaries) != 1 || summaries[0].RowCount != 0 || summaries[0].Delimiter != "	" {
		t.Fatalf("unexpected schema summary: %#v", summaries)
	}
	if len(summaries[0].Columns) != 3 || summaries[0].Columns[0].Name != "id" {
		t.Fatalf("unexpected columns: %#v", summaries[0].Columns)
	}

	queryOutput, _, err := runCLITest(t, []string{"--file", path, "--format", "json", "SELECT count(*) AS n FROM empty"}, "")
	if err != nil {
		t.Fatalf("query header-only file failed: %v", err)
	}
	rows, err := parseJSONRows(queryOutput)
	if err != nil {
		t.Fatalf("decode query json: %v", err)
	}
	if len(rows) != 1 || rows[0]["n"] != 0.0 {
		t.Fatalf("expected count 0, got %#v", rows)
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

func TestCLIWatchOnce(t *testing.T) {
	users := `id,name
1,Alice
2,Bob
3,Carol
`
	orders := `user_id,total
1,10
2,25
3,30
`
	tmp := t.TempDir()
	usersPath := writeTempCSV(t, tmp, "users.csv", users)
	ordersPath := writeTempCSV(t, tmp, "orders.csv", orders)

	output, _, err := runCLITest(t, []string{
		"watch",
		"--once",
		"--format", "json",
		"--file", usersPath,
		"--table", "u",
		"--file", "orders=" + ordersPath,
		"--interval", "500ms",
		"SELECT u.name, orders.total FROM u JOIN orders ON u.id = orders.user_id ORDER BY u.name",
	}, "")
	if err != nil {
		t.Fatalf("watch once failed: %v", err)
	}

	rows, err := parseJSONRows(output)
	if err != nil {
		t.Fatalf("decode json output: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(rows))
	}
	if rows[0]["name"] != "Alice" || rows[0]["total"] != 10.0 {
		t.Fatalf("unexpected first row: %#v", rows[0])
	}
}

func TestCLIWatchRequiresFileSource(t *testing.T) {
	_, stderr, err := runCLITest(t, []string{"watch", "--once", "SELECT count(*) AS count FROM stdin"}, "")
	if err == nil {
		t.Fatal("expected failure when watch has no --file")
	}
	if !strings.Contains(strings.ToLower(stderr), "watch mode requires --file") {
		t.Fatalf("expected watch file source error, got: %s", stderr)
	}
}

func TestCLIWatchIntervalValidation(t *testing.T) {
	tmp := t.TempDir()
	filePath := writeTempCSV(t, tmp, "users.csv", `id,name
1,Alice
`)

	_, stderr, err := runCLITest(t, []string{
		"watch",
		"--once",
		"--interval", "0s",
		"--file", filePath,
		"SELECT * FROM users",
	}, "")
	if err == nil {
		t.Fatal("expected failure for non-positive interval")
	}
	if !strings.Contains(strings.ToLower(stderr), "interval must be > 0") {
		t.Fatalf("expected interval validation error, got: %s", stderr)
	}

	_, stderr, err = runCLITest(t, []string{
		"watch",
		"--once",
		"--interval", "bogus",
		"--file", filePath,
		"SELECT * FROM users",
	}, "")
	if err == nil {
		t.Fatal("expected failure for invalid interval duration")
	}
	if !strings.Contains(strings.ToLower(stderr), "invalid --interval value") {
		t.Fatalf("expected parse error, got: %s", stderr)
	}
}

func TestCLIWatchRerunsOnChange(t *testing.T) {
	tmp := t.TempDir()
	filePath := writeTempCSV(t, tmp, "users.csv", `id,name
1,Alice
2,Bob
`)
	query := "SELECT count(*) AS count FROM users"

	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, cliBinary, "watch", "--file", filePath, "--interval", "80ms", "--format", "json", query)
	cmd.Dir = tmp

	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("create stdout pipe: %v", err)
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		t.Fatalf("create stderr pipe: %v", err)
	}

	var stdoutBuf, stderrBuf synchronizedBuffer
	go func() {
		_, _ = io.Copy(&stdoutBuf, stdoutPipe)
	}()
	go func() {
		_, _ = io.Copy(&stderrBuf, stderrPipe)
	}()

	if err := cmd.Start(); err != nil {
		t.Fatalf("start watch command: %v", err)
	}

	waitForOutput := func(contains string, timeout time.Duration) bool {
		deadline := time.Now().Add(timeout)
		for time.Now().Before(deadline) {
			if strings.Contains(stdoutBuf.String(), contains) {
				return true
			}
			time.Sleep(20 * time.Millisecond)
		}
		return false
	}

	if !waitForOutput(`"count": 2`, 300*time.Millisecond) {
		cancel()
		_ = cmd.Wait()
		t.Fatalf("expected initial watch run output, got: %s", stdoutBuf.String())
	}

	writeTempCSV(t, tmp, "users.csv", `id,name
1,Alice
2,Bob
3,Carol
`)

	if !waitForOutput("---- watch update ----", 500*time.Millisecond) {
		cancel()
		_ = cmd.Wait()
		t.Fatalf("expected watch update separator, got: %s", stdoutBuf.String())
	}
	if !waitForOutput(`"count": 3`, 500*time.Millisecond) {
		cancel()
		_ = cmd.Wait()
		t.Fatalf("expected updated watch run output, got: %s", stdoutBuf.String())
	}

	cancel()
	_ = cmd.Wait()

	output := stdoutBuf.String()
	if !strings.Contains(output, `"count": 2`) {
		t.Fatalf("missing initial result, got: %s", output)
	}
	if !strings.Contains(output, watchSeparator) {
		t.Fatalf("missing watch separator, got: %s", output)
	}
	if !strings.Contains(output, `"count": 3`) {
		t.Fatalf("missing updated result, got: %s", output)
	}

	if stderrBuf.Len() != 0 {
		t.Fatalf("unexpected stderr: %s", stderrBuf.String())
	}
}

func TestCLIWatchNoPersistenceFiles(t *testing.T) {
	tmp := t.TempDir()
	filePath := writeTempCSV(t, tmp, "users.csv", `id,name
1,Alice
2,Bob
`)

	_, _, err := runCLITestInDir(t, tmp, []string{"watch", "--once", "--file", filePath, "SELECT count(*) AS count FROM users"}, "")
	if err != nil {
		t.Fatalf("watch once failed: %v", err)
	}

	if _, err := os.Stat(filepath.Join(tmp, ".csvql")); err == nil {
		t.Fatalf("expected watch mode to avoid creating .csvql")
	} else if !os.IsNotExist(err) {
		t.Fatalf("unexpected .csvql stat error: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tmp, ".csvql_history")); err == nil {
		t.Fatalf("expected watch mode to avoid creating .csvql_history")
	} else if !os.IsNotExist(err) {
		t.Fatalf("unexpected .csvql_history stat error: %v", err)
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

func TestCLITuiStartupAndHelp(t *testing.T) {
	tempDir := t.TempDir()
	writeTempCSV(t, tempDir, "users.csv", `id,name
1,Alice
`)

	output, stderr, err := runCLITestInDir(t, tempDir, []string{"tui", "--dir", tempDir}, "help\nquit\n")
	if err != nil {
		t.Fatalf("tui startup failed: %v", err)
	}
	if stderr != "" {
		t.Fatalf("expected no stderr, got: %q", stderr)
	}
	if !strings.Contains(output, "Available commands:") {
		t.Fatalf("expected help text on startup, got: %q", output)
	}
	if !strings.Contains(output, "csvql tui") {
		t.Fatalf("expected startup banner, got: %q", output)
	}
	if !strings.Contains(output, "help") || !strings.Contains(output, "quit") {
		t.Fatalf("expected help lines, got: %q", output)
	}
}

func TestCLITuiFilesSortedAndRunFromIndex(t *testing.T) {
	tempDir := t.TempDir()
	writeTempCSV(t, tempDir, "z.csv", `id,name
1,Zane
2,Yuki
`)
	writeTempCSV(t, tempDir, "a.csv", `id,name
1,Amy
2,Ann
`)
	writeTempCSV(t, tempDir, "m.psv", `id|name
1|May
`)
	writeTempCSV(t, tempDir, "b.tsv", "id	name\n1	Bea\n")
	writeTempCSV(t, tempDir, "notes.md", `ignore`)

	output, _, err := runCLITestInDir(t, tempDir, []string{"tui", "--dir", tempDir}, "files\nuse 1\nsql SELECT name FROM a ORDER BY name\nrun\nquit\n")
	if err != nil {
		t.Fatalf("tui file selection run failed: %v", err)
	}

	first := strings.Index(output, "1) a.csv (table: a)")
	second := strings.Index(output, "2) b.tsv (table: b)")
	third := strings.Index(output, "3) m.psv (table: m)")
	fourth := strings.Index(output, "4) z.csv (table: z)")
	if first == -1 || second == -1 || third == -1 || fourth == -1 {
		t.Fatalf("expected sorted file list with normalized table names, got: %q", output)
	}
	if !(first < second && second < third && third < fourth) {
		t.Fatalf("expected files listed in sorted order, got indexes: %d,%d,%d,%d", first, second, third, fourth)
	}

	if !strings.Contains(output, "Amy") || !strings.Contains(output, "Ann") {
		t.Fatalf("unexpected run output, got: %q", output)
	}
}

func TestCLITuiUsePathAndSchema(t *testing.T) {
	tempDir := t.TempDir()
	path := writeTempCSV(t, tempDir, "sales.txt", `id,name,amount
1,North,10
2,South,20
`)

	output, _, err := runCLITestInDir(t, tempDir, []string{"tui", "--dir", tempDir}, "use "+path+"\nschema\nquit\n")
	if err != nil {
		t.Fatalf("tui schema command failed: %v", err)
	}
	if !strings.Contains(output, "table: sales") {
		t.Fatalf("expected schema table name, got: %q", output)
	}
	if !strings.Contains(output, "row_count: 2") {
		t.Fatalf("expected row count in schema output, got: %q", output)
	}
}

func TestCLITuiRelativePathPrefersBrowseDir(t *testing.T) {
	workingDir := t.TempDir()
	browseDir := filepath.Join(workingDir, "browse")
	if err := os.Mkdir(browseDir, 0o755); err != nil {
		t.Fatalf("create browse dir: %v", err)
	}
	writeTempCSV(t, workingDir, "users.csv", `id,name
1,CWD
`)
	writeTempCSV(t, browseDir, "users.csv", `id,name
1,BROWSE
`)

	output, _, err := runCLITestInDir(t, workingDir, []string{"tui", "--dir", browseDir}, "use users.csv\nsql SELECT name FROM users\nrun\nquit\n")
	if err != nil {
		t.Fatalf("tui relative path selection failed: %v", err)
	}
	if !strings.Contains(output, "BROWSE") || strings.Contains(output, "CWD") {
		t.Fatalf("expected relative path to prefer browse dir, got: %q", output)
	}
}

func TestCLITuiFormatAndErrorRecovery(t *testing.T) {
	tempDir := t.TempDir()
	writeTempCSV(t, tempDir, "users.csv", `id,name
1,Alice
2,Bob
`)

	output, stderr, err := runCLITestInDir(t, tempDir, []string{"tui", "--dir", tempDir}, "files\nuse 1\nsql SELECT bad FROM users\nrun\nsql SELECT name FROM users ORDER BY name\nformat json\nrun\nquit\n")
	if err != nil {
		t.Fatalf("tui error recovery test failed: %v", err)
	}
	if !strings.Contains(stderr, "query execution failed") {
		t.Fatalf("expected query error message in stderr, got: out=%q stderr=%q", output, stderr)
	}
	if !strings.Contains(output, "\"name\": \"Alice\"") {
		t.Fatalf("expected successful recovery run output, got: %q", output)
	}
}

func TestCLITuiAllScriptedFormats(t *testing.T) {
	tempDir := t.TempDir()
	writeTempCSV(t, tempDir, "users.csv", `id,name
1,Alice
`)

	cases := []struct {
		format string
		want   string
	}{
		{format: "csv", want: "name\nAlice\n"},
		{format: "tsv", want: "name\nAlice\n"},
		{format: "markdown", want: "| name |"},
	}
	for _, tc := range cases {
		t.Run(tc.format, func(t *testing.T) {
			output, _, err := runCLITestInDir(t, tempDir, []string{"tui", "--dir", tempDir}, "use 1\nsql SELECT name FROM users\nformat "+tc.format+"\nrun\nquit\n")
			if err != nil {
				t.Fatalf("tui %s format failed: %v", tc.format, err)
			}
			if !strings.Contains(output, tc.want) {
				t.Fatalf("expected %s output to contain %q, got: %q", tc.format, tc.want, output)
			}
		})
	}
}

func TestCLITuiRejectsNonTUIFlags(t *testing.T) {
	tempDir := t.TempDir()
	writeTempCSV(t, tempDir, "users.csv", `id,name
1,Alice
`)

	_, stderr, err := runCLITestInDir(t, tempDir, []string{"tui", "--dir", tempDir, "--format", "json"}, "quit\n")
	if err == nil {
		t.Fatal("expected tui to reject non-tui flags")
	}
	if !strings.Contains(stderr, "invalid tui flag") || !strings.Contains(stderr, "--format") {
		t.Fatalf("expected invalid tui flag error, got: %q", stderr)
	}

	_, stderr, err = runCLITestInDir(t, tempDir, []string{"tui", "--version"}, "quit\n")
	if err == nil {
		t.Fatal("expected tui to reject --version")
	}
	if !strings.Contains(stderr, "invalid tui flag") || !strings.Contains(stderr, "--version") {
		t.Fatalf("expected invalid tui --version error, got: %q", stderr)
	}
}

func TestCLIDirFlagOnlyValidForTUI(t *testing.T) {
	tempDir := t.TempDir()
	path := writeTempCSV(t, tempDir, "users.csv", `id,name
1,Alice
`)

	_, stderr, err := runCLITestInDir(t, tempDir, []string{"--dir", tempDir, "--file", path, "SELECT name FROM users"}, "")
	if err == nil {
		t.Fatal("expected non-tui command to reject --dir")
	}
	if !strings.Contains(stderr, "--dir is only supported") {
		t.Fatalf("expected --dir scope error, got: %q", stderr)
	}

	_, stderr, err = runCLITestInDir(t, tempDir, []string{"--dir", tempDir, "--version"}, "")
	if err == nil {
		t.Fatal("expected --version with --dir to reject --dir")
	}
	if !strings.Contains(stderr, "--dir is only supported") {
		t.Fatalf("expected --dir version scope error, got: %q", stderr)
	}
}

func TestCLITuiNoPersistenceFiles(t *testing.T) {
	tempDir := t.TempDir()
	writeTempCSV(t, tempDir, "users.csv", `id,name
1,Alice
2,Bob
`)

	_, _, err := runCLITestInDir(t, tempDir, []string{"tui", "--dir", tempDir}, "use 1\nsql SELECT name FROM users\nrun\nquit\n")
	if err != nil {
		t.Fatalf("tui no-persistence run failed: %v", err)
	}

	if _, err := os.Stat(filepath.Join(tempDir, ".csvql")); err == nil {
		t.Fatalf("expected interactive tui to avoid creating .csvql")
	} else if !os.IsNotExist(err) {
		t.Fatalf("unexpected .csvql stat error: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tempDir, ".csvql_history")); err == nil {
		t.Fatalf("expected interactive tui to avoid creating .csvql_history")
	} else if !os.IsNotExist(err) {
		t.Fatalf("unexpected .csvql_history stat error: %v", err)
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
