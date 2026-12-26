package semanticagents

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	krunner "knowledge/runner"
	"knowledge/runtime"
	"knowledge/semantic"
)

// ServeLayer serves Semantic Agents the semantic layer to read over MCP,
// reading in and answering on out: that of rt, each tool reading its latest
// version, and the ontology package in the file inherited, which the run
// drafts its ontology from, if there is one. A member starts it on its stdio
// (host semantic-tools).
func ServeLayer(ctx context.Context, rt *runtime.Runtime, inherited string, in io.ReadCloser, out io.WriteCloser) error {
	return layerView{rt: rt, inherited: inherited}.server().Run(ctx, &mcp.IOTransport{Reader: in, Writer: out})
}

// layerView reads the semantic layer of rt, and the ontology package in the
// file inherited, if there is one.
type layerView struct {
	rt        *runtime.Runtime
	inherited string
}

func (v layerView) server() *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "semantic-tools", Version: "v0.1.0"}, nil)
	text := func(out string, err error) (*mcp.CallToolResult, any, error) {
		if err != nil {
			return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}, nil, nil
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: out}}}, nil, nil
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "semantic_overview",
		Description: "语义层的全貌（最新版本）：语义域、关系类型、概念、节点、关系、证据关联、待复核、索引、未解决事项，以及带入的本体。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
		return text(v.overview(ctx))
	})
	type getIn struct {
		IDs []string `json:"ids" jsonschema:"要看的对象 ID，如 N-03、C-...、R12、X-...、U-...；候选节点写这一层输入里的写法，如 work-W1/N-03"`
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "semantic_get",
		Description: "按 ID 读语义层里的对象（最新版本），连同与它相连的关系、证据关联和待复核；候选节点给出陈述、种类和证据字段（记证据时照抄字段的 Source 和 Name）。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in getIn) (*mcp.CallToolResult, any, error) {
		return text(v.get(ctx, in.IDs))
	})
	type rulesIn struct {
		Task    string `json:"task" jsonschema:"你在做的任务：classify、consolidate、relate、abstract 或 verify"`
		Domain  string `json:"domain,omitempty" jsonschema:"所判断对象所在的语义域 ID"`
		Concept string `json:"concept,omitempty" jsonschema:"所判断对象归属的概念 ID"`
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "semantic_rules",
		Description: "读人设下的、在你判断的地方生效的规则（最新版本）：按你的任务和所判断对象的域、概念过滤，不适用的不列。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in rulesIn) (*mcp.CallToolResult, any, error) {
		return text(v.rules(ctx, semantic.RuleScope{Task: in.Task, Domain: in.Domain, Concept: in.Concept}))
	})
	return s
}

// latest reads the semantic layer at its latest version.
func (v layerView) latest(ctx context.Context, f func(runtime.Snapshot) error) error {
	var at runtime.Version
	if err := v.rt.View(ctx, func(r runtime.Reader) (err error) {
		at, err = r.Version()
		return err
	}); err != nil {
		return err
	}
	return v.rt.At(ctx, at, f)
}

// eachOf calls f with each object of kind at s, in order of ID.
func eachOf[T any](s runtime.Snapshot, kind semantic.ObjectKind, read func(string) (*T, error), f func(*T)) error {
	ids, err := s.IDs(kind)
	if err != nil {
		return err
	}
	for _, id := range ids {
		o, err := read(id)
		if err != nil {
			return err
		}
		f(o)
	}
	return nil
}

func (v layerView) rules(ctx context.Context, scope semantic.RuleScope) (string, error) {
	var b strings.Builder
	err := v.latest(ctx, func(s runtime.Snapshot) error {
		scope.From = int(s.Version())
		return eachOf(s, semantic.KindRule, s.Rule, func(r *semantic.Rule) {
			if !r.Applies(scope) {
				return
			}
			fmt.Fprintf(&b, "- %s（第 %d 版）：%s", r.ID, r.Version, r.Statement)
			if len(r.Apart) > 0 {
				fmt.Fprintf(&b, "；不得归并为一：%s", listOf(r.Apart))
			}
			b.WriteString("\n")
		})
	})
	switch {
	case err != nil:
		return "", err
	case b.Len() == 0:
		return "没有适用的人工规则。", nil
	}
	return "适用的人工规则：\n" + b.String(), nil
}

func (v layerView) overview(ctx context.Context) (string, error) {
	var b strings.Builder
	err := v.latest(ctx, func(s runtime.Snapshot) error {
		ontology, err := s.Ontology()
		if err != nil {
			return err
		}
		fmt.Fprintf(&b, "语义版本 %d，本体版本 v%d。候选节点在每一层的输入里，用 semantic_get 看它的证据字段。\n", s.Version(), ontology)
		section := func(title string) { fmt.Fprintf(&b, "\n## %s\n", title) }
		section("语义域")
		err = errors.Join(err, eachOf(s, semantic.KindDomain, s.Domain, func(d *semantic.Domain) {
			fmt.Fprintf(&b, "- %s %s%s：%s\n", d.ID, d.Name, lifeState(d.Live()), d.Description)
		}))
		section("关系类型")
		err = errors.Join(err, eachOf(s, semantic.KindRelationType, s.RelationType, func(t *semantic.RelationType) {
			fmt.Fprintf(&b, "- %s %s（第 %d 版%s%s，propagates %v）：%s\n", t.ID, t.Name, t.Version, deprecated(t.Deprecated), lifeState(t.Live()), t.Propagates, t.Definition)
		}))
		section("概念")
		err = errors.Join(err, eachOf(s, semantic.KindConcept, s.Concept, func(c *semantic.Concept) {
			fmt.Fprintf(&b, "- %s %s（%s，第 %d 版%s%s）：%s", c.ID, c.Name, c.Domain, c.Version, deprecated(c.Deprecated), lifeState(c.Live()), c.Definition)
			if len(c.Aliases) > 0 {
				fmt.Fprintf(&b, "；别名 %s", listOf(c.Aliases))
			}
			if c.Scope != "" {
				fmt.Fprintf(&b, "；适用范围 %s", c.Scope)
			}
			if len(c.Attributes) > 0 {
				fmt.Fprintf(&b, "；属性 %s", listOf(c.Attributes))
			}
			if len(c.Relations) > 0 {
				fmt.Fprintf(&b, "；成员只参与关系 %s", listOf(c.Relations))
			}
			if c.Source != "" {
				fmt.Fprintf(&b, "；来源 %s", c.Source)
			}
			b.WriteString("\n")
		}))
		section("节点")
		err = errors.Join(err, eachOf(s, semantic.KindNode, s.Node, func(n *semantic.Node) { fmt.Fprintf(&b, "- %s\n", nodeLine(n)) }))
		section("关系")
		err = errors.Join(err, eachOf(s, semantic.KindRelation, s.Relation, func(r *semantic.Relation) {
			fmt.Fprintf(&b, "- %s：%s %s %s%s\n", r.ID, r.From, r.Type, r.To, lifeState(r.Live()))
		}))
		section("证据关联")
		err = errors.Join(err, eachOf(s, semantic.KindEvidenceLink, s.EvidenceLink, func(l *semantic.EvidenceLink) {
			fmt.Fprintf(&b, "- %s：证据 %s %s %s%s\n", l.ID, l.Evidence, l.Stance, cmp.Or(l.Node, l.Relation), degree(l.Degree))
		}))
		section("待复核")
		err = errors.Join(err, eachOf(s, semantic.KindRecheck, s.Recheck, func(r *semantic.Recheck) {
			if r.State == semantic.Open {
				fmt.Fprintf(&b, "- %s %s：%s\n", r.Kind, r.Object, strings.Join(r.Causes, "；"))
			}
		}))
		section("索引")
		err = errors.Join(err, eachOf(s, semantic.KindIndex, s.Index, func(x *semantic.Index) {
			if !x.Live() {
				return
			}
			under := "根索引"
			if x.Parent != "" {
				under = "在 " + x.Parent + " 下"
			}
			fmt.Fprintf(&b, "- %s（%s，%s）%s；覆盖概念 %s；组织节点 %s\n", x.ID, x.Domain, under, x.Scope, listOf(x.Concepts), listOf(x.Nodes))
		}))
		section("未解决事项")
		open, oerr := s.OpenUnresolved()
		for _, u := range open {
			fmt.Fprintf(&b, "- %s（索引 %s，%s，关于 %s）：%s\n", u.ID, u.Index, u.Kind, subjects(u.Subjects), u.Note)
		}
		return errors.Join(err, oerr)
	})
	if err != nil {
		return "", err
	}
	p, err := v.inheritance()
	if err != nil {
		// The package may be being written: the semantic layer is told all the
		// same.
		fmt.Fprintf(&b, "\n## 带入的本体\n读不出来：%v\n", err)
		return b.String(), nil
	}
	if p == nil {
		return b.String(), nil
	}
	fmt.Fprintf(&b, "\n## 带入的本体（%s 第 v%d 版；未生效，只供起草参考）\n", p.Source, p.Number)
	for _, d := range p.Domains {
		fmt.Fprintf(&b, "- 语义域 %s %s：%s\n", d.ID, d.Name, d.Description)
	}
	for _, c := range p.Concepts {
		fmt.Fprintf(&b, "- 概念 %s %s（%s，第 %d 版）：%s；别名 %s；适用范围 %s；属性 %s；成员只参与关系 %s\n", c.ID, c.Name, c.Domain, c.Version,
			c.Definition, listOf(c.Aliases), cmp.Or(c.Scope, "无"), listOf(c.Attributes), listOf(c.Relations))
	}
	for _, t := range p.RelationTypes {
		was := ""
		if t.Deprecated {
			was = "，已废弃，只因有概念的关系约束说到它才带上"
		}
		fmt.Fprintf(&b, "- 关系类型 %s %s（第 %d 版%s）：%s\n", t.ID, t.Name, t.Version, was, t.Definition)
	}
	return b.String(), nil
}

// inheritance is the ontology package the run drafts from, or nil.
func (v layerView) inheritance() (*semantic.OntologyPackage, error) {
	data, err := os.ReadFile(v.inherited)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var p semantic.OntologyPackage
	return &p, json.Unmarshal(data, &p)
}

func (v layerView) get(ctx context.Context, ids []string) (string, error) {
	if len(ids) == 0 {
		return "", errors.New("give the IDs of the objects to read")
	}
	var b strings.Builder
	dump := func(o any) {
		data, _ := json.MarshalIndent(o, "", "  ") // the semantic layer's objects marshal
		fmt.Fprintf(&b, "\n%s\n", data)
	}
	var candidates []string
	err := v.latest(ctx, func(s runtime.Snapshot) error {
		fmt.Fprintf(&b, "语义版本 %d\n", s.Version())
		for _, id := range ids {
			kinds, err := objectsOf(s, id, dump)
			if err != nil {
				return err
			}
			if len(kinds) == 0 {
				candidates = append(candidates, id)
				continue
			}
			if err := aroundOf(s, kinds, id, &b); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	for _, id := range candidates {
		c, err := v.candidate(ctx, id)
		if err != nil {
			return "", err
		}
		if c == nil {
			fmt.Fprintf(&b, "\n%s：没有这个对象\n", id)
			continue
		}
		dump(c)
	}
	return b.String(), nil
}

// objectsOf dumps each object of s with id, of whatever kind, since an ID is
// unique within its kind alone, and returns their kinds.
func objectsOf(s runtime.Snapshot, id string, dump func(any)) ([]semantic.ObjectKind, error) {
	readers := []struct {
		kind semantic.ObjectKind
		read func(string) (any, error)
	}{
		{semantic.KindNode, func(id string) (any, error) { return s.Node(id) }},
		{semantic.KindConcept, func(id string) (any, error) { return s.Concept(id) }},
		{semantic.KindRelationType, func(id string) (any, error) { return s.RelationType(id) }},
		{semantic.KindRelation, func(id string) (any, error) { return s.Relation(id) }},
		{semantic.KindEvidence, func(id string) (any, error) { return s.Evidence(id) }},
		{semantic.KindEvidenceLink, func(id string) (any, error) { return s.EvidenceLink(id) }},
		{semantic.KindIndex, func(id string) (any, error) { return s.Index(id) }},
		{semantic.KindUnresolved, func(id string) (any, error) { return s.Unresolved(id) }},
		{semantic.KindDomain, func(id string) (any, error) { return s.Domain(id) }},
		{semantic.KindRule, func(id string) (any, error) { return s.Rule(id) }},
	}
	var kinds []semantic.ObjectKind
	for _, r := range readers {
		o, err := r.read(id)
		if runtime.IsNotFound(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		dump(o)
		kinds = append(kinds, r.kind)
	}
	return kinds, nil
}

// aroundOf writes what is about the objects of s of kinds with id: their
// relations, the evidence linked to them, what was merged into them, and
// their open rechecks.
func aroundOf(s runtime.Snapshot, kinds []semantic.ObjectKind, id string, b *strings.Builder) error {
	err := eachOf(s, semantic.KindRelation, s.Relation, func(r *semantic.Relation) {
		if r.Live() && (r.From == id || r.To == id) {
			fmt.Fprintf(b, "  相连的关系 %s：%s %s %s\n", r.ID, r.From, r.Type, r.To)
		}
	})
	var lerr error
	for _, kind := range kinds {
		if kind != semantic.KindNode && kind != semantic.KindRelation {
			continue
		}
		links, err := s.LinksOf(kind, id)
		lerr = errors.Join(lerr, err)
		for _, l := range links {
			fmt.Fprintf(b, "  证据关联 %s：证据 %s %s%s\n", l.ID, l.Evidence, l.Stance, degree(l.Degree))
		}
	}
	merged, merr := s.MergedInto(id)
	for _, n := range merged {
		fmt.Fprintf(b, "  归并进来的节点 %s：%s\n", n.ID, n.Statement)
	}
	for _, rechecked := range []semantic.ObjectKind{semantic.KindNode, semantic.KindRelation, semantic.KindIndex} {
		r, rerr := s.Recheck(semantic.RecheckID(rechecked, id))
		if runtime.IsNotFound(rerr) {
			continue
		}
		if rerr != nil {
			return rerr
		}
		if r.State == semantic.Open {
			for i, c := range r.Causes {
				fmt.Fprintf(b, "  待复核：%s，依赖路径 %s\n", c, strings.Join(r.Paths[i], " → "))
			}
		}
	}
	return errors.Join(err, lerr, merr)
}

// candidateView is a candidate node as the members read it: what they write
// as the source of a node made of it, and of its evidence.
type candidateView struct {
	Work, Candidate, Worker string
	Kind                    semantic.NodeKind
	Statement               string
	Fields                  []semantic.Field
}

// candidate is the candidate the object names, as a layer's input writes
// it, or nil.
func (v layerView) candidate(ctx context.Context, object string) (*candidateView, error) {
	src, ok := runtime.CandidateSource(krunner.ObjectID(object))
	if !ok {
		return nil, nil
	}
	var out *candidateView
	err := v.rt.View(ctx, func(r runtime.Reader) error {
		w, err := r.Work(src.Work)
		if runtime.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, c := range w.Candidates {
			if c.ID != src.Candidate {
				continue
			}
			out = &candidateView{Work: w.ID, Candidate: c.ID, Worker: w.Worker, Kind: c.Kind, Statement: c.Statement}
			for _, f := range c.Fields {
				out.Fields = append(out.Fields, semantic.Field{Source: f.Source, Name: f.Name})
			}
		}
		return nil
	})
	return out, err
}

func nodeLine(n *semantic.Node) string {
	var where []string
	where = append(where, string(n.Kind), n.Domain, string(n.State))
	if n.Concept != "" {
		where = append(where, "归在 "+n.Concept)
	}
	if n.MergedInto != "" {
		where = append(where, "归并进 "+n.MergedInto)
	}
	if v := n.Verified(); v != semantic.Unverified {
		where = append(where, string(v))
	}
	from := ""
	if len(n.DerivedFrom) > 0 {
		from = "（来自 " + listOf(n.DerivedFrom) + "）"
	}
	return fmt.Sprintf("%s [%s]%s %s", n.ID, strings.Join(where, "，"), from, n.Statement)
}

func lifeState(live bool) string {
	if live {
		return ""
	}
	return "，已作废"
}

func deprecated(d *semantic.Deprecation) string {
	switch {
	case d == nil:
		return ""
	case d.ReplacedBy != "":
		return "，已废弃，由 " + d.ReplacedBy + " 取代：" + d.Reason
	}
	return "，已废弃：" + d.Reason
}

func listOf(ids []string) string {
	if len(ids) == 0 {
		return "无"
	}
	return strings.Join(ids, "、")
}

func subjects(about []semantic.Subject) string {
	var ids []string
	for _, s := range about {
		ids = append(ids, string(s.Kind)+" "+s.ID)
	}
	return listOf(ids)
}

func degree(d semantic.Degree) string {
	if d == "" {
		return ""
	}
	return "（" + string(d) + "）"
}
