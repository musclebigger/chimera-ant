package taskagents

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"knowledge/production"
	"knowledge/runtime"
	"knowledge/semantic"
)

var organizer = semantic.Caller{Role: semantic.RoleSemanticAgents, Name: "organizer"}

// populate gives rt a semantic layer of two nodes about issuing countries,
// one merged into the other, related to a third, with evidence, and returns
// its version.
func populate(t *testing.T, rt *runtime.Runtime) runtime.Version {
	t.Helper()
	field := production.Field{Source: "payments", Type: semantic.Database, Name: "issuing_country", Version: "sha256:ab"}
	err := rt.WriteWork(ctx, semantic.Caller{Role: semantic.RoleWorker, Name: "worker-1"}, "W1", "T1", []production.Candidate{
		{ID: "c1", Kind: semantic.Fact, Statement: "NL issues 29622 transactions, the most", Fields: []production.Field{field}},
		{ID: "c2", Kind: semantic.Fact, Statement: "the Netherlands issue the most transactions", Fields: []production.Field{field}},
		{ID: "c3", Kind: semantic.Entity, Statement: "issuing country NL", Fields: []production.Field{field}},
	}, production.Acceptance{Task: "T1", Worker: "worker-1", By: "lead"})
	if err != nil {
		t.Fatal(err)
	}
	return submit(t, rt, "organize",
		semantic.CreateDomain{ID: "D-pay", Name: "payments", Description: "card payments"},
		semantic.DefineRelationType{ID: "RT-about", Name: "about", Definition: "a fact about an entity"},
		semantic.DefineConcept{ID: "C-volume", Domain: "D-pay", Name: "transaction volume", Definition: "how many transactions"},
		semantic.AddNode{ID: "N1", Domain: "D-pay", Kind: semantic.Fact, Statement: "NL issues 29622 transactions, the most", Sources: []semantic.Source{{Work: "W1", Candidate: "c1"}}},
		semantic.AddNode{ID: "N2", Domain: "D-pay", Kind: semantic.Fact, Statement: "the Netherlands issue the most transactions", Sources: []semantic.Source{{Work: "W1", Candidate: "c2"}}},
		semantic.AddNode{ID: "N3", Domain: "D-pay", Kind: semantic.Entity, Statement: "issuing country NL", Sources: []semantic.Source{{Work: "W1", Candidate: "c3"}}},
		semantic.ClassifyNode{Node: "N1", Concept: "C-volume"},
		semantic.ClassifyNode{Node: "N2", Concept: "C-volume"},
		semantic.MergeNodes{Into: "N1", Nodes: []string{"N2"}},
		semantic.Relate{ID: "R1", Type: "RT-about", From: "N1", To: "N3", Basis: []string{"the count is NL's"}},
		semantic.RecordEvidence{ID: "E1", Source: semantic.Source{Work: "W1", Candidate: "c1"}, Field: semantic.Field{Source: "payments", Name: "issuing_country"}, Quote: "NL 29622"},
		semantic.LinkEvidence{ID: "L1", Evidence: "E1", Node: "N1", Stance: semantic.Supports, Degree: semantic.Strong},
	)
}

func submit(t *testing.T, rt *runtime.Runtime, reason string, ops ...semantic.Op) runtime.Version {
	t.Helper()
	return submitAs(t, rt, organizer, reason, ops...)
}

func submitAs(t *testing.T, rt *runtime.Runtime, caller semantic.Caller, reason string, ops ...semantic.Op) runtime.Version {
	t.Helper()
	var base runtime.Version
	if err := rt.View(ctx, func(r runtime.Reader) (err error) {
		base, err = r.Version()
		return err
	}); err != nil {
		t.Fatal(err)
	}
	receipt, err := rt.Submit(ctx, caller, runtime.ChangeRequest{Run: "R1", Key: reason, Base: base, Reason: reason, Ops: ops})
	if err != nil {
		t.Fatal(err)
	}
	return receipt.Request.Version
}

// serveKnowledge serves k and connects an MCP client to it, as an asker's
// harness would.
func serveKnowledge(t *testing.T, k Knowledge) *mcp.ClientSession {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	toServer, fromClient := io.Pipe()
	toClient, fromServer := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- ServeKnowledge(ctx, k, toServer, fromServer) }()
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "v1"}, nil).
		Connect(ctx, &mcp.IOTransport{Reader: toClient, Writer: fromClient}, nil)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		session.Close()
		cancel()
		<-done
	})
	return session
}

func ask(t *testing.T, s *mcp.ClientSession, tool string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	var b strings.Builder
	for _, c := range res.Content {
		b.WriteString(c.(*mcp.TextContent).Text)
	}
	return b.String(), res.IsError
}

// TestTheSemanticLayerIsAskedAtItsVersion: the knowledge tool tells what the
// semantic layer holds at the version it serves, not what was committed
// after: its overview, the nodes in use a keyword or a concept finds, and a
// node with what was merged into it, its relations and its evidence.
func TestTheSemanticLayerIsAskedAtItsVersion(t *testing.T) {
	f := newFixture(t, nil)
	rt := f.e.Knowledge
	v := populate(t, rt)
	submit(t, rt, "later", semantic.AddNode{ID: "N9", Domain: "D-pay", Kind: semantic.Fact, Statement: "committed later, NL", Sources: []semantic.Source{{Work: "W1", Candidate: "c3"}}})
	dir := t.TempDir()
	k := Knowledge{Runtime: rt, Version: v, MaxAsks: 10, Usage: filepath.Join(dir, "asks"), Reads: filepath.Join(dir, "reads")}
	s := serveKnowledge(t, k)

	tools, err := s.ListTools(context.Background(), nil)
	if err != nil || len(tools.Tools) != 4 {
		t.Fatalf("tools %v, %v", tools, err)
	}
	// A client refuses every tool for one whose properties are not an object.
	for _, tool := range tools.Tools {
		data, _ := json.Marshal(tool.InputSchema)
		var schema struct {
			Type       string          `json:"type"`
			Properties json.RawMessage `json:"properties"`
		}
		if err := json.Unmarshal(data, &schema); err != nil || schema.Type != "object" || (schema.Properties != nil && schema.Properties[0] != '{') {
			t.Errorf("%s: input schema %s", tool.Name, data)
		}
	}
	for tool, want := range map[string][]string{
		"semantic_overview": {fmt.Sprintf("语义版本 %d", v), "D-pay payments：card payments", "C-volume transaction volume（D-pay）", "RT-about about", "已归类 1，未归类 1，已归并 1"},
	} {
		got, isErr := ask(t, s, tool, nil)
		for _, w := range want {
			if isErr || !strings.Contains(got, w) {
				t.Errorf("%s lacks %q:\n%s", tool, w, got)
			}
		}
	}
	found, _ := ask(t, s, "semantic_find", map[string]any{"q": "nl"})
	if !strings.Contains(found, "找到 2 个节点") || !strings.Contains(found, "N1 [fact]") || strings.Contains(found, "N2") || strings.Contains(found, "N9") {
		t.Errorf("finding nl, merged and later nodes left out:\n%s", found)
	}
	byConcept, _ := ask(t, s, "semantic_find", map[string]any{"concept": "C-volume"})
	if !strings.Contains(byConcept, "找到 1 个节点") || !strings.Contains(byConcept, "N1") {
		t.Errorf("finding by concept:\n%s", byConcept)
	}
	n1, _ := ask(t, s, "semantic_node", map[string]any{"id": "N1"})
	for _, w := range []string{"N1 [fact] NL issues 29622 transactions, the most", "（概念 C-volume）", "归并进来的：N2", "关系 R1 RT-about：N1 → N3（另一端：issuing country NL）",
		"证据 E1（supports）：payments.issuing_country，来源版本 sha256:ab，有效，原文「NL 29622」"} {
		if !strings.Contains(n1, w) {
			t.Errorf("node N1 lacks %q:\n%s", w, n1)
		}
	}
	if got, isErr := ask(t, s, "semantic_node", map[string]any{"id": "N9"}); !isErr {
		t.Errorf("a node committed after the version: %s", got)
	}
	// Five asks, four of them read: the one of N9 failed.
	if used, _ := count(k.Usage); used != 5 {
		t.Errorf("asks counted %d, want 5", used)
	}
	if reads, _ := count(k.Reads); reads != 4 {
		t.Errorf("reads counted %d, want 4", reads)
	}

	// The source changed since: the evidence waits to be checked again.
	later := submitAs(t, rt, semantic.Caller{Role: semantic.RoleHuman, Name: "auditor"}, "the source changed",
		semantic.UpdateSource{Source: "payments", Version: "sha256:cd", Historical: true, Change: semantic.Restructured, Fields: []string{"issuing_country"}})
	k.Version = later
	if got, _ := ask(t, serveKnowledge(t, k), "semantic_node", map[string]any{"id": "N1"}); !strings.Contains(got, "证据 E1（supports）：payments.issuing_country，来源版本 sha256:ab，待复核") {
		t.Errorf("evidence pending told as valid:\n%s", got)
	}
}

// TestTheItemsHandedBackAreAskedFor: semantic_open_items lists the items
// handed back at the version, those a keyword finds; none else.
func TestTheItemsHandedBackAreAskedFor(t *testing.T) {
	f := newFixture(t, nil)
	v := leaveOpen(t, f.e.Knowledge)
	dir := t.TempDir()
	k := Knowledge{Runtime: f.e.Knowledge, Version: v, MaxAsks: 10, Usage: filepath.Join(dir, "asks"), Reads: filepath.Join(dir, "reads")}
	s := serveKnowledge(t, k)
	all, _ := ask(t, s, "semantic_open_items", nil)
	if !strings.Contains(all, "U1（证据不足，关于 node N3）：only one field backs NL") || !strings.Contains(all, "U2（互相矛盾") || strings.Contains(all, "U3") || strings.Contains(all, "U4") || strings.Contains(all, "U5") {
		t.Errorf("the items handed back:\n%s", all)
	}
	if some, _ := ask(t, s, "semantic_open_items", map[string]any{"q": "MERCHANTS"}); !strings.Contains(some, "U2") || strings.Contains(some, "U1") {
		t.Errorf("the items a keyword finds:\n%s", some)
	}
	if none, _ := ask(t, s, "semantic_open_items", map[string]any{"q": "nothing like it"}); !strings.Contains(none, "没有这样的事项") {
		t.Errorf("no item found:\n%s", none)
	}
	// Each is an ask, none a read an answer may rest on.
	if used, _ := count(k.Usage); used != 3 {
		t.Errorf("asks counted %d, want 3", used)
	}
	if reads, _ := count(k.Reads); reads != 0 {
		t.Errorf("reads counted %d, want none", reads)
	}
}

// TestAnItemLongerThanAPageLeavesTheNextPageTold: an item longer than a
// page is cut, and the items after it are still reached.
func TestAnItemLongerThanAPageLeavesTheNextPageTold(t *testing.T) {
	f := newFixture(t, nil)
	populate(t, f.e.Knowledge)
	node := []semantic.Subject{{Kind: semantic.KindNode, ID: "N3"}}
	v := submit(t, f.e.Knowledge, "a long one",
		semantic.CreateIndex{ID: "I1", Domain: "D-pay", Scope: "transaction volume"},
		semantic.RaiseUnresolved{ID: "U-1", Index: "I1", Kind: semantic.WeakEvidence, Subjects: node, Note: strings.Repeat("很长的说明", 3000)},
		semantic.RaiseUnresolved{ID: "U-2", Index: "I1", Kind: semantic.WeakEvidence, Subjects: node, Note: "short"})
	s := serveKnowledge(t, Knowledge{Runtime: f.e.Knowledge, Version: v, MaxAsks: 10, Usage: filepath.Join(t.TempDir(), "asks")})
	first, _ := ask(t, s, "semantic_open_items", nil)
	if len(first) > maxAnswer || !strings.Contains(first, "U-1") || !strings.Contains(first, "这个事项太长") || !strings.Contains(first, "用 offset=1 接着看") {
		t.Fatalf("the first page, %d bytes:\n%.300s…%s", len(first), first, first[max(0, len(first)-300):])
	}
	if second, _ := ask(t, s, "semantic_open_items", map[string]any{"offset": 1}); !strings.Contains(second, "U-2（证据不足，关于 node N3）：short") {
		t.Errorf("the item after the long one:\n%s", second)
	}
}

// TestEveryItemHandedBackIsReachedPageByPage: items past a page are reached
// by offset, each once, none cut off.
func TestEveryItemHandedBackIsReachedPageByPage(t *testing.T) {
	f := newFixture(t, nil)
	populate(t, f.e.Knowledge)
	ops := []semantic.Op{semantic.CreateIndex{ID: "I1", Domain: "D-pay", Scope: "transaction volume"}}
	for i := 1; i <= 120; i++ {
		ops = append(ops, semantic.RaiseUnresolved{ID: fmt.Sprintf("U-%03d", i), Index: "I1", Kind: semantic.WeakEvidence,
			Subjects: []semantic.Subject{{Kind: semantic.KindNode, ID: "N3"}}, Note: strings.Repeat("同一个说明", 20)})
	}
	v := submit(t, f.e.Knowledge, "many open", ops...)
	s := serveKnowledge(t, Knowledge{Runtime: f.e.Knowledge, Version: v, MaxAsks: 100, Usage: filepath.Join(t.TempDir(), "asks")})
	seen := map[string]int{}
	offset, pages := 0, 0
	for {
		page, isErr := ask(t, s, "semantic_open_items", map[string]any{"q": "N3", "offset": offset})
		if isErr || len(page) > maxAnswer || strings.Contains(page, "结果太长") {
			t.Fatalf("page at offset %d cut or failed:\n%s", offset, page)
		}
		pages++
		for _, id := range regexp.MustCompile(`U-\d{3}`).FindAllString(page, -1) {
			seen[id]++
		}
		m := regexp.MustCompile(`用 offset=(\d+) 接着看`).FindStringSubmatch(page)
		if m == nil {
			break
		}
		offset, _ = strconv.Atoi(m[1])
	}
	if len(seen) != 120 || pages < 2 {
		t.Errorf("reached %d of 120 items in %d pages", len(seen), pages)
	}
	for id, n := range seen {
		if n != 1 {
			t.Errorf("%s listed %d times", id, n)
		}
	}
}

// TestANodeIsToldWithAllMergedIntoIt: a node merged into one merged into
// another is the last one's too, with its evidence.
func TestANodeIsToldWithAllMergedIntoIt(t *testing.T) {
	f := newFixture(t, nil)
	rt := f.e.Knowledge
	populate(t, rt)
	field := production.Field{Source: "payments", Type: semantic.Database, Name: "card_scheme", Version: "sha256:ab"}
	if err := rt.WriteWork(ctx, semantic.Caller{Role: semantic.RoleWorker, Name: "worker-2"}, "W2", "T2",
		[]production.Candidate{{ID: "c4", Kind: semantic.Fact, Statement: "NL issues the most, again", Fields: []production.Field{field}}},
		production.Acceptance{Task: "T2", Worker: "worker-2", By: "lead"}); err != nil {
		t.Fatal(err)
	}
	v := submit(t, rt, "a chain of merges",
		semantic.AddNode{ID: "N4", Domain: "D-pay", Kind: semantic.Fact, Statement: "NL issues the most, again", Sources: []semantic.Source{{Work: "W2", Candidate: "c4"}}},
		semantic.ClassifyNode{Node: "N4", Concept: "C-volume"},
		semantic.RecordEvidence{ID: "E4", Source: semantic.Source{Work: "W2", Candidate: "c4"}, Field: semantic.Field{Source: "payments", Name: "card_scheme"}, Quote: "again"},
		semantic.LinkEvidence{ID: "L4", Evidence: "E4", Node: "N4", Stance: semantic.Supports, Degree: semantic.Strong},
		semantic.AddNode{ID: "N5", Domain: "D-pay", Kind: semantic.Fact, Statement: "the top issuer", Sources: []semantic.Source{{Work: "W2", Candidate: "c4"}}},
		semantic.ClassifyNode{Node: "N5", Concept: "C-volume"},
		semantic.MergeNodes{Into: "N5", Nodes: []string{"N4"}},
		semantic.MergeNodes{Into: "N1", Nodes: []string{"N5"}},
	)
	dir := t.TempDir()
	got, _ := ask(t, serveKnowledge(t, Knowledge{Runtime: rt, Version: v, MaxAsks: 5, Usage: filepath.Join(dir, "asks")}), "semantic_node", map[string]any{"id": "N1"})
	for _, w := range []string{"归并进来的：N5", "归并进来的：N4", "证据 E4（supports）：payments.card_scheme"} {
		if !strings.Contains(got, w) {
			t.Errorf("node N1 lacks %q:\n%s", w, got)
		}
	}
	// Withdrawn since, N5 is none of N1's, nor what was merged into it.
	w := submit(t, rt, "N5 was wrong", semantic.Invalidate{Kind: semantic.KindNode, ID: "N5", Reason: "wrong"})
	got, _ = ask(t, serveKnowledge(t, Knowledge{Runtime: rt, Version: w, MaxAsks: 5, Usage: filepath.Join(dir, "asks2")}), "semantic_node", map[string]any{"id": "N1"})
	if strings.Contains(got, "N5") || strings.Contains(got, "N4") || !strings.Contains(got, "归并进来的：N2") {
		t.Errorf("node N1, N5 withdrawn:\n%s", got)
	}
}

// TestADecisionAsksNoMoreThanItMay: the asks of one decision are counted
// across the tool servers its members start, and past the most it may, an
// ask is refused, saying to decide on what was asked.
func TestADecisionAsksNoMoreThanItMay(t *testing.T) {
	f := newFixture(t, nil)
	v := populate(t, f.e.Knowledge)
	k := Knowledge{Runtime: f.e.Knowledge, Version: v, MaxAsks: 3, Usage: filepath.Join(t.TempDir(), "asks")}
	first, second := serveKnowledge(t, k), serveKnowledge(t, k)
	for _, s := range []*mcp.ClientSession{first, second, first} {
		if got, isErr := ask(t, s, "semantic_overview", nil); isErr {
			t.Fatalf("an ask within the most: %s", got)
		}
	}
	got, isErr := ask(t, second, "semantic_find", map[string]any{"q": "NL"})
	if !isErr || !strings.Contains(got, "请根据已经问到的给出决定") {
		t.Errorf("an ask past the most: %s", got)
	}

	// Asks made at once are taken one at a time: of twenty, one ask left
	// is taken once.
	k.Usage, k.MaxAsks = filepath.Join(t.TempDir(), "asks"), 1
	var (
		wg    sync.WaitGroup
		taken atomic.Int32
	)
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if k.take() == nil {
				taken.Add(1)
			}
		}()
	}
	wg.Wait()
	if taken.Load() != 1 {
		t.Errorf("%d asks taken at once of one left", taken.Load())
	}
}
