import { Plus } from "lucide-react"
import { type ReactNode, useState } from "react"

import { Button } from "@/components/ui/button"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { type Recheck, type Unresolved, useKcpCorrections, useKcpDiff, useKcpObjects, useKcpOverview, useKcpRuns } from "@/features/kcp/api"
import { anyValue, asValue, fromValue } from "@/features/kcp/choice"
import { CorrectionDialog } from "@/features/kcp/correction-dialog"
import { stateLabel, statusLabels } from "@/features/kcp/labels"
import { Empty, ObjectLink } from "@/features/kcp/parts"
import { usePerson } from "@/features/kcp/person"
import { touched } from "@/features/kcp/graph-elements"
import { CorrectionEntry, ProposalEntry, RunEntry } from "@/features/kcp/records"
import { recordsUntil, useSource } from "@/features/kcp/source"

/** The side panel's parts: what happens to the layer, and those the page adds before them. */
export type Activity = "changes" | "corrections" | "runs" | "open"

/** A part the page adds to the side panel, before the activity. */
export interface Part {
  value: string
  label: string
  content: ReactNode
}

const pageSize = 30

/**
 * What happens to the layer, beside the graph: proposals and what came of
 * them (Semantic Diff), people's corrections, Semantic Runs, and what is left
 * open for the Semantic Agents. Picking a record brings forward on the graph
 * what it touched, through highlight. Of an Evaluation's layer at a version
 * chosen, only what there was by then is shown.
 */
export function ActivityPanel({
  tab,
  onTab,
  onHighlight,
  version,
  before = [],
}: {
  tab: string
  onTab: (tab: string) => void
  onHighlight: (keys: string[]) => void
  version?: number
  before?: Part[]
}) {
  const until = recordsUntil(useSource(), version)
  const [picked, setPicked] = useState<string>()
  const [run, setRun] = useState<string>()
  const pick = (id: string, keys: string[]) => {
    const again = picked === id
    setPicked(again ? undefined : id)
    onHighlight(again ? [] : keys)
  }

  return (
    // As high as it is given: the tabs stay, what is under one scrolls.
    <Tabs value={tab} onValueChange={onTab} className="min-h-0 flex-1 gap-3">
      <TabsList className="w-full shrink-0">
        {before.map((p) => (
          <TabsTrigger key={p.value} value={p.value}>
            {p.label}
          </TabsTrigger>
        ))}
        <TabsTrigger value="changes">变更</TabsTrigger>
        <TabsTrigger value="corrections">纠正</TabsTrigger>
        <TabsTrigger value="runs">运行</TabsTrigger>
        <TabsTrigger value="open">待处理</TabsTrigger>
      </TabsList>
      {before.map((p) => (
        <TabsContent key={p.value} value={p.value} className="flex min-h-0 flex-col overflow-y-auto">
          {p.content}
        </TabsContent>
      ))}
      <TabsContent value="changes" className="min-h-0 overflow-y-auto">
        <Changes until={until} run={run} onRun={setRun} picked={picked} pick={pick} />
      </TabsContent>
      <TabsContent value="corrections" className="min-h-0 overflow-y-auto">
        {until === undefined ? <Corrections picked={picked} pick={pick} /> : <Unversioned />}
      </TabsContent>
      <TabsContent value="runs" className="min-h-0 overflow-y-auto">
        {until === undefined ? (
          <Runs
            picked={picked}
            onPick={(id) => {
              setRun(id)
              setPicked(undefined)
              onHighlight([])
              onTab("changes")
            }}
          />
        ) : (
          <Unversioned />
        )}
      </TabsContent>
      <TabsContent value="open" className="min-h-0 overflow-y-auto">
        <Open version={until} picked={picked} pick={pick} />
      </TabsContent>
    </Tabs>
  )
}

type Pick = (id: string, keys: string[]) => void

/** Stands for records kept as they are now, not as of a version: shown beside an earlier one, they would pass for its. */
function Unversioned() {
  return <Empty>这些记录不分语义版本，只在当前版本旁显示，以免把后来的混进来。</Empty>
}

/** Semantic Diff: the proposals, latest first, up to a version and of a run if given, with what came of them. */
function Changes({ until, run, onRun, picked, pick }: { until?: number; run?: string; onRun: (run?: string) => void; picked?: string; pick: Pick }) {
  const runs = useKcpRuns()
  const [status, setStatus] = useState<string>()
  const [limit, setLimit] = useState(pageSize)
  const diff = useKcpDiff({ run: until === undefined ? run : undefined, status, until, limit })
  const all = (diff.data?.Proposals ?? []).flatMap((p) => touched(p.Changes))
  return (
    <div className="space-y-2">
      <div className="flex gap-2">
        {until === undefined && <Choose label="Run" value={run} options={(runs.data ?? []).map((r) => [r.ID, r.ID])} onChange={onRun} />}
        <Choose label="结果" value={status} options={Object.entries(statusLabels)} onChange={setStatus} />
      </div>
      {until === undefined && run && all.length > 0 && (
        <Button size="sm" variant={picked === run ? "default" : "outline"} className="w-full" onClick={() => pick(run, all)}>
          在图上标出这次运行改过的对象
        </Button>
      )}
      {diff.isError && <Empty>读不出变更：{diff.error.message}</Empty>}
      {diff.data?.Proposals.length === 0 && <Empty>没有符合条件的提案。</Empty>}
      {diff.data?.Proposals.map((p) => (
        <ProposalEntry key={p.Request.ID} proposal={p} picked={picked === p.Request.ID} onPick={() => pick(p.Request.ID, touched(p.Changes))} />
      ))}
      {diff.data?.More && (
        <Button variant="ghost" size="sm" className="w-full" onClick={() => setLimit(limit + pageSize)}>
          再看更早的
        </Button>
      )}
    </div>
  )
}

function Corrections({ picked, pick }: { picked?: string; pick: Pick }) {
  const corrections = useKcpCorrections()
  const { readOnly } = useSource()
  if (corrections.isError) return <Empty>读不出纠正记录：{corrections.error.message}</Empty>
  if (corrections.data?.length === 0) return <Empty>还没有人工纠正。{!readOnly && "在图上选中对象，从它的页面纠正。"}</Empty>
  return (
    <div className="space-y-2">
      {corrections.data?.toReversed().map((c) => (
        <CorrectionEntry
          key={c.ID}
          record={c}
          picked={picked === c.ID}
          onPick={() => pick(c.ID, [`${c.Target.Kind}:${c.Target.ID}`, ...touched(c.Changes)])}
        />
      ))}
    </div>
  )
}

function Runs({ picked, onPick }: { picked?: string; onPick: (id: string) => void }) {
  const runs = useKcpRuns()
  if (runs.isError) return <Empty>读不出运行记录：{runs.error.message}</Empty>
  if (runs.data?.length === 0) return <Empty>还没有 Semantic Run。</Empty>
  return (
    <div className="space-y-2">
      <p className="text-xs text-muted-foreground">选一次运行，看它的每个提案和改过的对象。</p>
      {runs.data?.toReversed().map((r) => (
        <RunEntry key={r.ID} run={r} picked={picked === r.ID} onPick={() => onPick(r.ID)} />
      ))}
    </div>
  )
}

/**
 * What is left open: items the indexes leave, objects to verify again, and
 * people's rules, at a version or as they are now. All of it is the Semantic
 * Agents' to handle beside the main line; nothing here waits for a person. A
 * rule is set here.
 */
function Open({ version, picked, pick }: { version?: number; picked?: string; pick: Pick }) {
  const person = usePerson()
  const { readOnly } = useSource()
  const overview = useKcpOverview()
  const unresolved = useKcpObjects({ kind: "unresolved", version })
  const rechecks = useKcpObjects({ kind: "recheck", version })
  const rules = useKcpObjects({ kind: "rule", version })
  const [settingRule, setSettingRule] = useState(false)
  const open = (unresolved.data?.Items ?? []).filter((it) => it.State === "open")
  const verify = (rechecks.data?.Items ?? []).filter((it) => it.State === "open")
  return (
    <div className="space-y-4 text-sm">
      <p className="text-xs text-muted-foreground">这些都由 Semantic Agents 旁路处理，不需要人操作，也不阻塞任何流程。</p>
      <Section title={`待 Agent 复核 ${verify.length}`}>
        {verify.map((it) => {
          const r = it.Object as unknown as Recheck
          return (
            <Line key={it.ID} picked={picked === it.ID} onPick={() => pick(it.ID, [`${r.Kind}:${r.Object}`])}>
              <ObjectLink kind={r.Kind} id={r.Object} version={version} /> <span className="text-xs text-muted-foreground">{(r.Causes ?? []).join("；")}</span>
            </Line>
          )
        })}
      </Section>
      <Section title={`未解决项 ${open.length}`}>
        {open.map((it) => {
          const u = it.Object as unknown as Unresolved
          return (
            <Line key={it.ID} picked={picked === it.ID} onPick={() => pick(it.ID, (u.Subjects ?? []).map((s) => `${s.Kind}:${s.ID}`))}>
              <ObjectLink kind="unresolved" id={u.ID} version={version} /> <span>{u.Note}</span>
            </Line>
          )
        })}
      </Section>
      <Section title="规则">
        {(rules.data?.Items ?? []).map((it) => (
          <Line
            key={it.ID}
            picked={picked === it.ID}
            onPick={() => pick(it.ID, (((it.Object as { Apart?: string[] }).Apart ?? []) as string[]).map((n) => `node:${n}`))}
          >
            <ObjectLink kind="rule" id={it.ID} version={version} /> <span>{it.Label}</span>{" "}
            <span className="text-xs text-muted-foreground">{stateLabel(it.State)}</span>
          </Line>
        ))}
        {!readOnly && (
          <Button
            size="sm"
            variant="outline"
            disabled={!person || !overview.data}
            title={!person ? "先在右上角填上你的名字" : undefined}
            onClick={() => setSettingRule(true)}
          >
            <Plus className="size-4" />
            设立规则
          </Button>
        )}
        {settingRule && overview.data && <CorrectionDialog base={overview.data.Version} onClose={() => setSettingRule(false)} />}
      </Section>
    </div>
  )
}

function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div className="space-y-1.5">
      <div className="text-xs font-medium text-muted-foreground">{title}</div>
      {children}
    </div>
  )
}

function Line({ picked, onPick, children }: { picked: boolean; onPick: () => void; children: ReactNode }) {
  return (
    <div
      role="button"
      tabIndex={0}
      onClick={onPick}
      onKeyDown={(event) => event.key === "Enter" && onPick()}
      className={`cursor-pointer rounded-md border px-2 py-1.5 ${picked ? "border-amber-400 bg-amber-50/40" : "hover:bg-muted/50"}`}
    >
      {children}
    </div>
  )
}

function Choose({ label, value, options, onChange }: { label: string; value?: string; options: [string, string][]; onChange: (v?: string) => void }) {
  return (
    <Select value={value === undefined ? anyValue : asValue(value)} onValueChange={(v) => onChange(fromValue(v))}>
      <SelectTrigger className="min-w-0 flex-1">
        <SelectValue placeholder={label} />
      </SelectTrigger>
      <SelectContent>
        <SelectItem value={anyValue}>所有{label}</SelectItem>
        {options.map(([v, text]) => (
          <SelectItem key={v} value={asValue(v)}>
            {text}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}
