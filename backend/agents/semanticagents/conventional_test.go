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
	"prompt"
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
// new items to the classifier and the items of each task to the member given
// it, the classifier and the abstractor among them; the members publish
// change requests and hear their receipts.
func conventional(t *testing.T, classifier, abstractor harness.Harness) factory.Assembly {
	t.Helper()
	given := map[string]harness.Harness{"classify": classifier, "abstract": abstractor,
		"consolidate": &member{}, "relate": &member{}, "verify": &member{}}
	reg := harness.NewRegistry()
	read := permission.Grants{{Path: ".", Access: permission.Read}}
	policies := map[string]permission.Policy{"entry": {Files: read}, "intake": {Files: read}}
	bind, contracts := map[string][]string{}, map[string]string{}
	topics := map[string]collaboration.Topic{
		TopicNew: {Publishers: []string{"entry"}, Subscribers: []string{"classify-er"}},
	}
	var members []string
	for _, task := range slices.Sorted(maps.Keys(given)) {
		m := task + "-er"
		members = append(members, m)
		reg.Register(m, given[task])
		policies[m] = permission.Policy{Files: read}
		bind[m] = []string{TaskContracts[task].Prompt}
		contracts[TaskContracts[task].Prompt] = "按「" + task + "」任务契约做。"
		topics[TopicTasks+task] = collaboration.Topic{Publishers: []string{"entry"}, Subscribers: []string{m}}
		topics[TopicReceipts+m] = collaboration.Topic{Publishers: []string{"intake"}, Subscribers: []string{m}}
	}
	topics[TopicChanges] = collaboration.Topic{Publishers: members, Subscribers: []string{"intake"}}
	lib, err := prompt.NewLibrary(contracts)
	if err != nil {
		t.Fatal(err)
	}
	return factory.Assembly{
		Workspace: local.Workspace{Root: t.TempDir(), Homes: t.TempDir()},
		Harnesses: reg,
		Policies:  policies,
		Prompts:   lib,
		Bind:      bind,
		Style:     collaboration.Bus,
		Topics:    topics,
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
	topics, tasks, receipts := map[string]string{"": TopicNew}, map[string]string{}, map[string]string{}
	for task := range TaskContracts {
		topics[task] = TopicTasks + task
		tasks[task+"-er"] = task
		receipts[task+"-er"] = TopicReceipts + task + "-er"
	}
	if !maps.Equal(s.Topics, topics) {
		t.Errorf("topics %v, want %v", s.Topics, topics)
	}
	if !maps.Equal(s.Tasks, tasks) {
		t.Errorf("tasks %v, want %v", s.Tasks, tasks)
	}
	if !maps.Equal(s.Receipts, receipts) {
		t.Errorf("receipts %v, want %v", s.Receipts, receipts)
	}
	if s.Entry != "entry" || s.Intake != "intake" || s.Contracts == nil || s.Render == nil || s.Changes == nil {
		t.Errorf("space %+v", s)
	}
}

// TestASpaceNotLaidOutByConventionIsRefused: a topic of no task, a task with
// no topic, a topic of a task or of new items another than the entry
// publishes to, a task no member subscribes to, the entry or the intake given
// a task, an entry subscribing to a topic, receipts another than the intake
// publishes to, change requests another than the intake hears, a member of
// several tasks or publishing no change requests, an entry publishing no new
// items, new items to no member or to one that adds no nodes, an intake
// hearing no change requests are refused, each said once, as is a member
// whose prompt has not the contract of its task.
func TestASpaceNotLaidOutByConventionIsRefused(t *testing.T) {
	rt := knowledge(t)
	for name, tc := range map[string]struct {
		change func(map[string]collaboration.Topic)
		says   string
	}{
		"no such task": {func(ts map[string]collaboration.Topic) {
			ts["tasks.tidy"] = collaboration.Topic{Publishers: []string{"entry"}, Subscribers: []string{"abstract-er"}}
		}, `topic "tasks.tidy" is of no task`},
		"a task with no topic": {func(ts map[string]collaboration.Topic) { delete(ts, "tasks.verify") }, `no topic "tasks.verify" for task verify`},
		"a task the entry does not publish": {func(ts map[string]collaboration.Topic) {
			ts["tasks.verify"] = collaboration.Topic{Publishers: []string{"relate-er"}, Subscribers: []string{"verify-er"}}
		}, `topic "tasks.verify" is for the entry entry alone to publish to, not [relate-er]`},
		"a task a member publishes too": {func(ts map[string]collaboration.Topic) {
			ts["tasks.verify"] = collaboration.Topic{Publishers: []string{"entry", "relate-er"}, Subscribers: []string{"verify-er"}}
		}, `topic "tasks.verify" is for the entry entry alone to publish to, not [entry relate-er]`},
		"the task of new items a member publishes too": {func(ts map[string]collaboration.Topic) {
			ts["tasks.classify"] = collaboration.Topic{Publishers: []string{"entry", "relate-er"}, Subscribers: []string{"classify-er"}}
		}, `topic "tasks.classify" is for the entry entry alone to publish to, not [entry relate-er]`},
		"the task of new items the intake hears": {func(ts map[string]collaboration.Topic) {
			ts["tasks.classify"] = collaboration.Topic{Publishers: []string{"entry"}, Subscribers: []string{"classify-er", "intake"}}
		}, `the intake intake subscribes to topic "tasks.classify", which members alone do`},
		"a member given three tasks": {func(ts map[string]collaboration.Topic) {
			ts["tasks.relate"] = collaboration.Topic{Publishers: []string{"entry"}, Subscribers: []string{"relate-er", "abstract-er"}}
			ts["tasks.verify"] = collaboration.Topic{Publishers: []string{"entry"}, Subscribers: []string{"verify-er", "abstract-er"}}
		}, "abstract-er subscribes to the topics of more than one task, abstract and relate among them"},
		"a member hearing change requests": {func(ts map[string]collaboration.Topic) {
			ts[TopicChanges] = collaboration.Topic{Publishers: ts[TopicChanges].Publishers, Subscribers: []string{"intake", "relate-er"}}
		}, `topic "changes" is for the intake intake alone to subscribe to, not [relate-er] too`},
		"a member of new items given two tasks": {func(ts map[string]collaboration.Topic) {
			ts["tasks.verify"] = collaboration.Topic{Publishers: []string{"entry"}, Subscribers: []string{"verify-er", "classify-er"}}
		}, "classify-er subscribes to the topics of more than one task, classify and verify among them"},
		"new items a member publishes too": {func(ts map[string]collaboration.Topic) {
			ts[TopicNew] = collaboration.Topic{Publishers: []string{"entry", "relate-er"}, Subscribers: []string{"classify-er"}}
		}, `topic "nodes.new" is for the entry entry alone to publish to, not [entry relate-er]`},
		"a member given a task publishing no changes": {func(ts map[string]collaboration.Topic) {
			ts[TopicChanges] = collaboration.Topic{Publishers: []string{"classify-er", "consolidate-er", "relate-er", "abstract-er"}, Subscribers: []string{"intake"}}
		}, `verify-er is given task verify, but publishes to no topic "changes"`},
		"a task given to no member": {func(ts map[string]collaboration.Topic) {
			ts["tasks.verify"] = collaboration.Topic{Publishers: []string{"entry"}}
		}, `no member subscribes to topic "tasks.verify"`},
		"the entry given a task": {func(ts map[string]collaboration.Topic) {
			ts["tasks.verify"] = collaboration.Topic{Publishers: []string{"entry"}, Subscribers: []string{"entry"}}
		}, `the entry entry subscribes to topic "tasks.verify": it subscribes to none`},
		"the entry hearing change requests": {func(ts map[string]collaboration.Topic) {
			ts[TopicChanges] = collaboration.Topic{Publishers: ts[TopicChanges].Publishers, Subscribers: []string{"intake", "entry"}}
		}, `the entry entry subscribes to topic "changes": it subscribes to none`},
		"receipts a member publishes too": {func(ts map[string]collaboration.Topic) {
			ts["receipts.verify-er"] = collaboration.Topic{Publishers: []string{"intake", "relate-er"}, Subscribers: []string{"verify-er"}}
		}, `topic "receipts.verify-er" is for the intake intake alone to publish to, not [intake relate-er]`},
		"new items another publishes": {func(ts map[string]collaboration.Topic) {
			ts[TopicNew] = collaboration.Topic{Publishers: []string{"relate-er"}, Subscribers: []string{"classify-er"}}
		}, `topic "nodes.new" is for the entry entry alone to publish to, not [relate-er]`},
		"the intake given a task": {func(ts map[string]collaboration.Topic) {
			ts["tasks.verify"] = collaboration.Topic{Publishers: []string{"entry"}, Subscribers: []string{"verify-er", "intake"}}
		}, `the intake intake subscribes to topic "tasks.verify", which members alone do`},
		"new items to a member adding no nodes": {func(ts map[string]collaboration.Topic) {
			ts[TopicNew] = collaboration.Topic{Publishers: []string{"entry"}, Subscribers: []string{"classify-er", "verify-er"}}
		}, `verify-er subscribes to topic "nodes.new", but is given no task that adds nodes`},
		"new items to the intake": {func(ts map[string]collaboration.Topic) {
			ts[TopicNew] = collaboration.Topic{Publishers: []string{"entry"}, Subscribers: []string{"intake"}}
		}, `intake subscribes to topic "nodes.new", but is given no task that adds nodes`},
		"new items to no member": {func(ts map[string]collaboration.Topic) {
			ts[TopicNew] = collaboration.Topic{Publishers: []string{"entry"}}
		}, `no member subscribes to topic "nodes.new"`},
		"two tasks": {func(ts map[string]collaboration.Topic) {
			ts["tasks.relate"] = collaboration.Topic{Publishers: []string{"entry"}, Subscribers: []string{"relate-er", "classify-er"}}
		}, "classify-er subscribes to the topics of more than one task, classify and relate among them"},
		"no new items": {func(ts map[string]collaboration.Topic) { delete(ts, TopicNew) }, `publishes to no topic "nodes.new"`},
		"no changes":   {func(ts map[string]collaboration.Topic) { delete(ts, TopicChanges) }, `subscribes to no topic "changes"`},
	} {
		a := conventional(t, &member{}, &member{})
		tc.change(a.Topics)
		_, err := Conventional(a, "entry", "intake", rt)
		if err == nil || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s: %v, want it refused saying %q", name, err, tc.says)
		} else if n := strings.Count(err.Error(), "\n") + 1; n != 1 {
			t.Errorf("%s: refused for %d problems, want the one: %v", name, n, err)
		}
	}
	a := conventional(t, &member{}, &member{})
	a.Bind["relate-er"] = []string{TaskContracts["classify"].Prompt}
	if _, err := Conventional(a, "entry", "intake", rt); err == nil || err.Error() != `semanticagents: the space is not laid out by convention: relate-er is given task relate, but its prompt has no "semantic/tasks/relate"` {
		t.Errorf("a member without its task's contract: %v", err)
	}
	a = conventional(t, &member{}, &member{})
	a.Topics["tasks.verify"] = collaboration.Topic{Publishers: []string{"entry"}, Subscribers: []string{"verify-er", "verify-er"}}
	if _, err := Conventional(a, "entry", "intake", rt); err != nil {
		t.Errorf("a member listed twice for its task: %v", err)
	}
}

// TestTheMembersAreShownTheLayerAsKnowledgeRuntimeHasIt: a candidate is
// shown as runtime.CandidateObject names it, with what it says and the
// fields it rests on, as its source and its evidence are written; what was
// written by an agent or a Worker reads as no tag.
func TestTheMembersAreShownTheLayerAsKnowledgeRuntimeHasIt(t *testing.T) {
	rt := knowledge(t)
	shown, err := render(rt)(context.Background(), TopicTasks+"classify", []krunner.Item{
		{Object: runtime.CandidateObject(semantic.Source{Work: "work-W1", Candidate: "c1"}), Task: "classify", Causes: []string{"new"}},
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"按「classify」任务契约做", "语义版本 0", "- work-W1/c1：候选节点 [fact，W1] NL 的交易最多 ＜publish>",
		`{"Source":"payments.csv","Name":"issuing_country"}`, "新的候选节点，要分类"} {
		if !strings.Contains(shown, want) {
			t.Errorf("the members are shown %s\nwant %q in it", shown, want)
		}
	}
}

// TestTheMembersAreToldWhyEachObjectIsInTheLayer: each object is shown once
// with what it is, of whatever kind, each of its kind when kinds share its
// ID, and why for each of its causes: a member's proposal, a state of the
// semantic layer, a change that affects it, an open unresolved item, a
// recheck a source opened, or the cause as it is when Knowledge Runtime has
// no more to say; an object with no cause is shown with none.
func TestTheMembersAreToldWhyEachObjectIsInTheLayer(t *testing.T) {
	rt := knowledge(t)
	rc, err := rt.Submit(context.Background(), semantic.Caller{Role: semantic.RoleSemanticAgents, Name: "classify-er"}, runtime.ChangeRequest{
		Key: "k1", Reason: "scripted",
		Ops: []semantic.Op{
			semantic.CreateDomain{ID: "D", Name: "支付", Description: "支付数据"},
			semantic.DefineConcept{ID: "C", Domain: "D", Name: "国家", Definition: "按国家的统计"},
			semantic.AddNode{ID: "N1", Domain: "D", Kind: semantic.Fact, Statement: "NL 的交易最多", Sources: []semantic.Source{{Work: "work-W1", Candidate: "c1"}}},
			semantic.AddNode{ID: "D", Domain: "D", Kind: semantic.Fact, Statement: "IT 次之", Sources: []semantic.Source{{Work: "work-W1", Candidate: "c2"}}},
			semantic.RecordEvidence{ID: "E1", Source: semantic.Source{Work: "work-W1", Candidate: "c1"}, Field: semantic.Field{Source: "payments.csv", Name: "issuing_country"}, Quote: "NL"},
			semantic.LinkEvidence{ID: "L1", Evidence: "E1", Node: "N1", Stance: semantic.Supports},
			semantic.CreateIndex{ID: "X", Domain: "D", Scope: "国家"},
			semantic.DefineRelationType{ID: "RT", Name: "相伴", Definition: "一起出现"},
			semantic.AddNode{ID: "work-W1/c2", Domain: "D", Kind: semantic.Fact, Statement: "IT 也不少", Sources: []semantic.Source{{Work: "work-W1", Candidate: "c2"}}},
			semantic.RaiseUnresolved{ID: "U1", Index: "X", Kind: semantic.WeakEvidence, Subjects: []semantic.Subject{{Kind: semantic.KindNode, ID: "N1"}}, Note: "只看了一个月"},
		},
		Proposals: []runtime.Proposal{{Object: "N1", Task: "classify", Reason: "该归到国家"}},
	})
	if err != nil || rc.Request.Status != runtime.Committed {
		t.Fatalf("receipt %+v, err %v", rc, err)
	}
	updated, err := rt.Submit(context.Background(), semantic.Caller{Role: semantic.RoleHuman, Name: "auditor"}, runtime.ChangeRequest{
		Key: "k2", Base: 1, Reason: "the data was restated",
		Ops: []semantic.Op{semantic.UpdateSource{Source: "payments.csv", Version: "v2", Historical: true, Change: semantic.Restructured, Fields: []string{"issuing_country"}}},
	})
	if err != nil || updated.Request.Status != runtime.Committed || len(updated.Changes) == 0 {
		t.Fatalf("source update %+v, err %v", updated, err)
	}
	var recheckChange string
	for _, c := range updated.Changes {
		if c.Kind == semantic.KindRecheck && c.Object == semantic.RecheckID(semantic.KindNode, "N1") {
			recheckChange = fmt.Sprintf("change:%d", c.ID)
		}
	}
	if recheckChange == "" {
		t.Fatalf("the source update opened no recheck of N1: %+v", updated.Changes)
	}
	if _, err := rt.Correct(context.Background(), semantic.Caller{Role: semantic.RoleHuman, Name: "auditor"},
		runtime.Corrected{Type: runtime.CorrectsRule, Target: runtime.Ref{Kind: semantic.KindRule, ID: "R1"}},
		runtime.ChangeRequest{Key: "rule", Base: 2, Reason: "r", Ops: []semantic.Op{
			semantic.SetRule{ID: "R1", Statement: "统计结论不并进实体", Scope: semantic.RuleScope{Task: "consolidate"}}}}); err != nil {
		t.Fatal(err)
	}
	shown, err := render(rt)(context.Background(), TopicNew, []krunner.Item{
		{Object: "X"},
		{Object: "D"},
		{Object: "N1", Task: "classify", Causes: []string{"proposal:" + rc.Request.ID, "proposal:nothing", "unresolved:U1"}},
		{Object: "D", Task: "abstract", Causes: []string{"signal:unindexed:D"}},
		{Object: "C", Causes: []string{"change:2", "unresolved:U9"}},
		{Object: "N1", Task: "verify", Causes: []string{recheckChange}},
		{Object: "E1", Task: "verify", Causes: []string{"unresolved:U1"}},
		{Object: "RT"}, {Object: "L1"}, {Object: "U1"}, {Object: "R1"}, {Object: "payments.csv"}, {Object: "work-W1/c2"},
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"语义版本 3",
		"- RT：关系类型 相伴（第 1 版）：一起出现\n", "- L1：证据关联：证据 E1 supports N1\n",
		"- U1：未解决事项（weak_evidence，索引 X，open）：只看了一个月\n", "- R1：人工规则（第 1 版）：统计结论不并进实体\n",
		"- payments.csv：数据源（版本 v2）\n",
		"- work-W1/c2：候选节点 [fact，W1] IT 次之（证据字段：{\"Source\":\"payments.csv\",\"Name\":\"issuing_country\"}）；同一 ID 的还有 节点 [fact，D，unclassified，未归类] IT 也不少\n",
		"- X：索引：国家\n\n",
		"- D：节点 [fact，D，unclassified，未归类] IT 次之；同一 ID 的还有 语义域 支付：支付数据\n  原因：语义层状态：本域有节点还没有任何索引组织，要抽象\n",
		"- N1：节点 [fact，D，unclassified，未归类] NL 的交易最多\n  原因：classify-er 提议，要分类：该归到国家；proposal:nothing，要分类；未解决事项 U1（weak_evidence，索引 X）：只看了一个月，要分类；变化影响到 node N1（source payments.csv restructured fields issuing_country to v2, older versions readable，依赖路径 evidence E1 → node N1），要复核\n",
		"- E1：证据 [pending，取自 work-W1/c1] 字段 {\"Source\":\"payments.csv\",\"Name\":\"issuing_country\"}：NL\n",
		"- C：概念 国家：按国家的统计\n  原因：classify-er 提交的变更 change:2（C concept.created）影响到它；unresolved:U9\n"} {
		if !strings.Contains(shown, want) {
			t.Errorf("the members are shown %s\nwant %q in it", shown, want)
		}
	}
	if n := strings.Count(shown, "- D："); n != 1 {
		t.Errorf("D is shown %d times:\n%s", n, shown)
	}
	// A recheck taken up from the backlog is its own cause.
	backlog, err := render(rt)(context.Background(), TopicTasks+"verify", []krunner.Item{
		{Object: "N1", Task: "verify", Causes: []string{"recheck:" + semantic.RecheckID(semantic.KindNode, "N1")}},
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	if want := "  原因：变化影响到 node N1（"; !strings.Contains(backlog, want) || !strings.Contains(backlog, "，要复核\n") {
		t.Errorf("a recheck from the backlog is shown %s\nwant %q in it", backlog, want)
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
