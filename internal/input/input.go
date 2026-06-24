package input

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	TypeInteger   ColumnType = "INTEGER"
	TypeReal      ColumnType = "REAL"
	TypeBoolean   ColumnType = "BOOLEAN"
	TypeTimestamp ColumnType = "TIMESTAMP"
	TypeText      ColumnType = "TEXT"
)

type ColumnType string

type Column struct {
	Name string
	Type ColumnType
}

type Table struct {
	Name    string
	Columns []Column
	Rows    [][]any
}

type ParseOptions struct {
	Name      string
	Delimiter byte
}

var identifierCleanup = regexp.MustCompile(`[^a-zA-Z0-9_]`)
var timestampLayouts = []string{
	"2006-01-02",
	"2006-01-02 15:04:05",
	"2006-01-02T15:04:05",
	"2006-01-02T15:04:05Z07:00",
	"2006-01-02 15:04:05.000",
}

func ParseReader(reader io.Reader, opts ParseOptions) (*Table, error) {
	if strings.TrimSpace(opts.Name) == "" {
		return nil, fmt.Errorf("table name is required")
	}

	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, fmt.Errorf("read input: %w", err)
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("input is empty")
	}

	delimiter := opts.Delimiter
	if delimiter == 0 {
		delimiter = DetectDelimiter(data)
	}

	records, err := readAll(data, delimiter)
	if err != nil {
		return nil, err
	}
	if len(records) == 0 {
		return nil, fmt.Errorf("input must include a header row")
	}

	headers := NormalizeHeaders(records[0])
	if len(headers) == 0 {
		return nil, fmt.Errorf("header row is empty")
	}

	columnValues := make([][]string, len(headers))
	for _, row := range records[1:] {
		for idx := range headers {
			val := ""
			if idx < len(row) {
				val = strings.TrimSpace(row[idx])
			}
			columnValues[idx] = append(columnValues[idx], val)
		}
	}

	columns := make([]Column, len(headers))
	for idx := range headers {
		columns[idx] = Column{
			Name: headers[idx],
			Type: inferColumnType(columnValues[idx]),
		}
	}

	rows := make([][]any, len(records)-1)
	for rowIdx, rawRow := range records[1:] {
		row := make([]any, len(columns))
		for colIdx, column := range columns {
			val := ""
			if colIdx < len(rawRow) {
				val = strings.TrimSpace(rawRow[colIdx])
			}
			row[colIdx] = coerceValue(val, column.Type)
		}
		rows[rowIdx] = row
	}

	return &Table{
		Name:    NormalizeIdentifier(opts.Name),
		Columns: columns,
		Rows:    rows,
	}, nil
}

func DetectDelimiter(data []byte) byte {
	delims := []byte{',', '\t', '|', ';'}
	bestDelimiter := delims[0]
	bestScore := -1

	for _, delimiter := range delims {
		score := scoreDelimiter(data, delimiter)
		if score > bestScore {
			bestScore = score
			bestDelimiter = delimiter
		}
	}

	return bestDelimiter
}

func scoreDelimiter(data []byte, delimiter byte) int {
	records, err := readAll(data, delimiter)
	if err != nil || len(records) == 0 {
		return -1
	}

	headerCount := len(records[0])
	if headerCount <= 1 {
		return -1
	}
	if len(records) == 1 {
		return headerCount * 1_000_000
	}

	consistentRows := 0
	inconsistentPenalty := 0
	for _, row := range records[1:] {
		if len(row) == headerCount {
			consistentRows++
		} else {
			diff := headerCount - len(row)
			if diff < 0 {
				diff = -diff
			}
			inconsistentPenalty += diff
		}
	}

	totalRows := len(records) - 1
	if totalRows <= 0 {
		return -1
	}

	return headerCount*1_000_000 + consistentRows*1_000 - inconsistentPenalty*100
}

func NormalizeHeaders(headers []string) []string {
	used := map[string]bool{}
	out := make([]string, len(headers))
	for i, h := range headers {
		base := NormalizeIdentifier(h)
		candidate := base
		if used[candidate] {
			for suffix := 2; ; suffix++ {
				candidate = fmt.Sprintf("%s_%d", base, suffix)
				if !used[candidate] {
					break
				}
			}
		}
		out[i] = candidate
		used[candidate] = true
	}
	return out
}

func NormalizeIdentifier(raw string) string {
	normalized := strings.TrimSpace(strings.ToLower(raw))
	normalized = identifierCleanup.ReplaceAllString(normalized, "_")
	normalized = strings.Trim(normalized, "_")
	for strings.Contains(normalized, "__") {
		normalized = strings.ReplaceAll(normalized, "__", "_")
	}
	if normalized == "" {
		normalized = "col"
	}
	if unicode.IsDigit(rune(normalized[0])) {
		normalized = "col_" + normalized
	}
	return normalized
}

func inferColumnType(values []string) ColumnType {
	hasInt := false
	hasReal := false
	hasBool := false
	hasTimestamp := false
	hasText := false
	for _, value := range values {
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			continue
		}
		if isBoolean(trimmed) {
			hasBool = true
			continue
		}
		if isInteger(trimmed) {
			hasInt = true
			continue
		}
		if isReal(trimmed) {
			hasReal = true
			continue
		}
		if isTimestamp(trimmed) {
			hasTimestamp = true
			continue
		}
		hasText = true
	}

	if hasText {
		return TypeText
	}
	if hasBool && (hasInt || hasReal || hasTimestamp) {
		return TypeText
	}
	if hasTimestamp {
		return TypeTimestamp
	}
	if hasReal {
		return TypeReal
	}
	if hasInt {
		return TypeInteger
	}
	if hasBool {
		return TypeBoolean
	}
	return TypeText
}

func isInteger(value string) bool {
	_, err := strconv.ParseInt(value, 10, 64)
	return err == nil
}

func isReal(value string) bool {
	if isInteger(value) {
		return false
	}
	_, err := strconv.ParseFloat(value, 64)
	return err == nil
}

func isBoolean(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "true", "false", "yes", "no", "on", "off":
		return true
	default:
		return false
	}
}

func isTimestamp(value string) bool {
	for _, layout := range timestampLayouts {
		if _, err := time.Parse(layout, value); err == nil {
			return true
		}
	}
	return false
}

func coerceValue(value string, dataType ColumnType) any {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return nil
	}

	switch dataType {
	case TypeInteger:
		parsed, _ := strconv.ParseInt(trimmed, 10, 64)
		return parsed
	case TypeReal:
		parsed, _ := strconv.ParseFloat(trimmed, 64)
		return parsed
	case TypeBoolean:
		parsed := strings.ToLower(trimmed)
		switch parsed {
		case "true", "yes", "on", "1":
			return int64(1)
		default:
			return int64(0)
		}
	case TypeTimestamp:
		return trimmed
	default:
		return trimmed
	}
}

func readAll(data []byte, delimiter byte) ([][]string, error) {
	buf := bytes.NewBuffer(data)
	reader := csv.NewReader(buf)
	reader.Comma = rune(delimiter)
	reader.TrimLeadingSpace = true
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = true

	records, err := reader.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("parse delimited file: %w", err)
	}
	return records, nil
}
