# csvql

<p align="center">
  <strong>SQL for your CSVs, right from the terminal.</strong>
</p>

<p align="center">
  Query local CSV, TSV, pipe, and semicolon-delimited files with familiar SQL. Join files, preview schemas, save useful queries, watch changing data, ask AI for SQL, or expose safe tools over MCP.
</p>

<p align="center">
  <a href="https://github.com/bbrandlegacy/csvql/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/bbrandlegacy/csvql/actions/workflows/ci.yml/badge.svg"></a>
  <img alt="Go" src="https://img.shields.io/badge/Go-1.22+-00ADD8?logo=go&logoColor=white">
  <img alt="License" src="https://img.shields.io/badge/license-MIT-green">
  <img alt="Version" src="https://img.shields.io/badge/version-0.1.1-blue">
</p>

`csvql` is a small Go CLI for people who already know the question they want to ask, but do not want to import a spreadsheet, open a database client, or write a one-off parser first.

Give it a file and a SQL query:

```bash
csvql --file users.csv "SELECT name, city FROM users WHERE active = 1 ORDER BY name"
```

Need a join?

```bash
csvql \
  --file users=users.csv \
  --file orders=orders.csv \
  "SELECT users.name, sum(orders.total) AS spend
   FROM users
   JOIN orders ON users.id = orders.user_id
   GROUP BY users.name
   ORDER BY spend DESC"
```

## Why csvql?

- **No server to start**: files are loaded into an in-memory SQL engine per command.
- **Joins without ceremony**: pass multiple `--file` values and query across them.
- **Shell-native output**: render as aligned tables, JSON, CSV, TSV, or Markdown.
- **Friendly discovery**: inspect file schemas before writing the query.
- **Workflow memory**: save named queries and keep lightweight local query history.
- **Live iteration**: rerun queries when watched files change.
- **AI optional, not required**: ask natural-language questions using your own API key; only schema context is sent.
- **Agent-ready**: expose deterministic `csvql_schema` and `csvql_query` tools over MCP stdio.

## Install

### Latest tagged release

```bash
go install github.com/bbrandlegacy/csvql/cmd/csvql@v0.1.1
```

### Development build from main

```bash
go install github.com/bbrandlegacy/csvql/cmd/csvql@main
```

### Download a binary

Prebuilt Linux, macOS, and Windows binaries are attached to each GitHub release. Download the asset for your platform from the [latest release](https://github.com/bbrandlegacy/csvql/releases/latest), then verify it with `SHA256SUMS.txt`.

```bash
sha256sum -c SHA256SUMS.txt
```

### Build locally

```bash
git clone https://github.com/bbrandlegacy/csvql.git
cd csvql
go build -o csvql ./cmd/csvql
./csvql --version
```

After v0.1.1, install the latest tagged release with:

```bash
go install github.com/bbrandlegacy/csvql/cmd/csvql@latest
```

## Five-minute tour

Create a tiny dataset:

```bash
cat > users.csv <<'CSV'
id,name,city,active
1,Alice,Boston,1
2,Bob,Denver,0
3,Carol,Boston,1
CSV

cat > orders.csv <<'CSV'
id,user_id,total
100,1,42.50
101,1,15.00
102,3,99.00
CSV
```

Query one file:

```bash
csvql --file users.csv "SELECT name, city FROM users WHERE active = 1"
```

Join two files:

```bash
csvql --file users=users.csv --file orders=orders.csv \
  "SELECT users.name, orders.total FROM users JOIN orders ON users.id = orders.user_id"
```

Get JSON for scripts:

```bash
csvql --format json --file users.csv "SELECT name FROM users ORDER BY name"
```

Preview a schema:

```bash
csvql schema --file users.csv
```

Start an interactive session:

```bash
csvql tui --dir .
```

## Commands

```bash
csvql [--file path | --file table=path] [--table name]... [--format table|csv|json|tsv|markdown] [--no-history] "SQL_QUERY"
csvql schema [--file path | --file table=path] [--table name]... [--sample N] [--format table|json]
csvql save NAME "SQL_QUERY"
csvql list
csvql show NAME
csvql run NAME [--file path | --file table=path] [--table name]... [--format table|csv|json|tsv|markdown]
csvql watch [--file path | --file table=path] [--table name]... [--format table|csv|json|tsv|markdown] [--interval 1s] [--once] "SQL_QUERY"
csvql tui [--dir DIR]
csvql ask --file path [--file table=path] [--table name]... --question QUESTION [--format table|json|csv|tsv|markdown] [--dry-run]
csvql mcp
```

## Table naming

`csvql` normalizes table names into SQL-safe lowercase identifiers.

| Input | Registered table |
| --- | --- |
| `--file data.csv` | `data` |
| `--file orders.tsv` | `orders` |
| `--file users=people.csv` | `users` |
| piped stdin | `stdin` |

You can also pair repeated `--file` and `--table` values:

```bash
csvql --file users.csv --table u --file orders.csv --table o \
  "SELECT u.name, o.total FROM u JOIN o ON u.id = o.user_id"
```

Real paths that contain `=` still work as paths. Use `table=path` only when the left side is the table alias you want.

## Output formats

| Format | Use it for |
| --- | --- |
| `table` | human-readable terminal output, default |
| `json` | scripts, tools, APIs |
| `csv` | spreadsheet or pipeline handoff |
| `tsv` | shell-friendly delimited output |
| `markdown` | README, issue, and report snippets |

Examples:

```bash
csvql --format json --file data.csv "SELECT * FROM data ORDER BY created_at DESC"
csvql --format csv --file data.csv "SELECT * FROM data"
csvql --format markdown --file users.csv "SELECT name, city FROM users"
```

## Schema preview

Use `schema` when you have not looked at the file in a while and want column names, inferred types, row count, delimiter, and sample rows.

```bash
csvql schema --file users.csv
csvql schema --file users.csv --sample 10
csvql schema --file users=users.csv --file orders=orders.csv --format json
cat users.csv | csvql schema --format json
```

Human-readable example:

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
  - [3,"Carol","Boston"]
```

## Saved queries and history

Save useful SQL once:

```bash
csvql save active-users "SELECT name FROM users WHERE active = 1"
csvql list
csvql show active-users
csvql run active-users --file users=users.csv --format json
```

Local artifacts:

- `.csvql` stores saved query definitions as JSON in the current directory.
- `.csvql_history` stores successful ad-hoc query metadata as private JSONL (`0600`).
- History records the SQL text, selected output format, table names, and timestamp; it never records row values or sample data.
- Use `--no-history` when you do not want an ad-hoc query recorded.

## Interactive TUI mode

`csvql tui` is a deterministic, line-oriented interactive mode. It is intentionally dependency-light and works well over SSH, logs, and agent sessions.

```bash
csvql tui --dir ./data
```

Supported commands inside the session:

```text
help                         show commands
files                        list supported files
use NUMBER                   select a listed file
use PATH                     select a file by path
sql SELECT ...               set the SQL query
format table|csv|tsv|json|markdown
run                          execute the current query
schema                       inspect the selected file schema
quit                         exit
```

TUI mode supports `.csv`, `.tsv`, `.psv`, and `.txt` files and does not write `.csvql` or `.csvql_history`.

## Watch mode

Watch mode reruns a query when one or more explicit files change.

```bash
csvql watch --file users.csv "SELECT count(*) FROM users"

csvql watch --interval 2s --file users=users.csv --file orders=orders.csv \
  "SELECT users.name, orders.total FROM users JOIN orders ON users.id = orders.user_id"
```

Use `--once` for deterministic one-shot execution through the watch path:

```bash
csvql watch --once --file users.csv "SELECT count(*) FROM users"
```

Watch mode is explicit-file-only, uses stdlib polling, and avoids writing `.csvql` or `.csvql_history`.

## Ask mode: natural language to SQL

`csvql ask` can turn a question into SQL and run it against local files.

```bash
CSVQL_AI_API_KEY=... csvql ask --file users.csv --question "active users in Boston"
CSVQL_AI_API_KEY=... csvql ask --file users.csv --question "active users older than 30" --format json
CSVQL_AI_API_KEY=... csvql ask --file users.csv --question "active users older than 30" --dry-run
```

Configuration:

| Variable | Required | Default |
| --- | --- | --- |
| `CSVQL_AI_API_KEY` | yes | none |
| `CSVQL_AI_ENDPOINT` | no | `https://api.openai.com/v1/chat/completions` |
| `CSVQL_AI_MODEL` | no | `gpt-4o-mini` |

Safety notes:

- Ask mode sends schema context, not raw rows or sample rows.
- Generated SQL must be a single read-only `SELECT` or `WITH` query.
- Ask mode does not write `.csvql` or `.csvql_history`.

## MCP mode: csvql as an agent tool

`csvql mcp` starts a line-delimited JSON-RPC 2.0 server over stdio. It exposes two deterministic tools:

- `csvql_schema`: inspect file schema.
- `csvql_query`: run a read-only SQL query against explicit file specs.

Example:

```bash
cat <<'EOF' | csvql mcp
{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}
{"jsonrpc":"2.0","id":2,"method":"tools/list"}
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"csvql_query","arguments":{"path":"users.csv","sql":"SELECT name FROM users ORDER BY id","format":"json"}}}
{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"csvql_schema","arguments":{"path":"users.csv","table":"users","format":"json"}}}
EOF
```

MCP mode accepts explicit file specs only, rejects non-query provider/watch operations, uses read-only SQL validation, and does not write `.csvql` or `.csvql_history`.

## Stdin examples

```bash
cat users.csv | csvql "SELECT count(*) FROM stdin"

cat users.csv | csvql --file orders.csv --table o --format json \
  "SELECT stdin.name, o.total FROM stdin JOIN o ON stdin.id = o.user_id"
```

## Development

Run the full local validation ladder:

```bash
make validate
```

Equivalent expanded commands:

```bash
go mod tidy
gofmt -w cmd internal
go test ./...
go vet ./...
go test -race ./...
go test -cover ./...
go build -o /tmp/csvql-preprod/csvql ./cmd/csvql
git diff --check
```

## Current scope

`csvql` v0.1 focuses on local, deterministic CSV querying:

- SQL query execution over delimited local files and stdin.
- Multi-file joins with explicit table naming.
- Schema preview.
- Saved query and local history helpers.
- Watch, TUI, ask, and MCP modes.

Not yet in scope:

- Package manager formulas beyond `go install`.
- Long-running database servers.
- Cloud storage connectors.
- DuckDB-specific extensions.

## License

MIT. See [LICENSE](LICENSE).
