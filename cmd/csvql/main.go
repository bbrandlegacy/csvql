package main

import (
	"bytes"
	"context"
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

	queryFile := flagSet.String("file", "", "Input CSV/TSV file path")
	tableName := flagSet.String("table", "", "Explicit SQL table name")
	format := flagSet.String("format", "table", "Output format: table|csv|tsv|json|markdown")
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

	if query == "" {
		return fmt.Errorf("missing SQL query\n\n%s", usage())
	}

	sourceName, sourceData, err := resolveSource(*queryFile, stdin)
	if err != nil {
		return err
	}

	resolvedTable := strings.TrimSpace(*tableName)
	if resolvedTable == "" {
		defaultName := strings.TrimSuffix(filepath.Base(sourceName), filepath.Ext(filepath.Base(sourceName)))
		resolvedTable = input.NormalizeIdentifier(defaultName)
	}
	resolvedTable = input.NormalizeIdentifier(resolvedTable)
	if resolvedTable == "" {
		resolvedTable = "data"
	}

	table, err := input.ParseReader(bytes.NewReader(sourceData), input.ParseOptions{
		Name:      resolvedTable,
		Delimiter: 0,
	})
	if err != nil {
		return fmt.Errorf("failed to parse input: %w", err)
	}

	eng, err := engine.NewInMemoryEngine()
	if err != nil {
		return fmt.Errorf("failed to initialize engine: %w", err)
	}
	defer eng.Close()

	if err := eng.RegisterTable(ctx, table); err != nil {
		return fmt.Errorf("failed to register table: %w", err)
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

func resolveSource(file string, stdin io.Reader) (string, []byte, error) {
	if file != "" {
		data, err := os.ReadFile(file)
		if err != nil {
			return "", nil, fmt.Errorf("cannot read --file %q: %w", file, err)
		}
		if len(data) == 0 {
			return "", nil, fmt.Errorf("--file %q is empty", file)
		}
		return file, data, nil
	}

	if isTTY(stdin) {
		return "", nil, fmt.Errorf("no input source: provide --file or pipe delimited data to stdin\n\n%s", usage())
	}

	data, err := io.ReadAll(stdin)
	if err != nil {
		return "", nil, fmt.Errorf("failed to read stdin: %w", err)
	}
	if len(data) == 0 {
		return "", nil, fmt.Errorf("no input found on stdin")
	}
	return "stdin", data, nil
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

func usage() string {
	return strings.TrimSpace(`Usage:
  csvql [--file path] [--table name] [--format table|csv|json|tsv|markdown] "SQL_QUERY"

Examples:
  cat data.csv | csvql "SELECT count(*) FROM stdin"
  csvql --file data.tsv --format json "SELECT * FROM data WHERE status = 'active'"
  csvql --version
`)
}
