package taskpack

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	_ "modernc.org/sqlite" // the "sqlite" driver, pure Go
)

// file is the file of p at path.
func (p Package) file(path string) File {
	for _, f := range p.Files {
		if f.Path == path {
			return f
		}
	}
	return File{}
}

// build builds a database of each of p's data sources named, holding its
// table, reading their data from root, and returns the URI each is opened by.
// The databases are in the process's memory, each by a name made for the task
// alone, by which another connection of the process finds it: none is built
// where others may read or change it, shared between tasks, or left behind,
// and each task builds its own from the data it checked. A database lasts
// while a connection has it open; build's own are closed by close, once the
// databases are attached elsewhere. Building stops once ctx ends.
func build(ctx context.Context, root *os.Root, p Package, sources []string) (uris map[string]string, close func() error, err error) {
	var builders []*sql.DB
	close = func() error {
		var errs []error
		for _, db := range builders {
			errs = append(errs, db.Close())
		}
		return errors.Join(errs...)
	}
	uris = map[string]string{}
	for _, s := range p.DataSources {
		if !slices.Contains(sources, s.Name) {
			continue
		}
		uri := "file:/taskpack-" + rand.Text() + "?vfs=memdb"
		db, err := sql.Open("sqlite", uri)
		if err != nil {
			return nil, nil, errors.Join(err, close())
		}
		builders = append(builders, db)
		if err := fill(ctx, db, root, p.file(s.Path), s); err != nil {
			return nil, nil, errors.Join(fmt.Errorf("taskpack: %s: %s: %w", p.Name, s.Path, err), close())
		}
		uris[s.Name] = uri
	}
	return uris, close, nil
}

// fill loads data source s, in file f of root, into a table of its name in
// the empty database db, refusing it unless it has the rows its metadata
// says.
func fill(ctx context.Context, db *sql.DB, root *os.Root, f File, s Source) error {
	rows, err := loadSource(ctx, db, root, f, s.Name)
	if err == nil && rows != s.Rows {
		// Tasks are told of a source by its metadata.
		err = fmt.Errorf("%d rows, the metadata says %d", rows, s.Rows)
	}
	return err
}

// loadSource reads data source file f of root into a new table, and says how
// many rows it has. The file was checked with the package, but may have
// changed since: what is loaded is checked again, as it is read, and refused
// unless it is f.
func loadSource(ctx context.Context, db *sql.DB, root *os.Root, f File, table string) (int, error) {
	in, err := root.Open(filepath.FromSlash(f.Path))
	if err != nil {
		return 0, err
	}
	defer in.Close()
	h := sha256.New()
	until := readerUntil{ctx, in}
	r := io.TeeReader(until, h)
	var (
		columns []column
		rows    [][]any
	)
	switch strings.ToLower(path.Ext(f.Path)) {
	case ".csv":
		columns, rows, err = readCSV(ctx, r)
	case ".json":
		columns, rows, err = readJSON(ctx, r)
	default:
		return 0, fmt.Errorf("no loader for %s files", path.Ext(f.Path))
	}
	if err != nil {
		return 0, err
	}
	if _, err := io.Copy(h, until); err != nil { // what follows what was read
		return 0, err
	}
	n, err := in.Seek(0, io.SeekCurrent)
	if err != nil {
		return 0, err
	}
	if err := matches(n, h.Sum(nil), f); err != nil {
		return 0, fmt.Errorf("changed since it was checked: %w", err)
	}
	return len(rows), insert(ctx, db, table, columns, rows)
}

// readerUntil reads from r until ctx ends.
type readerUntil struct {
	ctx context.Context
	r   io.Reader
}

func (u readerUntil) Read(b []byte) (int, error) {
	if err := u.ctx.Err(); err != nil {
		return 0, err
	}
	return u.r.Read(b)
}

// columnNames are the columns named as a source names them, made each a
// name of its own as SQLite tells names apart, regardless of case: one with
// no name is called unnamed_ and its position; of those named alike, the
// first keeps its name and each later one has a number after it, the least
// from 2 up that no column is named.
func columnNames(names []string) []string {
	out := make([]string, len(names))
	taken := map[string]bool{}
	for i, n := range names {
		if n == "" {
			n = fmt.Sprintf("unnamed_%d", i)
		}
		out[i] = n
		taken[strings.ToLower(n)] = true
	}
	first := map[string]bool{}
	for i, n := range out {
		key := strings.ToLower(n)
		if !first[key] {
			first[key] = true
			continue
		}
		for k := 2; ; k++ {
			if candidate := fmt.Sprintf("%s_%d", n, k); !taken[strings.ToLower(candidate)] {
				out[i] = candidate
				taken[strings.ToLower(candidate)] = true
				break
			}
		}
	}
	return out
}

// column is a column of a table and its SQLite type.
type column struct{ name, kind string }

// readCSV reads a CSV file with a header row. A column whose values are all
// whole numbers is INTEGER, all numbers REAL, all true or false INTEGER 1 or 0
// (as in JSON sources), anything else TEXT; an empty value is NULL. A number
// is a plain decimal, such as -7, 0.5 or 2.5E-3: a code with leading zeros
// such as 0742 is text, as are Go's other ways of writing numbers and the
// words for infinity and not-a-number. A column without a name, such as the
// index a data frame was saved with, is called unnamed_ and its position.
// Once ctx ends, it reads and converts no further.
func readCSV(ctx context.Context, in io.Reader) ([]column, [][]any, error) {
	// Spreadsheets save CSV with a byte order mark: it is not the first
	// column's name, nor its quote's start.
	b := bufio.NewReader(in)
	if mark, _ := b.Peek(len(byteOrderMark)); string(mark) == byteOrderMark {
		b.Discard(len(byteOrderMark))
	}
	r := csv.NewReader(b)
	header, err := r.Read()
	if err != nil {
		return nil, nil, err
	}
	var records [][]string
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, err
		}
		records = append(records, rec)
	}
	// One after a blank line is not seen at the start, and reaches the
	// first column's name.
	header[0] = strings.TrimPrefix(header[0], byteOrderMark)
	names := make([]string, len(header))
	for i, h := range header {
		names[i] = strings.TrimSpace(h)
	}
	names = columnNames(names)
	columns := make([]column, len(header))
	for i := range header {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		columns[i] = column{name: names[i], kind: csvKind(records, i)}
	}
	rows := make([][]any, len(records))
	for n, rec := range records {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		row := make([]any, len(header))
		for i, v := range rec {
			row[i] = csvValue(v, columns[i].kind)
		}
		rows[n] = row
	}
	return columns, rows, nil
}

// byteOrderMark is UTF-8's.
const byteOrderMark = "\ufeff"

// boolean is the kind of a CSV column of true and false, stored as INTEGER.
const boolean = "BOOLEAN"

func csvKind(records [][]string, i int) string {
	kind := ""
	for _, rec := range records {
		v := rec[i]
		if v == "" {
			continue
		}
		this := "TEXT"
		switch {
		case wholeNumber.MatchString(v):
			this = "INTEGER"
			if _, err := strconv.ParseInt(v, 10, 64); err != nil {
				this = "REAL" // past what an INTEGER holds, as JSON's numbers are
			}
		case decimalNumber.MatchString(v):
			this = "REAL"
		default:
			if _, ok := truth(v); ok {
				this = boolean
			}
		}
		kind = merge(kind, this)
		if kind == "TEXT" {
			return kind
		}
	}
	if kind == "" {
		return "INTEGER" // nothing but empty values
	}
	return kind
}

// Plain decimals: a sign, digits without leading zeros, then for REAL a
// fraction or an exponent.
var (
	wholeNumber   = regexp.MustCompile(`^[+-]?(0|[1-9][0-9]*)$`)
	decimalNumber = regexp.MustCompile(`^[+-]?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)
)

// merge is the kind of a column that holds values of kind and of this: whole
// numbers and numbers are numbers; any other two differ, and are text.
func merge(kind, this string) string {
	switch {
	case kind == "" || kind == this:
		return this
	case (kind == "INTEGER" && this == "REAL") || (kind == "REAL" && this == "INTEGER"):
		return "REAL"
	}
	return "TEXT"
}

// truth reads the words CSV files spell true and false with.
func truth(v string) (int64, bool) {
	switch v {
	case "True", "true", "TRUE":
		return 1, true
	case "False", "false", "FALSE":
		return 0, true
	}
	return 0, false
}

func csvValue(v, kind string) any {
	if v == "" {
		return nil
	}
	switch kind {
	case "INTEGER":
		n, _ := strconv.ParseInt(v, 10, 64)
		return n
	case "REAL":
		x, _ := strconv.ParseFloat(v, 64)
		return x
	case boolean:
		n, _ := truth(v)
		return n
	}
	return v
}

// readJSON reads a JSON array of objects: its columns are the objects' keys,
// in the order they first appear. Arrays and objects are kept as JSON text,
// to be read with SQLite's JSON functions; true and false become 1 and 0.
// Once ctx ends, it reads and converts no further.
func readJSON(ctx context.Context, in io.Reader) ([]column, [][]any, error) {
	dec := json.NewDecoder(in)
	dec.UseNumber()
	notObjects := errors.New("want a JSON array of objects")
	// What is read is told apart from failing to read it, as when the
	// context it is read until ends.
	if t, err := dec.Token(); err != nil {
		return nil, nil, err
	} else if t != json.Delim('[') {
		return nil, nil, notObjects
	}
	var names []string
	kinds := map[string]string{}
	var objects []map[string]any
	for dec.More() {
		// Read key by key: a map would lose the order the keys come in.
		if t, err := dec.Token(); err != nil {
			return nil, nil, err
		} else if t != json.Delim('{') {
			return nil, nil, notObjects
		}
		obj := map[string]any{}
		for dec.More() {
			t, err := dec.Token()
			if err != nil {
				return nil, nil, err
			}
			key := t.(string)
			var v any
			if err := dec.Decode(&v); err != nil {
				return nil, nil, err
			}
			if _, seen := kinds[key]; !seen {
				names = append(names, key)
			}
			kinds[key] = jsonKind(kinds[key], v)
			obj[key] = v
		}
		if _, err := dec.Token(); err != nil { // the object's }
			return nil, nil, err
		}
		objects = append(objects, obj)
	}
	if _, err := dec.Token(); err != nil { // the array's ]
		return nil, nil, err
	}
	if len(names) == 0 {
		return nil, nil, errors.New("no columns: no object in it has a key")
	}
	columnNamed := columnNames(names)
	columns := make([]column, len(names))
	for i, n := range names {
		kind := kinds[n]
		if kind == "" {
			kind = "INTEGER" // nothing but nulls
		}
		columns[i] = column{name: columnNamed[i], kind: kind}
	}
	rows := make([][]any, len(objects))
	for n, obj := range objects {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		row := make([]any, len(names))
		for i, name := range names {
			row[i] = jsonValue(obj[name])
		}
		rows[n] = row
	}
	return columns, rows, nil
}

func jsonKind(kind string, v any) string {
	var this string
	switch x := v.(type) {
	case nil:
		return kind
	case bool:
		this = "INTEGER"
	case json.Number:
		if _, err := x.Int64(); err == nil {
			this = "INTEGER"
		} else {
			this = "REAL"
		}
	default:
		this = "TEXT"
	}
	return merge(kind, this)
}

func jsonValue(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case bool:
		if x {
			return int64(1)
		}
		return int64(0)
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return n
		}
		f, _ := x.Float64()
		return f
	case string:
		return x
	}
	data, _ := json.Marshal(v)
	return string(data)
}

// insert creates table with columns and fills it with rows, in one
// transaction.
func insert(ctx context.Context, db *sql.DB, table string, columns []column, rows [][]any) error {
	defs := make([]string, len(columns))
	marks := make([]string, len(columns))
	for i, c := range columns {
		kind := c.kind
		if kind == boolean {
			kind = "INTEGER"
		}
		defs[i] = ident(c.name) + " " + kind
		marks[i] = "?"
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("CREATE TABLE %s (%s)", ident(table), strings.Join(defs, ", "))); err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, fmt.Sprintf("INSERT INTO %s VALUES (%s)", ident(table), strings.Join(marks, ", ")))
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, row := range rows {
		if _, err := stmt.ExecContext(ctx, row...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ident quotes an SQL identifier.
func ident(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }
