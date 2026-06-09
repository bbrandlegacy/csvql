# csvql

`csvql` is a small Go CLI that loads local delimited files (CSV/TSV/pipe/semicolon) into an in-memory SQL database so you can run SQL directly from your shell.

Current release tag: **not yet published**

## Install and build

- Install from source:
  ```bash
  go install github.com/bbrandlegacy/csvql/cmd/csvql@main
  ```
- To install from a tagged release, use `go install github.com/bbrandlegacy/csvql/cmd/csvql@vX.Y.Z` after a tag is created.
- Build locally:
  ```bash
  go build -o csvql ./cmd/csvql
  ```
- Run from source while developing:
  ```bash
  go run ./cmd/csvql "SELECT * FROM data" --file data.csv
  ```

## Usage

```bash
csvql [--file path | --file table=path] [--table name]... [--format table|csv|json|tsv|markdown] [--no-history] "SQL_QUERY"
csvql watch [--file path | --file table=path] [--table name]... [--format table|csv|json|tsv|markdown] [--interval 1s] [--once] "SQL_QUERY"
csvql ask --file path [--file table=path] [--table name]... --question QUESTION [--format table|json|csv|tsv|markdown] [--dry-run]
csvql schema [--file path | --file table=path] [--table name]... [--sample N] [--format table|json]
csvql save NAME "SQL_QUERY"
csvql list
csvql show NAME
csvql run NAME [--file path | --file table=path] [--table name]... [--format table|csv|json|tsv|markdown]
csvql tui [--dir DIR]
csvql mcp
```

`csvql` supports:
- Single-file query with `--file` and automatic table naming.
- Multiple `--file` values in one invocation for joins.
- Inline table names using `--file table=path`.
- Optional explicit table names with repeated `--table`.
- Reading from `stdin` when no `--file` is required.
- `ask` mode with local schema prompting for SQL generation.
- `mcp` mode for MCP clients over stdio JSON-RPC (`initialize`, `tools/list`, `tools/call`).

## Table naming

- `--file data.csv` registers as `data`.
- `--file orders.tsv` registers as `orders`.
- `--file table=path.csv` registers as `table`.
- `stdin` is used for piped data unless `--table NAME` is provided for stdin.

The table name is normalized to SQL-safe lowercase identifiers.

## Query examples

- Single file:
  ```bash
  csvql --file data.csv "SELECT name, age FROM data WHERE age > 30"
  ```
- Query with SQL before flags:
  ```bash
  csvql "SELECT name FROM data WHERE age > 30" --file data.csv
  ```
- Multi-file join:
  ```bash
  csvql --file users.csv --file orders.csv "SELECT users.name, orders.total FROM users JOIN orders ON users.id = orders.user_id"
  ```
- Explicit joined aliases:
  ```bash
  csvql --file users.csv --table u --file orders.csv --table o "SELECT u.name, o.total FROM u JOIN o ON u.id = o.user_id"
  ```
- Inline `table=path` syntax:
  ```bash
  csvql --file users=users.csv --file orders=orders.csv "SELECT users.name, orders.total FROM users JOIN orders ON users.id = orders.user_id"
  ```
- Watch mode:
  ```bash
  csvql watch --file users.csv "SELECT count(*) FROM users"
  csvql watch --interval 2s --once --file users=users.csv --file orders=orders.csv "SELECT users.name, orders.total FROM users JOIN orders ON users.id = orders.user_id"
  ```
- AI question-to-SQL:
  ```bash
  CSVQL_AI_API_KEY=... csvql ask --file users.csv --question "active user names"
  CSVQL_AI_API_KEY=... csvql ask --file users.csv --question "active users older than 30" --format json
  CSVQL_AI_API_KEY=... csvql ask --file users.csv --question "active users older than 30" --dry-run
  ```
- AI config:
  - `CSVQL_AI_API_KEY` required
  - `CSVQL_AI_ENDPOINT` optional (defaults to `https://api.openai.com/v1/chat/completions`)
  - `CSVQL_AI_MODEL` optional (defaults to `gpt-4o-mini`)
- stdin only:
  ```bash
  cat users.csv | csvql "SELECT count(*) FROM stdin"
  ```
- stdin + file join:
  ```bash
  cat users.csv | csvql --file orders.csv --table o --format json "SELECT stdin.name, o.total FROM stdin JOIN o ON stdin.id = o.user_id"
  ```
- Saved queries and history:
  ```bash
  csvql save active-users "SELECT name FROM users WHERE active = 1"
  csvql list
  csvql show active-users
  csvql run active-users --file users=users.csv --format json
  csvql --no-history --file users.csv "SELECT count(*) FROM users"
  ```
- Local artifacts:
  - `.csvql` stores named queries as JSON in the current working directory.
  - `.csvql_history` appends successful ad-hoc query metadata as JSONL (`timestamp`, `sql`, `format`, `tables`).
  - No row values or sample data are written to `.csvql_history`.
- Interactive session:
  - `csvql tui` starts a deterministic line-oriented session.
  - `csvql tui --dir DIR` lists supported `.csv`, `.tsv`, `.psv`, and `.txt` files in deterministic sorted order with normalized table names.
  - Supported commands:
    - `help` (print commands)
    - `files` (re-list supported files)
    - `use NUMBER|PATH` (select a file; relative paths prefer `--dir`)
    - `sql SELECT ...` (set query)
    - `format table|csv|tsv|json|markdown` (set result format)
    - `run` (execute SQL)
  - `schema` (inspect selected file schema)
  - `quit` (exit)

- MCP stdio mode:
  - `csvql mcp` starts a line-delimited JSON-RPC 2.0 server with deterministic MCP tools.

  Example script:
  ```bash
  cat <<'EOF' | csvql mcp
  {"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}
  {"jsonrpc":"2.0","id":2,"method":"tools/list"}
  {"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"csvql_query","arguments":{"path":"users.csv","sql":"SELECT name FROM users ORDER BY id","format":"json"}}}
  {"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"csvql_schema","arguments":{"path":"users.csv","table":"users","format":"json"}}}
  EOF
  ```

## MCP mode safety notes

- MCP tools accept explicit file specs only; stdin sources are not supported.
- MCP tools reject watch loops and other non-query AI/provider operations.
- MCP mode runs queries with read-only SQL validation and does not write `.csvql` or `.csvql_history`.
- MCP JSON-RPC errors are returned per request line; each input line gets one response line.

- Output format examples:
  ```bash
  csvql --format json --file data.csv "SELECT * FROM data ORDER BY created_at DESC"
  csvql --format csv --file data.csv "SELECT * FROM data"
  csvql --format tsv --file data.tsv "SELECT * FROM data"
  csvql --format markdown --file data.csv "SELECT * FROM data"
  ```
- Schema preview examples:
  ```bash
  csvql schema --file users.csv
  csvql schema --file users.csv --sample 10
  cat users.csv | csvql schema --format json
  cat users.csv | csvql schema --sample 0
  csvql schema --file users=users.csv --file orders=orders.csv --format json
  ```
- Human-readable schema output:
  ```text
  $ csvql schema --file users.csv
  table: users
  row_count: 3
  delimiter: ,
  columns:
    - id: INTEGER
    - name: TEXT
    - city: TEXT
  sample_rows:
    - [1,"Alice","Boston"]
    - [2,"Bob","Denver"]
    - [3,"Carol","Boulder"]
  ```
- JSON schema output:
  ```json
  [
    {
      "table_name": "users",
      "row_count": 5,
      "delimiter": ",",
      "columns": [
        {
          "name": "id",
          "type": "INTEGER"
        },
        {
          "name": "name",
          "type": "TEXT"
        },
        {
          "name": "city",
          "type": "TEXT"
        }
      ],
      "sample_rows": [
        [1, "Alice", "Boston"],
        [2, "Bob", "Denver"],
        [3, "Carol", "Boulder"],
        [4, "Dennis", "Chicago"]
      ]
    }
  ]
  ```
- Version:
  ```bash
  csvql --version
  csvql version
  ```

## Supported formats

- `table` (default): terminal aligned table output (query mode) or schema summaries for `schema`
- `csv`: CSV output
- `tsv`: tab-separated output
- `json`: JSON array
- `markdown`: markdown table

## Validation and local release checks

From the repo root:

- `go mod tidy`
- `gofmt -w cmd internal`
- `go test ./...`
- `go vet ./...`
- `go test -race ./...`
- `go test -cover ./...`
- `go build -o /tmp/csvql-preprod/csvql ./cmd/csvql`
- `git diff --check`
- `make validate`

## Limitations

- Watch mode is command-line explicit-file-only and does not support stdin-only watch sources.
- Watch mode uses stdlib polling with `--interval` (default `1s`) and `--once` for deterministic single execution.
- Watch mode is deterministic and avoids writing `.csvql` or `.csvql_history`.
- `ask` mode is opt-in via `CSVQL_AI_API_KEY` and never writes `.csvql` or `.csvql_history`.
- AI workflows, cloud integrations, and package publishing remain out of scope.
- Saved queries and local history are persisted only as local `.csvql` and `.csvql_history` files in the current directory.
- `csvql tui` does not write `.csvql` or `.csvql_history`.
- Scope is v0.1 query execution, schema preview, and output formatting.
- Error messages are concise; stdin-only mode with no data prints a usage-oriented error.

## License

Licensed under the MIT License. See [LICENSE](LICENSE).
