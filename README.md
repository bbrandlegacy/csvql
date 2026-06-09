# csvql

`csvql` is a tiny Go CLI that loads CSV/TSV/pipe/semicolon-delimited files (and stdin streams) into an in-memory SQLite database so you can run SQL directly from the terminal.

## Install / Build

```bash
go install github.com/bbrandlegacy/csvql/cmd/csvql@latest
# or

go build -o csvql ./cmd/csvql
```

## Usage

```bash
csvql [--file path] [--table name] [--format table|csv|json|tsv|markdown] "SQL_QUERY"
```

Use `--file` to load a local file, or pipe data into stdin.

## MVP examples

```bash
csvql --file data.csv "SELECT * FROM data WHERE age > 30"
cat users.csv | csvql "SELECT count(*) AS count FROM stdin"
printf 'name\tage\nAlice\t31\nBob\t29\n' | csvql --format tsv "SELECT * FROM stdin WHERE age > 30"
cat orders.tsv | csvql --format json "SELECT status, sum(total) FROM stdin GROUP BY status"
csvql --format markdown --file data.csv "SELECT * FROM data ORDER BY created_at DESC LIMIT 5"
```

## Supported output formats

- `table` (default): aligned terminal table
- `csv`: CSV output
- `tsv`: tab-separated output
- `json`: JSON array of objects
- `markdown`: markdown table

## Error behavior

- `csvql` exits non-zero with concise errors when required input is missing.
- `--version` prints the binary version.

```bash
csvql --version
```
