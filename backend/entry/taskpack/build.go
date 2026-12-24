package taskpack

import (
	"bufio"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	_ "modernc.org/sqlite" // the "sqlite" driver, pure Go
)

// format is the version of how data sources are loaded: a database another
// version built is built again.
const format = 6

// built is the table a source's database records what it was built from in;
// a data source's name starts with a letter, so none is named so, and a task
// reads nothing of a database but its source's table.
const built = "_taskpack"

// file is the file of p at path.
func (p Package) file(path string) File {
	for _, f := range p.Files {
		if f.Path == path {
			return f
		}
	}
	return File{}
}

// fingerprint is what source s's database is made from and checked against:
// how sources are loaded, and the source's name, file, checksum and rows.
func (p Package) fingerprint(s Source) string {
	h := sha256.New()
	fmt.Fprintf(h, "format %d\n%s %s %s %d\n", format, s.Name, s.Path, p.file(s.Path).SHA256, s.Rows)
	return hex.EncodeToString(h.Sum(nil))
}

// databaseFile is the name of source's database made from what fingerprint
// names. A source's name has no hyphen, so the names of one source's
// databases match a pattern no other source's do.
func databaseFile(source, fingerprint string) string {
	return "taskpack-" + source + "-" + fingerprint[:16] + ".sqlite"
}

// build makes sure each of p's data sources named has a database of its own,
// in the databases' directory of p's directory dir, opened as root, holding
// its table, and returns where each is. A database is named by what it is
// made from and built in a file of its own, which takes the name only once
// whole: tasks opening the package at once each find it whole or build it,
// and one still reading an older database reads on. A source's older
// databases are removed, those still open where they can be. They are made
// from the data, so they are not kept in the repository either.
//
// SQLite opens a database by its path, not through root, so the directory is
// checked to be the package's own, not a link to elsewhere; and should it be
// made one meanwhile, nothing is made or removed outside the package: files
// are made, named and removed through root, and SQLite only reads, or writes
// into a file made through root, by a name no one knows before.
func build(root *os.Root, dir string, p Package, sources []string) (map[string]string, error) {
	if err := root.Mkdir(databases, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, err
	}
	if info, err := root.Lstat(databases); err != nil || info.Mode().Type() != fs.ModeDir {
		return nil, fmt.Errorf("taskpack: %s: %s is not a directory of the package's own", p.Name, databases)
	}
	out := map[string]string{}
	for _, s := range p.DataSources {
		if !slices.Contains(sources, s.Name) {
			continue
		}
		path, err := buildSource(root, dir, p, s)
		if err != nil {
			return nil, err
		}
		out[s.Name] = path
	}
	return out, nil
}

// buildSource builds source s's database in the databases' directory of the
// package in dir, opened as root.
func buildSource(root *os.Root, dir string, p Package, s Source) (string, error) {
	want := p.fingerprint(s)
	name := databaseFile(s.Name, want)
	target := filepath.Join(dir, databases, name)
	if have, err := fingerprintOf(target); err == nil && have == want {
		return target, nil
	}
	part := filepath.Join(databases, "."+rand.Text()+".part")
	f, err := root.OpenFile(part, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", err
	}
	f.Close()
	if err := fill(filepath.Join(dir, part), root, p.file(s.Path), s, want); err != nil {
		root.Remove(part)
		return "", fmt.Errorf("taskpack: %s: %s: %w", p.Name, s.Path, err)
	}
	if err := root.Rename(part, filepath.Join(databases, name)); err != nil {
		root.Remove(part)
		// Another task built it meanwhile, and has it open.
		if have, ferr := fingerprintOf(target); ferr != nil || have != want {
			return "", err
		}
	}
	d, err := root.Open(databases)
	if err != nil {
		return "", err
	}
	entries, _ := d.ReadDir(-1)
	d.Close()
	// The directory holds no file of the package.
	pattern := databaseFile(s.Name, strings.Repeat("?", 16))
	for _, e := range entries {
		if ok, _ := filepath.Match(pattern, e.Name()); ok && e.Name() != name {
			root.Remove(filepath.Join(databases, e.Name())) // in use by a task still reading it, it stays
		}
	}
	return target, nil
}

// fill loads data source s, in file f of root, into a table of its name in
// the empty database at path, refusing it unless it has the rows the manifest
// says, and records fingerprint in it. The database is there already: it is
// not made where there is none.
func fill(path string, root *os.Root, f File, s Source, fingerprint string) error {
	db, err := sql.Open("sqlite", databaseURI(path, "rw"))
	if err != nil {
		return err
	}
	loadErr := func() error {
		rows, err := loadSource(db, root, f, s.Name)
		if err != nil {
			return err
		}
		if rows != s.Rows {
			// Tasks are told of a source by its manifest.
			return fmt.Errorf("%d rows, the manifest says %d", rows, s.Rows)
		}
		_, err = db.Exec(fmt.Sprintf("CREATE TABLE %s (fingerprint TEXT); INSERT INTO %[1]s VALUES (?)", ident(built)), fingerprint)
		return err
	}()
	return errors.Join(loadErr, db.Close())
}

// fingerprintOf is what the database at path records it was made from.
func fingerprintOf(path string) (string, error) {
	if _, err := os.Stat(path); err != nil {
		return "", err
	}
	db, err := sql.Open("sqlite", databaseURI(path, "ro"))
	if err != nil {
		return "", err
	}
	defer db.Close()
	var f string
	err = db.QueryRow(fmt.Sprintf("SELECT fingerprint FROM %s", ident(built))).Scan(&f)
	return f, err
}

// databaseURI is the URI that opens the database at path in mode, ro or rw,
// whatever the path holds: a plain path SQLite would cut at
// its first ?.
func databaseURI(path, mode string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	slashed := filepath.ToSlash(abs)
	if !strings.HasPrefix(slashed, "/") {
		slashed = "/" + slashed // a drive letter: file:///C:/...
	}
	return (&url.URL{Scheme: "file", Path: slashed, RawQuery: "mode=" + mode}).String()
}

// loadSource reads data source file f of root into a new table, and says how
// many rows it has. The file was checked with the package, but may have
// changed since: what is loaded is checked again, as it is read, and refused
// unless it is f.
func loadSource(db *sql.DB, root *os.Root, f File, table string) (int, error) {
	in, err := root.Open(filepath.FromSlash(f.Path))
	if err != nil {
		return 0, err
	}
	defer in.Close()
	h := sha256.New()
	r := io.TeeReader(in, h)
	var (
		columns []column
		rows    [][]any
	)
	switch strings.ToLower(path.Ext(f.Path)) {
	case ".csv":
		columns, rows, err = readCSV(r)
	case ".json":
		columns, rows, err = readJSON(r)
	default:
		return 0, fmt.Errorf("no loader for %s files", path.Ext(f.Path))
	}
	if err != nil {
		return 0, err
	}
	if _, err := io.Copy(h, in); err != nil { // what follows what was read
		return 0, err
	}
	n, err := in.Seek(0, io.SeekCurrent)
	if err != nil {
		return 0, err
	}
	if err := matches(n, h.Sum(nil), f); err != nil {
		return 0, fmt.Errorf("changed since it was checked: %w", err)
	}
	return len(rows), insert(db, table, columns, rows)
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
func readCSV(in io.Reader) ([]column, [][]any, error) {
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
	names := make([]string, len(header))
	for i, h := range header {
		names[i] = strings.TrimSpace(h)
	}
	names = columnNames(names)
	columns := make([]column, len(header))
	for i := range header {
		columns[i] = column{name: names[i], kind: csvKind(records, i)}
	}
	rows := make([][]any, len(records))
	for n, rec := range records {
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
func readJSON(in io.Reader) ([]column, [][]any, error) {
	dec := json.NewDecoder(in)
	dec.UseNumber()
	notObjects := errors.New("want a JSON array of objects")
	if t, err := dec.Token(); err != nil || t != json.Delim('[') {
		return nil, nil, notObjects
	}
	var names []string
	kinds := map[string]string{}
	var objects []map[string]any
	for dec.More() {
		// Read key by key: a map would lose the order the keys come in.
		if t, err := dec.Token(); err != nil || t != json.Delim('{') {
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
func insert(db *sql.DB, table string, columns []column, rows [][]any) error {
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
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(fmt.Sprintf("CREATE TABLE %s (%s)", ident(table), strings.Join(defs, ", "))); err != nil {
		return err
	}
	stmt, err := tx.Prepare(fmt.Sprintf("INSERT INTO %s VALUES (%s)", ident(table), strings.Join(marks, ", ")))
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, row := range rows {
		if _, err := stmt.Exec(row...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ident quotes an SQL identifier.
func ident(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }
