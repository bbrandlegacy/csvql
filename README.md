# Research: csvql — SQL Queries on CSV Files CLI

**Date:** 2026-06-08
**Status:** BMAD-ready product brief input
**Category:** Developer Tool / Data Tool

---

## Problem

Developers and data people constantly need to query CSV files. Options today:
- Import into a database (too heavy)
- Use Excel/Sheets (not CLI, not scriptable)
- Write Python/pandas (requires environment setup)
- `awk`/`grep` (not SQL, not learnable)

Nobody wants to spin up Postgres to run `SELECT count(*) FROM users.csv WHERE country='US'`. There's no dominant, beautiful, Go-binary-distributed CLI that makes this zero-friction.

---

## Existing Competition

### csvq
- **Language:** Go
- **GitHub:** github.com/mithrandie/csvq
- **Stars:** High (thousands)
- **Features:** Full SQL (SELECT/JOIN/GROUP BY/ORDER BY/HAVING), CSV/TSV/JSON/JSONL input, multiple output formats (CSV/JSON/TSV/ASCII table/Markdown), streaming for large files
- **Limitations:** No TUI, pure CLI flags, no interactive mode, no data preview
- **Status:** Active 2025

### q (text as table)
- **Language:** Python
- **GitHub:** github.com/harelba/q
- **Stars:** 1k+
- **Features:** Quick SQL on delimited files, JOINs, SQLite dialect, column type inference
- **Limitations:** Python dependency required, no binary distribution, slow startup
- **Status:** Active

### trdsql
- **Language:** Go
- **GitHub:** github.com/noborus/trdsql
- **Features:** CSV/LTSV/JSON/YAML input, SQLite backend, 7+ output formats, streaming
- **Limitations:** Less known, no TUI, complex flags
- **Status:** Active

### DuckDB CLI
- **Language:** C++
- **GitHub:** github.com/duckdb/duckdb
- **Stars:** Very high
- **Features:** Columnar processing, extremely fast, PostgreSQL SQL dialect, S3/Parquet support, window functions, CTEs
- **Limitations:** Heavy install footprint, not a single Go binary, overkill for simple CSV queries
- **Status:** Very active, exploding in popularity 2024-2025
- **Note:** This is the 800lb gorilla — but it's a database engine, not a focused CSV tool

### textql
- **Language:** Go
- **GitHub:** github.com/dinedal/textql
- **Features:** CSV to SQLite, full SQL, JOINs across files
- **Limitations:** Creates intermediate database files, limited output formats, less active
- **Status:** Maintained but not actively developed

### sqlite-utils
- **Language:** Python
- **GitHub:** github.com/simonw/sqlite-utils
- **Stars:** High
- **Features:** CSV → SQLite, complex queries, plugin system, multiple output formats
- **Limitations:** Python required, not a Go binary
- **Status:** Active, good ecosystem

### usql
- **Language:** Go
- **GitHub:** github.com/xo/usql
- **Features:** Universal SQL CLI for 20+ database backends including CSV
- **Limitations:** CSV is secondary use case, complex setup
- **Status:** Active

---

## Feature Comparison Matrix

| Tool | Language | Single Binary | TUI | JOINs | Output Formats | Speed |
|------|----------|---------------|-----|-------|----------------|-------|
| **csvql (proposed)** | Go | Yes | Yes | Yes | Many | Fast |
| csvq | Go | Yes | No | Yes | 6+ | Good |
| DuckDB | C++ | No | No | Yes | 5+ | Fastest |
| q | Python | No | No | Yes | 3 | Slow |
| trdsql | Go | Yes | No | Yes | 7+ | Good |
| textql | Go | Yes | No | Yes | Limited | Good |
| sqlite-utils | Python | No | No | Yes | 4 | OK |

---

## The Gap

**Nobody has built the "DuckDB with a beautiful TUI and zero install friction."**

DuckDB wins on power but loses on UX and distribution. csvq wins on Go binary but has no interactive mode. None have a TUI that lets you:
- Browse CSV file structure before writing queries
- Preview results as you type
- Save/replay queries
- Join files visually

---

## Proposed Tool: `csvql`

### Core Vision
Single Go binary. SQL on any CSV/TSV/JSON file. TUI for interactive exploration. No install beyond `go install` or `brew install`.

### Key Features

**Core (v0.1)**
- `csvql "SELECT * FROM file.csv WHERE age > 30"` — direct query
- `csvql --file data.csv` — interactive mode
- Auto-detect delimiter (comma, tab, pipe, semicolon)
- Column type inference (string, int, float, date, bool)
- Output formats: table (pretty), CSV, JSON, TSV, Markdown
- JOIN across multiple files: `csvql "SELECT a.name, b.salary FROM a.csv a JOIN b.csv b ON a.id = b.id"`
- Pipe support: `cat data.csv | csvql "SELECT count(*) FROM stdin"`

**TUI (v0.2)**
- File browser — pick CSV to query
- Schema viewer — show columns, types, sample values
- Query editor with syntax highlighting
- Results pane with scrollable table
- Query history
- Export results to file

**Power Features (v0.3)**
- Computed columns: `SELECT price * quantity AS total FROM orders.csv`
- Aggregate functions: SUM, AVG, COUNT, MIN, MAX, STDEV
- Window functions (basic)
- Subqueries
- CASE statements
- Save named queries to `.csvql` config file
- Watch mode: re-run query when file changes

**AI Integration (v1.0)**
- `csvql ask "how many users signed up last month?" --file users.csv` — natural language to SQL via LLM
- `csvql describe --file data.csv` — AI summarizes what's in the file
- MCP server mode — AI agents can query CSV files safely

### SQL Dialect
Use DuckDB's Go bindings (`go-duckdb`) or SQLite (`modernc.org/sqlite` — pure Go, no CGo). SQLite is easier to distribute, DuckDB is faster for large files. Offer both via flag or auto-select based on file size.

### Differentiators vs Competition
1. **TUI** — no competitor has interactive exploration mode
2. **Single Go binary** — no Python, no DuckDB install
3. **AI natural language mode** — nobody has this in a CSV tool yet
4. **Watch mode** — live re-query on file change (devs love this for log analysis)
5. **`.csvql` saved queries** — reproducible, shareable query files

---

## Target Users
- Developers debugging production data exports
- Data analysts who live in terminal
- DevOps engineers querying log CSVs
- Anyone who gets sent a CSV and needs to answer a question fast

---

## Monetization Path
- Free / MIT core
- Pro: AI natural language mode (requires API key or subscription), cloud file support (S3/GCS), scheduled queries
- Team: shared query library, audit log

---

## Build Order
1. Core SQL engine (csvq or DuckDB binding) + basic CLI — Week 1
2. Output formats + JOIN support — Week 1
3. TUI browser + schema viewer — Week 2-3
4. Query history + saved queries — Week 3
5. AI natural language mode — Week 4
6. Watch mode + pipe support — Week 4

---

## Risks
- DuckDB (C++) is eating this space fast — Go binding (`go-duckdb`) exists but requires CGo, complicates single-binary distribution
- **Mitigation:** Start with SQLite (pure Go), add DuckDB as optional backend later
- csvq already does most of v0.1 — differentiation must come from TUI + AI features

---

## Resume / Portfolio Signal
- SQL parsing and execution engine knowledge
- TUI complexity (multi-pane, query editor)
- AI integration (natural language → SQL)
- Data tooling familiarity (attractive to data engineering roles)
