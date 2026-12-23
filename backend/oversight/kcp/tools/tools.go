package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"unicode/utf8"

	"knowledge/runtime"
	"knowledge/semantic"
	"oversight/kcp"
)

// errNoTool is wrapped by the error of calling a tool there is none of.
var errNoTool = errors.New("no such tool")

// maxResult is how much of a result goes back to the agent: the rest is cut,
// saying so, and the agent narrows what it asks. Claude Code puts a tool result
// of much more than 10,000 tokens in a file the agent then has to read, and
// the assistant can read no file: 20 KiB of JSON, even mostly Chinese, stays
// under that.
const maxResult = 20 << 10

// tool is a tool as MCP lists it.
type tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

// object is the schema of an object with these properties; a tool that takes
// no argument has none, an empty object and not null, or a client refuses the
// whole list.
func object(properties map[string]any, required ...string) map[string]any {
	if properties == nil {
		properties = map[string]any{}
	}
	schema := map[string]any{"type": "object", "properties": properties}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

var (
	str       = map[string]any{"type": "string"}
	num       = map[string]any{"type": "integer", "minimum": 0}
	version   = map[string]any{"type": "integer", "minimum": 0, "description": "语义版本；不给就是最新版本"}
	kinds     = []string{"domain", "concept", "relation_type", "index", "node", "relation", "evidence", "evidence_link", "rule", "unresolved", "recheck", "data_source"}
	kindField = map[string]any{"type": "string", "enum": kinds}
)

// catalog lists the tools.
var catalog = []tool{
	{"kcp_overview", "语义层现在的样子：语义版本与本体版本、各类对象按状态计数、语义域、开着的未解决项和待复核数、待组织的量、运行与纠正按状态计数。", object(nil)},
	{"kcp_find", "按种类找对象，可按语义域、索引（连同下级）、概念、关键词（ID 或内容）缩小，读某个版本。返回每个对象的 ID、一句话内容、语义域和状态。", object(map[string]any{
		"kind": kindField, "q": str, "domain": str, "index": str, "concept": str, "version": version,
	}, "kind")},
	{"kcp_object", "一个对象和判断它需要的东西：节点和关系的证据链（来源 Work、候选节点、证据的支持或反驳、字段、位置、来源版本）、局部关系、组织在它下面的对象、索引的组织状态、复核记录、它的变化历史。", object(map[string]any{
		"kind": kindField, "id": str, "version": version,
	}, "kind", "id")},
	{"kcp_graph", "知识图谱的一部分：以 focus 节点为中心 depth 步（1 到 3）之内，或某个语义域、索引、概念范围里的节点，连同它们的概念和关系、归并、综合依据。范围和中心不同时给。", object(map[string]any{
		"focus": str, "depth": num, "domain": str, "index": str, "concept": str, "version": version, "limit": num,
	})},
	{"kcp_diff", "语义变更：提案（Semantic Agents 的组织或人的纠正，包括无变化和被拒的）连同理由、依据、结果和实际变化，最新的在前。可按 Semantic Run、对象、对象种类、变化类型、结果、版本区间筛选；limit 默认 20。", object(map[string]any{
		"run": str, "object": str, "kind": kindField, "type": map[string]any{"type": "string", "enum": []string{"created", "modified", "merged", "invalidated"}},
		"status": map[string]any{"type": "string", "enum": []string{"committed", "no_op", "rejected", "failed"}}, "from": num, "until": num, "limit": num,
	})},
	{"kcp_corrections", "人工纠正的正式记录：操作者、类型、对象、基础与结果版本、理由、依据、变化前后、状态。", object(map[string]any{"run": str, "status": str})},
	{"kcp_contracts", "每种纠正能用的操作（带全部字段的空白模板）和能作废的对象种类。提议纠正之前先看它。", object(nil)},
	{"kcp_propose_correction", "提议一次纠正，交给人检查后提交：不会生效，人点提交才经 Knowledge Runtime 生效。写明类型、纠正的对象、操作（按 kcp_contracts 的模板）、理由和依据；撤销已有的纠正时写 revokes。", object(map[string]any{
		"type":     str,
		"target":   object(map[string]any{"kind": kindField, "id": str}, "kind", "id"),
		"ops":      map[string]any{"type": "array", "items": object(map[string]any{"verb": str, "op": map[string]any{"type": "object"}}, "verb", "op")},
		"reason":   str,
		"evidence": map[string]any{"type": "array", "items": str},
		"revokes":  str,
	}, "type", "target", "ops", "reason")},
}

// at is the version a tool reads: the one given, or the latest.
func at(v *int64) runtime.Version {
	if v == nil {
		return runtime.Latest
	}
	return runtime.Version(*v)
}

// Proposal is a correction the assistant proposes: what a person reviews,
// and submits through the panel's correction, if they agree.
type Proposal struct {
	Type   runtime.CorrectionType `json:"type"`
	Target struct {
		Kind semantic.ObjectKind `json:"kind"`
		ID   string              `json:"id"`
	} `json:"target"`
	Ops []struct {
		Verb string          `json:"verb"`
		Op   json.RawMessage `json:"op"`
	} `json:"ops"`
	Reason   string   `json:"reason"`
	Evidence []string `json:"evidence,omitempty"`
	Revokes  string   `json:"revokes,omitempty"`
}

// check reports, as an error, whether p could not be a correction: of no
// type there is, of no object, without a reason, or with operations its type
// does not take or not as Knowledge Runtime decodes them. Whether it holds
// is Knowledge Runtime's to say when it is submitted.
func (p Proposal) check() error {
	contracts, err := kcp.Contracts()
	if err != nil {
		return err
	}
	contract, ok := contracts[p.Type]
	switch {
	case !ok:
		return fmt.Errorf("没有这种纠正：%q", p.Type)
	case p.Target.Kind == "" || p.Target.ID == "":
		return errors.New("纠正要写明纠正的对象：种类和 ID")
	case p.Reason == "":
		return errors.New("纠正要写理由")
	case len(p.Ops) == 0:
		return errors.New("纠正至少有一个操作")
	}
	for i, op := range p.Ops {
		if !slices.ContainsFunc(contract.Ops, func(o runtime.LoggedOp) bool { return o.Verb == op.Verb }) {
			return fmt.Errorf("操作 %d：%s 纠正不能用 %q", i+1, p.Type, op.Verb)
		}
		if _, err := semantic.Decode(op.Verb, op.Op); err != nil {
			return fmt.Errorf("操作 %d：%v", i+1, err)
		}
	}
	return nil
}

// call runs the tool named with its arguments, and returns its result as
// text: JSON, cut to maxResult.
func call(ctx context.Context, panel *kcp.Panel, name string, args json.RawMessage) (string, error) {
	if len(args) == 0 || string(args) == "null" {
		args = json.RawMessage("{}")
	}
	var result any
	var err error
	switch name {
	case "kcp_overview":
		result, err = panel.Overview(ctx)
	case "kcp_find":
		var a struct {
			Kind                      semantic.ObjectKind
			Q, Domain, Index, Concept string
			Version                   *int64
		}
		if err = json.Unmarshal(args, &a); err != nil {
			break
		}
		var l kcp.Listing
		if l, err = panel.Objects(ctx, kcp.Query{Kind: a.Kind, Version: at(a.Version), Domain: a.Domain, Index: a.Index, Concept: a.Concept, Text: a.Q}); err == nil {
			// What each says, not all it keeps: kcp_object gives the rest.
			type line struct{ Kind, ID, Label, Domain, State string }
			lines := make([]line, len(l.Items))
			for i, it := range l.Items {
				lines[i] = line{string(it.Kind), it.ID, it.Label, it.Domain, it.State}
			}
			result = map[string]any{"Version": l.Version, "Items": lines}
		}
	case "kcp_object":
		var a struct {
			Kind    semantic.ObjectKind
			ID      string
			Version *int64
		}
		if err = json.Unmarshal(args, &a); err == nil {
			result, err = panel.Object(ctx, a.Kind, a.ID, at(a.Version))
		}
	case "kcp_graph":
		var a struct {
			Focus, Domain, Index, Concept string
			Depth, Limit                  int
			Version                       *int64
		}
		if err = json.Unmarshal(args, &a); err == nil {
			result, err = panel.Graph(ctx, kcp.GraphQuery{Version: at(a.Version), Focus: a.Focus, Depth: a.Depth, Limit: a.Limit,
				Domain: a.Domain, Index: a.Index, Concept: a.Concept})
		}
	case "kcp_diff":
		var a struct {
			Run, Object, Kind, Type, Status string
			From                            int64
			Until                           *int64
			Limit                           int
		}
		if err = json.Unmarshal(args, &a); err != nil {
			break
		}
		if a.Limit == 0 {
			a.Limit = 20
		}
		result, err = panel.Diff(ctx, kcp.DiffQuery{Run: a.Run, Object: a.Object, Kind: semantic.ObjectKind(a.Kind), Type: runtime.ChangeType(a.Type),
			Status: runtime.Status(a.Status), From: runtime.Version(a.From), Until: at(a.Until), Limit: a.Limit})
	case "kcp_corrections":
		var a struct{ Run, Status string }
		if err = json.Unmarshal(args, &a); err == nil {
			result, err = panel.Corrections(ctx, runtime.CorrectionFilter{Run: a.Run, Status: runtime.CorrectionStatus(a.Status)})
		}
	case "kcp_contracts":
		result, err = kcp.Contracts()
	case "kcp_propose_correction":
		var p Proposal
		if err = json.Unmarshal(args, &p); err == nil {
			if err = p.check(); err == nil {
				result = map[string]any{"proposed": p, "note": "已作为提议交给人检查：人点提交才生效，结果会出现在纠正记录里。"}
			}
		}
	default:
		return "", fmt.Errorf("%w: %q", errNoTool, name)
	}
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(result)
	if err != nil {
		return "", err
	}
	return fit(data), nil
}

// fit is data as it goes back to the agent: whole, or cut to maxResult on a
// character's boundary, saying how much is left out.
func fit(data []byte) string {
	if len(data) <= maxResult {
		return string(data)
	}
	cut := maxResult
	for cut > 0 && !utf8.RuneStart(data[cut]) {
		cut--
	}
	return string(data[:cut]) + fmt.Sprintf("\n…（结果太长，后面 %d 字节没有给出：缩小范围再问）", len(data)-cut)
}
