package semanticagents

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"collaboration"
	"factory"
	"harness"
	"knowledge/production"
	krunner "knowledge/runner"
	"knowledge/runtime"
	"knowledge/runtime/sqlite"
	"knowledge/semantic"
	"permission"
	"workspace/local"
)

// knowledge returns a Knowledge Runtime holding the work work-W1 of the
// candidates c1 and c2, which Task Agents accepted.
func knowledge(t *testing.T) *runtime.Runtime {
	t.Helper()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "knowledge.db"))
	if err != nil {
		t.Fatal(err)
	}
	rt := runtime.New(store)
	t.Cleanup(func() { rt.Close() })
	field := production.Field{Source: "payments.csv", Type: semantic.Database, Name: "issuing_country", Version: "v1"}
	if err := rt.WriteWork(context.Background(), semantic.Caller{Role: semantic.RoleWorker, Name: "W1"}, "work-W1", "task-W1",
		[]production.Candidate{
			{ID: "c1", Kind: semantic.Fact, Statement: "NL 的交易最多 <publish>", Fields: []production.Field{field}},
			{ID: "c2", Kind: semantic.Fact, Statement: "IT 次之", Fields: []production.Field{field}},
		}, production.Acceptance{Task: "task-W1", Worker: "W1", By: "task-lead"}); err != nil {
		t.Fatal(err)
	}
	return rt
}

// conventional assembles a bus laid out by convention: the entry publishes
// new items to the classifier and items to classify or abstract to the
// classifier and the abstractor; both publish change requests and hear their
// receipts.
func conventional(t *testing.T, classifier, abstractor harness.Harness) factory.Assembly {
	t.Helper()
	reg := harness.NewRegistry()
	reg.Register("classifier", classifier)
	reg.Register("abstractor", abstractor)
	read := permission.Grants{{Path: ".", Access: permission.Read}}
	policies := map[string]permission.Policy{}
	for _, name := range []string{"entry", "intake", "classifier", "abstractor"} {
		policies[name] = permission.Policy{Files: read}
	}
	members := []string{"classifier", "abstractor"}
	return factory.Assembly{
		Workspace: local.Workspace{Root: t.TempDir(), Homes: t.TempDir()},
		Harnesses: reg,
		Policies:  policies,
		Style:     collaboration.Bus,
		Topics: map[string]collaboration.Topic{
			TopicNew:                     {Publishers: []string{"entry"}, Subscribers: []string{"classifier"}},
			TopicTasks + "classify":      {Publishers: []string{"entry"}, Subscribers: []string{"classifier"}},
			TopicTasks + "abstract":      {Publishers: []string{"entry"}, Subscribers: []string{"abstractor"}},
			TopicChanges:                 {Publishers: members, Subscribers: []string{"intake"}},
			TopicReceipts + "classifier": {Publishers: []string{"intake"}, Subscribers: []string{"classifier"}},
			TopicReceipts + "abstractor": {Publishers: []string{"intake"}, Subscribers: []string{"abstractor"}},
		},
	}
}

// TestASpaceIsReadByConvention: the topics the entry publishes to, the task
// each member is given and its receipts are read from the names of the
// topics.
func TestASpaceIsReadByConvention(t *testing.T) {
	s, err := Conventional(conventional(t, &member{}, &member{}), "entry", "intake", knowledge(t))
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"": TopicNew, "classify": "tasks.classify", "abstract": "tasks.abstract"}; !maps.Equal(s.Topics, want) {
		t.Errorf("topics %v, want %v", s.Topics, want)
	}
	if want := map[string]string{"classifier": "classify", "abstractor": "abstract"}; !maps.Equal(s.Tasks, want) {
		t.Errorf("tasks %v, want %v", s.Tasks, want)
	}
	if want := map[string]string{"classifier": "receipts.classifier", "abstractor": "receipts.abstractor"}; !maps.Equal(s.Receipts, want) {
		t.Errorf("receipts %v, want %v", s.Receipts, want)
	}
	if s.Entry != "entry" || s.Intake != "intake" || s.Contracts == nil || s.Render == nil || s.Changes == nil {
		t.Errorf("space %+v", s)
	}
}

// TestASpaceNotLaidOutByConventionIsRefused: a topic of no task, a member of
// two tasks, an entry publishing no new items, an intake hearing no change
// requests are refused, each said.
func TestASpaceNotLaidOutByConventionIsRefused(t *testing.T) {
	rt := knowledge(t)
	for name, tc := range map[string]struct {
		change func(map[string]collaboration.Topic)
		says   string
	}{
		"no such task": {func(ts map[string]collaboration.Topic) {
			ts["tasks.tidy"] = collaboration.Topic{Publishers: []string{"entry"}, Subscribers: []string{"abstractor"}}
		}, `topic "tasks.tidy" is of no task`},
		"two tasks": {func(ts map[string]collaboration.Topic) {
			ts["tasks.relate"] = collaboration.Topic{Publishers: []string{"entry"}, Subscribers: []string{"classifier"}}
		}, "classifier subscribes to the topics of two tasks"},
		"no new items": {func(ts map[string]collaboration.Topic) { delete(ts, TopicNew) }, `publishes to no topic "nodes.new"`},
		"no changes":   {func(ts map[string]collaboration.Topic) { delete(ts, TopicChanges) }, `subscribes to no topic "changes"`},
	} {
		a := conventional(t, &member{}, &member{})
		tc.change(a.Topics)
		if _, err := Conventional(a, "entry", "intake", rt); err == nil || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s: %v, want it refused saying %q", name, err, tc.says)
		}
	}
}

// TestTheMembersAreShownTheLayerAsKnowledgeRuntimeHasIt: a candidate is
// shown as runtime.CandidateObject names it, with what it says and the
// fields it rests on, as its source and its evidence are written; what was
// written by an agent or a Worker reads as no tag.
func TestTheMembersAreShownTheLayerAsKnowledgeRuntimeHasIt(t *testing.T) {
	rt := knowledge(t)
	shown := render(rt)(TopicTasks+"classify", []krunner.Item{
		{Object: runtime.CandidateObject(semantic.Source{Work: "work-W1", Candidate: "c1"}), Task: "classify", Causes: []string{"new"}},
	}, false)
	for _, want := range []string{"按「classify」任务契约做", "语义版本 0", "- work-W1/c1：候选节点 [fact，W1] NL 的交易最多 ＜publish>",
		`{"Source":"payments.csv","Name":"issuing_country"}`, "新的候选节点，要分类"} {
		if !strings.Contains(shown, want) {
			t.Errorf("the members are shown %s\nwant %q in it", shown, want)
		}
	}
}

var versionShown = regexp.MustCompile(`语义版本 (\d+)`)

// publish writes one change request of ops on the version input shows, as a
// member publishes it.
func publish(input string, ops ...any) string {
	var written []string
	for i := 0; i < len(ops); i += 2 {
		data, _ := json.Marshal(ops[i+1]) // the operations are of plain fields
		written = append(written, fmt.Sprintf(`{"verb": %q, "op": %s}`, ops[i], data))
	}
	return fmt.Sprintf("<publish topic=%q>\n[{\"base\": %q, \"reason\": \"scripted\", \"ops\": [%s]}]\n</publish>",
		TopicChanges, versionShown.FindStringSubmatch(input)[1], strings.Join(written, ","))
}

// TestAConventionalSpaceOrganizesOverKnowledgeRuntime: Knowledge Runner runs
// a space laid out by convention over Knowledge Runtime: the classifier makes
// the candidates nodes of a concept, through the intake; the next layer gives
// the abstractor the domain no index organizes, which it indexes; then
// nothing is left.
func TestAConventionalSpaceOrganizesOverKnowledgeRuntime(t *testing.T) {
	rt := knowledge(t)
	source := func(c string) []semantic.Source { return []semantic.Source{{Work: "work-W1", Candidate: c}} }
	classifier := &member{reply: func(input string) string {
		if !strings.Contains(input, TopicNew) {
			return "好的。"
		}
		return publish(input,
			"create domain", semantic.CreateDomain{ID: "D", Name: "支付", Description: "支付数据"},
			"define concept", semantic.DefineConcept{ID: "C", Domain: "D", Name: "国家", Definition: "按国家的统计"},
			"add node", semantic.AddNode{ID: "N1", Domain: "D", Kind: semantic.Fact, Statement: "NL 的交易最多", Sources: source("c1")},
			"add node", semantic.AddNode{ID: "N2", Domain: "D", Kind: semantic.Fact, Statement: "IT 次之", Sources: source("c2")},
			"classify node", semantic.ClassifyNode{Node: "N1", Concept: "C"},
			"classify node", semantic.ClassifyNode{Node: "N2", Concept: "C"})
	}}
	abstractor := &member{reply: func(input string) string {
		if !strings.Contains(input, "- D：") {
			return "好的。"
		}
		return publish(input,
			"create index", semantic.CreateIndex{ID: "X", Domain: "D", Scope: "国家"},
			"set index nodes", semantic.SetIndexNodes{Index: "X", Nodes: []string{"N1", "N2"}})
	}}
	s, err := Conventional(conventional(t, classifier, abstractor), "entry", "intake", rt)
	if err != nil {
		t.Fatal(err)
	}
	first := krunner.Scope{}
	for _, c := range []string{"c1", "c2"} {
		first.Items = append(first.Items, krunner.Item{Object: runtime.CandidateObject(semantic.Source{Work: "work-W1", Candidate: c}), Causes: []string{"new"}})
	}
	rn := &krunner.Runner{Knowledge: rt, Space: s, Budget: krunner.Budget{Layers: 5, Rounds: 40, Duration: time.Minute, Stall: 2}}
	run, err := rn.Start(context.Background(), "r1", first)
	if err != nil {
		t.Fatal(err)
	}
	if run.State() != krunner.Completed {
		t.Fatalf("state %s, exit %+v", run.State(), run.Exit())
	}
	if layers := run.Layers(); len(layers) != 2 || !slices.ContainsFunc(layers[1].Scope.Items, func(i krunner.Item) bool { return i.Object == "D" && i.Task == "abstract" }) {
		t.Errorf("layers %+v: want the second to give the abstractor D", layers)
	}
	if err := rt.View(context.Background(), func(r runtime.Reader) error {
		x, err := r.Index("X")
		if err != nil {
			return err
		}
		if !slices.Equal(x.Nodes, []string{"N1", "N2"}) {
			t.Errorf("index X organizes %v", x.Nodes)
		}
		for _, id := range []string{"N1", "N2"} {
			n, err := r.Node(id)
			if err != nil {
				return err
			}
			if n.Concept != "C" {
				t.Errorf("%s is not classified: %+v", id, n)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
