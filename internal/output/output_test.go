package output

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/bbrandlegacy/csvql/internal/engine"
)

func fixtureResult() *engine.QueryResult {
	return &engine.QueryResult{
		Columns: []string{"name", "score"},
		Rows: [][]any{
			{"alice", 12.5},
			{"bob", 9.0},
		},
	}
}

func TestRenderCSVAndTSV(t *testing.T) {
	result := fixtureResult()
	out := &strings.Builder{}
	if err := Render(result, "csv", out); err != nil {
		t.Fatalf("render csv failed: %v", err)
	}
	csvOut := out.String()
	if !strings.Contains(csvOut, "name,score") {
		t.Fatalf("unexpected csv output: %q", csvOut)
	}

	out.Reset()
	if err := Render(result, "tsv", out); err != nil {
		t.Fatalf("render tsv failed: %v", err)
	}
	if !strings.Contains(out.String(), "name\tscore") {
		t.Fatalf("unexpected tsv output: %q", out.String())
	}
}

func TestRenderJSON(t *testing.T) {
	result := fixtureResult()
	out := &strings.Builder{}
	if err := Render(result, "json", out); err != nil {
		t.Fatalf("render json failed: %v", err)
	}

	var decoded []map[string]any
	if err := json.Unmarshal([]byte(out.String()), &decoded); err != nil {
		t.Fatalf("invalid json output: %v", err)
	}
	if len(decoded) != 2 || decoded[0]["name"] != "alice" || decoded[1]["name"] != "bob" {
		t.Fatalf("unexpected json rows: %#v", decoded)
	}
}

func TestRenderTableAndMarkdown(t *testing.T) {
	result := fixtureResult()

	out := &strings.Builder{}
	if err := Render(result, "table", out); err != nil {
		t.Fatalf("render table failed: %v", err)
	}
	table := out.String()
	if !strings.Contains(table, "| name") && !strings.Contains(table, "+") {
		t.Fatalf("unexpected table output: %q", table)
	}

	out.Reset()
	if err := Render(result, "markdown", out); err != nil {
		t.Fatalf("render markdown failed: %v", err)
	}
	markdown := out.String()
	if !strings.Contains(markdown, "| name | score |") {
		t.Fatalf("unexpected markdown output: %q", markdown)
	}
}
