package taskpack_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"entry/taskpack"
)

// files are a small package's files: a CSV table with its dictionary, a JSON
// table, a table no fixture grant names, a manual and a question file.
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
		"tasks/dev.jsonl": `{"task_id": "5", "question": "Which country?", "guidelines": "Just the code.", "level": "easy", "answer": "NL"}
{"task_id": 7, "question": "How many?", "guidelines": "", "level": "hard", "answer": "3"}
`,
	}
}

// manifest is the fixture's manifest, with the checksums of contents; edit
// changes it before it is written.
func manifest(contents map[string]string, edit func(m map[string]any)) map[string]any {
	var list []any
	for _, path := range []string{"context/payments.csv", "context/payments-readme.md", "context/rules.json", "context/secret.csv", "context/secret-dict.md", "context/manual.md", "tasks/dev.jsonl"} {
		sum := sha256.Sum256([]byte(contents[path]))
		list = append(list, map[string]any{"path": path, "url": "https://example.com/" + path, "size": len(contents[path]), "sha256": hex.EncodeToString(sum[:])})
	}
	m := map[string]any{
		"name": "fixture", "title": "A fixture", "task_type": "测试", "summary": "a fixture",
		"data_sources": []any{
			map[string]any{"name": "payments", "path": "context/payments.csv", "kind": "表", "rows": 3, "dictionary": "context/payments-readme.md", "description": "payments"},
			map[string]any{"name": "rules", "path": "context/rules.json", "kind": "规则", "rows": 2, "description": "rules"},
			map[string]any{"name": "secret", "path": "context/secret.csv", "kind": "表", "rows": 1, "dictionary": "context/secret-dict.md", "description": "not for every task"},
		},
		"documents":  []any{map[string]any{"path": "context/manual.md", "description": "the manual"}},
		"tasks":      []any{map[string]any{"path": "tasks/dev.jsonl", "count": 2, "answers": true, "scoring": "exact"}},
		"compute":    map[string]any{"query_timeout_seconds": 5, "max_rows": 200, "max_queries": 100},
		"parameters": map[string]any{"significance": 0.05},
		"source":     "https://example.com", "license": "CC0", "attribution": "nobody",
		"files": list,
	}
	if edit != nil {
		edit(m)
	}
	return m
}

// fixture writes the package, with the manifest edit makes, in a directory
// of its own.
func fixture(t *testing.T, rows int, edit func(m map[string]any)) string {
	t.Helper()
	dir := t.TempDir()
	contents := files(rows)
	for name, data := range contents {
		write(t, dir, name, data)
	}
	data, err := json.Marshal(manifest(contents, edit))
	if err != nil {
		t.Fatal(err)
	}
	write(t, dir, "package.json", string(data))
	return dir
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

var everyFixtureSource = taskpack.Grant{Sources: []string{"payments", "rules", "secret"}}

func open(t *testing.T, dir string, grant taskpack.Grant) *taskpack.Env {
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

// TestAPackageMustBeWhole: a manifest is refused, saying why, without a task
// type, with a data source, dictionary, document or question file not among
// its files, with a file outside the package, with no compute limits, or with
// a field it does not know.
func TestAPackageMustBeWhole(t *testing.T) {
	if _, err := taskpack.Load(fixture(t, 3, nil)); err != nil {
		t.Fatalf("the fixture: %v", err)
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
		{"a question file not among the files", `question file "tasks/all.jsonl"`, func(m map[string]any) {
			m["tasks"] = []any{map[string]any{"path": "tasks/all.jsonl", "count": 1}}
		}},
		{"a file outside the package", `"../escape.csv" must be a path inside`, func(m map[string]any) {
			m["files"].([]any)[0].(map[string]any)["path"] = "../escape.csv"
		}},
		{"a source named as no table can be", `data source "Payments"`, func(m map[string]any) {
			m["data_sources"].([]any)[0].(map[string]any)["name"] = "Payments"
		}},
		{"no compute limits", "max_queries must each be set", func(m map[string]any) {
			m["compute"] = map[string]any{"query_timeout_seconds": 5, "max_rows": 200}
		}},
		{"an unknown field", `unknown field "environment"`, func(m map[string]any) { m["environment"] = map[string]any{} }},
	} {
		_, err := taskpack.Load(fixture(t, 3, c.edit))
		if err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v, want it to say %q", c.name, err, c.says)
		}
	}
}

// TestAPackageOpensOnlyWhole: a package whose file does not match its
// manifest does not open.
func TestAPackageOpensOnlyWhole(t *testing.T) {
	dir := fixture(t, 3, nil)
	write(t, dir, "context/manual.md", "# Manual\nA fine applies above 9%.")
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

// TestTheDatabaseIsBuiltOnceFromItsData: a package's database is built once,
// and again only when its data changes.
func TestTheDatabaseIsBuiltOnceFromItsData(t *testing.T) {
	dir := fixture(t, 3, nil)
	open(t, dir, everyFixtureSource).Close()
	db := filepath.Join(dir, "taskpack.sqlite")
	first, err := os.Stat(db)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	open(t, dir, everyFixtureSource).Close()
	if again, _ := os.Stat(db); !again.ModTime().Equal(first.ModTime()) {
		t.Error("the database was built again from the same data")
	}
	// Five payments now, and the manifest's checksums with them.
	contents := files(5)
	write(t, dir, "context/payments.csv", contents["context/payments.csv"])
	data, _ := json.Marshal(manifest(contents, nil))
	write(t, dir, "package.json", string(data))
	if got := query(t, open(t, dir, everyFixtureSource), "SELECT count(*) FROM payments"); !strings.Contains(got, "\n5\n") {
		t.Errorf("not built again from the new data: %s", got)
	}
	if _, err := os.Stat(db + ".part"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a partial database was left: %v", err)
	}
}

// TestATaskReadsWhatItIsGranted: a task reads the data sources it is granted
// and nothing else: not another source, not the schema, not what the
// database records of itself; it writes nothing, attaches nothing, sets no
// pragma. It sees only the granted sources and their dictionaries.
func TestATaskReadsWhatItIsGranted(t *testing.T) {
	dir := fixture(t, 3, nil)
	env := open(t, dir, taskpack.Grant{Sources: []string{"payments", "rules"}})
	query(t, env, "SELECT p.merchant, r.rate FROM payments p JOIN rules r ON r.id = 1")
	query(t, env, "SELECT count(*) FROM PAYMENTS") // a table's name, as SQL has it, in any case
	query(t, env, "WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 3) SELECT sum(i), upper('x') FROM n")
	for _, sql := range []string{
		"SELECT * FROM secret",
		"SELECT * FROM main.secret",
		"SELECT * FROM SECRET",
		"SELECT p.merchant FROM payments p WHERE p.merchant IN (SELECT who FROM secret)",
		"WITH s AS (SELECT * FROM secret) SELECT count(*) FROM s",
		"WITH RECURSIVE s(x) AS (SELECT salary FROM secret UNION ALL SELECT x FROM s WHERE 0) SELECT * FROM s",
		"SELECT name FROM temp.sqlite_master",
		"SELECT name FROM sqlite_master",
		"SELECT name FROM sqlite_schema",
		"SELECT * FROM _taskpack",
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
	for _, grant := range []taskpack.Grant{{}, {Sources: []string{"payments", "orders"}}} {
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
		m["compute"] = map[string]any{"query_timeout_seconds": 1, "max_rows": 200, "max_queries": 4}
	})
	env := open(t, dir, taskpack.Grant{Sources: []string{"payments", "rules"}})
	got := query(t, env, "SELECT merchant FROM payments")
	if lines := strings.Count(got, "\n"); lines != 1+200+1 {
		t.Errorf("%d lines, want the header, 200 rows and the count", lines)
	}
	if !strings.Contains(got, "共 250 行，只返回前 200 行") {
		t.Errorf("the count is missing: %s", got[len(got)-120:])
	}
	if !strings.Contains(env.Sources(), "每条查询限时 1 秒，最多带回 200 行（并告知总行数）；本任务一共可以查询 4 次") {
		t.Errorf("the compute a task is told of:\n%s", env.Sources())
	}
	start := time.Now()
	_, err := env.Query(context.Background(), "WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n) SELECT count(*) FROM n")
	if err == nil || !strings.Contains(err.Error(), "longer than 1s") || time.Since(start) > 5*time.Second {
		t.Errorf("an endless query: %v after %s", err, time.Since(start))
	}
	query(t, env, "SELECT 1")
	if _, err := env.Query(context.Background(), "SELECT * FROM secret"); !errors.Is(err, taskpack.ErrNotGranted) {
		t.Fatalf("a fourth query: %v", err)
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

func TestQuestionsAreReadWithTheirAnswers(t *testing.T) {
	dir := fixture(t, 3, nil)
	qs, err := taskpack.Questions(dir, "tasks/dev.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	want := []taskpack.Question{
		{ID: "5", Question: "Which country?", Guidelines: "Just the code.", Level: "easy", Answer: "NL"},
		{ID: "7", Question: "How many?", Level: "hard", Answer: "3"},
	}
	if fmt.Sprint(qs) != fmt.Sprint(want) {
		t.Errorf("questions %+v", qs)
	}
	if _, err := taskpack.Questions(dir, "tasks/all.jsonl"); err == nil {
		t.Error("a set the manifest does not have was read")
	}
	miscounted := fixture(t, 3, func(m map[string]any) {
		m["tasks"].([]any)[0].(map[string]any)["count"] = 3
	})
	if _, err := taskpack.Questions(miscounted, "tasks/dev.jsonl"); err == nil || !strings.Contains(err.Error(), "the manifest says 3") {
		t.Errorf("a set of another count: %v", err)
	}
	unanswered := t.TempDir()
	contents := files(3)
	contents["tasks/dev.jsonl"] = `{"task_id": "5", "question": "Which country?"}` + "\n"
	for name, data := range contents {
		write(t, unanswered, name, data)
	}
	data, _ := json.Marshal(manifest(contents, func(m map[string]any) {
		m["tasks"].([]any)[0].(map[string]any)["count"] = 1
	}))
	write(t, unanswered, "package.json", string(data))
	if _, err := taskpack.Questions(unanswered, "tasks/dev.jsonl"); err == nil || !strings.Contains(err.Error(), "no answer") {
		t.Errorf("a question without its answer in a set with answers: %v", err)
	}
}
