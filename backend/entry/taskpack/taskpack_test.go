package taskpack_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/BurntSushi/toml"

	"entry/taskpack"
)

// files are a small package's environment: a CSV table with its dictionary,
// a JSON table, a table no fixture grant names, and a manual.
func files(rows int) map[string]string {
	var csv strings.Builder
	csv.WriteString(",merchant,amount,country,note,fraud\n")
	for i := range rows {
		fmt.Fprintf(&csv, "%d,m%d,%d.5,NL,,%v\n", i, i%3, i, i%2 == 0)
	}
	return map[string]string{
		"context/payments.csv":       csv.String(),
		"context/payments-readme.md": "amount is in EUR",
		"context/rules.json": `[
  {"id": 1, "schemes": ["A", "B"], "intracountry": true, "rate": 10},
  {"id": 2, "schemes": [], "intracountry": null, "rate": 2.5, "extra": {"k": "v"}}
]`,
		"context/secret.csv":     "who,salary\nann,100\n",
		"context/secret-dict.md": "salaries",
		"context/manual.md":      "# Manual\nA fine applies above 8.3%.",
	}
}

// metadata is the fixture's metadata, with the checksums of contents; edit
// changes it before it is written.
func metadata(contents map[string]string, edit func(m map[string]any)) map[string]any {
	var list []any
	for _, path := range []string{"context/payments.csv", "context/payments-readme.md", "context/rules.json", "context/secret.csv", "context/secret-dict.md", "context/manual.md"} {
		list = append(list, fileEntry(path, contents[path]))
	}
	m := map[string]any{
		"task_type": "测试", "summary": "a fixture",
		"data_sources": []any{
			map[string]any{"name": "payments", "path": "context/payments.csv", "kind": "表", "rows": rowsOf(contents["context/payments.csv"]), "dictionary": "context/payments-readme.md", "description": "payments"},
			map[string]any{"name": "rules", "path": "context/rules.json", "kind": "规则", "rows": rowsOf(contents["context/rules.json"]), "description": "rules"},
			map[string]any{"name": "secret", "path": "context/secret.csv", "kind": "表", "rows": rowsOf(contents["context/secret.csv"]), "dictionary": "context/secret-dict.md", "description": "not for every task"},
		},
		"documents":  []any{map[string]any{"path": "context/manual.md", "description": "the manual"}},
		"compute":    map[string]any{"query_timeout_seconds": 5, "max_rows": 200, "max_result_bytes": 20000, "max_queries": 100},
		"parameters": map[string]any{"significance": 0.05},
		"source":     "https://example.com", "license": "CC0", "attribution": "nobody",
		"files": list,
	}
	if edit != nil {
		edit(m)
	}
	return m
}

// fileEntry is the metadata's entry of the file at path holding data.
func fileEntry(path, data string) map[string]any {
	sum := sha256.Sum256([]byte(data))
	return map[string]any{"path": path, "url": "https://example.com/" + path, "size": len(data), "sha256": hex.EncodeToString(sum[:])}
}

// rowsOf is how many rows a fixture's data holds: the lines after a CSV's
// header, or the objects of a JSON array.
func rowsOf(data string) int {
	if strings.HasPrefix(strings.TrimSpace(data), "[") {
		var objects []any
		if err := json.Unmarshal([]byte(data), &objects); err != nil {
			panic(err)
		}
		return len(objects)
	}
	return strings.Count(strings.TrimRight(data, "\n"), "\n")
}

// fixture writes the package, with the metadata edit makes, in a directory
// of its own.
func fixture(t *testing.T, rows int, edit func(m map[string]any)) string {
	t.Helper()
	dir := t.TempDir()
	contents := files(rows)
	for name, data := range contents {
		write(t, dir, "environment/"+name, data)
	}
	writeTask(t, dir, metadata(contents, edit))
	return dir
}

// writeTask writes in dir the Harbor task of metadata m, its fuwalls table:
// its instruction, its environment's Dockerfile, and its task.toml,
// delivering the answer at /app/answer.txt, with the metadata Harbor's own
// task template keeps beside the fuwalls table. It has no verifier: it is
// answered blind.
func writeTask(t *testing.T, dir string, m map[string]any) {
	t.Helper()
	write(t, dir, "instruction.md", "Which country has the most payments? Write its code to /app/answer.txt.\n")
	write(t, dir, "environment/Dockerfile", "FROM python:3.11-slim\nCOPY context/ /data/context/\n")
	writeConfig(t, dir, map[string]any{
		"schema_version": "1.4",
		"artifacts":      []any{"/app/answer.txt"},
		"task":           map[string]any{"name": "fixture/countries"},
		"verifier":       map[string]any{"timeout_sec": 60},
		"metadata":       map[string]any{"difficulty": "easy", "category": "data", "fuwalls": m},
	})
}

// writeConfig writes c as the task.toml of the task in dir.
func writeConfig(t *testing.T, dir string, c map[string]any) {
	t.Helper()
	var b strings.Builder
	if err := toml.NewEncoder(&b).Encode(c); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "task.toml", b.String())
}

func write(t *testing.T, dir, name, data string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

var everyFixtureSource = taskpack.Task{Sources: []string{"payments", "rules", "secret"}}

func open(t *testing.T, dir string, grant taskpack.Task) *taskpack.Env {
	t.Helper()
	env, err := taskpack.Open(context.Background(), dir, grant)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { env.Close() })
	return env
}

func query(t *testing.T, env *taskpack.Env, sql string) string {
	t.Helper()
	out, err := env.Query(context.Background(), sql)
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return out
}

// TestAPackageMustBeWhole: a package is refused, saying why, without a task
// type, with a data source, dictionary or document not among its files, with
// a file outside its environment, with no compute limits, or with a field of
// its fuwalls table it does not know; a table in its parameters is the
// task's own.
func TestAPackageMustBeWhole(t *testing.T) {
	if _, err := taskpack.Load(fixture(t, 3, nil)); err != nil {
		t.Fatalf("the fixture: %v", err)
	}
	// Parameters are the task's own, tables in them too.
	nested, err := taskpack.Load(fixture(t, 3, func(m map[string]any) {
		m["parameters"] = map[string]any{"significance": 0.05, "bands": map[string]any{"low": map[string]any{"below": 10}}, "groups": []any{map[string]any{"name": "a"}}}
	}))
	if err != nil || fmt.Sprint(nested.Parameters["bands"]) != "map[low:map[below:10]]" {
		t.Errorf("nested parameters: %v, %v", nested.Parameters, err)
	}
	for _, c := range []struct {
		name, says string
		edit       func(m map[string]any)
	}{
		{"no task type", "task_type is required", func(m map[string]any) { m["task_type"] = " " }},
		{"a source not among the files", `data source "context/other.csv" is not among`, func(m map[string]any) {
			m["data_sources"].([]any)[0].(map[string]any)["path"] = "context/other.csv"
		}},
		{"a dictionary not among the files", `dictionary "context/none.md"`, func(m map[string]any) {
			m["data_sources"].([]any)[0].(map[string]any)["dictionary"] = "context/none.md"
		}},
		{"a document not among the files", `document "manual.pdf"`, func(m map[string]any) {
			m["documents"] = []any{map[string]any{"path": "manual.pdf"}}
		}},
		{"a file outside the package", `"../escape.csv" must be a path inside`, func(m map[string]any) {
			m["files"].([]any)[0].(map[string]any)["path"] = "../escape.csv"
		}},
		{"a source named as no table can be", `data source "Payments"`, func(m map[string]any) {
			m["data_sources"].([]any)[0].(map[string]any)["name"] = "Payments"
		}},
		{"no compute limits", "max_queries must each be set", func(m map[string]any) {
			m["compute"] = map[string]any{"query_timeout_seconds": 5, "max_rows": 200, "max_result_bytes": 100}
		}},
		{"no limit of a result's bytes", "max_result_bytes", func(m map[string]any) {
			m["compute"] = map[string]any{"query_timeout_seconds": 5, "max_rows": 200, "max_queries": 100}
		}},
		{"an unknown field", `unknown field "metadata.fuwalls.environment"`, func(m map[string]any) { m["environment"] = map[string]any{} }},
	} {
		_, err := taskpack.Load(fixture(t, 3, c.edit))
		if err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v, want it to say %q", c.name, err, c.says)
		}
	}
}

// TestAPackageOpensOnlyWhole: a package whose file does not match its
// metadata does not open.
func TestAPackageOpensOnlyWhole(t *testing.T) {
	dir := fixture(t, 3, nil)
	write(t, dir, "environment/context/manual.md", "# Manual\nA fine applies above 9%.")
	_, err := taskpack.Open(context.Background(), dir, everyFixtureSource)
	if err == nil || !strings.Contains(err.Error(), "context/manual.md") {
		t.Fatalf("a changed manual: %v", err)
	}
}

func TestBuildLoadsTablesWithTypes(t *testing.T) {
	env := open(t, fixture(t, 3, nil), everyFixtureSource)
	sources := env.Sources()
	for _, want := range []string{
		"字段：unnamed_0 INTEGER, merchant TEXT, amount REAL, country TEXT, note INTEGER, fraud INTEGER\n",
		"字段：id INTEGER, schemes TEXT, intracountry INTEGER, rate REAL, extra TEXT\n",
	} {
		if !strings.Contains(sources, want) {
			t.Errorf("the sources lack %q:\n%s", want, sources)
		}
	}
	if got := query(t, env, "SELECT count(*) FROM payments WHERE note IS NULL"); !strings.Contains(got, "\n3\n") {
		t.Errorf("empty CSV values are not NULL: %s", got)
	}
	if got := query(t, env, "SELECT sum(fraud) FROM payments"); !strings.Contains(got, "\n2\n") {
		t.Errorf("CSV True/False are not 1/0: %s", got)
	}
	if got := query(t, env, "SELECT r.id, s.value FROM rules r, json_each(r.schemes) s ORDER BY 1, 2"); !strings.Contains(got, "1\tA\n1\tB\n") {
		t.Errorf("JSON arrays are not readable with json_each: %s", got)
	}
	if got := query(t, env, "SELECT json_extract(extra, '$.k'), intracountry FROM rules WHERE id = 2"); !strings.Contains(got, "v\tNULL\n") {
		t.Errorf("JSON objects and nulls: %s", got)
	}
	if got := query(t, env, "SELECT amount FROM payments WHERE merchant = 'm1'"); !strings.Contains(got, "\n1.5\n") {
		t.Errorf("REAL: %s", got)
	}
}

// TestATasksDatabasesAreItsOwn: a task's databases are built where no one
// else reads or changes them: in no file, neither in the package's directory,
// which stays as it is, nor among temporary files.
func TestATasksDatabasesAreItsOwn(t *testing.T) {
	temp := t.TempDir()
	for _, name := range []string{"TMP", "TEMP", "TMPDIR"} {
		t.Setenv(name, temp)
	}
	dir := fixture(t, 3, nil)
	before := listing(t, dir)
	env := open(t, dir, everyFixtureSource)
	if got := query(t, env, "SELECT count(*) FROM payments"); !strings.Contains(got, "\n3\n") {
		t.Errorf("payments: %s", got)
	}
	if built := listing(t, temp); built != temp+"\n" {
		t.Errorf("among temporary files:\n%s", built)
	}
	if after := listing(t, dir); after != before {
		t.Errorf("the package's directory, before:\n%s\nafter:\n%s", before, after)
	}
}

// listing is every file in dir, by its path.
func listing(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		fmt.Fprintln(&b, path)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// TestATaskReadsWhatItIsGranted: a task reads the data sources it is granted
// and nothing else: not another source, not the schema; it writes nothing,
// attaches nothing, sets no pragma. It sees only the granted sources and their dictionaries.
func TestATaskReadsWhatItIsGranted(t *testing.T) {
	dir := fixture(t, 3, nil)
	env := open(t, dir, taskpack.Task{Sources: []string{"payments", "rules"}})
	query(t, env, "SELECT p.merchant, r.rate FROM payments p JOIN rules r ON r.id = 1")
	query(t, env, "SELECT count(*) FROM PAYMENTS") // a table's name, as SQL has it, in any case
	query(t, env, "WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 3) SELECT sum(i), upper('x') FROM n")
	// A source not granted is not there (see TestATableNotGrantedIsNotThere).
	for _, sql := range []string{
		"SELECT * FROM secret",
		"SELECT * FROM main.secret",
		"SELECT * FROM SECRET",
		"SELECT p.merchant FROM payments p WHERE p.merchant IN (SELECT who FROM secret)",
		"WITH s AS (SELECT * FROM secret) SELECT count(*) FROM s",
		"WITH RECURSIVE s(x) AS (SELECT salary FROM secret UNION ALL SELECT x FROM s WHERE 0) SELECT * FROM s",
	} {
		if out, err := env.Query(context.Background(), sql); err == nil || out != "" {
			t.Errorf("%s: %q, %v, want it to fail", sql, out, err)
		}
	}
	for _, sql := range []string{
		"SELECT name FROM temp.sqlite_master",
		"SELECT name FROM sqlite_master",
		"SELECT name FROM sqlite_schema",
		"SELECT name FROM pragma_table_info('secret')",
		"PRAGMA query_only = OFF",
		"ATTACH 'other.db' AS other",
		"DELETE FROM payments",
		"INSERT INTO rules (id) VALUES (3)",
		"CREATE TABLE t (x)",
		"CREATE TEMP TABLE t (x)",
		"SELECT load_extension('x')",
	} {
		if _, err := env.Query(context.Background(), sql); !errors.Is(err, taskpack.ErrNotGranted) {
			t.Errorf("%s: %v, want it refused as not granted", sql, err)
		}
	}
	if got := query(t, env, "SELECT count(*) FROM payments"); !strings.Contains(got, "\n3\n") {
		t.Errorf("the data changed: %s", got)
	}
	// The function a query's rows are handed through is the service's own.
	if _, err := env.Query(context.Background(), "SELECT _taskpack_row('a token', 1)"); err == nil || !strings.Contains(err.Error(), "the service's own") {
		t.Errorf("calling the service's row function: %v", err)
	}
	sources := env.Sources()
	if strings.Contains(sources, "secret") || !strings.Contains(sources, "### 表 payments") || !strings.Contains(sources, "### 表 rules") {
		t.Errorf("the sources a task sees:\n%s", sources)
	}
	if _, err := env.Document("secret-dict"); err == nil {
		t.Error("the dictionary of a source not granted is readable")
	}
	if text, err := env.Document("payments-readme"); err != nil || text != "amount is in EUR" {
		t.Errorf("the dictionary of a granted source: %q, %v", text, err)
	}
	if text, err := env.Document("manual"); err != nil || !strings.Contains(text, "8.3%") {
		t.Errorf("the manual: %q, %v", text, err)
	}
	for _, grant := range []taskpack.Task{{}, {Sources: []string{"payments", "orders"}}} {
		if _, err := taskpack.Open(context.Background(), dir, grant); err == nil {
			t.Errorf("grant %v opened", grant.Sources)
		}
	}
}

// TestATaskComputesWithinItsQuota: a query brings back at most max_rows rows
// and says how many there were, runs no longer than the timeout, and a task
// runs no more queries than max_queries; each refusal says why.
func TestATaskComputesWithinItsQuota(t *testing.T) {
	dir := fixture(t, 250, func(m map[string]any) {
		m["compute"] = map[string]any{"query_timeout_seconds": 1, "max_rows": 200, "max_result_bytes": 20000, "max_queries": 4}
	})
	env := open(t, dir, taskpack.Task{Sources: []string{"payments", "rules"}})
	got := query(t, env, "SELECT merchant FROM payments")
	if lines := strings.Count(got, "\n"); lines != 1+200+1 {
		t.Errorf("%d lines, want the header, 200 rows and the count", lines)
	}
	if !strings.Contains(got, "共 250 行，只返回前 200 行") {
		t.Errorf("the count is missing: %s", got[len(got)-120:])
	}
	if !strings.Contains(env.Sources(), "每条查询限时 1 秒，最多带回 200 行、20000 字节（并告知总行数）；本任务一共可以查询 4 次") {
		t.Errorf("the compute a task is told of:\n%s", env.Sources())
	}
	start := time.Now()
	_, err := env.Query(context.Background(), "WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n) SELECT count(*) FROM n")
	if err == nil || !strings.Contains(err.Error(), "longer than 1s") || time.Since(start) > 5*time.Second {
		t.Errorf("an endless query: %v after %s", err, time.Since(start))
	}
	query(t, env, "SELECT 1")
	if _, err := env.Query(context.Background(), "SELECT * FROM secret"); err == nil {
		t.Fatal("a fourth query, of a source not granted, ran")
	}
	if _, err := env.Query(context.Background(), "SELECT 1"); !errors.Is(err, taskpack.ErrQuotaUsed) || !strings.Contains(err.Error(), "(4)") {
		t.Errorf("a fifth query: %v, want the quota used", err)
	}
	for _, sql := range []string{"", " ; ", "SELECT 1; SELECT 2"} {
		if _, err := open(t, dir, everyFixtureSource).Query(context.Background(), sql); err == nil {
			t.Errorf("%q ran", sql)
		}
	}
}

// TestAQueryStopsAtItsTimeoutWhereverItIsSlow: a query whose first row comes
// at once and whose next takes long is stopped at the timeout, as one slow
// from the start is.
func TestAQueryStopsAtItsTimeoutWhereverItIsSlow(t *testing.T) {
	dir := fixture(t, 400, func(m map[string]any) {
		m["compute"] = map[string]any{"query_timeout_seconds": 1, "max_rows": 200, "max_result_bytes": 20000, "max_queries": 100}
	})
	env := open(t, dir, everyFixtureSource)
	start := time.Now()
	_, err := env.Query(context.Background(), "SELECT 1 UNION ALL SELECT count(*) FROM payments a, payments b, payments c, payments d")
	if err == nil || !strings.Contains(err.Error(), "longer than 1s") || time.Since(start) > 4*time.Second {
		t.Errorf("slow after its first row: %v after %s", err, time.Since(start))
	}
	if got := query(t, env, "SELECT count(*) FROM payments"); !strings.Contains(got, "\n400\n") {
		t.Errorf("the next query: %s", got)
	}
}

// TestATimeoutIsTheQuerysOwn: a query is told it ran past the package's
// timeout only when it did; when its caller's context ends first, it is told
// the caller's end.
func TestATimeoutIsTheQuerysOwn(t *testing.T) {
	dir := fixture(t, 400, func(m map[string]any) {
		m["compute"] = map[string]any{"query_timeout_seconds": 30, "max_rows": 200, "max_result_bytes": 20000, "max_queries": 100}
	})
	env := open(t, dir, everyFixtureSource)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := env.Query(ctx, "SELECT count(*) FROM payments a, payments b, payments c, payments d")
	if !errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "longer than 30s") || time.Since(start) > 3*time.Second {
		t.Errorf("its caller's context ended: %v after %s", err, time.Since(start))
	}
}

// TestAResultMayHaveEveryColumnSQLiteAllows: a query brings back as many
// columns as a statement may have, in their order.
func TestAResultMayHaveEveryColumnSQLiteAllows(t *testing.T) {
	env := open(t, fixture(t, 3, nil), everyFixtureSource)
	for _, n := range []int{1200, 2000} {
		columns := make([]string, n)
		names := make([]string, n)
		values := make([]string, n)
		for i := range n {
			columns[i] = fmt.Sprintf("%d AS c%d", i, i)
			names[i] = fmt.Sprintf("c%d", i)
			values[i] = fmt.Sprint(i)
		}
		got := query(t, env, "SELECT "+strings.Join(columns, ", "))
		if want := strings.Join(names, "\t") + "\n" + strings.Join(values, "\t") + "\n（共 1 行）\n"; got != want {
			t.Errorf("%d columns: %.200q…", n, got)
		}
	}
}

// TestARowOfManyTextsIsKeptWhole: a row of more columns than one function
// call takes, of texts SQLite computes row by row, comes back as it is, its
// earlier parts unchanged by the later ones.
func TestARowOfManyTextsIsKeptWhole(t *testing.T) {
	env := open(t, fixture(t, 3, func(m map[string]any) {
		m["compute"] = map[string]any{"query_timeout_seconds": 5, "max_rows": 200, "max_result_bytes": 1 << 20, "max_queries": 100}
	}), everyFixtureSource)
	const n = 1200
	columns := make([]string, n)
	for i := range n {
		columns[i] = fmt.Sprintf("printf('r%%d-c%d', unnamed_0) AS c%d", i, i)
	}
	got := query(t, env, "SELECT "+strings.Join(columns, ", ")+" FROM payments ORDER BY unnamed_0")
	lines := strings.Split(got, "\n")
	for row := range 3 {
		cells := strings.Split(lines[1+row], "\t")
		if len(cells) != n {
			t.Fatalf("row %d: %d cells", row, len(cells))
		}
		for i, c := range cells {
			if want := fmt.Sprintf("r%d-c%d", row, i); c != want {
				t.Fatalf("row %d, column %d: %q, want %q", row, i, c, want)
			}
		}
	}
}

// TestAResultIsAsTheQueryHasIt: what a query brings back is its rows, in its
// order, under its columns' names, those named alike too.
func TestAResultIsAsTheQueryHasIt(t *testing.T) {
	env := open(t, fixture(t, 250, nil), everyFixtureSource)
	got := query(t, env, "SELECT unnamed_0, amount FROM payments WHERE unnamed_0 < 6 ORDER BY unnamed_0 DESC")
	if want := "unnamed_0\tamount\n5\t5.5\n4\t4.5\n3\t3.5\n2\t2.5\n1\t1.5\n0\t0.5\n（共 6 行）\n"; got != want {
		t.Errorf("in its order:\n%s\nwant\n%s", got, want)
	}
	got = query(t, env, "SELECT p.merchant, q.merchant, count(*) FROM payments p JOIN payments q ON q.unnamed_0 = p.unnamed_0 + 1 GROUP BY 1, 2 ORDER BY 3 DESC, 1")
	if want := "merchant\tmerchant\tcount(*)\nm0\tm1\t83\nm1\tm2\t83\nm2\tm0\t83\n（共 3 行）\n"; got != want {
		t.Errorf("columns named alike:\n%s\nwant\n%s", got, want)
	}
	if got := query(t, env, "WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 3) SELECT i FROM n ORDER BY i DESC;"); got != "i\n3\n2\n1\n（共 3 行）\n" {
		t.Errorf("a WITH of its own, ending in a semicolon: %q", got)
	}
	if got := query(t, env, "VALUES (1, 'a'), (2, NULL) -- the end"); got != "column1\tcolumn2\n1\ta\n2\tNULL\n（共 2 行）\n" {
		t.Errorf("VALUES, ending in a comment: %q", got)
	}
}

// TestAResultKeepsItsShape: a result is a line a row and a field a column,
// whatever a value or a column's name holds: tabs and line breaks in them,
// blobs too, are written as spaces.
func TestAResultKeepsItsShape(t *testing.T) {
	env := open(t, fixture(t, 3, nil), everyFixtureSource)
	for sql, want := range map[string]string{
		"SELECT x'410a42' AS b, 1":                         "b\t1\nA B\t1\n（共 1 行）\n",
		"SELECT CAST('a' || char(9) || 'b' AS BLOB), 2":    "CAST('a' || char(9) || 'b' AS BLOB)\t2\na b\t2\n（共 1 行）\n",
		"SELECT 1 AS \"x\ty\", 2 AS \"line\nbreak\"":       "x y\tline break\n1\t2\n（共 1 行）\n",
		"SELECT 'one' || char(13) || char(10) || 'two', 3": "'one' || char(13) || char(10) || 'two'\t3\none  two\t3\n（共 1 行）\n",
	} {
		if got := query(t, env, sql); got != want {
			t.Errorf("%s:\n%q\nwant\n%q", sql, got, want)
		}
	}
}

// TestAQueryMayEndInAnOpenComment: a query ending in a comment never closed,
// as SQLite takes one, runs as it would without it.
func TestAQueryMayEndInAnOpenComment(t *testing.T) {
	env := open(t, fixture(t, 3, nil), everyFixtureSource)
	for _, sql := range []string{"SELECT count(*) FROM payments /* trailing", "SELECT count(*) FROM payments; /* trailing", "SELECT count(*) FROM payments /* open; SELECT 2"} {
		if got := query(t, env, sql); !strings.Contains(got, "\n3\n") {
			t.Errorf("%q: %s", sql, got)
		}
	}
}

// TestColumnsNamedAlikeButForCaseAreKept: SQLite tells no case apart in
// columns' names, so of those a source names alike but for case, the later
// are named with a number after them; a JSON key with no name is named as a
// CSV column with none is.
func TestColumnsNamedAlikeButForCaseAreKept(t *testing.T) {
	dir := t.TempDir()
	contents := files(3)
	contents["context/rules.json"] = `[{"Id": 1, "id": 2, "ID": 3, "id_2": 4, "": 5}]`
	contents["context/secret.csv"] = "a,A,b\n1,2,3\n"
	for name, data := range contents {
		write(t, dir, "environment/"+name, data)
	}
	writeTask(t, dir, metadata(contents, nil))
	env := open(t, dir, everyFixtureSource)
	for _, want := range []string{
		"字段：Id INTEGER, id_3 INTEGER, ID_4 INTEGER, id_2 INTEGER, unnamed_4 INTEGER\n",
		"字段：a INTEGER, A_2 INTEGER, b INTEGER\n",
	} {
		if !strings.Contains(env.Sources(), want) {
			t.Errorf("the sources lack %q:\n%s", want, env.Sources())
		}
	}
	if got := query(t, env, "SELECT Id, id_3, ID_4, id_2, unnamed_4 FROM rules"); !strings.Contains(got, "\n1\t2\t3\t4\t5\n") {
		t.Errorf("rules: %s", got)
	}
}

// TestAQueryIsOneStatement: a query is one statement, whatever its string
// literals, quoted names and comments hold; two are refused, not run with all
// but the last result lost.
func TestAQueryIsOneStatement(t *testing.T) {
	env := open(t, fixture(t, 3, nil), taskpack.Task{Sources: []string{"payments"}})
	for _, sql := range []string{
		"SELECT count(*) FROM payments WHERE merchant LIKE '%;%'",
		"SELECT ';' AS \"a;b\", 1 AS [c;d], 2 AS `e;f` FROM payments -- totals; by merchant",
		"SELECT /* one; two */ count(*) FROM payments;",
		"SELECT 'it''s; fine'",
	} {
		query(t, env, sql)
	}
	for _, sql := range []string{
		"SELECT merchant FROM payments; SELECT 99",
		"SELECT 1; -- a comment\nSELECT 2",
		"SELECT ';'; SELECT 2",
	} {
		if _, err := env.Query(context.Background(), sql); err == nil || !strings.Contains(err.Error(), "only one statement") {
			t.Errorf("%q: %v, want it refused as more than one statement", sql, err)
		}
	}
}

// TestAQueryTakesNoParameters: a query is sent with no parameter, so one it
// names is refused, saying to write the value in; inside a TCL-style one, as
// $x(...), SQLite reads no quote, so one could otherwise hide a semicolon.
func TestAQueryTakesNoParameters(t *testing.T) {
	env := open(t, fixture(t, 3, nil), taskpack.Task{Sources: []string{"payments"}})
	for _, sql := range []string{
		"SELECT $x(') ; SELECT count(*) FROM payments -- '",
		"SELECT count(*) FROM payments WHERE merchant = ?",
		"SELECT count(*) FROM payments WHERE merchant = ?1",
		"SELECT :m",
		"SELECT @m",
		"SELECT $m",
		"SELECT #m",
	} {
		if _, err := env.Query(context.Background(), sql); err == nil || !strings.Contains(err.Error(), "takes no parameters") {
			t.Errorf("%q: %v, want it refused for its parameter", sql, err)
		}
	}
	query(t, env, "SELECT json_extract('{\"a\": 1}', '$.a'), '?', ':m' FROM payments -- $x ?")
	// $ within a name is the name's, as SQLite reads it.
	if got := query(t, env, "SELECT a$b, a$b$ FROM (SELECT 7 AS a$b, 8 AS a$b$)"); got != "a$b\ta$b$\n7\t8\n（共 1 行）\n" {
		t.Errorf("names holding $: %q", got)
	}
}

// TestATableNotGrantedIsNotThere: to a task, a data source it is not granted
// is as a table that is not there, however a query names it: every error is
// the one a table of no data source gives, and tells nothing of its columns.
func TestATableNotGrantedIsNotThere(t *testing.T) {
	env := open(t, fixture(t, 3, nil), taskpack.Task{Sources: []string{"payments"}})
	for _, sql := range []string{
		"SELECT * FROM %s",
		"SELECT * FROM %[1]s, %[1]s",
		"SELECT * FROM %s(1)",
		"SELECT * FROM %s INDEXED BY x",
		"SELECT * FROM payments JOIN %s USING (who)",
		"SELECT * FROM %s.sqlite_master",
		"REINDEX %s",
	} {
		_, notGranted := env.Query(context.Background(), fmt.Sprintf(sql, "secret"))
		_, notThere := env.Query(context.Background(), fmt.Sprintf(sql, "nowhere"))
		if notGranted == nil || notThere == nil {
			t.Errorf("%s: %v, %v", sql, notGranted, notThere)
			continue
		}
		if strings.ReplaceAll(notGranted.Error(), "secret", "nowhere") != notThere.Error() {
			t.Errorf("%s: a source not granted is told apart from no table: %q, %q", sql, notGranted, notThere)
		}
		for _, column := range []string{"who", "salary"} {
			if strings.Contains(notGranted.Error(), column) && !strings.Contains(sql, column) {
				t.Errorf("%s: the error names %s's column %s: %v", sql, "secret", column, notGranted)
			}
		}
	}
	if _, err := env.Query(context.Background(), "SELECT name FROM payments.sqlite_master"); !errors.Is(err, taskpack.ErrNotGranted) {
		t.Errorf("a granted source's schema: %v, want it refused", err)
	}
}

// TestNamesThatMeanSomethingElseAreRefused: a data source is not named as
// SQLite names a database or a table it has of its own, nor as the JSON
// table-valued functions a query may read.
func TestNamesThatMeanSomethingElseAreRefused(t *testing.T) {
	for _, name := range []string{"main", "temp", "json_each", "json_tree", "sqlite_stat1"} {
		_, err := taskpack.Load(fixture(t, 3, func(m map[string]any) {
			m["data_sources"].([]any)[2].(map[string]any)["name"] = name
		}))
		if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("%q", name)) {
			t.Errorf("a data source named %s: %v", name, err)
		}
	}
}

// TestADataFileIsReadOnlyAsItsSource: a data source's file is not also a
// document or a dictionary, which would be read without its grant.
func TestADataFileIsReadOnlyAsItsSource(t *testing.T) {
	for what, edit := range map[string]func(m map[string]any){
		"document": func(m map[string]any) {
			m["documents"] = append(m["documents"].([]any), map[string]any{"path": "context/secret.csv"})
		},
		"dictionary": func(m map[string]any) {
			m["data_sources"].([]any)[0].(map[string]any)["dictionary"] = "context/secret.csv"
		},
	} {
		_, err := taskpack.Load(fixture(t, 3, edit))
		if err == nil || !strings.Contains(err.Error(), `"context/secret.csv" is data source secret's data`) {
			t.Errorf("a data file as a %s: %v", what, err)
		}
	}
	// The same file, named otherwise where names are told apart by case
	// alone, or the same data, copied.
	sameData := func(path string) func(m map[string]any) {
		return func(m map[string]any) {
			secret := m["files"].([]any)[3].(map[string]any)
			m["files"] = append(m["files"].([]any), map[string]any{"path": path, "url": "https://example.com/" + path, "size": secret["size"], "sha256": secret["sha256"]})
			m["documents"] = append(m["documents"].([]any), map[string]any{"path": path})
		}
	}
	if _, err := taskpack.Load(fixture(t, 3, sameData("context/Secret.csv"))); err == nil || !strings.Contains(err.Error(), `"context/Secret.csv" is listed twice`) {
		t.Errorf("the data file in other case, as a document: %v", err)
	}
	if _, err := taskpack.Load(fixture(t, 3, sameData("context/copy.txt"))); err == nil || !strings.Contains(err.Error(), "holds data source secret's data") {
		t.Errorf("a copy of the data, as a document: %v", err)
	}
	dictionaryCopy := func(m map[string]any) {
		dict := m["files"].([]any)[4].(map[string]any) // context/secret-dict.md
		m["files"] = append(m["files"].([]any), map[string]any{"path": "docs/fields.md", "url": "https://example.com/f", "size": dict["size"], "sha256": dict["sha256"]})
		m["documents"] = append(m["documents"].([]any), map[string]any{"path": "docs/fields.md"})
	}
	if _, err := taskpack.Load(fixture(t, 3, dictionaryCopy)); err == nil || !strings.Contains(err.Error(), "holds data source secret's dictionary") {
		t.Errorf("a copy of a dictionary, as a document: %v", err)
	}
	if _, err := taskpack.Load(fixture(t, 3, func(m map[string]any) {
		m["documents"] = append(m["documents"].([]any), map[string]any{"path": "tasks/MANUAL.md"})
		m["files"] = append(m["files"].([]any), map[string]any{"path": "tasks/MANUAL.md", "url": "https://example.com/m", "size": 0, "sha256": strings.Repeat("0", 64)})
	})); err == nil || !strings.Contains(err.Error(), `called "MANUAL"`) {
		t.Errorf("two documents whose names differ in case alone: %v", err)
	}
}

// TestATaskIsAHarborTask: a package is read from the Harbor task it is: its
// name, its instruction, its difficulty and the one artifact its answer is
// delivered at, as a path or a table of its source; a task without one of
// them, or of steps, is refused, saying why. Harbor's own settings are
// Harbor's, and so is what its metadata keeps beside the fuwalls table.
func TestATaskIsAHarborTask(t *testing.T) {
	p, err := taskpack.Load(fixture(t, 3, nil))
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "fixture/countries" || p.Artifact != "/app/answer.txt" || !strings.HasPrefix(p.Instruction, "Which country") || p.TaskType != "测试" || p.Level != "easy" || p.Scored {
		t.Errorf("the package: %+v", p)
	}
	config := func(edit func(c map[string]any)) map[string]any {
		c := map[string]any{
			"schema_version": "1.4",
			"artifacts":      []any{"/app/answer.txt"},
			"task":           map[string]any{"name": "fixture/countries"},
			"metadata":       map[string]any{"fuwalls": metadata(files(3), nil)},
		}
		edit(c)
		return c
	}
	for _, c := range []struct {
		name, says string
		edit       func(c map[string]any)
	}{
		{"no name", `[task] name ""`, func(c map[string]any) { delete(c, "task") }},
		{"a name not org/name", `[task] name "countries"`, func(c map[string]any) { c["task"] = map[string]any{"name": "countries"} }},
		{"a name with ..", `[task] name "a..b/c"`, func(c map[string]any) { c["task"] = map[string]any{"name": "a..b/c"} }},
		{"no fuwalls table", "task_type is required", func(c map[string]any) { c["metadata"] = map[string]any{"difficulty": "easy"} }},
		{"no artifact", "artifacts: 0", func(c map[string]any) { delete(c, "artifacts") }},
		{"two artifacts", "artifacts: 2", func(c map[string]any) { c["artifacts"] = []any{"/app/a.txt", "/app/b.txt"} }},
		{"an artifact not an absolute path", "is not an absolute path", func(c map[string]any) { c["artifacts"] = []any{"answer.txt"} }},
		{"the root as the artifact", "is not an absolute path", func(c map[string]any) { c["artifacts"] = []any{"/"} }},
		{"a difficulty not a word", "difficulty 3 is not a word", func(c map[string]any) {
			c["metadata"].(map[string]any)["difficulty"] = 3
		}},
		{"steps", "a task of steps", func(c map[string]any) { c["steps"] = []any{map[string]any{"name": "one"}} }},
	} {
		dir := fixture(t, 3, nil)
		writeConfig(t, dir, config(c.edit))
		if _, err := taskpack.Load(dir); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v, want it to say %q", c.name, err, c.says)
		}
	}
	table := fixture(t, 3, nil)
	writeConfig(t, table, config(func(c map[string]any) {
		c["artifacts"] = []any{map[string]any{"source": "/app/answer.json", "destination": "answer.json"}}
	}))
	if p, err := taskpack.Load(table); err != nil || p.Artifact != "/app/answer.json" {
		t.Errorf("an artifact as a table: %q, %v", p.Artifact, err)
	}
	bare := fixture(t, 3, nil)
	if err := os.RemoveAll(filepath.Join(bare, "environment")); err != nil {
		t.Fatal(err)
	}
	if _, err := taskpack.Load(bare); err == nil || !strings.Contains(err.Error(), "environment/ is required") {
		t.Errorf("no environment: %v", err)
	}
	blank := fixture(t, 3, nil)
	write(t, blank, "instruction.md", " \n")
	if _, err := taskpack.Load(blank); err == nil || !strings.Contains(err.Error(), "instruction.md is required") {
		t.Errorf("a blank instruction: %v", err)
	}
}

// TestWhatTheVerifierHoldsIsNotInTheEnvironment: a task with a verifier is
// scored, one without is answered blind; and no file of the environment
// holds what a file of the verifier or of the solution holds, which the
// agents answering the task are not to see.
func TestWhatTheVerifierHoldsIsNotInTheEnvironment(t *testing.T) {
	scored := fixture(t, 3, nil)
	write(t, scored, "tests/test.sh", "#!/usr/bin/env bash\n")
	write(t, scored, "tests/answer.txt", "NL\n")
	write(t, scored, "solution/solve.sh", "echo NL > /app/answer.txt\n")
	if p, err := taskpack.Load(scored); err != nil || !p.Scored {
		t.Errorf("a task with a verifier: scored %v, %v", p.Scored, err)
	}
	for what, file := range map[string]string{"verifier": "tests/data/expected.md", "solution": "solution/manual.md"} {
		dir := fixture(t, 3, nil)
		write(t, dir, "tests/test.sh", "#!/usr/bin/env bash\n")
		write(t, dir, file, files(3)["context/manual.md"])
		_, err := taskpack.Load(dir)
		if want := `"context/manual.md" holds ` + file; err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("the manual, also in the %s: %v, want it to say %s", what, err, want)
		}
	}
	// An empty file of the verifier, as a package's __init__.py, is like
	// any other empty file of the environment: nothing is hidden in it.
	empty := fixture(t, 3, func(m map[string]any) {
		m["files"] = append(m["files"].([]any), fileEntry("context/blank.md", ""))
		m["documents"] = append(m["documents"].([]any), map[string]any{"path": "context/blank.md"})
	})
	write(t, empty, "environment/context/blank.md", "")
	write(t, empty, "tests/test.sh", "#!/usr/bin/env bash\n")
	write(t, empty, "tests/__init__.py", "")
	if _, err := taskpack.Load(empty); err != nil {
		t.Errorf("an empty file of the verifier, and of the environment: %v", err)
	}
	noScript := fixture(t, 3, nil)
	write(t, noScript, "tests/answer.txt", "NL\n")
	if _, err := taskpack.Load(noScript); err == nil || !strings.Contains(err.Error(), "the verifier has no tests/test.sh") {
		t.Errorf("a verifier without its script: %v", err)
	}
}

// TestAPackageOpensFromAnyDirectory: a package opens wherever it is, whatever
// its directory's name holds, and its older databases are removed there when
// its data changes.
func TestAPackageOpensFromAnyDirectory(t *testing.T) {
	from := fixture(t, 3, nil)
	dir := filepath.Join(t.TempDir(), "a%20b #c [1]")
	if err := os.CopyFS(dir, os.DirFS(from)); err != nil {
		t.Fatal(err)
	}
	first := open(t, dir, everyFixtureSource)
	if got := query(t, first, "SELECT count(*) FROM payments"); !strings.Contains(got, "\n3\n") {
		t.Errorf("payments: %s", got)
	}
	first.Close()
	contents := files(5)
	write(t, dir, "environment/context/payments.csv", contents["context/payments.csv"])
	writeTask(t, dir, metadata(contents, nil))
	if got := query(t, open(t, dir, everyFixtureSource), "SELECT count(*) FROM payments"); !strings.Contains(got, "\n5\n") {
		t.Errorf("payments, its data changed: %s", got)
	}
}

// TestAPackageOpensFromADirectoryWithAQuestionMark: where a file's name may
// hold ?, which SQLite takes a plain path to end at, a package there opens
// with its data. Windows names no file so.
func TestAPackageOpensFromADirectoryWithAQuestionMark(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows names no file with ?")
	}
	dir := filepath.Join(t.TempDir(), "what?")
	if err := os.CopyFS(dir, os.DirFS(fixture(t, 3, nil))); err != nil {
		t.Fatal(err)
	}
	if got := query(t, open(t, dir, everyFixtureSource), "SELECT count(*) FROM payments"); !strings.Contains(got, "\n3\n") {
		t.Errorf("payments: %s", got)
	}
}

// TestASourceHasTheRowsItsMetadataSays: the rows the metadata gives a data
// source are what tasks are told of it, so a source of other rows is refused,
// also when only the metadata changed after its database was built.
func TestASourceHasTheRowsItsMetadataSays(t *testing.T) {
	dir := fixture(t, 3, func(m map[string]any) {
		m["data_sources"].([]any)[0].(map[string]any)["rows"] = 250
	})
	_, err := taskpack.Open(context.Background(), dir, everyFixtureSource)
	if err == nil || !strings.Contains(err.Error(), "3 rows, the metadata says 250") {
		t.Errorf("payments of 3 rows, its metadata saying 250: %v", err)
	}
	built := fixture(t, 3, nil)
	open(t, built, everyFixtureSource).Close()
	writeTask(t, built, metadata(files(3), func(m map[string]any) {
		m["data_sources"].([]any)[0].(map[string]any)["rows"] = 999
	}))
	if _, err := taskpack.Open(context.Background(), built, everyFixtureSource); err == nil || !strings.Contains(err.Error(), "the metadata says 999") {
		t.Errorf("its metadata changed to 999 rows after it was built: %v", err)
	}
}

// TestAResultIsAtMostItsBytes: a query brings back at most max_result_bytes,
// saying how many rows there were and that the rest is left out, however few
// rows hold them; and no value is made so large as to exhaust the server.
func TestAResultIsAtMostItsBytes(t *testing.T) {
	dir := fixture(t, 250, func(m map[string]any) {
		m["compute"] = map[string]any{"query_timeout_seconds": 5, "max_rows": 200, "max_result_bytes": 300, "max_queries": 100}
	})
	env := open(t, dir, everyFixtureSource)
	for _, sql := range []string{"SELECT group_concat(merchant) FROM payments", "SELECT merchant, amount FROM payments"} {
		got := query(t, env, sql)
		body, note, ok := strings.Cut(got, "（")
		if !ok || len(body) > 300 || !strings.Contains(note, "超过 300 字节") {
			t.Errorf("%s: %d bytes before the note %q", sql, len(body), note)
		}
	}
	if got := query(t, env, "SELECT merchant, amount FROM payments"); !strings.Contains(got, "共 250 行") {
		t.Errorf("the rows there were: %s", got)
	}
	start := time.Now()
	for _, sql := range []string{
		"SELECT length(randomblob(900000000))",
		"SELECT randomblob(16000000) AS a, randomblob(16000000) AS b",
		"SELECT length(group_concat(printf('%0200d', a.unnamed_0))) FROM payments a, payments b",
	} {
		if _, err := env.Query(context.Background(), sql); err == nil || !strings.Contains(err.Error(), "too big") {
			t.Errorf("%s: %v, want it too big", sql, err)
		}
	}
	if time.Since(start) > 5*time.Second {
		t.Errorf("values too big took %s to be refused", time.Since(start))
	}
	// The most a row may make: SQLite's most columns, each of the most a
	// value may hold, cut to what a result brings back.
	columns := make([]string, 2000)
	for i := range columns {
		columns[i] = fmt.Sprintf("randomblob(%d) AS b%d", 128<<10, i)
	}
	got, err := env.Query(context.Background(), "SELECT "+strings.Join(columns, ", "))
	if err != nil || !strings.Contains(got, "超过 300 字节") {
		t.Errorf("a row of 2000 values of 128 KiB: %.200q, %v", got, err)
	}
}

// TestATaskIsGrantedAtMostTenSources: SQLite attaches no more than ten
// databases, so a task is granted at most ten data sources, and is told so.
func TestATaskIsGrantedAtMostTenSources(t *testing.T) {
	sources := []string{"payments", "rules", "secret"}
	dir := fixture(t, 3, func(m map[string]any) {
		for i := range 8 {
			name := fmt.Sprintf("copy%d", i)
			sources = append(sources, name)
			m["data_sources"] = append(m["data_sources"].([]any), map[string]any{"name": name, "path": "context/payments.csv", "rows": rowsOf(files(3)["context/payments.csv"])})
		}
	})
	if got := query(t, open(t, dir, taskpack.Task{Sources: sources[:10]}), "SELECT count(*) FROM copy6"); !strings.Contains(got, "\n3\n") {
		t.Errorf("the tenth source: %s", got)
	}
	if _, err := taskpack.Open(context.Background(), dir, taskpack.Task{Sources: sources}); err == nil || !strings.Contains(err.Error(), "at most 10") {
		t.Errorf("eleven sources: %v", err)
	}
}

// TestCSVValuesAreNumbersOnlyAsDecimals: a CSV column is a number only when
// every value is a plain decimal; codes with leading zeros, Go's other number
// syntax and the words for infinity and not-a-number stay text.
func TestCSVValuesAreNumbersOnlyAsDecimals(t *testing.T) {
	dir := t.TempDir()
	contents := files(3)
	// Saved with a byte order mark, as spreadsheets save CSV, its first name
	// quoted.
	contents["context/secret.csv"] = "\ufeff\"zip\",period,odd,rate,big,count\n" +
		"01234,2024_01,nan,0.5,1e3,-7\n" +
		"0742,2024_02,Inf,-2.25,2.5E-3,0\n" +
		"9999,2024_03,0x1p3,10,3,12\n"
	for name, data := range contents {
		write(t, dir, "environment/"+name, data)
	}
	writeTask(t, dir, metadata(contents, nil))
	env := open(t, dir, taskpack.Task{Sources: []string{"secret"}})
	if want := "字段：zip TEXT, period TEXT, odd TEXT, rate REAL, big REAL, count INTEGER\n"; !strings.Contains(env.Sources(), want) {
		t.Errorf("the types, want %q:\n%s", want, env.Sources())
	}
	if got := query(t, env, "SELECT count(*) FROM secret WHERE zip = '01234' AND period = '2024_01' AND odd = 'nan'"); !strings.Contains(got, "\n1\n") {
		t.Errorf("the values as written: %s", got)
	}
}

// TestAWholeNumberTooLargeForAnIntegerIsANumber: a whole number past what an
// INTEGER holds is a number still, a REAL as JSON's is, so that its column
// compares and orders as numbers do.
func TestAWholeNumberTooLargeForAnIntegerIsANumber(t *testing.T) {
	dir := t.TempDir()
	contents := files(3)
	contents["context/secret.csv"] = "id\n12345678901234567890\n5\n"
	for name, data := range contents {
		write(t, dir, "environment/"+name, data)
	}
	writeTask(t, dir, metadata(contents, nil))
	env := open(t, dir, everyFixtureSource)
	if !strings.Contains(env.Sources(), "字段：id REAL\n") {
		t.Errorf("the column's type:\n%s", env.Sources())
	}
	if got := query(t, env, "SELECT typeof(max(id)), max(id) > 1e19 FROM secret"); !strings.Contains(got, "\nreal\t1\n") {
		t.Errorf("its largest: %s", got)
	}
}

// TestAJSONSourceWithoutColumnsIsRefused: a JSON data source with no object
// keys has no table to make, and says so.
func TestAJSONSourceWithoutColumnsIsRefused(t *testing.T) {
	for _, rules := range []string{"[]", "[{}, {}]"} {
		dir := t.TempDir()
		contents := files(3)
		contents["context/rules.json"] = rules
		for name, data := range contents {
			write(t, dir, "environment/"+name, data)
		}
		writeTask(t, dir, metadata(contents, nil))
		_, err := taskpack.Open(context.Background(), dir, everyFixtureSource)
		if err == nil || !strings.Contains(err.Error(), "context/rules.json") || !strings.Contains(err.Error(), "no columns") {
			t.Errorf("%s: %v", rules, err)
		}
	}
}

// TestDocumentNamesAreOneEach: two documents, or a document and a dictionary,
// that would be called by the same name are refused.
func TestDocumentNamesAreOneEach(t *testing.T) {
	_, err := taskpack.Load(fixture(t, 3, func(m map[string]any) {
		m["documents"] = append(m["documents"].([]any), map[string]any{"path": "tasks/manual.md", "description": "another"})
		m["files"] = append(m["files"].([]any), map[string]any{"path": "tasks/manual.md", "url": "https://example.com/m", "size": 0, "sha256": strings.Repeat("0", 64)})
	}))
	if err == nil || !strings.Contains(err.Error(), `"manual"`) {
		t.Errorf("two documents called manual: %v", err)
	}
	_, err = taskpack.Load(fixture(t, 3, func(m map[string]any) {
		m["documents"] = append(m["documents"].([]any), map[string]any{"path": "context/payments-readme.md", "description": "also a document"})
	}))
	if err == nil || !strings.Contains(err.Error(), "read with the source's grant alone") {
		t.Errorf("a dictionary that is also a document, every task's to read: %v", err)
	}
	if _, err := taskpack.Load(fixture(t, 3, func(m map[string]any) {
		m["data_sources"].([]any)[1].(map[string]any)["dictionary"] = "context/payments-readme.md"
	})); err != nil {
		t.Errorf("one dictionary for two sources: %v", err)
	}
}

// TestPackagesOpenTogether: tasks opening a package at once all open it
// whole; and one opening it after its data changed opens the new data while
// another still reads the old.
func TestPackagesOpenTogether(t *testing.T) {
	dir := fixture(t, 3, nil)
	const n = 8
	errs := make(chan error, n)
	for range n {
		go func() {
			env, err := taskpack.Open(context.Background(), dir, everyFixtureSource)
			if err == nil {
				var got string
				got, err = env.Query(context.Background(), "SELECT count(*) FROM payments")
				if err == nil && !strings.Contains(got, "\n3\n") {
					err = fmt.Errorf("payments: %s", got)
				}
				err = errors.Join(err, env.Close())
			}
			errs <- err
		}()
	}
	for range n {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	old := open(t, dir, everyFixtureSource)
	contents := files(5)
	write(t, dir, "environment/context/payments.csv", contents["context/payments.csv"])
	writeTask(t, dir, metadata(contents, nil))
	if got := query(t, open(t, dir, everyFixtureSource), "SELECT count(*) FROM payments"); !strings.Contains(got, "\n5\n") {
		t.Errorf("the new data: %s", got)
	}
	if got := query(t, old, "SELECT count(*) FROM payments"); !strings.Contains(got, "\n3\n") {
		t.Errorf("the old data, read on: %s", got)
	}
}

// TestAnEmptyUsageFileCountsNone: a usage file made empty, as a temporary
// file is, counts no query yet.
func TestAnEmptyUsageFileCountsNone(t *testing.T) {
	usage := filepath.Join(t.TempDir(), "usage")
	write(t, filepath.Dir(usage), "usage", "")
	env := open(t, fixture(t, 3, nil), taskpack.Task{Sources: []string{"payments"}, Usage: usage})
	query(t, env, "SELECT 1")
	if data, _ := os.ReadFile(usage); string(data) != "1" {
		t.Errorf("the usage file after a query: %q", data)
	}
}

// TestATaskCountsItsQueriesAcrossEnvironments: with a usage file, a task's
// queries are counted across every environment it opens, as when its tool
// server is started again; without one, in the one environment.
func TestATaskCountsItsQueriesAcrossEnvironments(t *testing.T) {
	dir := fixture(t, 3, func(m map[string]any) {
		m["compute"] = map[string]any{"query_timeout_seconds": 5, "max_rows": 200, "max_result_bytes": 20000, "max_queries": 3}
	})
	task := taskpack.Task{Sources: []string{"payments"}, Usage: filepath.Join(t.TempDir(), "usage")}
	first := open(t, dir, task)
	query(t, first, "SELECT 1")
	query(t, first, "SELECT 2")
	first.Close()
	again := open(t, dir, task)
	query(t, again, "SELECT 3")
	if _, err := again.Query(context.Background(), "SELECT 4"); !errors.Is(err, taskpack.ErrQuotaUsed) {
		t.Errorf("a fourth query of the task, in another environment: %v", err)
	}
	alone := open(t, dir, taskpack.Task{Sources: []string{"payments"}})
	for i := range 3 {
		query(t, alone, fmt.Sprintf("SELECT %d", i))
	}
	if _, err := alone.Query(context.Background(), "SELECT 4"); !errors.Is(err, taskpack.ErrQuotaUsed) {
		t.Errorf("a fourth query without a usage file: %v", err)
	}
}

// TestColumnNamesAreWithinTheResultsBytes: the columns' names are of what a
// query brings back, and as many bytes as a row: cut with the rest, saying
// so, even of a query with no rows.
func TestColumnNamesAreWithinTheResultsBytes(t *testing.T) {
	dir := fixture(t, 3, func(m map[string]any) {
		m["compute"] = map[string]any{"query_timeout_seconds": 5, "max_rows": 200, "max_result_bytes": 300, "max_queries": 100}
	})
	env := open(t, dir, everyFixtureSource)
	long := strings.Repeat("x", 400)
	for _, sql := range []string{
		fmt.Sprintf(`SELECT 1 AS %q WHERE 0`, long),
		fmt.Sprintf(`SELECT merchant AS %q FROM payments`, long),
	} {
		got := query(t, env, sql)
		body, note, ok := strings.Cut(got, "（")
		if !ok || len(body) > 300 || !strings.Contains(note, "超过 300 字节") {
			t.Errorf("%.40s: %d bytes before the note %q", sql, len(body), note)
		}
	}
}

// TestAByteOrderMarkIsNoColumnsName: a byte order mark is not of the first
// column's name, before a quoted name or after a blank line alike.
func TestAByteOrderMarkIsNoColumnsName(t *testing.T) {
	for _, data := range []string{"\ufeff\"who\",salary\nann,100\n", "\n\ufeffwho,salary\nann,100\n"} {
		dir := t.TempDir()
		contents := files(3)
		contents["context/secret.csv"] = data
		for name, data := range contents {
			write(t, dir, "environment/"+name, data)
		}
		writeTask(t, dir, metadata(contents, func(m map[string]any) {
			m["data_sources"].([]any)[2].(map[string]any)["rows"] = 1 // a blank line is no row
		}))
		env := open(t, dir, taskpack.Task{Sources: []string{"secret"}})
		if want := "字段：who TEXT, salary INTEGER\n"; !strings.Contains(env.Sources(), want) {
			t.Errorf("%q: the columns, want %q:\n%s", data, want, env.Sources())
		}
	}
}
