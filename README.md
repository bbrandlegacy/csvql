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
csvql [--file path | --file table=path] [--table name]... [--format table|csv|json|tsv|markdown] "SQL_QUERY"
```

Use `--file` to load local files, optionally with `table=path` to set table names inline, or pipe data into stdin.

## MVP examples

```bash
csvql --file data.csv "SELECT * FROM data WHERE age > 30"
csvql --file users.csv --file orders.csv "SELECT users.name, orders.total FROM users JOIN orders ON users.id = orders.user_id"
csvql --file users.csv --table u --file orders.csv --table o "SELECT u.name, o.total FROM u JOIN o ON u.id = o.user_id"
csvql --file u=users.csv --file o=orders.csv "SELECT u.name, o.total FROM u JOIN o ON u.id = o.user_id"
cat users.csv | csvql "SELECT count(*) AS count FROM stdin"
printf 'name\tage\nAlice\t31\nBob\t29\n' | csvql --format tsv "SELECT * FROM stdin WHERE age > 30"
cat orders.tsv | csvql --format json "SELECT status, sum(total) FROM stdin GROUP BY status"
cat users.csv | csvql --file orders.csv "SELECT stdin.name, orders.total FROM stdin JOIN orders ON stdin.id = orders.user_id"
csvql --format markdown --file data.csv "SELECT * FROM data ORDER BY created_at DESC LIMIT 5"
csvql --version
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
