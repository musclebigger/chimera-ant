package semanticagents

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"knowledge/production"
	"knowledge/runtime"
	"knowledge/runtime/sqlite"
	"knowledge/semantic"
)

// TestTheMembersReadTheLatestLayerThroughTheTools: what Knowledge Runtime keeps, at its
// latest version, is what the tools tell: each object of an ID, whatever its
// kind; a candidate as a layer's input names it; the layer even when the
// package carried cannot be read.
func TestTheMembersReadTheLatestLayerThroughTheTools(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store, err := sqlite.Open(filepath.Join(dir, "knowledge.db"))
	if err != nil {
		t.Fatal(err)
	}
	rt := runtime.New(store)
	defer rt.Close()
	worker := semantic.Caller{Role: semantic.RoleWorker, Name: "W1"}
	field := production.Field{Source: "payments", Type: semantic.Database, Name: "issuing_country", Version: "v1"}
	must(t, rt.WriteWork(ctx, worker, "work-W1", "task-W1", []production.Candidate{
		{ID: "N-01", Kind: semantic.Fact, Statement: "NL 的交易最多", Fields: []production.Field{field}},
		{ID: "N-02", Kind: semantic.Fact, Statement: "NL 的欺诈也最多", Fields: []production.Field{field}}},
		production.Acceptance{Task: "task-W1", Worker: "W1", By: "task-lead"}))
	_, err = rt.Submit(ctx, semantic.Caller{Role: semantic.RoleSemanticAgents, Name: "classifier"}, runtime.ChangeRequest{
		Key: "k1", Base: runtime.InitialVersion, Ops: []semantic.Op{
			semantic.CreateDomain{ID: "D", Name: "支付", Description: "支付数据"},
			semantic.DefineConcept{ID: "C-count", Domain: "D", Name: "笔数", Definition: "交易笔数"},
			semantic.AddNode{ID: "N-01", Domain: "D", Kind: semantic.Fact, Statement: "NL 的交易最多", Sources: []semantic.Source{{Work: "work-W1", Candidate: "N-01"}}},
			semantic.ClassifyNode{Node: "N-01", Concept: "C-count"},
			semantic.CreateIndex{ID: "X", Domain: "D", Scope: "交易量"},
			semantic.SetIndexNodes{Index: "X", Nodes: []string{"N-01"}},
			semantic.RaiseUnresolved{ID: "U-1", Index: "X", Kind: semantic.WeakEvidence,
				Subjects: []semantic.Subject{{Kind: semantic.KindNode, ID: "N-01"}}, Note: "只看了一个月"},
			semantic.AddNode{ID: "N-02", Domain: "D", Kind: semantic.Fact, Statement: "NL 的欺诈也最多", Sources: []semantic.Source{{Work: "work-W1", Candidate: "N-02"}}},
			semantic.DefineRelationType{ID: "RT-with", Name: "相伴", Definition: "一起出现"},
			semantic.Relate{ID: "R-1", Type: "RT-with", From: "N-01", To: "N-02"},
			semantic.RecordEvidence{ID: "E-1", Source: semantic.Source{Work: "work-W1", Candidate: "N-02"}, Field: semantic.Field{Source: "payments", Name: "issuing_country"}, Quote: "NL"},
			semantic.LinkEvidence{ID: "L-1", Evidence: "E-1", Relation: "R-1", Stance: semantic.Supports}}})
	must(t, err)
	_, err = rt.Correct(ctx, semantic.Caller{Role: semantic.RoleHuman, Name: "auditor"},
		runtime.Corrected{Type: runtime.CorrectsRule, Target: runtime.Ref{Kind: semantic.KindRule, ID: "R-1"}},
		runtime.ChangeRequest{Key: "rule", Base: 1, Reason: "r", Ops: []semantic.Op{
			semantic.SetRule{ID: "R-1", Statement: "统计结论不并进实体", Scope: semantic.RuleScope{Task: "consolidate"}}}})
	must(t, err)
	_, err = rt.Submit(ctx, semantic.Caller{Role: semantic.RoleHuman, Name: "auditor"}, runtime.ChangeRequest{
		Key: "restated", Base: 2, Reason: "the data was restated", Ops: []semantic.Op{
			semantic.UpdateSource{Source: "payments", Version: "v2", Historical: true, Change: semantic.Restructured, Fields: []string{"issuing_country"}}}})
	must(t, err)
	_, err = rt.Submit(ctx, semantic.Caller{Role: semantic.RoleSemanticAgents, Name: "classifier"}, runtime.ChangeRequest{
		Key: "k2", Base: 3, Ops: []semantic.Op{
			semantic.AddNode{ID: "work-W1/N-01", Domain: "D", Kind: semantic.Fact, Statement: "NL 的交易最多，按笔数", Sources: []semantic.Source{{Work: "work-W1", Candidate: "N-01"}}},
			semantic.AddNode{ID: "N-03", Domain: "D", Kind: semantic.Fact, Statement: "荷兰交易最多", Sources: []semantic.Source{{Work: "work-W1", Candidate: "N-01"}}},
			semantic.MergeNodes{Into: "N-01", Nodes: []string{"N-03"}}}})
	must(t, err)

	ro, err := sqlite.OpenReadOnly(filepath.Join(dir, "knowledge.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	v := layerView{rt: runtime.New(ro), inherited: filepath.Join(dir, "inherited.json")}
	overview, err := v.overview(ctx)
	must(t, err)
	for _, want := range []string{"语义版本 4", "- D 支付：支付数据", "- C-count 笔数（D，第 1 版）：交易笔数", "- N-01 [fact，D，classified，归在 C-count] NL 的交易最多",
		"- X（D，根索引）交易量；覆盖概念 无；组织节点 N-01", "- U-1（索引 X，weak_evidence，关于 node N-01）：只看了一个月"} {
		if !strings.Contains(overview, want) {
			t.Errorf("the overview has no %q:\n%s", want, overview)
		}
	}
	got, err := v.get(ctx, []string{"N-01", "R-1", "work-W1/N-01", "payments", "nothing"})
	must(t, err)
	for _, want := range []string{`"Concept": "C-count"`, "相连的关系 R-1：N-01 RT-with N-02", "证据关联 L-1：证据 E-1 supports", "统计结论不并进实体", "归并进来的节点 N-03：荷兰交易最多",
		"待复核：source payments restructured fields issuing_country to v2, older versions readable，依赖路径 evidence E-1 → relation R-1",
		`"Statement": "NL 的交易最多，按笔数"`, `"Version": "v2"`,
		`"Work": "work-W1"`, `"Name": "issuing_country"`, "nothing：没有这个对象"} {
		if !strings.Contains(got, want) {
			t.Errorf("got no %q:\n%s", want, got)
		}
	}
	// The candidate is told right after the node of its name, before the
	// next ID.
	if node, candidate, next := strings.Index(got, "NL 的交易最多，按笔数"), strings.Index(got, `"Worker": "W1"`), strings.Index(got, `"Version": "v2"`); !(node < candidate && candidate < next) {
		t.Errorf("work-W1/N-01's node at %d, its candidate at %d, payments at %d:\n%s", node, candidate, next, got)
	}
	if strings.Contains(overview, "带入的本体") {
		t.Errorf("an ontology carried with no package:\n%s", overview)
	}
	if none, err := (layerView{rt: v.rt}).overview(ctx); err != nil || strings.Contains(none, "带入的本体") {
		t.Errorf("the overview with no file named for a package: %v\n%s", err, none)
	}
	must(t, os.WriteFile(v.inherited, []byte(`{"Source": "dabstep`), 0o644))
	if overview, err := v.overview(ctx); err != nil || !strings.Contains(overview, "- D 支付：支付数据") || !strings.Contains(overview, "## 带入的本体\n读不出来：") {
		t.Errorf("the overview with a package half written: %v\n%s", err, overview)
	}
	p, err := json.Marshal(semantic.OntologyPackage{Source: "dabstep-run-1", Number: 3,
		Concepts: []semantic.PackagedConcept{{ID: "C-old", Domain: "D", ConceptTerms: semantic.ConceptTerms{Name: "旧概念", Definition: "以前的"}, Version: 2}}})
	must(t, err)
	must(t, os.WriteFile(v.inherited, p, 0o644))
	if overview, err := v.overview(ctx); err != nil || !strings.Contains(overview, "## 带入的本体（dabstep-run-1 第 v3 版") ||
		!strings.Contains(overview, "- 概念 C-old 旧概念（D，第 2 版）：以前的") {
		t.Errorf("the overview with a package carried: %v\n%s", err, overview)
	}
	rules, err := v.rules(ctx, semantic.RuleScope{Task: "consolidate"})
	if err != nil || !strings.Contains(rules, "R-1（第 1 版）：统计结论不并进实体") {
		t.Errorf("rules %q, %v", rules, err)
	}
	if rules, _ := v.rules(ctx, semantic.RuleScope{Task: "classify"}); rules != "没有适用的人工规则。" {
		t.Errorf("a rule of consolidation applies to classification: %q", rules)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
