package engine

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"

	_ "modernc.org/sqlite"

	"github.com/bbrandlegacy/csvql/internal/input"
)

type Engine struct {
	db *sql.DB
}

type QueryResult struct {
	Columns []string
	Rows    [][]any
}

func NewInMemoryEngine() (*Engine, error) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec("PRAGMA journal_mode = OFF"); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Engine{db: db}, nil
}

func (e *Engine) Close() error {
	if e.db == nil {
		return nil
	}
	return e.db.Close()
}

func (e *Engine) RegisterTable(ctx context.Context, table *input.Table) error {
	if table == nil {
		return fmt.Errorf("table is nil")
	}
	if len(table.Columns) == 0 {
		return fmt.Errorf("table %q has no columns", table.Name)
	}

	columnClauses := make([]string, len(table.Columns))
	quotedColumns := make([]string, len(table.Columns))
	for i, c := range table.Columns {
		quotedColumns[i] = quoteIdent(c.Name)
		columnClauses[i] = fmt.Sprintf("%s %s", quotedColumns[i], mapColumnType(c.Type))
	}

	createStmt := fmt.Sprintf("CREATE TABLE %s (%s)", quoteIdent(table.Name), strings.Join(columnClauses, ", "))
	if _, err := e.db.ExecContext(ctx, createStmt); err != nil {
		return fmt.Errorf("create table %q: %w", table.Name, err)
	}

	insertColumns := strings.Join(quotedColumns, ", ")
	placeholders := strings.Repeat("?,", len(table.Columns))
	if len(placeholders) > 0 {
		placeholders = strings.TrimSuffix(placeholders, ",")
	}
	insertStmt := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", quoteIdent(table.Name), insertColumns, placeholders)
	stmt, err := e.db.PrepareContext(ctx, insertStmt)
	if err != nil {
		return fmt.Errorf("prepare insert for %q: %w", table.Name, err)
	}
	defer stmt.Close()

	for _, row := range table.Rows {
		values := make([]any, len(table.Columns))
		for i := range table.Columns {
			if i < len(row) {
				values[i] = row[i]
			} else {
				values[i] = nil
			}
		}
		if _, err := stmt.ExecContext(ctx, values...); err != nil {
			return fmt.Errorf("insert row into %q: %w", table.Name, err)
		}
	}
	return nil
}

func (e *Engine) Query(ctx context.Context, query string) (*QueryResult, error) {
	rows, err := e.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	columns, err := rows.Columns()
	if err != nil {
		return nil, err
	}

	result := &QueryResult{Columns: columns}
	for rows.Next() {
		values := make([]any, len(columns))
		scanArgs := make([]any, len(columns))
		for i := range values {
			scanArgs[i] = &values[i]
		}
		if err := rows.Scan(scanArgs...); err != nil {
			return nil, err
		}
		for i, val := range values {
			values[i] = normalizeValue(val)
		}
		result.Rows = append(result.Rows, values)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

func mapColumnType(columnType input.ColumnType) string {
	switch columnType {
	case input.TypeReal:
		return "REAL"
	case input.TypeBoolean:
		return "INTEGER"
	case input.TypeTimestamp:
		return "TEXT"
	case input.TypeInteger:
		return "INTEGER"
	default:
		return "TEXT"
	}
}

func normalizeValue(value any) any {
	if value == nil {
		return nil
	}
	switch v := value.(type) {
	case []byte:
		if parsed, err := strconv.ParseInt(string(v), 10, 64); err == nil {
			return parsed
		}
		if parsed, err := strconv.ParseFloat(string(v), 64); err == nil {
			return parsed
		}
		return string(v)
	default:
		return value
	}
}

func quoteIdent(identifier string) string {
	return fmt.Sprintf("%q", strings.ReplaceAll(identifier, "\"", "\\\""))
}
