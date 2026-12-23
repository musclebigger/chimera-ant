package taskpack

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"modernc.org/sqlite"
)

// Grant is what a task may read of a package: the data sources it names, and
// only those. The package's documents are every task's to read; a data
// source's dictionary is read with the source.
type Grant struct {
	Sources []string
}

// ErrNotGranted is what a query that reads anything but the granted data
// sources fails with, as does one that writes or changes anything.
var ErrNotGranted = errors.New("only reading the data sources granted to the task is allowed")

// ErrQuotaUsed is what a query fails with once the task has run as many as the
// package's compute allows.
var ErrQuotaUsed = errors.New("the task has run all the queries its compute allows")

// Env is a package open for one task: the data sources it is granted, which
// it queries read-only where the data lives, within the package's compute.
type Env struct {
	dir     string
	pkg     Package
	grant   map[string]bool
	sources string // what Sources says, known when the database opens
	db      *sql.DB
	conn    *sql.Conn

	mu      sync.Mutex
	queries int  // run so far
	denied  bool // whether the authorizer refused something of the query running
}

// Open opens the package in dir for a task granted grant: it checks every file
// of the package against the manifest, builds the database if it is not
// there, and opens it so that the task can read the granted data sources and
// nothing else, as SQLite itself enforces.
func Open(ctx context.Context, dir string, grant Grant) (*Env, error) {
	p, err := Load(dir)
	if err != nil {
		return nil, err
	}
	granted, err := p.granted(grant)
	if err != nil {
		return nil, err
	}
	if err := p.verify(dir); err != nil {
		return nil, err
	}
	path, err := build(dir, p)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", readOnly(path))
	if err != nil {
		return nil, err
	}
	e := &Env{dir: dir, pkg: p, grant: granted, db: db}
	if err := e.open(ctx); err != nil {
		return nil, errors.Join(err, e.Close())
	}
	return e, nil
}

// granted is the set of data sources grant names, all of them p's.
func (p Package) granted(grant Grant) (map[string]bool, error) {
	if len(grant.Sources) == 0 {
		return nil, fmt.Errorf("taskpack: %s: the grant names no data source", p.Name)
	}
	set := map[string]bool{}
	for _, name := range grant.Sources {
		if !slices.ContainsFunc(p.DataSources, func(s Source) bool { return s.Name == name }) {
			return nil, fmt.Errorf("taskpack: %s: the grant names %q, which is not one of its data sources", p.Name, name)
		}
		set[name] = true
	}
	return set, nil
}

// open takes the one connection queries run on, describes the granted
// sources while it still may, then makes the connection refuse writes and
// let a statement read nothing but the granted tables.
func (e *Env) open(ctx context.Context) error {
	e.db.SetMaxOpenConns(1)
	conn, err := e.db.Conn(ctx)
	if err != nil {
		return err
	}
	e.conn = conn
	if _, err := conn.ExecContext(ctx, "PRAGMA query_only = ON"); err != nil {
		return err
	}
	if e.sources, err = e.describe(ctx); err != nil {
		return err
	}
	return conn.Raw(func(driver any) error {
		c, ok := driver.(sqlite.AuthorizerRegisterer)
		if !ok {
			return errors.New("taskpack: the SQLite driver cannot authorize statements")
		}
		return c.RegisterAuthorizer(e.authorize)
	})
}

// tableFunctions are the table-valued functions a query may read, as from a
// table: those over JSON text, how arrays and objects in a data source are
// read.
var tableFunctions = map[string]bool{"json_each": true, "json_tree": true}

// authorize lets a statement select, recurse, call functions and read the
// granted tables (and the JSON table-valued functions), and nothing else: no
// other table, not the schema, no pragma, no attaching a database, no write.
// What a statement makes itself, such as a common table expression, it reads
// from no database, and may read. A refusal is noted, for Query to tell.
func (e *Env) authorize(action sqlite.AuthorizerActionCode, arg1, arg2, database, _ string) sqlite.AuthorizerReturnCode {
	switch action {
	case sqlite.AuthSelect, sqlite.AuthRecursive:
		return sqlite.AuthorizerOK
	case sqlite.AuthFunction:
		if !strings.EqualFold(arg2, "load_extension") {
			return sqlite.AuthorizerOK
		}
	case sqlite.AuthRead:
		if database == "" || database == "main" && (e.grant[arg1] || tableFunctions[arg1]) {
			return sqlite.AuthorizerOK
		}
	}
	e.denied = true
	return sqlite.AuthorizerDeny
}

// Close closes the database.
func (e *Env) Close() error {
	var err error
	if e.conn != nil {
		err = e.conn.Close()
	}
	return errors.Join(err, e.db.Close())
}

// Sources describes what the task may use: the package and its task type,
// each granted data source with its table's columns, the compute it has, and
// the documents it may read.
func (e *Env) Sources() string { return e.sources }

func (e *Env) describe(ctx context.Context) (string, error) {
	p := e.pkg
	var b strings.Builder
	fmt.Fprintf(&b, "任务包：%s（任务类型：%s）\n%s\n\n", p.Name, p.TaskType, p.Summary)
	b.WriteString("## 数据源（每个数据源是一张表，用 query 工具以 SQL 查询；只列出本任务被授权的数据源）\n")
	for _, s := range p.DataSources {
		if !e.grant[s.Name] {
			continue
		}
		fmt.Fprintf(&b, "\n### 表 %s（%s，%d 行）\n%s\n", s.Name, s.Kind, s.Rows, s.Description)
		if s.Dictionary != "" {
			fmt.Fprintf(&b, "字段说明见文档 %s。\n", documentName(s.Dictionary))
		}
		rows, err := e.conn.QueryContext(ctx, "SELECT name, type FROM pragma_table_info(?)", s.Name)
		if err != nil {
			return "", err
		}
		var cols []string
		for rows.Next() {
			var name, kind string
			if err := rows.Scan(&name, &kind); err != nil {
				rows.Close()
				return "", err
			}
			cols = append(cols, name+" "+kind)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "字段：%s\n", strings.Join(cols, ", "))
	}
	b.WriteString("\n数组和对象字段存成 JSON 文本，用 json_each、json_extract 读取；true / false 一律存成 1 / 0；缺失值为 NULL。\n")
	c := p.Compute
	fmt.Fprintf(&b, "\n## 计算配额\n每条查询限时 %d 秒，最多带回 %d 行（并告知总行数）；本任务一共可以查询 %d 次。\n", c.QueryTimeoutSeconds, c.MaxRows, c.MaxQueries)
	if len(p.Parameters) > 0 {
		b.WriteString("\n## 任务参数\n")
		for _, name := range sortedKeys(p.Parameters) {
			fmt.Fprintf(&b, "- %s：%v\n", name, p.Parameters[name])
		}
	}
	b.WriteString("\n## 文档（用 read_document 读取）\n")
	for _, d := range e.documents() {
		fmt.Fprintf(&b, "- %s：%s\n", d.name, d.description)
	}
	return b.String(), nil
}

// Query runs one statement that reads the granted data sources, and returns
// its columns and up to the package's max_rows rows as tab-separated text,
// then how many rows there were in all. It counts against the task's
// queries, and runs no longer than the package's query timeout.
func (e *Env) Query(ctx context.Context, query string) (string, error) {
	q := strings.TrimSpace(query)
	q = strings.TrimSpace(strings.TrimSuffix(q, ";"))
	switch {
	case q == "":
		return "", errors.New("the query is empty")
	case strings.Contains(q, ";"):
		return "", errors.New("only one statement is allowed")
	}
	c := e.pkg.Compute
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.queries >= c.MaxQueries {
		return "", fmt.Errorf("%w (%d)", ErrQuotaUsed, c.MaxQueries)
	}
	e.queries++
	timeout := time.Duration(c.QueryTimeoutSeconds) * time.Second
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	e.denied = false
	out, err := e.run(ctx, q, c.MaxRows)
	switch {
	case e.denied:
		return "", fmt.Errorf("%w: %v", ErrNotGranted, err)
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return "", fmt.Errorf("the query ran longer than %s", timeout)
	}
	return out, err
}

func (e *Env) run(ctx context.Context, q string, maxRows int) (string, error) {
	rows, err := e.conn.QueryContext(ctx, q)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString(strings.Join(cols, "\t"))
	b.WriteByte('\n')
	values := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range values {
		ptrs[i] = &values[i]
	}
	total := 0
	for rows.Next() {
		total++
		if total > maxRows {
			continue
		}
		if err := rows.Scan(ptrs...); err != nil {
			return "", err
		}
		cells := make([]string, len(values))
		for i, v := range values {
			cells[i] = cell(v)
		}
		b.WriteString(strings.Join(cells, "\t"))
		b.WriteByte('\n')
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if total > maxRows {
		fmt.Fprintf(&b, "（共 %d 行，只返回前 %d 行：请用聚合、过滤或 LIMIT 缩小结果）\n", total, maxRows)
	} else {
		fmt.Fprintf(&b, "（共 %d 行）\n", total)
	}
	return b.String(), nil
}

// Document returns the text of the document named name: one of the package's
// documents, or the dictionary of a granted data source.
func (e *Env) Document(name string) (string, error) {
	docs := e.documents()
	for _, d := range docs {
		if d.name == name {
			data, err := os.ReadFile(filepath.Join(e.dir, filepath.FromSlash(d.path)))
			return string(data), err
		}
	}
	names := make([]string, len(docs))
	for i, d := range docs {
		names[i] = d.name
	}
	return "", fmt.Errorf("no document %q; the documents are %s", name, strings.Join(names, ", "))
}

type document struct{ name, path, description string }

// documents are the package's documents and the dictionaries of the granted
// data sources, each named by its file name without the extension.
func (e *Env) documents() []document {
	var out []document
	for _, d := range e.pkg.Documents {
		out = append(out, document{documentName(d.Path), d.Path, d.Description})
	}
	for _, s := range e.pkg.DataSources {
		if s.Dictionary != "" && e.grant[s.Name] {
			out = append(out, document{documentName(s.Dictionary), s.Dictionary, "表 " + s.Name + " 的字段说明"})
		}
	}
	return out
}

func documentName(path string) string {
	base := filepath.Base(filepath.FromSlash(path))
	return strings.TrimSuffix(base, filepath.Ext(base))
}

func cell(v any) string {
	switch x := v.(type) {
	case nil:
		return "NULL"
	case []byte:
		return string(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return strings.ReplaceAll(strings.ReplaceAll(fmt.Sprint(v), "\t", " "), "\n", " ")
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
