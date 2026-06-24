package input

import (
	"strings"
	"testing"
)

func TestDetectDelimiter(t *testing.T) {
	assertDelimiter := func(t *testing.T, data string, want byte) {
		t.Helper()
		got := DetectDelimiter([]byte(data))
		if got != want {
			t.Fatalf("expected delimiter %q, got %q", want, got)
		}
	}

	assertDelimiter(t, "name,age\nalice,30\n", ',')
	assertDelimiter(t, "name	age\n1	2\n", '	')
	assertDelimiter(t, "name|age\nalice|30\n", '|')
	assertDelimiter(t, "name;age\nalice;30\n", ';')
	assertDelimiter(t, "name	age\n", '	')
	assertDelimiter(t, "name|age\n", '|')

	t.Run("semicolon with quoted commas", func(t *testing.T) {
		data := `name;comment;age
"Alice Smith";"a,b,c";31
"Bob, Jr";"x,y,z";42
`
		got := DetectDelimiter([]byte(data))
		if got != ';' {
			t.Fatalf("expected semicolon delimiter, got %q", got)
		}
	})
}

func TestNormalizeHeaders(t *testing.T) {
	got := NormalizeHeaders([]string{"User ID", "user-id", "user id", "", "1id"})
	expected := []string{"user_id", "user_id_2", "user_id_3", "col", "col_1id"}

	if len(got) != len(expected) {
		t.Fatalf("expected %d headers, got %d", len(expected), len(got))
	}
	for i := range expected {
		if got[i] != expected[i] {
			t.Fatalf("header[%d] expected %q got %q", i, expected[i], got[i])
		}
	}
}

func TestNormalizeHeadersAvoidsGeneratedSuffixCollision(t *testing.T) {
	got := NormalizeHeaders([]string{"a", "a_2", "a"})
	expected := []string{"a", "a_2", "a_3"}
	if len(got) != len(expected) {
		t.Fatalf("expected %d headers, got %d", len(expected), len(got))
	}
	for i := range expected {
		if got[i] != expected[i] {
			t.Fatalf("header[%d] expected %q got %q", i, expected[i], got[i])
		}
	}
}

func TestTypeInferenceAndValueCoercion(t *testing.T) {
	csvData := `id,score,active,created,name
1,3.14,true,2024-01-01,alice
2,2.72,false,2024-01-02,bob
`
	table, err := ParseReader(strings.NewReader(csvData), ParseOptions{Name: "sample"})
	if err != nil {
		t.Fatalf("parse failed: %v", err)
	}

	if table.Columns[0].Type != TypeInteger || table.Columns[1].Type != TypeReal || table.Columns[2].Type != TypeBoolean || table.Columns[3].Type != TypeTimestamp || table.Columns[4].Type != TypeText {
		t.Fatalf("unexpected inferred types: %+v", table.Columns)
	}

	if table.Rows[0][0] != int64(1) || table.Rows[0][1] != 3.14 || table.Rows[0][2] != int64(1) {
		t.Fatalf("unexpected first row values: %+v", table.Rows[0])
	}
	if table.Rows[1][3] != "2024-01-02" {
		t.Fatalf("unexpected timestamp value: %#v", table.Rows[1][3])
	}
}

func TestParseReaderAllowsHeaderOnlyInput(t *testing.T) {
	table, err := ParseReader(strings.NewReader("id,name,active\n"), ParseOptions{Name: "empty"})
	if err != nil {
		t.Fatalf("parse header-only input: %v", err)
	}
	if table.Name != "empty" {
		t.Fatalf("unexpected table name: %q", table.Name)
	}
	if len(table.Columns) != 3 {
		t.Fatalf("expected 3 columns, got %d", len(table.Columns))
	}
	for _, column := range table.Columns {
		if column.Type != TypeText {
			t.Fatalf("expected header-only columns to default to TEXT, got %+v", table.Columns)
		}
	}
	if len(table.Rows) != 0 {
		t.Fatalf("expected zero rows, got %d", len(table.Rows))
	}
}
