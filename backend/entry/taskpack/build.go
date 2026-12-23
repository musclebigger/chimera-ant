package taskpack

import (
	"crypto/sha256"
	"database/sql"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	_ "modernc.org/sqlite" // the "sqlite" driver, pure Go
)

// databaseFile is the database build makes in a package's directory, a table
// a data source. It is made from the data, so it is not kept in the
// repository either.
const databaseFile = "taskpack.sqlite"

// format is the version of how data sources are loaded: a database another
// version built is built again.
const format = 1

// built is the table a database records what it was built from in; a data
// source's name starts with a letter, so none is named so, and none is ever
// granted.
const built = "_taskpack"

// fingerprint is what a database is made from: how it loads and the
// checksums of the data sources.
func (p Package) fingerprint() string {
	sums := map[string]string{}
	for _, f := range p.Files {
		sums[f.Path] = f.SHA256
	}
	h := sha256.New()
	fmt.Fprintf(h, "format %d\n", format)
	for _, s := range p.DataSources {
		fmt.Fprintf(h, "%s %s %s\n", s.Name, s.Path, sums[s.Path])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// build loads every data source of p, whose directory is dir, into the
// package's database, a table a source, unless it is there already made from
// the same data. A new database replaces the old one only once it is whole.
func build(dir string, p Package) (string, error) {
	target := filepath.Join(dir, databaseFile)
	want := p.fingerprint()
	if have, err := fingerprintOf(target); err == nil && have == want {
		return target, nil
	}
	part := target + ".part"
	os.Remove(part)
	db, err := sql.Open("sqlite", part)
	if err != nil {
		return "", err
	}
	loadErr := func() error {
		for _, s := range p.DataSources {
			if err := load(db, filepath.Join(dir, filepath.FromSlash(s.Path)), s.Name); err != nil {
				return fmt.Errorf("taskpack: %s: %s: %w", p.Name, s.Path, err)
			}
		}
		_, err := db.Exec(fmt.Sprintf("CREATE TABLE %s (fingerprint TEXT); INSERT INTO %[1]s VALUES (?)", ident(built)), want)
		return err
	}()
	if err := errors.Join(loadErr, db.Close()); err != nil {
		os.Remove(part)
		return "", err
	}
	if err := os.Remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
		os.Remove(part)
		return "", err
	}
	return target, os.Rename(part, target)
}

// fingerprintOf is what the database at path records it was made from.
func fingerprintOf(path string) (string, error) {
	if _, err := os.Stat(path); err != nil {
		return "", err
	}
	db, err := sql.Open("sqlite", readOnly(path))
	if err != nil {
		return "", err
	}
	defer db.Close()
	var f string
	err = db.QueryRow(fmt.Sprintf("SELECT fingerprint FROM %s", ident(built))).Scan(&f)
	return f, err
}

// readOnly is the data source name that opens the database at path for
// reading only.
func readOnly(path string) string { return "file:" + filepath.ToSlash(path) + "?mode=ro" }

// load reads a data source into a new table.
func load(db *sql.DB, path, table string) error {
	var (
		columns []column
		rows    [][]any
		err     error
	)
	switch strings.ToLower(filepath.Ext(path)) {
	case ".csv":
		columns, rows, err = readCSV(path)
	case ".json":
		columns, rows, err = readJSON(path)
	default:
		return fmt.Errorf("no loader for %s files", filepath.Ext(path))
	}
	if err != nil {
		return err
	}
	return insert(db, table, columns, rows)
}

// column is a column of a table and its SQLite type.
type column struct{ name, kind string }

// readCSV reads a CSV file with a header row. A column whose values are all
// whole numbers is INTEGER, all numbers REAL, all true or false INTEGER 1 or 0
// (as in JSON sources), anything else TEXT; an empty value is NULL. A column
// without a name, such as the index a data frame was saved with, is called
// unnamed_ and its position.
func readCSV(path string) ([]column, [][]any, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	r := csv.NewReader(f)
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
	columns := make([]column, len(header))
	for i, h := range header {
		name := strings.TrimSpace(h)
		if name == "" {
			name = fmt.Sprintf("unnamed_%d", i)
		}
		columns[i] = column{name: name, kind: csvKind(records, i)}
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
		if _, err := strconv.ParseInt(v, 10, 64); err == nil {
			this = "INTEGER"
		} else if _, err := strconv.ParseFloat(v, 64); err == nil {
			this = "REAL"
		} else if _, ok := truth(v); ok {
			this = boolean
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
func readJSON(path string) ([]column, [][]any, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	dec := json.NewDecoder(f)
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
	columns := make([]column, len(names))
	for i, n := range names {
		kind := kinds[n]
		if kind == "" {
			kind = "INTEGER" // nothing but nulls
		}
		columns[i] = column{name: n, kind: kind}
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
