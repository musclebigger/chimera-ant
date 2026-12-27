package taskagents

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"knowledge/runtime"
	"knowledge/semantic"
)

// decision is what the space decides in a round: to answer the question,
// saying what the answer rests on, or to dispatch tasks, saying why what is
// known does not answer it.
type decision struct {
	Answer   string       `json:"answer,omitempty"`
	Basis    string       `json:"basis"`
	Dispatch []dispatched `json:"dispatch,omitempty"`
}

// dispatched is a task as the space dispatches it.
type dispatched struct {
	Subject string   `json:"subject"`
	Scope   string   `json:"scope"`
	Measure string   `json:"measure"`
	Brief   string   `json:"brief"`
	Sources []string `json:"sources"`
	// Covers are the items handed back by the semantic layer the task is
	// to settle, if any.
	Covers []string `json:"covers,omitempty"`
}

// verdict is the space's review of a report.
type verdict struct {
	Verdict string `json:"verdict"`
	Reason  string `json:"reason"`
	// By is the ID of the collaboration of the space that gave it, ""
	// for one the code gave without the space.
	By string `json:"-"`
}

// The verdicts.
const (
	accept = "accept"
	give   = "return" // the task back to its Worker group
	drop   = "drop"
)

// block reads the JSON of the last <decision> block of reply into v,
// refusing fields v does not have.
func block(reply string, v any) error {
	const open, closing = "<decision>", "</decision>"
	start := strings.LastIndex(reply, open)
	if start < 0 {
		return errors.New("回复里没有 <decision> 块")
	}
	body, _, ok := strings.Cut(reply[start+len(open):], closing)
	if !ok {
		return errors.New("<decision> 块没有以 </decision> 结束")
	}
	dec := json.NewDecoder(bytes.NewReader([]byte(body)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("<decision> 块里不是要求的 JSON：%w", err)
	}
	var more json.RawMessage
	if err := dec.Decode(&more); err != io.EOF {
		return errors.New("<decision> 块里只能有一个 JSON 对象，后面不能再有别的内容")
	}
	return nil
}

// situation is what the space is told, in a round: the version of the
// semantic layer it may ask of, and the file its reads of it are counted in,
// if the layer is not empty; what the layer hands back at the version; and
// how many Workers are idle.
type situation struct {
	run     *run
	version runtime.Version
	reads   string
	handed  []*semantic.Unresolved
	idle    int
}

// decision reads the decision of reply and checks it holds.
func (s situation) decision(reply string) (decision, error) {
	var d decision
	if err := block(reply, &d); err != nil {
		return decision{}, err
	}
	d.Answer, d.Basis = strings.TrimSpace(d.Answer), strings.TrimSpace(d.Basis)
	last := s.run.round == s.run.e.Rounds
	switch {
	case (d.Answer == "") == (len(d.Dispatch) == 0):
		return decision{}, errors.New("answer 和 dispatch 必须给一个，也只能给一个")
	case d.Basis == "":
		return decision{}, errors.New("basis 不能为空：写明决定依据什么")
	case len(d.Dispatch) > 0 && last:
		return decision{}, errors.New("这是最后一轮，只能回答，不能再派发")
	case len(d.Dispatch) > s.idle:
		return decision{}, fmt.Errorf("派发了 %d 题，空闲的 Worker 运行组只有 %d 个：一个 Worker 一题，派发数不能超过空闲数", len(d.Dispatch), s.idle)
	}
	// An answer rests on the semantic layer, where it holds anything: the
	// Workers' reports are for accepting their work, not for answering.
	if d.Answer != "" && s.reads != "" {
		n, err := count(s.reads)
		if err != nil {
			return decision{}, err
		}
		if n == 0 {
			return decision{}, fmt.Errorf("语义层里有知识（语义版本 %d），回答之前要先用 semantic_overview、semantic_find、semantic_node 问它，并且问到东西：答案以这一次读到的语义层里的知识为依据", s.version)
		}
	}
	for i, t := range d.Dispatch {
		switch {
		case strings.TrimSpace(t.Subject) == "" || strings.TrimSpace(t.Scope) == "" || strings.TrimSpace(t.Measure) == "" || strings.TrimSpace(t.Brief) == "":
			return decision{}, fmt.Errorf("第 %d 题：subject、scope、measure 和 brief 都不能为空：写明主体、范围、口径和要查什么", i+1)
		case len(t.Sources) == 0:
			return decision{}, fmt.Errorf("第 %d 题：没有写用哪些数据源", i+1)
		}
		for _, src := range t.Sources {
			if !slices.Contains(s.run.task.Sources, src) {
				return decision{}, fmt.Errorf("第 %d 题：数据源 %q 不在本任务能用的数据源里（%s）", i+1, src, strings.Join(s.run.task.Sources, "、"))
			}
		}
		for _, item := range t.Covers {
			if !slices.ContainsFunc(s.handed, func(u *semantic.Unresolved) bool { return u.ID == item }) {
				return decision{}, fmt.Errorf("第 %d 题：covers 里的 %q 不是语义层交回的补做事项", i+1, item)
			}
		}
	}
	return d, nil
}

// summary is the decision as the space is told it in later rounds.
func (d decision) summary(round int, version runtime.Version) string {
	if d.Answer != "" {
		return fmt.Sprintf("第 %d 轮（语义版本 %d）：回答。依据：%s", round, version, d.Basis)
	}
	subjects := make([]string, len(d.Dispatch))
	for i, t := range d.Dispatch {
		subjects[i] = t.Subject
	}
	return fmt.Sprintf("第 %d 轮（语义版本 %d）：派发 %d 题（%s）。依据：%s", round, version, len(d.Dispatch), strings.Join(subjects, "；"), d.Basis)
}

// parseVerdict reads the verdict of reply and checks it holds, a task that
// may be returned left times more.
func parseVerdict(reply string, left int) (verdict, error) {
	var v verdict
	if err := block(reply, &v); err != nil {
		return verdict{}, err
	}
	v.Reason = strings.TrimSpace(v.Reason)
	switch {
	case v.Verdict != accept && v.Verdict != give && v.Verdict != drop:
		return verdict{}, fmt.Errorf("verdict 只能是 accept、return 或 drop，不是 %q", v.Verdict)
	case v.Reason == "":
		return verdict{}, errors.New("reason 不能为空")
	case v.Verdict == give && left <= 0:
		return verdict{}, fmt.Errorf("这道题已经退回了 %d 次，不能再退回：只能 accept 或 drop", maxReturns)
	}
	return v, nil
}

// maxHandedBack is about how much of the situation the items handed back
// take: the rest are counted, to be asked for.
const maxHandedBack = 4 << 10

// decide is what the space is told to decide a round.
func (s situation) decide() string {
	r, e := s.run, s.run.e
	var b strings.Builder
	s.task(&b)
	fmt.Fprintf(&b, "\n## 现在\n评测 %s，第 %d 轮（最多 %d 轮）。\n", e.ID, r.round, e.Rounds)
	if s.version == runtime.InitialVersion {
		b.WriteString("语义层还是空的，没有可问的知识。\n")
	} else {
		fmt.Fprintf(&b, "语义层在语义版本 %d：%s 用 semantic_overview、semantic_find、semantic_node 问它，这次决定一共可以问 %d 次。只用已有知识就能回答的，直接回答，不派发。\n",
			s.version, strings.Join(e.Space.Askers, "、"), e.MaxAsks)
	}
	fmt.Fprintf(&b, "空闲的 Worker 运行组：%d 个。一个 Worker 一题，题目之间互不依赖、并发执行；派发数不能超过空闲数，可以少派。\n", s.idle)
	if len(s.handed) > 0 {
		b.WriteString("\n## 语义层交回的补做\n语义层组织时发现下面这些证据不够、或者互相矛盾，要补查数据才能定。")
		if r.round < e.Rounds {
			b.WriteString("和题目有关的，可以派题去查，在那道题的 covers 里写上对应的事项；和题目无关的不用管。补查回来的 Work 由语义层组织之后，事项由它自己了结。\n")
		} else {
			b.WriteString("这是最后一轮，不能再派题去查：回答时留意和题目有关的这几处。\n")
		}
		start, listed := b.Len(), 0
		for _, u := range s.handed {
			line := item(u)
			if b.Len()-start+len(line) > maxHandedBack {
				break
			}
			b.WriteString(line)
			listed++
		}
		if left := len(s.handed) - listed; left > 0 {
			fmt.Fprintf(&b, "还有 %d 项没有列出：%s 可以用 semantic_open_items 按关键词查。查它也算一次问数，但不算读到知识：回答之前仍要用 semantic_overview、semantic_find、semantic_node 问到东西。\n", left, strings.Join(e.Space.Askers, "、"))
		}
	}
	if len(r.decisions) > 0 {
		b.WriteString("\n## 之前各轮的决定\n")
		for _, d := range r.decisions {
			b.WriteString("- " + d + "\n")
		}
	}
	tracks(&b, r.tracks())
	if m := e.Memory; m != nil {
		b.WriteString("\n## 上一次运行的记忆\n")
		fmt.Fprintf(&b, "题目：%s\n回答：%s\n依据：%s\n", m.Question, m.Answer, m.Basis)
		tracks(&b, m.Tracks)
	}
	b.WriteString("\n## 交回决定\n在回复的最后写一个 <decision> 块，里面是 JSON，二选一：\n")
	b.WriteString(`- 回答：<decision>{"answer": "按作答要求写出的答案", "basis": "依据：读了哪些节点、为什么足以回答"}</decision>` + "\n")
	if r.round < e.Rounds {
		b.WriteString(`- 派发：<decision>{"dispatch": [{"subject": "主体", "scope": "范围（期间、哪些记录）", "measure": "口径（怎么算）", "brief": "要查什么、交回什么", "sources": ["数据源"]}], "basis": "为什么现有知识回答不了"}</decision>` + "\n")
		if len(s.handed) > 0 {
			b.WriteString(`  针对语义层交回的补做的题，再加 "covers": ["事项"]。` + "\n")
		}
	} else {
		b.WriteString("这是最后一轮，只能回答。\n")
	}
	return b.String()
}

// review is what the space is told to review a report, of a task that may be
// returned left times more.
func (s situation) review(a Assignment, rep Report, left int) string {
	var b strings.Builder
	s.task(&b)
	fmt.Fprintf(&b, "\n## 验收任务 %s\n主体：%s\n范围：%s\n口径：%s\n要查什么：%s\n数据源：%s\n", a.Task, a.Subject, a.Scope, a.Measure, a.Brief, strings.Join(a.Sources, "、"))
	for i, why := range a.Returns {
		fmt.Fprintf(&b, "第 %d 次退回的原因：%s\n", i+1, why)
	}
	fmt.Fprintf(&b, "\n## Worker 运行组 %s 交回的工作总结\n%s\n", rep.Worker, rep.Summary)
	b.WriteString("\n## 候选节点\n")
	for _, c := range rep.Candidates {
		data, _ := json.Marshal(c)
		b.WriteString(string(data) + "\n")
	}
	b.WriteString("\n## 交回决定\n只看这一份：做够了就通过，Worker 随即写入它的 Work；不够就退回，说清缺什么，只退回这一份补做；这道题不值得再做就放弃，结束它。\n")
	b.WriteString("在回复的最后写一个 <decision> 块：")
	if left > 0 {
		fmt.Fprintf(&b, `<decision>{"verdict": "accept、return 或 drop", "reason": "理由"}</decision>（这道题还能退回 %d 次）`+"\n", left)
	} else {
		b.WriteString(`<decision>{"verdict": "accept 或 drop", "reason": "理由"}</decision>（这道题已经不能再退回）` + "\n")
	}
	return b.String()
}

// task writes the task: the question and how it is to be answered, as its
// instruction asks, what of it the answer is, and the package's data sources
// and documents.
func (s situation) task(b *strings.Builder) {
	t := s.run.task
	fmt.Fprintf(b, "# 任务\n任务类型：%s\n\n## 题目\n%s\n", t.Package.TaskType, strings.TrimSpace(t.Package.Instruction))
	fmt.Fprintf(b, "\n## 回答\n回答会原样写进 %s 交付：只写要交付的内容本身。\n", t.Package.Artifact)
	b.WriteString("\n## 任务包的数据源（Worker 用任务包的查询接口在这些数据上计算；派发只能用这些）\n")
	for _, src := range t.Package.DataSources {
		if slices.Contains(t.Sources, src.Name) {
			fmt.Fprintf(b, "- %s（%s，%d 行）：%s\n", src.Name, src.Kind, src.Rows, src.Description)
		}
	}
	if len(t.Package.Documents) > 0 {
		b.WriteString("\n## 任务包的文档（Worker 可以读）\n")
		for _, d := range t.Package.Documents {
			fmt.Fprintf(b, "- %s：%s\n", d.Path, d.Description)
		}
	}
}

// tracks writes the records of the tasks dispatched: what each covers and
// where it stands, not what its Worker found, which is asked of the semantic
// layer once organized; nor why it was returned, which may quote it.
func tracks(b *strings.Builder, ts []Track) {
	if len(ts) == 0 {
		return
	}
	b.WriteString("\n## 任务追踪\n")
	for _, t := range ts {
		fmt.Fprintf(b, "- %s（第 %d 轮，%s，退回 %d 次）主体：%s；范围：%s；口径：%s；要查什么：%s", t.Task, t.Round, t.State, len(t.Returns), t.Subject, t.Scope, t.Measure, t.Brief)
		if len(t.Covers) > 0 {
			fmt.Fprintf(b, "；补做：%s", strings.Join(t.Covers, "、"))
		}
		b.WriteString("\n")
	}
}
