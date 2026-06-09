package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/bbrandlegacy/csvql/internal/engine"
	"github.com/bbrandlegacy/csvql/internal/input"
	"github.com/bbrandlegacy/csvql/internal/output"
)

const version = "0.1.0"

func main() {
	if err := execute(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func execute(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	ctx := context.Background()
	flagSet := flag.NewFlagSet("csvql", flag.ContinueOnError)
	flagSet.SetOutput(stderr)

	var filePaths repeatedValue
	var tableNames repeatedValue
	flagSet.Var(&filePaths, "file", "Input CSV/TSV file path, optionally as table=path.csv")
	flagSet.Var(&tableNames, "table", "Explicit SQL table name (paired with each --file in order)")
	format := flagSet.String("format", "table", "Output format: table|csv|json|tsv|markdown")
	sampleLimit := flagSet.Int("sample", 5, "Number of sample rows for schema output; 0 suppresses samples")
	showVersion := flagSet.Bool("version", false, "Print version and exit")

	parseArgs := args
	query := ""
	if len(parseArgs) > 0 && !strings.HasPrefix(parseArgs[0], "-") {
		query = parseArgs[0]
		parseArgs = parseArgs[1:]
	}

	if err := flagSet.Parse(parseArgs); err != nil {
		return err
	}

	if *showVersion {
		fmt.Fprintf(stdout, "csvql %s\n", version)
		return nil
	}

	args = flagSet.Args()
	if strings.EqualFold(strings.TrimSpace(query), "version") && len(args) == 0 {
		fmt.Fprintf(stdout, "csvql %s\n", version)
		return nil
	}

	if len(args) == 1 && query == "" && strings.EqualFold(strings.TrimSpace(args[0]), "version") {
		fmt.Fprintf(stdout, "csvql %s\n", version)
		return nil
	}

	if query == "" {
		if len(args) == 0 {
			return fmt.Errorf("missing SQL query\n\n%s", usage())
		}
		if len(args) > 1 {
			return fmt.Errorf("too many positional arguments\n\n%s", usage())
		}
		query = args[0]
	} else if len(args) > 0 {
		return fmt.Errorf("too many positional arguments\n\n%s", usage())
	}

	isSchemaCommand := strings.EqualFold(strings.TrimSpace(query), "schema")

	if query == "" {
		return fmt.Errorf("missing SQL query\n\n%s", usage())
	}

	if isSchemaCommand {
		if *sampleLimit < 0 {
			return fmt.Errorf("sample must be >= 0")
		}
	}

	fileSpecs, remainingTables, err := resolveFileTableNames(filePaths, tableNames)
	if err != nil {
		return err
	}

	sources := make([]registeredSource, 0, len(fileSpecs))
	for _, spec := range fileSpecs {
		data, err := os.ReadFile(spec.Path)
		if err != nil {
			return fmt.Errorf("cannot read --file %q: %w", spec.Path, err)
		}
		if len(data) == 0 {
			return fmt.Errorf("--file %q is empty", spec.Path)
		}
		sources = append(sources, registeredSource{
			Name:  spec.Table,
			Data:  data,
			Label: spec.Path,
		})
	}

	stdinData, hasStdin, err := readStdin(stdin)
	if err != nil {
		return fmt.Errorf("failed to read stdin: %w", err)
	}

	if !hasStdin && len(sources) == 0 {
		if isTTY(stdin) {
			return fmt.Errorf("no input source: provide --file or pipe delimited data to stdin\n\n%s", usage())
		}
		return fmt.Errorf("no input found on stdin")
	}

	if hasStdin {
		stdinTable := "stdin"
		if len(remainingTables) > 0 {
			stdinTable = input.NormalizeIdentifier(strings.TrimSpace(remainingTables[0]))
			if stdinTable == "" {
				stdinTable = "stdin"
			}
			remainingTables = remainingTables[1:]
		}
		sources = append(sources, registeredSource{
			Name:  stdinTable,
			Data:  stdinData,
			Label: "stdin",
		})
	}

	if len(remainingTables) > 0 {
		return fmt.Errorf("too many --table values: %d", len(remainingTables))
	}

	if err := validateUniqueTableNames(sources); err != nil {
		return err
	}

	parsedTables := make([]*input.Table, 0, len(sources))
	for _, source := range sources {
		table, err := input.ParseReader(bytes.NewReader(source.Data), input.ParseOptions{
			Name:      source.Name,
			Delimiter: 0,
		})
		if err != nil {
			return fmt.Errorf("failed to parse %s: %w", source.Label, err)
		}
		parsedTables = append(parsedTables, table)
	}

	if isSchemaCommand {
		summaries, err := buildSchemaSummaries(sources, parsedTables, *sampleLimit)
		if err != nil {
			return err
		}
		if err := renderSchemaOutput(summaries, strings.ToLower(*format), stdout); err != nil {
			return err
		}
		return nil
	}

	eng, err := engine.NewInMemoryEngine()
	if err != nil {
		return fmt.Errorf("failed to initialize engine: %w", err)
	}
	defer eng.Close()

	for _, table := range parsedTables {
		if err := eng.RegisterTable(ctx, table); err != nil {
			return fmt.Errorf("failed to register table %q: %w", table.Name, err)
		}
	}

	result, err := eng.Query(ctx, query)
	if err != nil {
		return fmt.Errorf("query execution failed: %w", err)
	}

	if err := output.Render(result, strings.ToLower(*format), stdout); err != nil {
		return fmt.Errorf("failed to render output: %w", err)
	}

	return nil
}

type repeatedValue []string

func (r *repeatedValue) String() string {
	return strings.Join(*r, ",")
}

func (r *repeatedValue) Set(value string) error {
	*r = append(*r, value)
	return nil
}

type resolvedFile struct {
	Path  string
	Table string
}

type registeredSource struct {
	Name  string
	Data  []byte
	Label string
}

func resolveFileTableNames(fileValues, tableValues repeatedValue) ([]resolvedFile, []string, error) {
	tableQueue := make([]string, len(tableValues))
	copy(tableQueue, tableValues)

	files := make([]resolvedFile, 0, len(fileValues))
	for _, raw := range fileValues {
		path, table, inline, err := parseFileSpec(raw)
		if err != nil {
			return nil, nil, err
		}

		if table == "" {
			if len(tableQueue) > 0 {
				table = tableQueue[0]
				tableQueue = tableQueue[1:]
			} else {
				table = defaultTableName(path)
			}
		} else if inline {
			// keep explicit inline table name
		}

		table = input.NormalizeIdentifier(strings.TrimSpace(table))
		if table == "" {
			table = "data"
		}

		files = append(files, resolvedFile{
			Path:  path,
			Table: table,
		})
	}

	return files, tableQueue, nil
}

func parseFileSpec(raw string) (path string, table string, inline bool, err error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", false, fmt.Errorf("invalid --file value")
	}

	if _, err := os.Stat(raw); err == nil || !os.IsNotExist(err) {
		return raw, "", false, nil
	}

	idx := strings.Index(raw, "=")
	if idx <= 0 {
		return raw, "", false, nil
	}
	if idx == len(raw)-1 {
		return "", "", false, fmt.Errorf("invalid --file %q: missing path after '='", raw)
	}

	table = strings.TrimSpace(raw[:idx])
	path = strings.TrimSpace(raw[idx+1:])
	if table == "" || path == "" {
		return "", "", false, fmt.Errorf("invalid --file value %q", raw)
	}

	if isSimpleIdentifier(table) {
		return path, table, true, nil
	}

	return raw, "", false, nil
}

func isSimpleIdentifier(value string) bool {
	if value == "" {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		if i == 0 {
			if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && c != '_' {
				return false
			}
			continue
		}
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '_' {
			return false
		}
	}
	return true
}

func readStdin(stdin io.Reader) ([]byte, bool, error) {
	if isTTY(stdin) {
		return nil, false, nil
	}

	data, err := io.ReadAll(stdin)
	if err != nil {
		return nil, false, err
	}
	if len(data) == 0 {
		return nil, false, nil
	}
	return data, true, nil
}

func defaultTableName(path string) string {
	base := filepath.Base(path)
	name := strings.TrimSuffix(base, filepath.Ext(base))
	name = input.NormalizeIdentifier(name)
	if name == "" {
		return "data"
	}
	return name
}

func validateUniqueTableNames(sources []registeredSource) error {
	seen := map[string]bool{}
	for _, source := range sources {
		name := strings.ToLower(strings.TrimSpace(source.Name))
		if seen[name] {
			return fmt.Errorf("duplicate table name %q", source.Name)
		}
		seen[name] = true
	}
	return nil
}

func isTTY(in io.Reader) bool {
	f, ok := in.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}

	return info.Mode()&os.ModeCharDevice != 0
}

type schemaColumn struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

type schemaSummary struct {
	TableName  string         `json:"table_name"`
	RowCount   int            `json:"row_count"`
	Delimiter  string         `json:"delimiter"`
	Columns    []schemaColumn `json:"columns"`
	SampleRows [][]any        `json:"sample_rows"`
}

func buildSchemaSummaries(sources []registeredSource, tables []*input.Table, sampleLimit int) ([]schemaSummary, error) {
	if sampleLimit < 0 {
		return nil, fmt.Errorf("sample must be >= 0")
	}

	summaries := make([]schemaSummary, 0, len(tables))
	for i, table := range tables {
		delimiter := ","
		if i < len(sources) {
			delimiter = string(input.DetectDelimiter(sources[i].Data))
		}

		summary := schemaSummary{
			TableName:  table.Name,
			RowCount:   len(table.Rows),
			Delimiter:  delimiter,
			SampleRows: make([][]any, 0),
		}
		summary.Columns = make([]schemaColumn, len(table.Columns))
		for idx, column := range table.Columns {
			summary.Columns[idx] = schemaColumn{
				Name: column.Name,
				Type: string(column.Type),
			}
		}

		rowCount := len(table.Rows)
		limit := sampleLimit
		if sampleLimit == 0 {
			limit = 0
		} else if limit > rowCount {
			limit = rowCount
		}
		for idx := 0; idx < limit; idx++ {
			summary.SampleRows = append(summary.SampleRows, table.Rows[idx])
		}

		summaries = append(summaries, summary)
	}
	return summaries, nil
}

func renderSchemaOutput(summaries []schemaSummary, format string, w io.Writer) error {
	switch format {
	case "table", "":
		return renderSchemaTable(summaries, w)
	case "json":
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(summaries)
	default:
		return fmt.Errorf("unsupported schema output format: %q", format)
	}
}

func renderSchemaTable(summaries []schemaSummary, w io.Writer) error {
	if len(summaries) == 0 {
		fmt.Fprintln(w, "no schemas")
		return nil
	}
	for tableIndex, summary := range summaries {
		if tableIndex > 0 {
			fmt.Fprintln(w)
		}
		fmt.Fprintf(w, "table: %s\n", summary.TableName)
		fmt.Fprintf(w, "row_count: %d\n", summary.RowCount)
		fmt.Fprintf(w, "delimiter: %s\n", summary.Delimiter)
		fmt.Fprintln(w, "columns:")
		for _, column := range summary.Columns {
			fmt.Fprintf(w, "  - %s: %s\n", column.Name, column.Type)
		}
		fmt.Fprintln(w, "sample_rows:")
		for _, sample := range summary.SampleRows {
			rowJSON, err := json.Marshal(sample)
			if err != nil {
				return fmt.Errorf("failed to encode sample row: %w", err)
			}
			fmt.Fprintf(w, "  - %s\n", string(rowJSON))
		}
		if len(summary.SampleRows) == 0 {
			fmt.Fprintln(w, "  - <none>")
		}
	}
	return nil
}

func usage() string {
	return strings.TrimSpace(`Usage:
  csvql [--file path] [--file table=path] [--table name]... [--format table|csv|json|tsv|markdown] "SQL_QUERY"
  csvql schema [--file path] [--file table=path] [--table name]...

Examples:
  csvql --file users.csv --file orders.csv "SELECT users.name, orders.total FROM users JOIN orders ON users.id = orders.user_id"
  csvql --file users.csv --table u --file orders.csv --table o "SELECT u.name, o.total FROM u JOIN o ON u.id = o.user_id"
  csvql --file u=users.csv --file o=orders.csv "SELECT u.name, o.total FROM u JOIN o ON u.id = o.user_id"
  cat users.csv | csvql "SELECT count(*) FROM stdin"
  csvql "SELECT * FROM data WHERE age > 30" --file data.csv
  csvql --version
  csvql schema --file users.csv
  csvql schema --file users.csv --sample 3
  cat users.csv | csvql schema --format json
`)
}
