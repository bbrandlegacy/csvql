package engine

import (
	"context"
	"testing"

	"github.com/bbrandlegacy/csvql/internal/input"
)

func TestEngineWhereOrderBy(t *testing.T) {
	table := &input.Table{
		Name: "orders",
		Columns: []input.Column{
			{Name: "id", Type: input.TypeInteger},
			{Name: "name", Type: input.TypeText},
			{Name: "amount", Type: input.TypeReal},
		},
		Rows: [][]any{
			{int64(1), "alice", 12.5},
			{int64(2), "bob", 9.0},
			{int64(3), "carl", 20.2},
		},
	}

	eng, err := NewInMemoryEngine()
	if err != nil {
		t.Fatalf("engine init failed: %v", err)
	}
	defer eng.Close()

	if err := eng.RegisterTable(context.Background(), table); err != nil {
		t.Fatalf("register table failed: %v", err)
	}

	result, err := eng.Query(context.Background(), "SELECT name FROM orders WHERE amount >= 10 ORDER BY amount DESC")
	if err != nil {
		t.Fatalf("query failed: %v", err)
	}
	if len(result.Rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(result.Rows))
	}
	if result.Rows[0][0] != "carl" || result.Rows[1][0] != "alice" {
		t.Fatalf("unexpected row order: %#v", result.Rows)
	}
}

func TestEngineAggregates(t *testing.T) {
	table := &input.Table{
		Name: "metrics",
		Columns: []input.Column{
			{Name: "value", Type: input.TypeReal},
		},
		Rows: [][]any{{10.0}, {20.0}, {30.0}},
	}

	eng, err := NewInMemoryEngine()
	if err != nil {
		t.Fatalf("engine init failed: %v", err)
	}
	defer eng.Close()

	if err := eng.RegisterTable(context.Background(), table); err != nil {
		t.Fatalf("register table failed: %v", err)
	}

	result, err := eng.Query(context.Background(), "SELECT COUNT(*) AS count, SUM(value) AS total FROM metrics")
	if err != nil {
		t.Fatalf("query failed: %v", err)
	}
	if len(result.Rows) != 1 {
		t.Fatalf("expected single row, got %d", len(result.Rows))
	}
	row := result.Rows[0]
	if row[0] != int64(3) {
		t.Fatalf("expected count 3, got %#v", row[0])
	}
	if row[1] != 60.0 {
		t.Fatalf("expected total 60, got %#v", row[1])
	}
}
