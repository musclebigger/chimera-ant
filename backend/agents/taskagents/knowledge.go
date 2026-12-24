package taskagents

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"knowledge/runtime"
	"knowledge/semantic"
)

// Knowledge is what Task Agents ask of (relation 55): the semantic layer of a
// Knowledge Runtime at one version, read only, for as many asks as one
// decision allows. Every answer is of that version, so what a decision rests
// on is traced to the version it read.
type Knowledge struct {
	Runtime *runtime.Runtime
	Version runtime.Version
	// MaxAsks is how many asks one decision may make, counted in the file
	// Usage names, across every tool server the decision's members start.
	MaxAsks int
	Usage   string
	// Reads, if set, counts the asks that read the semantic layer, as
	// opposed to those that failed: an answer rests on what was read.
	Reads string
}

// ErrAsksUsed is what an ask fails with once the decision made as many as it
// may.
var ErrAsksUsed = errors.New("the decision has made all the asks it may")

// maxAnswer is how much of an answer goes back to the agent: the rest is cut,
// saying so, and the agent narrows what it asks.
const maxAnswer = 20 << 10

// maxFound is how many objects a find lists.
const maxFound = 50

// Server is an MCP server offering Task Agents the semantic layer to ask of:
// semantic_overview, semantic_find, semantic_node and semantic_open_items.
func (k Knowledge) Server() *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "knowledge", Version: "v1"}, nil)
	// ask answers an ask, which counts against the decision's; one that
	// read knowledge an answer may rest on counts as read as well.
	ask := func(ctx context.Context, knowledge bool, read func(runtime.Snapshot, *strings.Builder) error) (*mcp.CallToolResult, any, error) {
		var b strings.Builder
		err := k.take()
		if err == nil {
			err = k.Runtime.At(ctx, k.Version, func(snap runtime.Snapshot) error { return read(snap, &b) })
		}
		if err == nil && knowledge {
			err = k.read()
		}
		if err != nil {
			return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}, nil, nil
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: within(b.String())}}}, nil, nil
	}
	limits := fmt.Sprintf("读的是语义版本 %d；这次决定一共可以问 %d 次，每调用一次工具算一次。", k.Version, k.MaxAsks)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "semantic_overview",
		Description: "语义层的概况：语义域、概念、关系类型，以及节点按状态的计数。先用它了解语义层里有什么。" + limits,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
		return ask(ctx, true, overview)
	})
	type findIn struct {
		Q       string `json:"q,omitempty" jsonschema:"关键词，在节点的 ID 和陈述里找，不区分大小写"`
		Concept string `json:"concept,omitempty" jsonschema:"只找归在这个概念下的节点，写概念的 ID"`
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "semantic_find",
		Description: fmt.Sprintf("按关键词或概念找语义层里在用的节点（已归并、已作废的不列），每个给出 ID、类别、陈述和概念，最多 %d 个。", maxFound) + limits,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in findIn) (*mcp.CallToolResult, any, error) {
		return ask(ctx, true, func(snap runtime.Snapshot, b *strings.Builder) error { return find(snap, b, in.Q, in.Concept) })
	})
	type nodeIn struct {
		ID string `json:"id" jsonschema:"节点的 ID"`
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "semantic_node",
		Description: "一个节点和判断它需要的东西：陈述、概念、是否已核实、归并进来的节点、它所综合的节点、它参与的关系，以及证据（来自哪个数据源的哪个字段、位置、来源版本、原文）。" + limits,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in nodeIn) (*mcp.CallToolResult, any, error) {
		return ask(ctx, true, func(snap runtime.Snapshot, b *strings.Builder) error { return node(snap, b, in.ID) })
	})
	type itemsIn struct {
		Q      string `json:"q,omitempty" jsonschema:"关键词，在事项的 ID、说明和关于的对象里找，不区分大小写；不写就列出全部"`
		Offset int    `json:"offset,omitempty" jsonschema:"跳过前面多少个找到的事项，接着上一页看；不写从头开始"`
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "semantic_open_items",
		Description: "语义层交回的补做：开着的证据不足、互相矛盾事项，每个给出 ID、种类、关于哪些对象、说明。派题针对它们时，把事项 ID 写进那道题的 covers。一页列不下时，结果最后会写明用哪个 offset 接着看。" + limits,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in itemsIn) (*mcp.CallToolResult, any, error) {
		// What is left open is no knowledge an answer rests on.
		return ask(ctx, false, func(snap runtime.Snapshot, b *strings.Builder) error { return openItems(snap, b, in.Q, in.Offset) })
	})
	return s
}

// handBack are the kinds of open item the semantic layer hands back to Task
// Agents, as they are told them: those more data may settle.
var handBack = map[semantic.UnresolvedKind]string{
	semantic.WeakEvidence:     "证据不足",
	semantic.SemanticConflict: "互相矛盾",
}

// handedBack are the open items of snap of the kinds handed back: the way the
// Semantic Agents ask for work they cannot do themselves, facts coming only
// from Work accepted. A conflict with a rule is a person's to judge, not one
// more data settles: it is not handed back. An index leaving items open
// stays live.
func handedBack(snap runtime.Snapshot) ([]*semantic.Unresolved, error) {
	open, err := snap.OpenUnresolved()
	return slices.DeleteFunc(open, func(u *semantic.Unresolved) bool {
		_, ok := handBack[u.Kind]
		return !ok || slices.ContainsFunc(u.Subjects, func(s semantic.Subject) bool { return s.Kind == semantic.KindRule })
	}), err
}

// item is an item handed back, on a line.
func item(u *semantic.Unresolved) string {
	about := make([]string, len(u.Subjects))
	for i, sub := range u.Subjects {
		about[i] = string(sub.Kind) + " " + sub.ID
	}
	return fmt.Sprintf("- %s（%s，关于 %s）：%s\n", u.ID, handBack[u.Kind], strings.Join(about, "、"), u.Note)
}

// maxPage is how much of an answer one page of items takes, well within
// maxAnswer: the next page is asked for by offset, so that none is cut off.
const maxPage = maxAnswer - 1<<10

// openItems writes the items handed back that q finds, past the first offset
// of them, a page at a time.
func openItems(snap runtime.Snapshot, b *strings.Builder, q string, offset int) error {
	items, err := handedBack(snap)
	if err != nil {
		return err
	}
	q = strings.ToLower(q)
	var found []string
	for _, u := range items {
		if line := item(u); strings.Contains(strings.ToLower(line), q) {
			found = append(found, line)
		}
	}
	if len(found) == 0 {
		b.WriteString("没有这样的事项\n")
		return nil
	}
	offset = min(max(offset, 0), len(found))
	fmt.Fprintf(b, "找到 %d 个事项", len(found))
	if offset > 0 {
		fmt.Fprintf(b, "，从第 %d 个起", offset+1)
	}
	b.WriteString("\n")
	next := offset
	for ; next < len(found); next++ {
		line := found[next]
		if b.Len()+len(line) > maxPage {
			if next > offset {
				break
			}
			// An item longer than a page is cut, so that where the next
			// page begins is still told.
			line = cut(line, maxPage-b.Len(), "（这个事项太长，后面的没有给出）\n")
		}
		b.WriteString(line)
	}
	if next < len(found) {
		fmt.Fprintf(b, "还有 %d 个没有列出：用 offset=%d 接着看。\n", len(found)-next, next)
	}
	return nil
}

// ServeKnowledge serves k's tools over MCP on in and out, until in ends or ctx
// is done.
func ServeKnowledge(ctx context.Context, k Knowledge, in io.ReadCloser, out io.WriteCloser) error {
	return k.Server().Run(ctx, &mcp.IOTransport{Reader: in, Writer: out})
}

// take counts one ask against the decision's, refusing it once they are all
// made. The asks of a decision are taken one at a time, whichever of its tool
// servers takes them.
func (k Knowledge) take() error {
	return locked(k.Usage, func() error {
		used, err := count(k.Usage)
		if err != nil {
			return err
		}
		if used >= k.MaxAsks {
			return fmt.Errorf("%w（%d 次）：请根据已经问到的给出决定", ErrAsksUsed, k.MaxAsks)
		}
		return put(k.Usage, used+1)
	})
}

// read counts an ask that read the semantic layer, if reads are counted.
func (k Knowledge) read() error {
	if k.Reads == "" {
		return nil
	}
	return locked(k.Usage, func() error {
		n, err := count(k.Reads)
		if err != nil {
			return err
		}
		return put(k.Reads, n+1)
	})
}

// lockWait is how long a count waits for another to be taken.
const lockWait = 10 * time.Second

// locked runs f holding the lock of the count at path, across processes: a
// file made beside it, by one alone, and removed once f returns.
func locked(path string, f func() error) error {
	lock := path + ".lock"
	for start := time.Now(); ; {
		l, err := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			l.Close()
			break
		}
		if !errors.Is(err, os.ErrExist) {
			return err
		}
		if time.Since(start) > lockWait {
			return fmt.Errorf("taskagents: the count %s stayed locked %s: %s may be left by a process stopped", path, lockWait, lock)
		}
		time.Sleep(5 * time.Millisecond)
	}
	defer os.Remove(lock)
	return f()
}

// count is how many the file at path counts: none, while there is no such
// file or it is empty.
func count(path string) (int, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	c := strings.TrimSpace(string(data))
	if c == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(c)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("taskagents: %s holds %q, not a count", path, data)
	}
	return n, nil
}

// put makes the file at path count n, through a file of its own that
// replaces it only once written.
func put(path string, n int) error {
	part, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	_, werr := part.WriteString(strconv.Itoa(n))
	if err := errors.Join(werr, part.Close()); err != nil {
		os.Remove(part.Name())
		return err
	}
	if err := os.Rename(part.Name(), path); err != nil {
		os.Remove(part.Name())
		return err
	}
	return nil
}

// within is s cut at maxAnswer, where a character begins, saying so.
func within(s string) string {
	return cut(s, maxAnswer, "\n（结果太长，后面的没有给出：请问得更具体些）\n")
}

// cut is s cut at n bytes, where a character begins, saying so with note.
func cut(s string, n int, note string) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + note
}

func overview(snap runtime.Snapshot, b *strings.Builder) error {
	fmt.Fprintf(b, "语义版本 %d\n", snap.Version())
	domains, err := live(snap, semantic.KindDomain, snap.Domain)
	if err != nil {
		return err
	}
	b.WriteString("\n## 语义域\n")
	for _, d := range domains {
		fmt.Fprintf(b, "- %s %s：%s\n", d.ID, d.Name, d.Description)
	}
	concepts, err := live(snap, semantic.KindConcept, snap.Concept)
	if err != nil {
		return err
	}
	b.WriteString("\n## 概念\n")
	for _, c := range concepts {
		fmt.Fprintf(b, "- %s %s（%s）：%s\n", c.ID, c.Name, c.Domain, c.Definition)
	}
	types, err := live(snap, semantic.KindRelationType, snap.RelationType)
	if err != nil {
		return err
	}
	b.WriteString("\n## 关系类型\n")
	for _, t := range types {
		fmt.Fprintf(b, "- %s %s：%s\n", t.ID, t.Name, t.Definition)
	}
	ids, err := snap.IDs(semantic.KindNode)
	if err != nil {
		return err
	}
	states := map[semantic.State]int{}
	for _, id := range ids {
		n, err := snap.Node(id)
		if err != nil {
			return err
		}
		states[n.State]++
	}
	fmt.Fprintf(b, "\n## 节点\n已归类 %d，未归类 %d，已归并 %d，已作废 %d\n",
		states[semantic.Classified], states[semantic.Unclassified], states[semantic.Merged], states[semantic.Invalidated])
	return nil
}

func find(snap runtime.Snapshot, b *strings.Builder, q, concept string) error {
	ids, err := snap.IDs(semantic.KindNode)
	if err != nil {
		return err
	}
	q = strings.ToLower(q)
	var lines []string
	for _, id := range ids {
		n, err := snap.Node(id)
		if err != nil {
			return err
		}
		switch {
		case n.State == semantic.Merged || n.State == semantic.Invalidated,
			concept != "" && n.Concept != concept,
			q != "" && !strings.Contains(strings.ToLower(n.ID+" "+n.Statement), q):
			continue
		}
		lines = append(lines, fmt.Sprintf("- %s [%s] %s%s", n.ID, n.Kind, n.Statement, conceptOf(n)))
	}
	fmt.Fprintf(b, "语义版本 %d，找到 %d 个节点", snap.Version(), len(lines))
	if len(lines) > maxFound {
		fmt.Fprintf(b, "，只列出前 %d 个：请问得更具体些", maxFound)
		lines = lines[:maxFound]
	}
	b.WriteString("\n" + strings.Join(lines, "\n") + "\n")
	return nil
}

func conceptOf(n *semantic.Node) string {
	if n.Concept == "" {
		return ""
	}
	return "（概念 " + n.Concept + "）"
}

func node(snap runtime.Snapshot, b *strings.Builder, id string) error {
	n, err := snap.Node(id)
	if err != nil {
		return err
	}
	fmt.Fprintf(b, "语义版本 %d\n%s [%s] %s\n状态：%s", snap.Version(), n.ID, n.Kind, n.Statement, n.State)
	if n.Verification != "" {
		fmt.Fprintf(b, "，%s", n.Verification)
	}
	b.WriteString(conceptOf(n) + "\n")
	if n.MergedInto != "" {
		fmt.Fprintf(b, "已归并进 %s：问它\n", n.MergedInto)
	}
	merged, err := mergedInto(snap, n.ID)
	if err != nil {
		return err
	}
	for _, m := range merged {
		fmt.Fprintf(b, "归并进来的：%s %s\n", m.ID, m.Statement)
	}
	for _, d := range n.DerivedFrom {
		if from, err := snap.Node(d); err == nil {
			fmt.Fprintf(b, "综合自：%s %s\n", from.ID, from.Statement)
		}
	}
	relations, err := live(snap, semantic.KindRelation, snap.Relation)
	if err != nil {
		return err
	}
	for _, r := range relations {
		other := ""
		switch n.ID {
		case r.From:
			other = r.To
		case r.To:
			other = r.From
		default:
			continue
		}
		o, err := snap.Node(other)
		if err != nil {
			return err
		}
		fmt.Fprintf(b, "关系 %s %s：%s → %s（另一端：%s）\n", r.ID, r.Type, r.From, r.To, o.Statement)
	}
	// The evidence of the node and of those merged into it.
	for _, of := range append([]string{n.ID}, ids(merged)...) {
		links, err := snap.LinksOf(semantic.KindNode, of)
		if err != nil {
			return err
		}
		for _, l := range links {
			if !l.Live() {
				continue
			}
			e, err := snap.Evidence(l.Evidence)
			if err != nil {
				return err
			}
			fmt.Fprintf(b, "证据 %s（%s）：%s.%s", e.ID, l.Stance, e.Field.Source, e.Field.Name)
			if e.Location != "" {
				fmt.Fprintf(b, "，位置 %s", e.Location)
			}
			fmt.Fprintf(b, "，来源版本 %s，%s", e.SourceVersion, validity(e.Validity))
			if e.Quote != "" {
				fmt.Fprintf(b, "，原文「%s」", e.Quote)
			}
			b.WriteString("\n")
		}
	}
	return nil
}

// validity says whether evidence still holds for what its source now is.
func validity(v semantic.Validity) string {
	switch v {
	case semantic.Pending:
		return "待复核（来源变了，还没核对它是否仍然成立）"
	case semantic.Inapplicable:
		return "已不成立（核对后，对来源现在的样子不再成立）"
	}
	return "有效"
}

// mergedInto returns the nodes merged into the node, at any depth: those
// merged into one merged into it are its too, with their evidence. A node
// invalidated since it was merged is withdrawn, and none of it.
func mergedInto(snap runtime.Snapshot, node string) ([]*semantic.Node, error) {
	var out []*semantic.Node
	for queue := []string{node}; len(queue) > 0; queue = queue[1:] {
		direct, err := snap.MergedInto(queue[0])
		if err != nil {
			return nil, err
		}
		for _, m := range direct {
			if m.State != semantic.Merged {
				continue
			}
			out = append(out, m)
			queue = append(queue, m.ID)
		}
	}
	return out, nil
}

func ids(nodes []*semantic.Node) []string {
	out := make([]string, len(nodes))
	for i, n := range nodes {
		out[i] = n.ID
	}
	return out
}

// live returns the objects of the kind in effect at the snapshot, in order.
func live[T interface{ Live() bool }](snap runtime.Snapshot, kind semantic.ObjectKind, get func(string) (T, error)) ([]T, error) {
	ids, err := snap.IDs(kind)
	if err != nil {
		return nil, err
	}
	var out []T
	for _, id := range ids {
		o, err := get(id)
		if err != nil {
			return nil, err
		}
		if o.Live() {
			out = append(out, o)
		}
	}
	return slices.Clip(out), nil
}
