package output

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strings"

	"github.com/bbrandlegacy/csvql/internal/engine"
)

type Format string

const (
	FormatTable    Format = "table"
	FormatCSV      Format = "csv"
	FormatTSV      Format = "tsv"
	FormatJSON     Format = "json"
	FormatMarkdown Format = "markdown"
)

var supportedFormats = map[Format]struct{}{
	FormatTable:    {},
	FormatCSV:      {},
	FormatTSV:      {},
	FormatJSON:     {},
	FormatMarkdown: {},
}

func Render(result *engine.QueryResult, format string, w io.Writer) error {
	if result == nil {
		return fmt.Errorf("nil result")
	}

	norm := strings.ToLower(format)
	if _, ok := supportedFormats[Format(norm)]; !ok {
		return fmt.Errorf("unsupported output format: %q", format)
	}

	switch Format(norm) {
	case FormatTable:
		return renderTable(result, w)
	case FormatCSV:
		return renderCSV(result, ',', w)
	case FormatTSV:
		return renderCSV(result, '\t', w)
	case FormatJSON:
		return renderJSON(result, w)
	case FormatMarkdown:
		return renderMarkdown(result, w)
	default:
		return fmt.Errorf("unsupported format: %q", format)
	}
}

func renderTable(result *engine.QueryResult, w io.Writer) error {
	rows := valueGrid(result)
	width := make([]int, len(result.Columns))
	for _, row := range rows {
		for idx, col := range row {
			if len(col) > width[idx] {
				width[idx] = len(col)
			}
		}
	}
	if len(width) == 0 {
		return nil
	}

	line := "+"
	for _, wdt := range width {
		line += strings.Repeat("-", wdt+2) + "+"
	}
	sep := func() {
		fmt.Fprintln(w, line)
	}

	sep()
	for i, row := range rows {
		for idx, col := range row {
			fmt.Fprintf(w, "| %*s ", width[idx], col)
			if idx == len(row)-1 {
				fmt.Fprintln(w, "|")
			}
		}
		if i == 0 {
			sep()
		}
	}
	sep()
	return nil
}

func renderCSV(result *engine.QueryResult, delimiter rune, w io.Writer) error {
	csvWriter := csv.NewWriter(w)
	csvWriter.Comma = delimiter
	if err := csvWriter.Write(result.Columns); err != nil {
		return err
	}
	for _, row := range result.Rows {
		if err := csvWriter.Write(rowToStrings(row)); err != nil {
			return err
		}
	}
	csvWriter.Flush()
	return csvWriter.Error()
}

func renderJSON(result *engine.QueryResult, w io.Writer) error {
	records := make([]map[string]any, 0, len(result.Rows))
	for _, row := range result.Rows {
		record := make(map[string]any, len(result.Columns))
		for idx, col := range result.Columns {
			record[col] = nil
			if idx < len(row) {
				record[col] = row[idx]
			}
		}
		records = append(records, record)
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(records)
}

func renderMarkdown(result *engine.QueryResult, w io.Writer) error {
	if len(result.Columns) == 0 {
		return nil
	}

	fmt.Fprintln(w, "| "+strings.Join(escapeMarkdown(result.Columns), " | ")+" |")
	fmt.Fprintln(w, "|"+strings.Repeat(" --- |", len(result.Columns)))

	for _, row := range result.Rows {
		texts := rowToStrings(row)
		for idx := range texts {
			texts[idx] = strings.ReplaceAll(texts[idx], "|", "\\|")
		}
		fmt.Fprintln(w, "| "+strings.Join(texts, " | ")+" |")
	}
	return nil
}

func escapeMarkdown(values []string) []string {
	out := make([]string, len(values))
	for idx, val := range values {
		out[idx] = strings.ReplaceAll(val, "|", "\\|")
	}
	return out
}

func valueGrid(result *engine.QueryResult) [][]string {
	rows := make([][]string, 0, len(result.Rows)+1)
	rows = append(rows, rowToStringsFromText(result.Columns))
	for _, row := range result.Rows {
		rows = append(rows, rowToStrings(row))
	}
	return rows
}

func rowToStrings(row []any) []string {
	if len(row) == 0 {
		return nil
	}
	out := make([]string, len(row))
	for i, value := range row {
		out[i] = valueToString(value)
	}
	return out
}

func rowToStringsFromText(values []string) []string {
	out := make([]string, len(values))
	for idx, val := range values {
		out[idx] = val
	}
	return out
}

func valueToString(v any) string {
	if v == nil {
		return ""
	}
	switch value := v.(type) {
	case []byte:
		return string(value)
	case bool:
		if value {
			return "true"
		}
		return "false"
	case float64:
		if math.Trunc(value) == value {
			return fmt.Sprintf("%.0f", value)
		}
		return fmt.Sprintf("%g", value)
	default:
		return fmt.Sprintf("%v", value)
	}
}
