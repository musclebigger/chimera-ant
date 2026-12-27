package semanticagents

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"factory"
	krunner "knowledge/runner"
	"knowledge/runtime"
	"knowledge/semantic"
)

// The topics of a space laid out by convention (see Conventional).
const (
	TopicNew      = "nodes.new" // the entry's: items with no task, new candidates first
	TopicTasks    = "tasks."    // the entry's, tasks.<task>: items to do the task on, for the member given it
	TopicChanges  = "changes"   // the members': change requests, for the intake
	TopicReceipts = "receipts." // the intake's, receipts.<member>: what of the member's change requests was rejected
)

// Conventional returns the space of Semantic Agents assembly a lays out by
// convention, over the Knowledge Runtime rt: a bus whose entry is Knowledge
// Runner's instance and intake Knowledge Runtime's, both of which the space
// registers itself. The entry publishes items with no task to TopicNew and
// those of a task to TopicTasks+<task>, a topic for each task of
// TaskContracts, the entry alone publishing to these and subscribing to
// nothing; a member subscribing to TopicTasks+<task> is given that task, one
// alone, and each task is given to a member; the members subscribing to
// TopicNew are given tasks whose contracts let them add the new candidates
// as nodes; neither the entry nor the intake is a member; the members
// publish their change requests to TopicChanges, which the intake alone
// subscribes to, and hear what was rejected on TopicReceipts+<member>, which the intake
// alone publishes to; each member's prompt holds the contract of its task.
// Each layer's items are written to the members as rt has them.
func Conventional(a factory.Assembly, entry, intake string, rt *runtime.Runtime) (*Space, error) {
	s := &Space{Assembly: a, Entry: entry, Intake: intake, Changes: rt, Contracts: TaskContracts, Render: render(rt),
		Topics: map[string]string{}, Tasks: map[string]string{}, Receipts: map[string]string{}}
	var bad []error
	torn := map[string]bool{} // members subscribing to the topics of more than one task
	for _, name := range slices.Sorted(maps.Keys(a.Topics)) {
		topic := a.Topics[name]
		if slices.Contains(topic.Subscribers, entry) {
			// The entry answers what it hears with it, as if it were a layer.
			bad = append(bad, fmt.Errorf("the entry %s subscribes to topic %q: it subscribes to none", entry, name))
		}
		if m, ok := strings.CutPrefix(name, TopicReceipts); ok {
			if !slices.Equal(topic.Publishers, []string{intake}) {
				bad = append(bad, fmt.Errorf("topic %q is for the intake %s alone to publish to, not %v", name, intake, topic.Publishers))
			}
			s.Receipts[m] = name
		}
		task, ofTask := strings.CutPrefix(name, TopicTasks)
		_, contracted := TaskContracts[task]
		if ofTask && contracted {
			// A member is given the task of its topic whatever else is wrong
			// with the topic, so that what follows of it is not mistaken.
			for _, m := range topic.Subscribers {
				if given, ok := s.Tasks[m]; ok && given != task && !torn[m] {
					bad = append(bad, fmt.Errorf("%s subscribes to the topics of more than one task, %s and %s among them", m, given, task))
					torn[m] = true
				}
				if m != entry && m != intake {
					s.Tasks[m] = task
				}
			}
		}
		switch {
		case name == TopicNew && slices.Equal(topic.Publishers, []string{entry}):
			s.Topics[""] = name
		case name == TopicNew:
			bad = append(bad, fmt.Errorf("topic %q is for the entry %s alone to publish to, not %v", name, entry, topic.Publishers))
		case !ofTask:
		case !contracted:
			bad = append(bad, fmt.Errorf("topic %q is of no task with a contract", name))
		case !slices.Equal(topic.Publishers, []string{entry}):
			bad = append(bad, fmt.Errorf("topic %q is for the entry %s alone to publish to, not %v", name, entry, topic.Publishers))
		case slices.Contains(topic.Subscribers, entry): // refused above
		case slices.Contains(topic.Subscribers, intake):
			bad = append(bad, fmt.Errorf("the intake %s subscribes to topic %q, which members alone do", intake, name))
		case len(topic.Subscribers) == 0:
			bad = append(bad, fmt.Errorf("no member subscribes to topic %q", name))
		default:
			s.Topics[task] = name
		}
	}
	newItems, ok := a.Topics[TopicNew]
	switch {
	case !ok:
		bad = append(bad, fmt.Errorf("the entry %s publishes to no topic %q", entry, TopicNew))
	case s.Topics[""] == "": // refused above, for who publishes to it
	case len(newItems.Subscribers) == 0:
		bad = append(bad, fmt.Errorf("no member subscribes to topic %q", TopicNew))
	default:
		for _, m := range newItems.Subscribers {
			if task := s.Tasks[m]; m != entry && !torn[m] && !slices.Contains(TaskContracts[task].Ops, "add node") {
				bad = append(bad, fmt.Errorf("%s subscribes to topic %q, but is given no task that adds nodes", m, TopicNew))
			}
		}
	}
	for _, task := range slices.Sorted(maps.Keys(TaskContracts)) {
		if _, ok := a.Topics[TopicTasks+task]; !ok {
			bad = append(bad, fmt.Errorf("no topic %q for task %s", TopicTasks+task, task))
		}
	}
	for _, m := range slices.Sorted(maps.Keys(s.Tasks)) {
		// The layer tells a member to keep to its task's contract, which its
		// prompt holds.
		if contract := TaskContracts[s.Tasks[m]].Prompt; !torn[m] && !slices.Contains(a.Bind[m], contract) {
			bad = append(bad, fmt.Errorf("%s is given task %s, but its prompt has no %q", m, s.Tasks[m], contract))
		}
	}
	if changes, ok := a.Topics[TopicChanges]; !ok || !slices.Contains(changes.Subscribers, intake) {
		bad = append(bad, fmt.Errorf("the intake %s subscribes to no topic %q", intake, TopicChanges))
	} else {
		if others := slices.DeleteFunc(slices.Clone(changes.Subscribers), func(m string) bool { return m == intake || m == entry }); len(others) > 0 {
			// The entry is refused above, for any topic it hears.
			bad = append(bad, fmt.Errorf("topic %q is for the intake %s alone to subscribe to, not %v too", TopicChanges, intake, others))
		}
		for _, m := range slices.Sorted(maps.Keys(s.Tasks)) {
			if !slices.Contains(changes.Publishers, m) {
				bad = append(bad, fmt.Errorf("%s is given task %s, but publishes to no topic %q", m, s.Tasks[m], TopicChanges))
			}
		}
	}
	if err := errors.Join(bad...); err != nil {
		return nil, fmt.Errorf("semanticagents: the space is not laid out by convention: %w", err)
	}
	return s, nil
}

// render writes the items of a layer published to a topic, as rt has them
// at its latest version: each object once, with what it is and why it is to
// be organized.
func render(rt *runtime.Runtime) func(ctx context.Context, topic string, items []krunner.Item, whole bool) (string, error) {
	return func(ctx context.Context, topic string, items []krunner.Item, whole bool) (string, error) {
		var b strings.Builder
		if task, ok := strings.CutPrefix(topic, TopicTasks); ok {
			fmt.Fprintf(&b, "按「%s」任务契约做（见系统提示里的任务契约）。", task)
		}
		err := rt.View(ctx, func(r runtime.Reader) error {
			v, err := r.Version()
			if err != nil {
				return err
			}
			fmt.Fprintf(&b, "语义版本 %d。", v)
			if whole {
				b.WriteString("这一层要整体检查整个语义层：用 semantic_overview 看全貌。\n")
			}
			if len(items) == 0 {
				return nil
			}
			b.WriteString("这一层要组织的对象：\n")
			l := layer{r: r}
			var order []krunner.ObjectID
			causes := map[krunner.ObjectID][]string{}
			for _, it := range items {
				if !slices.Contains(order, it.Object) {
					order = append(order, it.Object)
				}
				for _, c := range it.Causes {
					why, err := l.why(it, c)
					if err != nil {
						return err
					}
					if !slices.Contains(causes[it.Object], why) {
						causes[it.Object] = append(causes[it.Object], why)
					}
				}
			}
			for _, id := range order {
				what, err := l.what(id)
				if err != nil {
					return err
				}
				fmt.Fprintf(&b, "\n- %s：%s\n", id, what)
				if len(causes[id]) > 0 {
					fmt.Fprintf(&b, "  原因：%s\n", strings.Join(causes[id], "；"))
				}
			}
			return nil
		})
		if err != nil {
			return "", err
		}
		// What the agents and the Workers wrote is told as text: none of it
		// may read as a tag of the bus, or as an event.
		return strings.ReplaceAll(b.String(), "<", "＜"), nil
	}
}

// layer reads what a layer's items are, and why, from Knowledge Runtime.
type layer struct {
	r       runtime.Reader
	changes map[string]runtime.Change // by cause, read once asked for
}

// what says what an object of the layer is: each object with its ID, of
// whatever kind, since an ID is unique within its kind alone.
func (l *layer) what(id krunner.ObjectID) (string, error) {
	var found []string
	// A candidate's name is an ID a member may give a node too: both are
	// told.
	if src, ok := runtime.CandidateSource(id); ok {
		w, err := l.r.Work(src.Work)
		if err != nil && !runtime.IsNotFound(err) {
			return "", err
		}
		if w != nil {
			for _, c := range w.Candidates {
				if c.ID == src.Candidate {
					var fs []string
					for _, f := range c.Fields {
						data, _ := json.Marshal(semantic.Field{Source: f.Source, Name: f.Name}) // strings marshal
						fs = append(fs, string(data))
					}
					found = append(found, fmt.Sprintf("候选节点 [%s，%s] %s（证据字段：%s）", c.Kind, w.Worker, c.Statement, strings.Join(fs, "；")))
				}
			}
		}
	}
	readers := []func(string) (string, error){
		func(id string) (string, error) {
			n, err := l.r.Node(id)
			if err != nil {
				return "", err
			}
			where := "未归类"
			if n.Concept != "" {
				where = "归在 " + n.Concept
			}
			return fmt.Sprintf("节点 [%s，%s，%s，%s] %s", n.Kind, n.Domain, n.State, where, n.Statement), nil
		},
		func(id string) (string, error) {
			c, err := l.r.Concept(id)
			if err != nil {
				return "", err
			}
			return "概念 " + c.Name + "：" + c.Definition, nil
		},
		func(id string) (string, error) {
			rel, err := l.r.Relation(id)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("关系 %s %s %s", rel.From, rel.Type, rel.To), nil
		},
		func(id string) (string, error) {
			x, err := l.r.Index(id)
			if err != nil {
				return "", err
			}
			return "索引：" + x.Scope, nil
		},
		func(id string) (string, error) {
			d, err := l.r.Domain(id)
			if err != nil {
				return "", err
			}
			return "语义域 " + d.Name + "：" + d.Description, nil
		},
		func(id string) (string, error) {
			e, err := l.r.Evidence(id)
			if err != nil {
				return "", err
			}
			field, _ := json.Marshal(e.Field) // strings marshal
			return fmt.Sprintf("证据 [%s，取自 %s/%s] 字段 %s：%s", e.Validity, e.Source.Work, e.Source.Candidate, field, cmp.Or(e.Quote, e.Hash)), nil
		},
		func(id string) (string, error) {
			t, err := l.r.RelationType(id)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("关系类型 %s（第 %d 版）：%s", t.Name, t.Version, t.Definition), nil
		},
		func(id string) (string, error) {
			el, err := l.r.EvidenceLink(id)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("证据关联：证据 %s %s %s%s", el.Evidence, el.Stance, cmp.Or(el.Node, el.Relation), degree(el.Degree)), nil
		},
		func(id string) (string, error) {
			u, err := l.r.Unresolved(id)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("未解决事项（%s，索引 %s，%s）：%s", u.Kind, u.Index, u.State, u.Note), nil
		},
		func(id string) (string, error) {
			d, err := l.r.DataSource(id)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("数据源（版本 %s）", d.Version), nil
		},
		func(id string) (string, error) {
			r, err := l.r.Rule(id)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("人工规则（第 %d 版）：%s", r.Version, r.Statement), nil
		},
	}
	for _, read := range readers {
		what, err := read(string(id))
		if runtime.IsNotFound(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		found = append(found, what)
	}
	if len(found) == 0 {
		return "（语义层里没有这个对象）", nil
	}
	return strings.Join(found, "；同一 ID 的还有 "), nil
}

// why says why an item is to be organized, for one of its causes.
func (l *layer) why(it krunner.Item, cause string) (string, error) {
	task := map[string]string{"classify": "分类", "consolidate": "归并", "relate": "关联", "abstract": "抽象", "verify": "复核"}[it.Task]
	if task != "" {
		task = "，要" + task
	}
	kind, ref, _ := strings.Cut(cause, ":")
	switch kind {
	case "new":
		return "新的候选节点" + task, nil
	case "proposal":
		reqs, err := l.r.Requests(runtime.RequestFilter{ID: ref})
		if err != nil {
			return "", err
		}
		for _, req := range reqs {
			for _, p := range req.Proposals {
				if p.Object == string(it.Object) && p.Task == it.Task {
					return fmt.Sprintf("%s 提议%s：%s", req.Caller.Name, task, p.Reason), nil
				}
			}
		}
	case "unresolved":
		u, err := l.r.Unresolved(ref)
		if err != nil && !runtime.IsNotFound(err) {
			return "", err
		}
		if u != nil {
			return fmt.Sprintf("未解决事项 %s（%s，索引 %s）：%s%s", u.ID, u.Kind, u.Index, u.Note, task), nil
		}
	case "signal":
		switch state, _, _ := strings.Cut(ref, ":"); state {
		case "unclassified":
			return "语义层状态：有节点在概念生效后仍未归类" + task, nil
		case "cross-concept":
			return "语义层状态：出现了跨概念的关系" + task, nil
		case "unindexed":
			return "语义层状态：本域有节点还没有任何索引组织" + task, nil
		case "unorganized":
			return "这次运行交给你们的候选还没有做成节点" + task, nil
		}
	case "recheck":
		r, err := l.r.Recheck(ref)
		if err != nil && !runtime.IsNotFound(err) {
			return "", err
		}
		if r != nil {
			return rechecked(r) + task, nil
		}
	case "change":
		c, ok, err := l.change(cause)
		if err != nil {
			return "", err
		}
		if ok && c.Kind == semantic.KindRecheck {
			r, err := l.r.Recheck(c.Object)
			if err != nil && !runtime.IsNotFound(err) {
				return "", err
			}
			if r != nil {
				return rechecked(r) + task, nil
			}
		}
		if ok {
			reqs, err := l.r.Requests(runtime.RequestFilter{ID: c.Request})
			if err != nil {
				return "", err
			}
			by := ""
			if len(reqs) == 1 {
				by = reqs[0].Caller.Name + " 提交的"
			}
			return fmt.Sprintf("%s变更 %s（%s %s.%s）影响到它%s", by, cause, c.Object, c.Kind, c.Type, task), nil
		}
	}
	return cause + task, nil
}

// change returns the change cause names.
func (l *layer) change(cause string) (runtime.Change, bool, error) {
	if l.changes == nil {
		all, err := l.r.Changes(runtime.ChangeFilter{})
		if err != nil {
			return runtime.Change{}, false, err
		}
		l.changes = map[string]runtime.Change{}
		for _, c := range all {
			l.changes["change:"+strconv.FormatInt(c.ID, 10)] = c
		}
	}
	c, ok := l.changes[cause]
	return c, ok, nil
}

// rechecked says what a recheck says: what changed that affected its
// object, a source, a correction, the ontology or what it depends on, and
// through what.
func rechecked(r *semantic.Recheck) string {
	var says []string
	for i, c := range r.Causes {
		says = append(says, c+"，依赖路径 "+strings.Join(r.Paths[i], " → "))
	}
	return fmt.Sprintf("变化影响到 %s %s（%s）", r.Kind, r.Object, strings.Join(says, "；"))
}
