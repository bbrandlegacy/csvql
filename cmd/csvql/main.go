package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/bbrandlegacy/csvql/internal/engine"
	"github.com/bbrandlegacy/csvql/internal/input"
	"github.com/bbrandlegacy/csvql/internal/output"
)

const (
	version           = "0.1.1"
	savedQueriesFile  = ".csvql"
	historyFile       = ".csvql_history"
	watchSeparator    = "---- watch update ----"
	defaultAIModel    = "gpt-4o-mini"
	defaultAIEndpoint = "https://api.openai.com/v1/chat/completions"
	mcpProtocolName   = "2024-11-05"
)

const tuiDefaultFormat = "table"

var errTUIQuit = errors.New("quit")

const (
	mcpCodeParseError       = -32700
	mcpCodeInvalidRequest   = -32600
	mcpCodeMethodNotFound   = -32601
	mcpCodeInvalidParams    = -32602
	mcpCodeInternalError    = -32603
	mcpCodeToolExecutionErr = -32000
)

type mcpJSONRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type mcpJSONRPCResponse struct {
	JSONRPC string           `json:"jsonrpc"`
	ID      json.RawMessage  `json:"id"`
	Result  any              `json:"result,omitempty"`
	Error   *mcpJSONRPCError `json:"error,omitempty"`
}

type mcpJSONRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type mcpToolDescription struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

type mcpToolsListResult struct {
	Tools []mcpToolDescription `json:"tools"`
}

type mcpCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type mcpCallResult struct {
	Content []mcpTextContent `json:"content"`
}

type mcpTextContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type mcpSchemaArgs struct {
	Files  []string `json:"files"`
	Path   string   `json:"path"`
	Table  string   `json:"table"`
	Sample int      `json:"sample"`
	Format string   `json:"format"`
}

type mcpQueryArgs struct {
	Files  []string `json:"files"`
	Path   string   `json:"path"`
	Table  string   `json:"table"`
	SQL    string   `json:"sql"`
	Query  string   `json:"query"`
	Format string   `json:"format"`
}

type mcpInitializationResult struct {
	ProtocolVersion string                    `json:"protocolVersion"`
	Capabilities    map[string]map[string]any `json:"capabilities"`
	ServerInfo      map[string]string         `json:"serverInfo"`
}

func main() {
	if err := execute(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func wantsHelp(args []string) bool {
	if len(args) == 0 {
		return false
	}
	if args[0] == "help" {
		return true
	}
	for _, arg := range args {
		switch arg {
		case "-h", "--help", "help":
			return true
		}
	}
	return false
}

func execute(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if wantsHelp(args) {
		fmt.Fprintln(stdout, usage())
		return nil
	}

	ctx := context.Background()
	flagSet := flag.NewFlagSet("csvql", flag.ContinueOnError)
	flagSet.SetOutput(stderr)

	var filePaths repeatedValue
	var tableNames repeatedValue
	flagSet.Var(&filePaths, "file", "Input CSV/TSV file path, optionally as table=path.csv")
	flagSet.Var(&tableNames, "table", "Explicit SQL table name (paired with each --file in order)")
	format := flagSet.String("format", "table", "Output format: table|csv|json|tsv|markdown")
	askQuestion := flagSet.String("question", "", "Natural-language question for ask mode")
	dryRun := flagSet.Bool("dry-run", false, "Print generated SQL only for ask mode")
	browseDir := flagSet.String("dir", ".", "Directory to browse files in tui mode")
	sampleLimit := flagSet.Int("sample", 5, "Number of sample rows for schema output; 0 suppresses samples")
	showVersion := flagSet.Bool("version", false, "Print version and exit")
	noHistory := flagSet.Bool("no-history", false, "Disable writing query history for ad-hoc query execution")
	interval := &durationFlag{value: time.Second}
	once := &boolFlag{}
	flagSet.Var(interval, "interval", "Polling interval for watch mode; must be a positive duration such as 500ms or 2s")
	flagSet.Var(once, "once", "Run watch query exactly once and exit")

	parseArgs := args
	commandArg := ""
	commandTail := []string{}
	if len(parseArgs) > 0 && !strings.HasPrefix(parseArgs[0], "-") {
		commandArg = parseArgs[0]
		parseArgs = parseArgs[1:]

		switch strings.ToLower(strings.TrimSpace(commandArg)) {
		case "save":
			if len(parseArgs) > 0 && !strings.HasPrefix(parseArgs[0], "-") {
				commandTail = append(commandTail, parseArgs[0])
				parseArgs = parseArgs[1:]
			}
			if len(parseArgs) > 0 && !strings.HasPrefix(parseArgs[0], "-") {
				commandTail = append(commandTail, parseArgs[0])
				parseArgs = parseArgs[1:]
			}
		case "show", "run":
			if len(parseArgs) > 0 && !strings.HasPrefix(parseArgs[0], "-") {
				commandTail = append(commandTail, parseArgs[0])
				parseArgs = parseArgs[1:]
			}
		}
	}

	if err := flagSet.Parse(parseArgs); err != nil {
		return err
	}

	flagArgs := append(commandTail, flagSet.Args()...)

	if strings.EqualFold(strings.TrimSpace(commandArg), "tui") {
		if len(flagArgs) != 0 {
			return fmt.Errorf("invalid tui syntax: csvql tui [--dir DIR]\n\n%s", usage())
		}
		invalidTUIFlags := []string{}
		flagSet.Visit(func(f *flag.Flag) {
			if f.Name != "dir" {
				invalidTUIFlags = append(invalidTUIFlags, "--"+f.Name)
			}
		})
		if len(invalidTUIFlags) > 0 {
			return fmt.Errorf("invalid tui flag(s): %s; usage: csvql tui [--dir DIR]", strings.Join(invalidTUIFlags, ", "))
		}
		return runTUI(ctx, stdin, stdout, stderr, *browseDir)
	}

	if strings.EqualFold(strings.TrimSpace(commandArg), "mcp") {
		if len(flagArgs) != 0 {
			return fmt.Errorf("invalid mcp syntax: csvql mcp\n\n%s", usage())
		}
		mcpFlags := []string{}
		flagSet.Visit(func(f *flag.Flag) {
			mcpFlags = append(mcpFlags, "--"+f.Name)
		})
		if len(mcpFlags) > 0 {
			return fmt.Errorf("invalid mcp flag(s): %s; usage: csvql mcp\n\n%s", strings.Join(mcpFlags, ", "), usage())
		}
		return runMCP(ctx, stdin, stdout)
	}

	usedDirFlag := false
	flagSet.Visit(func(f *flag.Flag) {
		if f.Name == "dir" {
			usedDirFlag = true
		}
	})
	if usedDirFlag {
		return fmt.Errorf("--dir is only supported with: csvql tui [--dir DIR]")
	}

	if *showVersion {
		fmt.Fprintf(stdout, "csvql %s\n", version)
		return nil
	}

	if len(commandArg) == 0 {
		if len(flagArgs) == 0 {
			return fmt.Errorf("missing SQL query\n\n%s", usage())
		}
		if len(flagArgs) > 1 {
			return fmt.Errorf("too many positional arguments\n\n%s", usage())
		}
		commandArg = flagArgs[0]
		flagArgs = nil
	}

	command := strings.ToLower(strings.TrimSpace(commandArg))
	if command != "ask" && (*askQuestion != "" || *dryRun) {
		invalid := []string{}
		if *askQuestion != "" {
			invalid = append(invalid, "--question")
		}
		if *dryRun {
			invalid = append(invalid, "--dry-run")
		}
		return fmt.Errorf("invalid ask flag(s): %s; usage: csvql ask --file ... --question QUESTION [--format ...] [--dry-run]\n\n%s", strings.Join(invalid, ", "), usage())
	}

	if command != "watch" && (interval.set || once.set) {
		invalid := []string{}
		if interval.set {
			invalid = append(invalid, "--interval")
		}
		if once.set {
			invalid = append(invalid, "--once")
		}
		return fmt.Errorf("invalid watch flag(s): %s; usage: csvql watch [--file ...] [--table ...] [--format ...] [--interval DURATION] [--once] \"SQL_QUERY\"\n\n%s", strings.Join(invalid, ", "), usage())
	}

	if command == "version" && len(flagArgs) == 0 {
		fmt.Fprintf(stdout, "csvql %s\n", version)
		return nil
	}

	if command == "version" && len(flagArgs) > 0 {
		return fmt.Errorf("too many positional arguments\n\n%s", usage())
	}

	switch command {
	case "schema":
		if len(flagArgs) != 0 {
			return fmt.Errorf("too many positional arguments\n\n%s", usage())
		}
		if *sampleLimit < 0 {
			return fmt.Errorf("sample must be >= 0")
		}

		sources, tables, err := resolveSources(filePaths, tableNames, stdin)
		if err != nil {
			return err
		}
		summaries, err := buildSchemaSummaries(sources, tables, *sampleLimit)
		if err != nil {
			return err
		}
		if err := renderSchemaOutput(summaries, strings.ToLower(*format), stdout); err != nil {
			return err
		}
		return nil
	case "save":
		if len(flagArgs) != 2 {
			return fmt.Errorf("invalid save syntax: csvql save NAME SQL\n\n%s", usage())
		}
		return saveNamedQuery(flagArgs[0], flagArgs[1], savedQueriesFile)
	case "list":
		if len(flagArgs) != 0 {
			return fmt.Errorf("invalid list syntax: csvql list\n\n%s", usage())
		}
		return listNamedQueries(stdout)
	case "show":
		if len(flagArgs) != 1 {
			return fmt.Errorf("invalid show syntax: csvql show NAME\n\n%s", usage())
		}
		return showNamedQuery(stdout, flagArgs[0], savedQueriesFile)
	case "run":
		if len(flagArgs) != 1 {
			return fmt.Errorf("invalid run syntax: csvql run NAME [query flags]\n\n%s", usage())
		}
		query, err := resolveSavedQuery(flagArgs[0], savedQueriesFile)
		if err != nil {
			return err
		}
		return runQuery(ctx, query, filePaths, tableNames, stdin, stdout, *format, false)
	case "watch":
		if len(filePaths) == 0 {
			return fmt.Errorf("watch mode requires --file; stdin-only watching is not supported\n\n%s", usage())
		}
		if len(flagArgs) != 1 {
			return fmt.Errorf("invalid watch syntax: csvql watch [--file ...] [--table ...] [--format ...] [--interval DURATION] [--once] \"SQL_QUERY\"\n\n%s", usage())
		}
		return runWatch(ctx, flagArgs[0], filePaths, tableNames, stdout, *format, interval.value, once.value)
	case "ask":
		if len(filePaths) == 0 {
			return fmt.Errorf("ask requires --file\n\n%s", usage())
		}
		if strings.TrimSpace(*askQuestion) == "" {
			return fmt.Errorf("ask requires --question\n\n%s", usage())
		}
		if len(flagArgs) != 0 {
			return fmt.Errorf("invalid ask syntax: csvql ask --file ... --question QUESTION [--format ...] [--dry-run]\n\n%s", usage())
		}
		return runAsk(ctx, *askQuestion, filePaths, tableNames, stdout, *format, *dryRun)
	}

	if len(flagArgs) != 0 {
		return fmt.Errorf("too many positional arguments\n\n%s", usage())
	}

	if command == "" {
		return fmt.Errorf("missing SQL query\n\n%s", usage())
	}

	recordHistory := !*noHistory
	return runQuery(ctx, commandArg, filePaths, tableNames, stdin, stdout, *format, recordHistory)
}

func runAsk(ctx context.Context, question string, filePaths repeatedValue, tableNames repeatedValue, stdout io.Writer, format string, dryRun bool) error {
	sources, parsedTables, err := resolveSources(filePaths, tableNames, bytes.NewReader(nil))
	if err != nil {
		return err
	}

	client, err := newAIClient()
	if err != nil {
		return err
	}
	prompt, err := buildAISchemaPrompt(parsedTables)
	if err != nil {
		return fmt.Errorf("failed to build AI schema prompt: %w", err)
	}
	if len(sources) == 0 {
		return fmt.Errorf("ask requires --file")
	}

	rawSQL, err := client.TranslateToSQL(ctx, prompt, question)
	if err != nil {
		return fmt.Errorf("failed to translate question: %w", err)
	}
	sql, err := validateGeneratedSQL(rawSQL)
	if err != nil {
		return err
	}

	if dryRun {
		_, err := fmt.Fprintln(stdout, sql)
		return err
	}

	return runQuery(ctx, sql, filePaths, tableNames, bytes.NewReader(nil), stdout, format, false)
}

func runMCP(ctx context.Context, stdin io.Reader, stdout io.Writer) error {
	scanner := bufio.NewScanner(stdin)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		response := processMCPLine(ctx, line)
		if response == "" {
			continue
		}
		if _, err := fmt.Fprintln(stdout, response); err != nil {
			return err
		}
	}

	return scanner.Err()
}

func processMCPLine(ctx context.Context, raw string) string {
	requestID := json.RawMessage("null")
	if raw == "" {
		return encodeMCPErrorResponse(requestID, mcpCodeParseError, "empty line")
	}

	var request mcpJSONRPCRequest
	if err := json.Unmarshal([]byte(raw), &request); err != nil {
		return encodeMCPErrorResponse(requestID, mcpCodeParseError, "invalid JSON-RPC request")
	}
	if request.JSONRPC != "2.0" {
		return encodeMCPErrorResponse(request.ID, mcpCodeInvalidRequest, "jsonrpc must be 2.0")
	}
	if strings.TrimSpace(request.Method) == "" {
		return encodeMCPErrorResponse(request.ID, mcpCodeInvalidRequest, "missing method")
	}
	if len(request.ID) > 0 {
		requestID = request.ID
	} else if strings.HasPrefix(request.Method, "notifications/") {
		return ""
	}

	switch request.Method {
	case "initialize":
		return encodeMCPResult(requestID, mcpHandleInitialize(request.Params))
	case "tools/list":
		result := mcpToolsListResult{Tools: buildMCPToolList()}
		return encodeMCPResult(requestID, result)
	case "tools/call":
		return handleMCPToolCall(ctx, requestID, request.Params)
	default:
		return encodeMCPErrorResponse(requestID, mcpCodeMethodNotFound, fmt.Sprintf("unknown method %q", request.Method))
	}
}

func encodeMCPResult(id json.RawMessage, result any) string {
	resp := mcpJSONRPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result:  result,
	}
	if len(resp.ID) == 0 {
		resp.ID = json.RawMessage("null")
	}

	encoded, err := json.Marshal(resp)
	if err != nil {
		return encodeMCPErrorResponse(resp.ID, mcpCodeInternalError, "failed to encode response")
	}
	return string(encoded)
}

func encodeMCPErrorResponse(id json.RawMessage, code int, message string) string {
	resp := mcpJSONRPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error: &mcpJSONRPCError{
			Code:    code,
			Message: message,
		},
	}
	if len(resp.ID) == 0 {
		resp.ID = json.RawMessage("null")
	}
	encoded, err := json.Marshal(resp)
	if err != nil {
		return `{"jsonrpc":"2.0","id":null,"error":{"code":-32603,"message":"failed to encode error"}}`
	}
	return string(encoded)
}

func mcpHandleInitialize(params json.RawMessage) mcpInitializationResult {
	_ = params
	return mcpInitializationResult{
		ProtocolVersion: mcpProtocolName,
		Capabilities: map[string]map[string]any{
			"tools": {
				"listChanged": false,
			},
		},
		ServerInfo: map[string]string{
			"name":    "csvql",
			"version": version,
		},
	}
}

func buildMCPToolList() []mcpToolDescription {
	return []mcpToolDescription{
		{
			Name:        "csvql_schema",
			Description: "Inspect local CSV/TSV files and return schema metadata for explicit file specs.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"files": map[string]any{
						"type":  "array",
						"items": map[string]any{"type": "string"},
					},
					"path":   map[string]any{"type": "string"},
					"table":  map[string]any{"type": "string"},
					"sample": map[string]any{"type": "integer", "minimum": 0},
					"format": map[string]any{"type": "string", "enum": []string{"table", "json"}},
				},
				"anyOf": []map[string]any{
					{"required": []string{"path"}},
					{"required": []string{"files"}},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "csvql_query",
			Description: "Execute a single read-only SELECT/WITH SQL statement against explicit local file specs.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"files": map[string]any{
						"type":  "array",
						"items": map[string]any{"type": "string"},
					},
					"path":   map[string]any{"type": "string"},
					"table":  map[string]any{"type": "string"},
					"sql":    map[string]any{"type": "string"},
					"query":  map[string]any{"type": "string"},
					"format": map[string]any{"type": "string", "enum": []string{"table", "csv", "tsv", "json", "markdown"}},
				},
				"allOf": []map[string]any{
					{"anyOf": []map[string]any{{"required": []string{"path"}}, {"required": []string{"files"}}}},
					{"anyOf": []map[string]any{{"required": []string{"sql"}}, {"required": []string{"query"}}}},
				},
				"additionalProperties": false,
			},
		},
	}
}

func handleMCPToolCall(ctx context.Context, requestID json.RawMessage, rawParams json.RawMessage) string {
	var params mcpCallParams
	if err := json.Unmarshal(rawParams, &params); err != nil {
		return encodeMCPErrorResponse(requestID, mcpCodeInvalidParams, "invalid tools/call params")
	}
	params.Name = strings.TrimSpace(params.Name)
	if params.Name == "" {
		return encodeMCPErrorResponse(requestID, mcpCodeInvalidParams, "tools/call requires name")
	}

	switch params.Name {
	case "csvql_schema":
		return runMCPToolSchema(ctx, requestID, params.Arguments)
	case "csvql_query":
		return runMCPToolQuery(ctx, requestID, params.Arguments)
	default:
		return encodeMCPErrorResponse(requestID, mcpCodeMethodNotFound, fmt.Sprintf("unknown tool %q", params.Name))
	}
}

func runMCPToolSchema(ctx context.Context, requestID json.RawMessage, rawArgs json.RawMessage) string {
	var args mcpSchemaArgs
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return encodeMCPErrorResponse(requestID, mcpCodeInvalidParams, "invalid csvql_schema arguments")
	}

	fileValues, tableNames, err := resolveMCPFileInputs(args.Path, args.Table, args.Files)
	if err != nil {
		return encodeMCPErrorResponse(requestID, mcpCodeInvalidParams, err.Error())
	}

	sources, tables, err := resolveSources(fileValues, tableNames, bytes.NewReader(nil))
	if err != nil {
		return encodeMCPErrorResponse(requestID, mcpCodeToolExecutionErr, err.Error())
	}

	format := strings.ToLower(strings.TrimSpace(args.Format))
	if format == "" {
		format = "json"
	}

	summaries, err := buildSchemaSummaries(sources, tables, args.Sample)
	if err != nil {
		return encodeMCPErrorResponse(requestID, mcpCodeToolExecutionErr, err.Error())
	}

	if args.Sample == 0 {
		for idx := range summaries {
			summaries[idx].SampleRows = nil
		}
	}

	var output strings.Builder
	if err := renderSchemaOutput(summaries, format, &output); err != nil {
		return encodeMCPErrorResponse(requestID, mcpCodeToolExecutionErr, err.Error())
	}

	_ = ctx
	response := mcpCallResult{Content: []mcpTextContent{{Type: "text", Text: output.String()}}}
	return encodeMCPResult(requestID, response)
}

func runMCPToolQuery(ctx context.Context, requestID json.RawMessage, rawArgs json.RawMessage) string {
	var args mcpQueryArgs
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return encodeMCPErrorResponse(requestID, mcpCodeInvalidParams, "invalid csvql_query arguments")
	}

	fileValues, tableNames, err := resolveMCPFileInputs(args.Path, args.Table, args.Files)
	if err != nil {
		return encodeMCPErrorResponse(requestID, mcpCodeInvalidParams, err.Error())
	}

	sql := strings.TrimSpace(args.SQL)
	if sql == "" {
		sql = strings.TrimSpace(args.Query)
	}
	if sql == "" {
		return encodeMCPErrorResponse(requestID, mcpCodeInvalidParams, "csvql_query requires sql")
	}

	query, err := validateGeneratedSQL(sql)
	if err != nil {
		return encodeMCPErrorResponse(requestID, mcpCodeInvalidParams, err.Error())
	}

	format := strings.ToLower(strings.TrimSpace(args.Format))
	if format == "" {
		format = "table"
	}

	var output strings.Builder
	if err := runQuery(ctx, query, fileValues, tableNames, bytes.NewReader(nil), &output, format, false); err != nil {
		return encodeMCPErrorResponse(requestID, mcpCodeToolExecutionErr, err.Error())
	}

	response := mcpCallResult{Content: []mcpTextContent{{Type: "text", Text: output.String()}}}
	return encodeMCPResult(requestID, response)
}

func resolveMCPFileInputs(path, table string, files []string) (repeatedValue, repeatedValue, error) {
	fileValues := make(repeatedValue, 0, len(files)+1)
	if strings.TrimSpace(path) != "" {
		fileValues = append(fileValues, strings.TrimSpace(path))
	}
	fileValues = append(fileValues, files...)
	if len(fileValues) == 0 {
		return nil, nil, fmt.Errorf("MCP tools require explicit file specs; stdin is not supported")
	}

	tableNames := make(repeatedValue, 0, 1)
	if table != "" {
		if strings.TrimSpace(path) == "" {
			return nil, nil, fmt.Errorf("table requires path")
		}
		tableNames = append(tableNames, table)
	}

	return fileValues, tableNames, nil
}

func newAIClient() (*chatCompletionClient, error) {
	apiKey := strings.TrimSpace(os.Getenv("CSVQL_AI_API_KEY"))
	if apiKey == "" {
		return nil, fmt.Errorf("CSVQL_AI_API_KEY is required for ask mode; dry-run still requires API configuration\n\nconfigure environment: CSVQL_AI_API_KEY, optional CSVQL_AI_ENDPOINT, optional CSVQL_AI_MODEL")
	}
	endpoint := strings.TrimSpace(os.Getenv("CSVQL_AI_ENDPOINT"))
	if endpoint == "" {
		endpoint = defaultAIEndpoint
	}
	model := strings.TrimSpace(os.Getenv("CSVQL_AI_MODEL"))
	if model == "" {
		model = defaultAIModel
	}
	return &chatCompletionClient{
		apiKey:   apiKey,
		endpoint: endpoint,
		model:    model,
		http:     http.DefaultClient,
	}, nil
}

func buildAISchemaPrompt(tables []*input.Table) (string, error) {
	type aiColumn struct {
		Name string `json:"name"`
		Type string `json:"type"`
	}
	type aiTable struct {
		TableName string     `json:"table_name"`
		RowCount  int        `json:"row_count"`
		Columns   []aiColumn `json:"columns"`
	}

	payload := make([]aiTable, 0, len(tables))
	for _, table := range tables {
		columns := make([]aiColumn, 0, len(table.Columns))
		for _, column := range table.Columns {
			columns = append(columns, aiColumn{
				Name: column.Name,
				Type: string(column.Type),
			})
		}
		payload = append(payload, aiTable{
			TableName: table.Name,
			RowCount:  len(table.Rows),
			Columns:   columns,
		})
	}
	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatCompletionRequest struct {
	Model       string        `json:"model"`
	Messages    []chatMessage `json:"messages"`
	Temperature float64       `json:"temperature"`
}

type chatCompletionChoice struct {
	Message chatMessage `json:"message"`
}

type chatCompletionResponse struct {
	Choices []chatCompletionChoice `json:"choices"`
}

type chatCompletionClient struct {
	apiKey   string
	endpoint string
	model    string
	http     *http.Client
}

func (c *chatCompletionClient) TranslateToSQL(ctx context.Context, schemaMetadata, question string) (string, error) {
	reqPayload := chatCompletionRequest{
		Model: c.model,
		Messages: []chatMessage{
			{
				Role:    "system",
				Content: "Translate natural-language data questions into SQL. Use only the provided schema metadata. Return only SQL.",
			},
			{
				Role: "user",
				Content: fmt.Sprintf("Question: %s\n\nSchema:\n%s\n\nReturn exactly one read-only SELECT/WITH statement.",
					question, schemaMetadata),
			},
		},
		Temperature: 0,
	}
	requestBody, err := json.Marshal(reqPayload)
	if err != nil {
		return "", fmt.Errorf("build AI request: %w", err)
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(requestBody))
	if err != nil {
		return "", fmt.Errorf("build AI request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+c.apiKey)

	response, err := c.http.Do(request)
	if err != nil {
		return "", fmt.Errorf("AI request failed: %w", err)
	}
	defer response.Body.Close()

	body, err := io.ReadAll(response.Body)
	if err != nil {
		return "", fmt.Errorf("read AI response: %w", err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return "", fmt.Errorf("AI request failed: %s", response.Status)
	}

	var parsed chatCompletionResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", fmt.Errorf("decode AI response: %w", err)
	}
	if len(parsed.Choices) == 0 || strings.TrimSpace(parsed.Choices[0].Message.Content) == "" {
		return "", fmt.Errorf("AI response missing SQL")
	}

	return sanitizeGeneratedSQL(parsed.Choices[0].Message.Content), nil
}

var unsafeSQLPattern = regexp.MustCompile(`(?i)\b(?:INSERT|UPDATE|DELETE|DROP|ALTER|CREATE|ATTACH|DETACH|PRAGMA|VACUUM)\b`)

func validateGeneratedSQL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("generated SQL is empty")
	}
	if strings.Count(raw, ";") > 1 {
		return "", fmt.Errorf("multiple statements are not supported")
	}
	if idx := strings.Index(raw, ";"); idx >= 0 {
		trailing := strings.TrimSpace(raw[idx+1:])
		raw = strings.TrimSpace(raw[:idx])
		if raw == "" || trailing != "" {
			return "", fmt.Errorf("only one SQL statement is supported")
		}
	}
	upper := strings.ToUpper(strings.TrimLeft(raw, " \t\r\n"))
	if !strings.HasPrefix(upper, "SELECT") && !strings.HasPrefix(upper, "WITH") {
		return "", fmt.Errorf("only SELECT and WITH statements are supported")
	}
	if !strings.Contains(upper, "SELECT") {
		return "", fmt.Errorf("generated SQL must contain SELECT")
	}
	if unsafeSQLPattern.MatchString(raw) {
		return "", fmt.Errorf("generated SQL contains disallowed keywords")
	}
	return raw, nil
}

func sanitizeGeneratedSQL(raw string) string {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(raw, "```") {
		return raw
	}
	raw = strings.TrimPrefix(raw, "```")
	if newline := strings.Index(raw, "\n"); newline >= 0 {
		raw = raw[newline+1:]
	}
	if idx := strings.Index(raw, "```"); idx >= 0 {
		raw = raw[:idx]
	}
	return strings.TrimSpace(raw)
}

func runWatch(ctx context.Context, query string, filePaths repeatedValue, tableNames repeatedValue, stdout io.Writer, format string, interval time.Duration, once bool) error {
	if interval <= 0 {
		return fmt.Errorf("interval must be > 0")
	}

	fileSpecs, remainingTables, err := resolveFileTableNames(filePaths, tableNames)
	if err != nil {
		return err
	}
	if len(fileSpecs) == 0 {
		return fmt.Errorf("watch mode requires --file; stdin-only watching is not supported")
	}
	if len(remainingTables) > 0 {
		return fmt.Errorf("too many --table values: %d", len(remainingTables))
	}

	signatures, err := resolveWatchSignatures(fileSpecs)
	if err != nil {
		return err
	}

	if err := runQuery(ctx, query, filePaths, tableNames, bytes.NewReader(nil), stdout, format, false); err != nil {
		return err
	}
	if once {
		return nil
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		<-ticker.C
		nextSignatures, err := resolveWatchSignatures(fileSpecs)
		if err != nil {
			return err
		}
		if watchSignaturesEqual(signatures, nextSignatures) {
			continue
		}
		if _, err := fmt.Fprintln(stdout, watchSeparator); err != nil {
			return err
		}
		if err := runQuery(ctx, query, filePaths, tableNames, bytes.NewReader(nil), stdout, format, false); err != nil {
			return err
		}
		signatures = nextSignatures
	}
}

func runQuery(ctx context.Context, query string, filePaths repeatedValue, tableNames repeatedValue, stdin io.Reader, stdout io.Writer, format string, recordHistory bool) error {
	sources, parsedTables, err := resolveSources(filePaths, tableNames, stdin)
	if err != nil {
		return err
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

	if err := output.Render(result, strings.ToLower(format), stdout); err != nil {
		return fmt.Errorf("failed to render output: %w", err)
	}

	if recordHistory {
		if err := appendQueryHistory(query, format, sources); err != nil {
			return err
		}
	}

	return nil
}

func runTUI(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, directory string) error {
	session := &tuiSession{
		Dir:        directory,
		Format:     tuiDefaultFormat,
		Prompt:     "csvql> ",
		InputFiles: []tuiFile{},
	}
	if strings.TrimSpace(session.Dir) == "" {
		session.Dir = "."
	}
	session.Dir = filepath.Clean(session.Dir)

	files, err := resolveBrowserFiles(session.Dir)
	if err != nil {
		return err
	}
	session.InputFiles = files

	_, err = fmt.Fprintln(stdout, "csvql tui")
	if err != nil {
		return err
	}
	if err := printTUIHelp(stdout); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(stdout, "browse directory: %s\n", session.Dir); err != nil {
		return err
	}
	if err := printTUIFiles(session, stdout); err != nil {
		return err
	}

	scanner := bufio.NewScanner(stdin)
	for {
		if _, err := fmt.Fprint(stdout, session.Prompt); err != nil {
			return err
		}
		if !scanner.Scan() {
			if err := scanner.Err(); err != nil {
				return err
			}
			return nil
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if err := runTUICommand(ctx, session, line, stdout); err != nil {
			if errors.Is(err, errTUIQuit) {
				return nil
			}
			if _, err := fmt.Fprintln(stderr, "error:", err); err != nil {
				return err
			}
		}
	}
}

func runTUICommand(ctx context.Context, session *tuiSession, line string, stdout io.Writer) error {
	command, argument := splitTUILine(line)
	switch command {
	case "help":
		if argument != "" {
			return fmt.Errorf("help takes no arguments")
		}
		return printTUIHelp(stdout)
	case "files":
		if argument != "" {
			return fmt.Errorf("files takes no arguments")
		}
		return printTUIFiles(session, stdout)
	case "use":
		if argument == "" {
			return fmt.Errorf("use requires NUMBER or PATH")
		}
		return applyTUISelection(ctx, session, argument)
	case "sql":
		query := strings.TrimSpace(argument)
		if query == "" {
			return fmt.Errorf("sql requires a query; usage: sql SELECT ...")
		}
		session.CurrentQuery = query
		_, err := fmt.Fprintln(stdout, "query set")
		return err
	case "format":
		f := strings.ToLower(strings.TrimSpace(argument))
		switch f {
		case "table", "csv", "tsv", "json", "markdown":
			session.Format = f
			_, err := fmt.Fprintf(stdout, "format set to %s\n", session.Format)
			return err
		case "":
			return fmt.Errorf("format requires one of table|csv|json|tsv|markdown")
		default:
			return fmt.Errorf("unsupported format %q", f)
		}
	case "run":
		if argument != "" {
			return fmt.Errorf("run takes no arguments")
		}
		return runTUIQuery(ctx, session, stdout)
	case "schema":
		if argument != "" {
			return fmt.Errorf("schema takes no arguments")
		}
		return showTUISchema(stdout, session)
	case "quit":
		if argument != "" {
			return fmt.Errorf("quit takes no arguments")
		}
		return errTUIQuit
	default:
		return fmt.Errorf("unknown command %q", command)
	}
}

func splitTUILine(raw string) (command string, argument string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ""
	}
	parts := strings.Fields(raw)
	command = strings.ToLower(parts[0])
	if len(parts) > 1 {
		argument = strings.TrimSpace(raw[len(parts[0]):])
	}
	return command, argument
}

func printTUIHelp(output io.Writer) error {
	helpText := `Available commands:
  help                         show commands
  files                        list supported files in current directory
  use <NUMBER|PATH>            select file by list number or path
  sql SELECT ...                set SQL query
  format table|csv|tsv|json|markdown  set result format
  run                          execute current SQL
  schema                       print schema for selected file
  quit                         exit`
	_, err := fmt.Fprintln(output, helpText)
	return err
}

type tuiFile struct {
	Path  string
	Name  string
	Table string
}

type tuiSelection struct {
	Path       string
	Table      string
	Data       []byte
	TableModel *input.Table
}

type tuiSession struct {
	Dir          string
	Format       string
	Prompt       string
	InputFiles   []tuiFile
	CurrentQuery string
	Selected     tuiSelection
}

func printTUIFiles(session *tuiSession, output io.Writer) error {
	files, err := resolveBrowserFiles(session.Dir)
	if err != nil {
		return err
	}
	session.InputFiles = files
	if len(files) == 0 {
		_, err := fmt.Fprintf(output, "no supported files in %s\n", session.Dir)
		return err
	}
	for idx, file := range files {
		_, err := fmt.Fprintf(output, "%d) %s (table: %s)\n", idx+1, file.Name, file.Table)
		if err != nil {
			return err
		}
	}
	return nil
}

func applyTUISelection(ctx context.Context, session *tuiSession, rawArgument string) error {
	_ = ctx
	arg := strings.TrimSpace(rawArgument)
	if arg == "" {
		return fmt.Errorf("use requires NUMBER or PATH")
	}

	if n, err := strconv.Atoi(arg); err == nil {
		selected, err := selectFromFiles(session, n-1)
		if err != nil {
			return err
		}
		return selectTUIFile(session, selected.Path)
	}

	path, err := resolveTUIPath(session.Dir, arg)
	if err != nil {
		return err
	}
	return selectTUIFile(session, path)
}

func runTUIQuery(ctx context.Context, session *tuiSession, stdout io.Writer) error {
	if strings.TrimSpace(session.CurrentQuery) == "" {
		return fmt.Errorf("no SQL set; use: sql SELECT ...")
	}
	if session.Selected.TableModel == nil {
		return fmt.Errorf("no file selected; use: use <NUMBER|PATH>")
	}

	eng, err := engine.NewInMemoryEngine()
	if err != nil {
		return fmt.Errorf("failed to initialize engine: %w", err)
	}
	defer eng.Close()

	if err := eng.RegisterTable(ctx, session.Selected.TableModel); err != nil {
		return fmt.Errorf("failed to register table %q: %w", session.Selected.TableModel.Name, err)
	}

	result, err := eng.Query(ctx, session.CurrentQuery)
	if err != nil {
		return fmt.Errorf("query execution failed: %w", err)
	}

	if err := output.Render(result, session.Format, stdout); err != nil {
		return fmt.Errorf("failed to render output: %w", err)
	}

	return nil
}

func showTUISchema(output io.Writer, session *tuiSession) error {
	if session.Selected.TableModel == nil {
		return fmt.Errorf("no file selected; use: use <NUMBER|PATH>")
	}
	summaries, err := buildSchemaSummaries([]registeredSource{{
		Name:  session.Selected.TableModel.Name,
		Data:  session.Selected.Data,
		Label: session.Selected.Path,
	}}, []*input.Table{session.Selected.TableModel}, 5)
	if err != nil {
		return err
	}
	return renderSchemaOutput(summaries, "table", output)
}

func selectTUIFile(session *tuiSession, path string) error {
	table, data, err := parseLocalFileForTUI(path)
	if err != nil {
		return err
	}
	session.Selected.Path = path
	session.Selected.Table = table.Name
	session.Selected.TableModel = table
	session.Selected.Data = data
	return nil
}

func parseLocalFileForTUI(path string) (*input.Table, []byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to read %q: %w", path, err)
	}
	if len(data) == 0 {
		return nil, nil, fmt.Errorf("file %q is empty", path)
	}

	table, err := input.ParseReader(bytes.NewReader(data), input.ParseOptions{
		Name:      defaultTableName(path),
		Delimiter: 0,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("failed to parse %q: %w", path, err)
	}
	return table, data, nil
}

func resolveTUIPath(baseDir string, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("file path required")
	}

	candidate := raw
	if filepath.IsAbs(raw) {
		if _, err := os.Stat(candidate); err != nil {
			return "", fmt.Errorf("file not found: %q", raw)
		}
		if !isSupportedDataFile(candidate) {
			return "", fmt.Errorf("unsupported file type: %q", raw)
		}
		return filepath.Clean(candidate), nil
	}

	baseCandidate := filepath.Join(baseDir, raw)
	if _, err := os.Stat(baseCandidate); err == nil {
		candidate = baseCandidate
	} else if _, err := os.Stat(candidate); err != nil {
		return "", fmt.Errorf("file not found: %q", raw)
	}
	if !isSupportedDataFile(candidate) {
		return "", fmt.Errorf("unsupported file type: %q", raw)
	}
	return filepath.Clean(candidate), nil
}

func isSupportedDataFile(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".csv", ".tsv", ".psv", ".txt":
		return true
	default:
		return false
	}
}

func resolveBrowserFiles(dir string) ([]tuiFile, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("cannot read --dir %q: %w", dir, err)
	}

	files := make([]tuiFile, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !isSupportedDataFile(name) {
			continue
		}
		files = append(files, tuiFile{
			Path:  filepath.Join(dir, name),
			Name:  name,
			Table: defaultTableName(name),
		})
	}
	sort.Slice(files, func(i, j int) bool {
		return strings.ToLower(files[i].Name) < strings.ToLower(files[j].Name)
	})
	return files, nil
}

func selectFromFiles(session *tuiSession, idx int) (tuiFile, error) {
	if len(session.InputFiles) == 0 {
		return tuiFile{}, fmt.Errorf("no files listed yet")
	}
	if idx < 0 || idx >= len(session.InputFiles) {
		return tuiFile{}, fmt.Errorf("invalid file number: %d", idx+1)
	}
	return session.InputFiles[idx], nil
}

func resolveSources(filePaths repeatedValue, tableNames repeatedValue, stdin io.Reader) ([]registeredSource, []*input.Table, error) {
	fileSpecs, remainingTables, err := resolveFileTableNames(filePaths, tableNames)
	if err != nil {
		return nil, nil, err
	}

	sources := make([]registeredSource, 0, len(fileSpecs))
	for _, spec := range fileSpecs {
		data, err := os.ReadFile(spec.Path)
		if err != nil {
			return nil, nil, fmt.Errorf("cannot read --file %q: %w", spec.Path, err)
		}
		if len(data) == 0 {
			return nil, nil, fmt.Errorf("--file %q is empty", spec.Path)
		}
		sources = append(sources, registeredSource{
			Name:  spec.Table,
			Data:  data,
			Label: spec.Path,
		})
	}

	stdinData, hasStdin, err := readStdin(stdin)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to read stdin: %w", err)
	}

	if !hasStdin && len(sources) == 0 {
		if isTTY(stdin) {
			return nil, nil, fmt.Errorf("no input source: provide --file or pipe delimited data to stdin\n\n%s", usage())
		}
		return nil, nil, fmt.Errorf("no input found on stdin")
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
		return nil, nil, fmt.Errorf("too many --table values: %d", len(remainingTables))
	}

	if err := validateUniqueTableNames(sources); err != nil {
		return nil, nil, err
	}

	parsedTables := make([]*input.Table, 0, len(sources))
	for _, source := range sources {
		table, err := input.ParseReader(bytes.NewReader(source.Data), input.ParseOptions{
			Name:      source.Name,
			Delimiter: 0,
		})
		if err != nil {
			return nil, nil, fmt.Errorf("failed to parse %s: %w", source.Label, err)
		}
		parsedTables = append(parsedTables, table)
	}

	return sources, parsedTables, nil
}

type savedQueryStore struct {
	Version int               `json:"version"`
	Queries map[string]string `json:"queries"`
}

type queryHistoryEntry struct {
	Timestamp string   `json:"timestamp"`
	SQL       string   `json:"sql"`
	Format    string   `json:"format"`
	Tables    []string `json:"tables"`
}

func loadSavedQueryStore(filePath string) (savedQueryStore, bool, error) {
	store := savedQueryStore{Version: 1, Queries: map[string]string{}}

	data, err := os.ReadFile(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return store, false, nil
		}
		return store, false, err
	}

	if err := json.Unmarshal(data, &store); err != nil {
		return store, true, fmt.Errorf("invalid %s: %w", filePath, err)
	}
	if store.Queries == nil {
		store.Queries = map[string]string{}
	}
	if store.Version == 0 {
		store.Version = 1
	}
	return store, true, nil
}

func writeSavedQueryStore(filePath string, store savedQueryStore) error {
	if store.Queries == nil {
		store.Queries = map[string]string{}
	}
	store.Version = 1

	tempDir := filepath.Dir(filePath)
	if tempDir == "." {
		tempDir = "."
	}
	file, err := os.CreateTemp(tempDir, ".csvql*.json")
	if err != nil {
		return fmt.Errorf("failed to create temp file for %s: %w", filePath, err)
	}
	defer os.Remove(file.Name())
	if err := file.Close(); err != nil {
		return fmt.Errorf("failed to close temp file: %w", err)
	}

	output, err := os.OpenFile(file.Name(), os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("failed to open temp query store: %w", err)
	}
	defer output.Close()

	enc := json.NewEncoder(output)
	enc.SetIndent("", "  ")
	if err := enc.Encode(store); err != nil {
		return fmt.Errorf("failed to encode %s: %w", filePath, err)
	}
	if err := output.Sync(); err != nil {
		return fmt.Errorf("failed to sync %s: %w", filePath, err)
	}
	if err := os.Rename(file.Name(), filePath); err != nil {
		return fmt.Errorf("failed to write %s: %w", filePath, err)
	}

	return nil
}

func saveNamedQuery(name, sql, filePath string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("query name cannot be empty")
	}

	store, _, err := loadSavedQueryStore(filePath)
	if err != nil {
		return err
	}
	store.Queries[name] = sql
	return writeSavedQueryStore(filePath, store)
}

func listNamedQueries(output io.Writer) error {
	store, exists, err := loadSavedQueryStore(savedQueriesFile)
	if err != nil {
		return err
	}
	if !exists || len(store.Queries) == 0 {
		fmt.Fprintln(output, "no saved queries")
		return nil
	}
	names := make([]string, 0, len(store.Queries))
	for name := range store.Queries {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		fmt.Fprintln(output, name)
	}
	return nil
}

func showNamedQuery(output io.Writer, name, filePath string) error {
	store, _, err := loadSavedQueryStore(filePath)
	if err != nil {
		return err
	}
	sql, ok := store.Queries[name]
	if !ok {
		return fmt.Errorf("saved query %q does not exist", name)
	}
	fmt.Fprintln(output, sql)
	return nil
}

func resolveSavedQuery(name, filePath string) (string, error) {
	store, exists, err := loadSavedQueryStore(filePath)
	if err != nil {
		return "", err
	}
	if !exists {
		return "", fmt.Errorf("no saved queries found; use csvql save NAME SQL")
	}
	sql, ok := store.Queries[name]
	if !ok {
		return "", fmt.Errorf("saved query %q does not exist", name)
	}
	return sql, nil
}

func appendQueryHistory(sql, format string, sources []registeredSource) error {
	entries := queryHistoryEntry{
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		SQL:       sql,
		Format:    strings.ToLower(format),
		Tables:    make([]string, 0, len(sources)),
	}
	for _, source := range sources {
		entries.Tables = append(entries.Tables, source.Name)
	}

	payload, err := json.Marshal(entries)
	if err != nil {
		return fmt.Errorf("failed to encode query history: %w", err)
	}
	payload = append(payload, '\n')

	f, err := os.OpenFile(historyFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("failed to open %s: %w", historyFile, err)
	}
	defer f.Close()

	if _, err := f.Write(payload); err != nil {
		return fmt.Errorf("failed to write %s: %w", historyFile, err)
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

type boolFlag struct {
	value bool
	set   bool
}

func (b *boolFlag) IsBoolFlag() bool {
	return true
}

func (b *boolFlag) String() string {
	return strconv.FormatBool(b.value)
}

func (b *boolFlag) Set(raw string) error {
	parsed, err := strconv.ParseBool(raw)
	if err != nil {
		return fmt.Errorf("invalid boolean value for --once: %w", err)
	}
	b.value = parsed
	b.set = true
	return nil
}

type durationFlag struct {
	value time.Duration
	set   bool
}

func (d *durationFlag) String() string {
	return d.value.String()
}

func (d *durationFlag) Set(raw string) error {
	parsed, err := time.ParseDuration(raw)
	if err != nil {
		return fmt.Errorf("invalid --interval value: %w", err)
	}
	if parsed <= 0 {
		return fmt.Errorf("interval must be > 0")
	}
	d.value = parsed
	d.set = true
	return nil
}

type watchFileSignature struct {
	size    int64
	modNano int64
}

func resolveWatchSignatures(fileSpecs []resolvedFile) (map[string]watchFileSignature, error) {
	signatures := make(map[string]watchFileSignature, len(fileSpecs))
	for _, spec := range fileSpecs {
		info, err := os.Stat(spec.Path)
		if err != nil {
			return nil, fmt.Errorf("failed to stat --file %q: %w", spec.Path, err)
		}
		signatures[spec.Path] = watchFileSignature{
			size:    info.Size(),
			modNano: info.ModTime().UnixNano(),
		}
	}
	return signatures, nil
}

func watchSignaturesEqual(first, second map[string]watchFileSignature) bool {
	if len(first) != len(second) {
		return false
	}
	for path, left := range first {
		right, ok := second[path]
		if !ok {
			return false
		}
		if right.size != left.size || right.modNano != left.modNano {
			return false
		}
	}
	return true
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
  csvql [--file path] [--file table=path] [--table name]... [--format table|csv|json|tsv|markdown] [--no-history] "SQL_QUERY"
  csvql watch [--file path] [--file table=path] [--table name]... [--format table|csv|json|tsv|markdown] [--interval 1s] [--once] "SQL_QUERY"
  csvql ask --file path [--file table=path] [--table name]... [--question QUESTION] [--format table|csv|json|tsv|markdown] [--dry-run]
  csvql save NAME "SQL_QUERY"
  csvql list
  csvql show NAME
  csvql run NAME [--file path] [--file table=path] [--table name]... [--format table|csv|json|tsv|markdown]
  csvql schema [--file path] [--file table=path] [--table name]...
  csvql mcp
  csvql tui [--dir DIR]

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
  cat <<'EOF' | csvql mcp
  {"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}
  {"jsonrpc":"2.0","id":2,"method":"tools/list"}
  {"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"csvql_query","arguments":{"path":"users.csv","sql":"SELECT * FROM users LIMIT 10"}}}
  EOF
  CSVQL_AI_API_KEY=... csvql ask --file users.csv --question "active user names"
`)
}
