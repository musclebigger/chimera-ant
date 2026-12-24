package taskpack

import (
	"context"
	"crypto/rand"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// Task is what one task is given of a package. It may read the data sources
// Sources names, and only those; the package's documents are every task's to
// read, and a data source's dictionary is read with the source. Its queries
// are counted in the file Usage names, across every environment it opens,
// such as when its tool server is started again; one task is worked on in one
// environment at a time. Without Usage, they are counted in one environment
// alone.
type Task struct {
	Sources []string
	Usage   string
}

// ErrNotGranted is what a query fails with that reads anything of the
// databases but the granted data sources' tables, or writes or changes
// anything. A data source not granted is not there for the task at all: a
// query naming it fails as one naming no table does.
var ErrNotGranted = errors.New("the query reads what is not in the data sources granted to the task, or writes")

// maxSources is how many data sources one task may be granted: SQLite
// attaches at most ten databases to a connection, one a source.
const maxSources = 10

// maxValue is the largest string or blob a query may make or read: one
// larger fails as too big. A row holds at most 2000 values (SQLite's limit of
// a statement's columns), all at once, so no row takes more than 2000 such:
// 256 MiB, however a query makes them (randomblob, printf, group_concat),
// and no query exhausts the server's memory. What a query brings back is far
// less (the package's max_result_bytes); this bounds what it computes with.
// SQLite's own bound of its heap would be the plainer one, but this build of
// it does not keep the count that bound needs.
const maxValue = 128 << 10

// ErrQuotaUsed is what a query fails with once the task has run as many as the
// package's compute allows.
var ErrQuotaUsed = errors.New("the task has run all the queries its compute allows")

// Env is a package open for one task: the data sources it is granted, which
// it queries read-only where the data lives, within the package's compute.
type Env struct {
	maxArgs int      // how many arguments an SQL function takes on the connection
	root    *os.Root // the package's directory, its documents read through it
	pkg     Package
	grant   map[string]bool
	usage   string // the file the task's queries are counted in, if any
	sources string // what Sources says, known when the database opens
	db      *sql.DB
	conn    *sql.Conn

	mu      sync.Mutex
	queries int  // run in this environment, when there is no usage file
	denied  bool // whether the authorizer refused something of the query running
}

// Open opens the package in dir for task: it checks every file of the package
// against the manifest, builds the granted data sources' databases if they
// are not there, and opens them so that the task can read those sources and
// nothing else, as SQLite itself enforces: the task's connection is an empty
// database the granted sources' databases alone are attached to, read-only.
func Open(ctx context.Context, dir string, task Task) (*Env, error) {
	// Another task opening the package after its data changed builds the new
	// databases and removes the old, maybe between this one's building and
	// attaching them: then this one opens it again, on the new data.
	for tries := 1; ; tries++ {
		e, err := openOnce(ctx, dir, task)
		if errors.Is(err, errGone) && tries < 3 {
			continue
		}
		return e, err
	}
}

// errGone is what attaching a database fails with that is no longer there.
var errGone = errors.New("the database was removed before it was attached")

func openOnce(ctx context.Context, dir string, task Task) (*Env, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	e, err := openIn(ctx, root, dir, task)
	if err != nil {
		return nil, errors.Join(err, root.Close())
	}
	return e, nil
}

// openIn opens the package in dir, opened as root, for task. The environment
// it returns closes root with itself.
func openIn(ctx context.Context, root *os.Root, dir string, task Task) (*Env, error) {
	p, err := load(root, dir)
	if err != nil {
		return nil, err
	}
	granted, err := p.granted(task.Sources)
	if err != nil {
		return nil, err
	}
	if err := p.verify(root); err != nil {
		return nil, err
	}
	paths, err := build(root, dir, p, slices.Collect(maps.Keys(granted)))
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file::memory:")
	if err != nil {
		return nil, err
	}
	e := &Env{root: root, pkg: p, grant: granted, usage: task.Usage, db: db}
	if err := e.open(ctx, paths); err != nil {
		return nil, errors.Join(err, e.closeDatabase())
	}
	return e, nil
}

// granted is the set of the data sources named, all of them p's.
func (p Package) granted(sources []string) (map[string]bool, error) {
	if len(sources) == 0 {
		return nil, fmt.Errorf("taskpack: %s: the task is granted no data source", p.Name)
	}
	set := map[string]bool{}
	for _, name := range sources {
		if !slices.ContainsFunc(p.DataSources, func(s Source) bool { return s.Name == name }) {
			return nil, fmt.Errorf("taskpack: %s: the task is granted %q, which is not one of its data sources", p.Name, name)
		}
		set[name] = true
	}
	if len(set) > maxSources {
		return nil, fmt.Errorf("taskpack: %s: the task is granted %d data sources; a task is granted at most %d", p.Name, len(set), maxSources)
	}
	return set, nil
}

// open takes the one connection queries run on, attaches to it the granted
// sources' databases at paths, each as a database of the source's name,
// describes them while it still may, then makes the connection refuse writes
// and let a statement read nothing but the sources' tables.
func (e *Env) open(ctx context.Context, paths map[string]string) error {
	e.db.SetMaxOpenConns(1)
	conn, err := e.db.Conn(ctx)
	if err != nil {
		return err
	}
	e.conn = conn
	for _, name := range slices.Sorted(maps.Keys(paths)) {
		if _, err := conn.ExecContext(ctx, "ATTACH ? AS "+ident(name), databaseURI(paths[name], "ro")); err != nil {
			if _, serr := os.Stat(paths[name]); errors.Is(serr, os.ErrNotExist) {
				err = errGone
			}
			return fmt.Errorf("taskpack: attaching %s: %w", name, err)
		}
	}
	if _, err := conn.ExecContext(ctx, "PRAGMA query_only = ON"); err != nil {
		return err
	}
	// What a statement keeps of its rows while it runs (sorting them, telling
	// them apart, a common table expression made whole, what a recursion has
	// still to go through) goes to temporary files once past SQLite's cache,
	// not to memory, however many rows that is: no query holds the data in
	// the server's memory.
	if _, err := conn.ExecContext(ctx, "PRAGMA temp_store = FILE"); err != nil {
		return err
	}
	if _, err := sqlite.Limit(conn, sqlite3.SQLITE_LIMIT_LENGTH, maxValue); err != nil {
		return err
	}
	if e.maxArgs, err = sqlite.Limit(conn, sqlite3.SQLITE_LIMIT_FUNCTION_ARG, -1); err != nil {
		return err
	}
	if e.maxArgs < 4 {
		return fmt.Errorf("taskpack: SQLite takes %d arguments a function, too few to hand a query's rows over", e.maxArgs)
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
// granted sources' tables (and the JSON table-valued functions), and nothing
// else: nothing else of their databases (their schema, what they record of
// their making), no pragma, no attaching a database, no write. What a
// statement makes itself, such as a common table expression, it reads from no
// database, and may read. A refusal is noted, for Query to tell.
func (e *Env) authorize(action sqlite.AuthorizerActionCode, arg1, arg2, database, _ string) sqlite.AuthorizerReturnCode {
	switch action {
	case sqlite.AuthSelect, sqlite.AuthRecursive:
		return sqlite.AuthorizerOK
	case sqlite.AuthFunction:
		if !strings.EqualFold(arg2, "load_extension") {
			return sqlite.AuthorizerOK
		}
	case sqlite.AuthRead:
		switch {
		case database == "", // what the statement makes itself
			database == "main" && tableFunctions[arg1], // the empty database has nothing else
			e.grant[database] && arg1 == database:      // a granted source's table, in its database
			return sqlite.AuthorizerOK
		}
	}
	e.denied = true
	return sqlite.AuthorizerDeny
}

// Close closes the database and the package's directory.
func (e *Env) Close() error {
	return errors.Join(e.closeDatabase(), e.root.Close())
}

func (e *Env) closeDatabase() error {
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
		rows, err := e.conn.QueryContext(ctx, "SELECT name, type FROM pragma_table_info(?, ?)", s.Name, s.Name)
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
	fmt.Fprintf(&b, "\n## 计算配额\n每条查询限时 %d 秒，最多带回 %d 行、%d 字节（并告知总行数）；本任务一共可以查询 %d 次。\n", c.QueryTimeoutSeconds, c.MaxRows, c.MaxResultBytes, c.MaxQueries)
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
// cut at max_result_bytes, then how many rows there were in all. It counts against the task's
// queries, and runs no longer than the package's query timeout.
func (e *Env) Query(ctx context.Context, query string) (string, error) {
	n, statement, parameter := scan(query)
	switch {
	case parameter != "":
		return "", fmt.Errorf("the query names the parameter %s, but a query takes no parameters: write each value in it", parameter)
	case n == 0:
		return "", errors.New("the query is empty")
	case n > 1:
		// SQLite would run every one and bring back the last one's rows.
		return "", errors.New("only one statement is allowed")
	}
	c := e.pkg.Compute
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.take(); err != nil {
		return "", err
	}
	timeout := time.Duration(c.QueryTimeoutSeconds) * time.Second
	queryCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	e.denied = false
	out, err := e.run(queryCtx, statement, c.MaxRows, c.MaxResultBytes)
	switch {
	case err == nil:
		return out, nil // finished, however close to its end
	case e.denied:
		return "", e.refusal()
	case ctx.Err() != nil:
		return "", ctx.Err() // the caller's own end came first
	case errors.Is(queryCtx.Err(), context.DeadlineExceeded):
		return "", fmt.Errorf("the query ran longer than %s", timeout)
	}
	return "", err
}

// refusal is ErrNotGranted, saying what the task is granted.
func (e *Env) refusal() error {
	names := make([]string, 0, len(e.grant))
	for name := range e.grant {
		names = append(names, name)
	}
	slices.Sort(names)
	return fmt.Errorf("%w; the data sources granted are %s, their columns as list_sources tells", ErrNotGranted, strings.Join(names, ", "))
}

// take counts one query against the task's, refusing it once they are all
// run: in the task's usage file if it has one, so that every environment it
// opens counts them together, else in this environment.
func (e *Env) take() error {
	limit := e.pkg.Compute.MaxQueries
	if e.usage == "" {
		if e.queries >= limit {
			return fmt.Errorf("%w (%d)", ErrQuotaUsed, limit)
		}
		e.queries++
		return nil
	}
	used, err := readUsage(e.usage)
	if err != nil {
		return err
	}
	if used >= limit {
		return fmt.Errorf("%w (%d)", ErrQuotaUsed, limit)
	}
	return writeUsage(e.usage, used+1)
}

// readUsage is how many queries the usage file at path counts; none, while
// there is no such file or it is empty.
func readUsage(path string) (int, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	count := strings.TrimSpace(string(data))
	if count == "" {
		return 0, nil // made empty, as a temporary file is
	}
	n, err := strconv.Atoi(count)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("taskpack: usage file %s holds %q, not a count of queries", path, data)
	}
	return n, nil
}

// writeUsage makes the usage file at path count n, through a file of its own
// that replaces it only once written.
func writeUsage(path string, n int) error {
	part, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	_, werr := part.WriteString(strconv.Itoa(n))
	if err := errors.Join(werr, part.Close()); err != nil {
		os.Remove(part.Name())
		return err
	}
	if err := os.Rename(part.Name(), path); err != nil {
		os.Remove(part.Name())
		return err
	}
	return nil
}

// run runs statement q, bringing back what result does of its rows.
//
// The driver interrupts a statement at its context's end only while the call
// that starts it runs, so rows read one by one after the first would run on
// past the timeout. So the statement is run whole within one call: as a
// common table expression whose every row is handed, as it comes, to the
// query's result (see rowFunction), counted, and kept while there is room.
func (e *Env) run(ctx context.Context, q string, maxRows, maxBytes int) (string, error) {
	columns, err := e.columns(q)
	if err != nil {
		return "", err
	}
	if len(columns) == 0 {
		return "", errors.New("the statement brings back no rows: a query is a SELECT, WITH or VALUES")
	}
	// A row is handed over in parts, as a function takes so many arguments,
	// each told which part of how many it is.
	perCall := e.maxArgs - 3
	parts := (len(columns) + perCall - 1) / perCall
	r := &result{maxRows: maxRows, maxBytes: maxBytes, parts: parts}
	header := make([]string, len(columns))
	for i, c := range columns {
		header[i] = flat(c)
	}
	r.keep(strings.Join(header, "\t") + "\n")
	token := rand.Text()
	results.Store(token, r)
	defer results.Delete(token)
	names := make([]string, len(columns))
	for i := range columns {
		names[i] = ident(fmt.Sprintf("_c%d", i+1))
	}
	calls := make([]string, parts)
	for k := range parts {
		calls[k] = fmt.Sprintf("%s(%s, %d, %s)", rowFunction, quoteText(token), k, strings.Join(names[k*perCall:min((k+1)*perCall, len(names))], ", "))
	}
	// The statement on lines of its own: a comment ending it ends there.
	whole := fmt.Sprintf("WITH _taskpack_q(%s) AS (\n%s\n) SELECT %s FROM _taskpack_q",
		strings.Join(names, ", "), q, strings.Join(calls, ", "))
	if _, err := e.conn.ExecContext(ctx, whole); err != nil {
		return "", err
	}
	return r.text(), nil
}

// columns are the names of the columns statement q brings back, as SQLite
// prepares it, none for a statement that brings back nothing.
func (e *Env) columns(q string) ([]string, error) {
	var names []string
	err := e.conn.Raw(func(driver any) error {
		c, ok := driver.(interface {
			ColumnInfo(string) ([]sqlite.ColumnInfo, error)
		})
		if !ok {
			return errors.New("taskpack: the SQLite driver cannot describe a statement")
		}
		info, err := c.ColumnInfo(q)
		for _, col := range info {
			names = append(names, col.Name)
		}
		return err
	})
	return names, err
}

// rowFunction is the SQL function run hands a query's rows to, each with the
// token of the result they are for; no task knows another query's token.
const rowFunction = "_taskpack_row"

// results are the results of the queries running, by token.
var results sync.Map

func init() {
	// The values are read where SQLite has them, not copied: a row may hold
	// many large ones, and what is kept of them is far less (see takePart).
	sqlite.MustRegisterFunction(rowFunction, &sqlite.FunctionImpl{NArgs: -1, Scalar: takeRow, VolatileArgs: true})
}

// takeRow hands a part of a row to the result its first argument names; the
// second says which part it is.
func takeRow(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
	if len(args) > 1 {
		token, _ := args[0].(string)
		part, _ := args[1].(int64)
		if r, ok := results.Load(token); ok {
			r.(*result).takePart(int(part), args[2:])
			return nil, nil
		}
	}
	return nil, fmt.Errorf("%s is the service's own", rowFunction)
}

// result is what a query brings back: its columns' names, then up to maxRows
// of its rows, all cut at maxBytes, and how many rows there were. What it
// keeps never passes maxBytes.
type result struct {
	maxRows, maxBytes int
	b                 strings.Builder
	total             int
	cut               bool
	parts             int        // a row comes in so many parts
	row               [][]string // the parts of the row coming, by their place
	got               int        // the parts of it come so far
}

// takePart takes a part of the row coming at its place, in whatever order
// SQLite computes the parts; once it has every part, it takes the row. Of a
// row that is not to be kept nothing is read; of one that is, no more than
// the room left in the result.
func (r *result) takePart(part int, values []driver.Value) {
	if r.row == nil {
		r.row = make([][]string, r.parts)
	}
	cells := make([]string, len(values)) // the values last only this call
	if !r.cut && r.total < r.maxRows {
		room := r.maxBytes - r.b.Len()
		for i, v := range values {
			cells[i] = cellWithin(v, room+1) // one more, to tell it overflows
		}
	}
	r.row[part] = cells
	if r.got++; r.got < r.parts {
		return
	}
	var row []string
	for _, p := range r.row {
		row = append(row, p...)
	}
	r.row, r.got = nil, 0
	r.take(row)
}

// take counts a row, and keeps it while there is room.
func (r *result) take(cells []string) {
	r.total++
	if r.total > r.maxRows || r.cut {
		return // counted, not brought back
	}
	r.keep(strings.Join(cells, "\t") + "\n")
}

// keep adds line to the result, the columns' names or a row, while there is
// room, and cuts it where there is not; then nothing more is kept.
func (r *result) keep(line string) {
	if r.b.Len()+len(line) > r.maxBytes {
		// Cut, leaving room for the line the note starts on.
		r.b.WriteString(prefix(line, r.maxBytes-r.b.Len()-1))
		r.cut = true
		return
	}
	r.b.WriteString(line)
}

// text is the result as a task reads it: the columns' names and the rows
// kept, tab-separated, then how many rows there were, and whether some were
// left out.
func (r *result) text() string {
	b := &r.b
	switch {
	case r.cut:
		fmt.Fprintf(b, "\n（结果超过 %d 字节，后面的没有给出；共 %d 行：请用聚合、过滤或 LIMIT 缩小结果）\n", r.maxBytes, r.total)
	case r.total > r.maxRows:
		fmt.Fprintf(b, "（共 %d 行，只返回前 %d 行：请用聚合、过滤或 LIMIT 缩小结果）\n", r.total, r.maxRows)
	default:
		fmt.Fprintf(b, "（共 %d 行）\n", r.total)
	}
	return b.String()
}

// quoteText is s as an SQL string literal.
func quoteText(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// prefix is as much of s as n bytes hold, cut where a character begins.
func prefix(s string, n int) string {
	if n <= 0 {
		return ""
	}
	for n < len(s) && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:min(n, len(s))]
}

// Document returns the text of the document named name: one of the package's
// documents, or the dictionary of a granted data source.
func (e *Env) Document(name string) (string, error) {
	docs := e.documents()
	for _, d := range docs {
		if d.name == name {
			data, err := e.root.ReadFile(filepath.FromSlash(d.path))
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
	dictionaries := map[string]int{} // path -> its place in out
	for _, s := range e.pkg.DataSources {
		if s.Dictionary == "" || !e.grant[s.Name] {
			continue
		}
		if i, ok := dictionaries[s.Dictionary]; ok {
			// One dictionary for several sources.
			out[i].description += "、" + s.Name
			continue
		}
		dictionaries[s.Dictionary] = len(out)
		out = append(out, document{documentName(s.Dictionary), s.Dictionary, "字段说明：表 " + s.Name})
	}
	return out
}

func documentName(path string) string {
	base := filepath.Base(filepath.FromSlash(path))
	return strings.TrimSuffix(base, filepath.Ext(base))
}

// cellWithin is a value as a field of a result, cut at n bytes: a value may
// be far larger than what a result brings back.
func cellWithin(v any, n int) string {
	switch x := v.(type) {
	case []byte:
		if len(x) > n {
			x = x[:n]
		}
		return flat(string(x))
	case string:
		// SQLite's own memory, as takeRow reads it, reused once the call
		// returns: kept beyond it, as a row's part is, it is copied.
		return strings.Clone(flat(prefix(x, n)))
	}
	return prefix(cell(v), n)
}

// cell is a value as a field of a result: on one line, holding no tab.
func cell(v any) string {
	switch x := v.(type) {
	case nil:
		return "NULL"
	case []byte:
		return flat(string(x))
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return flat(fmt.Sprint(v))
}

// flat is s with its tabs and line breaks written as spaces, so that it
// stays one field of one line of a result.
var flat = strings.NewReplacer("\t", " ", "\r", " ", "\n", " ").Replace

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
