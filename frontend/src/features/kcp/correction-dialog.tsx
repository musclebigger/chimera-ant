import { Plus, Trash2 } from "lucide-react"
import { useState } from "react"
import { toast } from "sonner"

import { Field } from "@/components/field"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Textarea } from "@/components/ui/textarea"
import { Input } from "@/components/ui/input"
import { type Kind, type LoggedOp, type Ref, useKcpContracts } from "@/features/kcp/api"
import { fillTarget, type Keyed, keyFor } from "@/features/kcp/correction"
import { newID } from "@/features/kcp/id"
import { browsed, correctionTypeLabels, kindLabels, statusLabels } from "@/features/kcp/labels"
import { usePerson } from "@/features/kcp/person"
import { useKcpCorrect } from "@/features/kcp/use-correct"

/** An operation as the person edits it: its verb, and its fields as JSON text. */
interface Draft {
  verb: string
  text: string
}

/**
 * A person's correction of target, through the one way Knowledge Runtime
 * takes corrections: a type, the operations that type may take, why, and on
 * what. It is made against base, the version of what the person looked at
 * when deciding, fixed when the dialog opens, and takes effect at once or is
 * refused, a conflict if what it changes was changed since; either way it is
 * on record. revokes, if given, is the correction it takes back. Without a
 * target, it sets a new rule, under an ID the person gives. A correction
 * that makes an object (defining a concept, making an index, recording
 * evidence) corrects that object: the person names it in place of the one the
 * dialog opened on.
 */
export function CorrectionDialog({
  target: given,
  base: seen,
  revokes: initialRevokes = "",
  type: initialType,
  draft,
  onClose,
}: {
  target?: Ref
  base: number
  revokes?: string
  type?: string
  /** A correction drafted for the person, by the assistant of conversation assistedBy: filled in, to review. */
  draft?: { type: string; ops: LoggedOp[]; reason: string; evidence: string[]; revokes?: string; assistedBy: string }
  onClose: () => void
}) {
  const revokes = draft?.revokes ?? initialRevokes
  const person = usePerson()
  const contracts = useKcpContracts()
  const correct = useKcpCorrect()
  const [base] = useState(seen)
  const [keyed, setKeyed] = useState<Keyed>(() => ({ key: newID() }))
  const newRule = !given
  const [named, setNamed] = useState<Ref>(given ?? { Kind: "rule", ID: "" })
  // An ID is exactly what it is, spaces and all: "N1 " is not "N1".
  const target: Ref = named
  const [type, setType] = useState(draft?.type ?? (newRule ? "rule" : (initialType ?? "")))
  const [drafts, setDrafts] = useState<Draft[]>(() => (draft?.ops ?? []).map((o) => ({ verb: o.Verb, text: JSON.stringify(o.Op, null, 2) })))
  const [reason, setReason] = useState(draft?.reason ?? "")
  const [evidence, setEvidence] = useState((draft?.evidence ?? []).join("\n"))

  const contract = contracts.data?.[type]
  const blank = (verb: string): Draft => {
    const op = contract?.Ops.find((o) => o.Verb === verb)
    return { verb, text: op ? JSON.stringify(fillTarget(op, target).Op, null, 2) : "{}" }
  }
  const parsed = drafts.map((d): LoggedOp | Error => {
    try {
      return { Verb: d.verb, Op: JSON.parse(d.text) }
    } catch (error) {
      return error instanceof Error ? error : new Error(String(error))
    }
  })
  const ops = parsed.filter((p): p is LoggedOp => !(p instanceof Error))
  const ready = !!target.ID && !!type && ops.length > 0 && ops.length === drafts.length && !!reason.trim() && !!person

  const submit = () => {
    const content = {
      Person: person,
      Type: type,
      Target: target,
      Revokes: revokes,
      Base: base,
      Reason: reason.trim(),
      Evidence: evidence.split("\n").map((e) => e.trim()).filter(Boolean),
      Ops: ops,
    }
    const next = keyFor(keyed, JSON.stringify(content), newID)
    setKeyed(next)
    correct.mutate(
      { correction: { ...content, Key: next.key }, assistedBy: draft?.assistedBy },
      {
        onSuccess: (receipt) => {
          const r = receipt.Request
          if (r.Status === "committed" || r.Status === "no_op") {
            toast.success(r.Status === "committed" ? `纠正已生效，语义版本 v${r.Version}` : "纠正没有改变什么：它要的已经成立")
            onClose()
          } else {
            toast.error(`纠正${statusLabels[r.Status] ?? r.Status}${r.Conflicted ? "：基于的版本之后对象被改过，请回到当前版本重新查看" : ""}`, {
              description: r.Result,
            })
          }
        },
        onError: (error) => toast.error("纠正没有被接收", { description: error.message }),
      },
    )
  }

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-h-[90svh] overflow-y-auto sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>
            {newRule ? (
              "设立一条规则"
            ) : (
              <>
                {revokes ? "撤销纠正" : "纠正"} {kindLabels[target.Kind]} <span className="font-mono">{target.ID}</span>
              </>
            )}
          </DialogTitle>
          <DialogDescription>
            {draft && <span className="font-medium text-amber-700">这是助理拟的提议，检查、修改后由你提交。 </span>}
            基于版本 v{base} 提交，同步生效，不经审批；受影响的对象由 Semantic Agents 旁路复核。之后对象被改过，按冲突拒绝，不覆盖后来的变更。
            {revokes && (
              <>
                {" "}撤销 <span className="font-mono">{revokes}</span>：至少把它改过的某个字段改回去。
              </>
            )}
          </DialogDescription>
        </DialogHeader>
        <div className="space-y-4">
          <Field
            label={newRule ? "规则 ID" : "纠正的对象"}
            hint={
              newRule
                ? "新规则的稳定 ID，之后修订、撤销都用它；先填好，再加操作。"
                : "新建对象（定义概念、建索引、记证据）的纠正，纠正的是新对象：先改成它的种类和 ID，再加操作。"
            }
          >
            <div className="flex gap-2">
              {!newRule && (
                <Select value={named.Kind} disabled={!!revokes} onValueChange={(k) => setNamed({ ...named, Kind: k as Kind })}>
                  <SelectTrigger className="w-36">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {browsed.map((k) => (
                      <SelectItem key={k} value={k}>
                        {kindLabels[k]}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              )}
              <Input
                className="font-mono"
                value={named.ID}
                disabled={!!revokes}
                onChange={(event) => setNamed({ ...named, ID: event.target.value })}
                placeholder={newRule ? "例如 RULE-apart-hanna" : "对象 ID"}
              />
            </div>
          </Field>
          <Field label="纠正类型">
            <Select
              disabled={newRule}
              value={type}
              onValueChange={(t) => {
                setType(t)
                setDrafts([])
              }}
            >
              <SelectTrigger>
                <SelectValue placeholder="选择纠正类型" />
              </SelectTrigger>
              <SelectContent>
                {Object.keys(contracts.data ?? {}).map((t) => (
                  <SelectItem key={t} value={t}>
                    {correctionTypeLabels[t] ?? t}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
          {contract && (
            <div className="space-y-2">
              <div className="text-sm font-medium">操作</div>
              {drafts.map((d, i) => (
                <div key={i} className="space-y-1 rounded-md border p-2">
                  <div className="flex items-center justify-between">
                    <span className="font-mono text-sm">{d.verb}</span>
                    <Button variant="ghost" size="sm" onClick={() => setDrafts(drafts.filter((_, j) => j !== i))} aria-label="去掉这个操作">
                      <Trash2 className="size-4" />
                    </Button>
                  </div>
                  <Textarea
                    className="font-mono text-xs"
                    rows={Math.min(12, d.text.split("\n").length + 1)}
                    value={d.text}
                    onChange={(event) => setDrafts(drafts.map((x, j) => (j === i ? { ...x, text: event.target.value } : x)))}
                  />
                  {parsed[i] instanceof Error && <p className="text-xs text-destructive">不是合法的 JSON：{parsed[i].message}</p>}
                </div>
              ))}
              <Select value="" disabled={!target.ID} onValueChange={(verb) => setDrafts([...drafts, blank(verb)])}>
                <SelectTrigger className="w-64">
                  <Plus className="size-4" />
                  <SelectValue placeholder="加一个操作" />
                </SelectTrigger>
                <SelectContent>
                  {contract.Ops.map((op) => (
                    <SelectItem key={op.Verb} value={op.Verb}>
                      {op.Verb}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
              {contract.Invalidates && contract.Invalidates.length > 0 && (
                <p className="text-xs text-muted-foreground">这类纠正能作废：{contract.Invalidates.map((k) => kindLabels[k] ?? k).join("、")}</p>
              )}
            </div>
          )}
          <Field label="理由（必填）">
            <Textarea value={reason} onChange={(event) => setReason(event.target.value)} placeholder="为什么这样纠正" />
          </Field>
          <Field label="依据（每行一条，可选）">
            <Textarea rows={2} value={evidence} onChange={(event) => setEvidence(event.target.value)} placeholder="证据 ID、Work 或别的依据" />
          </Field>
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            取消
          </Button>
          <Button disabled={!ready || correct.isPending} onClick={submit}>
            提交纠正
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
