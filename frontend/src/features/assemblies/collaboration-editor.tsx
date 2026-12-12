import { Plus, Trash2 } from "lucide-react"
import { useState } from "react"

import type { CollaborationSpec, TopicSpec } from "@/api/types"
import { Field } from "@/components/field"
import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import {
  addTopic,
  collaborationTypes,
  edges,
  removeTopic,
  setEntry,
  setLink,
  setParent,
  setTopicMember,
} from "@/features/assemblies/collaboration"

const topicName = /^[a-z0-9_.-]+$/

/** Edits the structure a collaboration is built from, by its type, with an overview of who reaches whom. */
export function CollaborationEditor({
  collaboration: c,
  names,
  onChange,
}: {
  collaboration: CollaborationSpec
  names: string[]
  onChange: (c: CollaborationSpec) => void
}) {
  if (c.type === "") return null
  const others = names.filter((n) => n !== c.entry)
  return (
    <div className="space-y-5">
      <EntryField collaboration={c} names={names} onChange={onChange} />
      {(c.type === "supervisor" || c.type === "group_chat") && (
        <Field label={c.type === "supervisor" ? "worker" : "成员"} hint="除了上面选的实例，其余都是。">
          <Names names={others} />
        </Field>
      )}
      {c.type === "hierarchy" && (
        <Field label="上级" hint="除了树根，每个实例选一个上级；上级可以给直接下属派活。">
          <div className="grid gap-3 sm:grid-cols-2">
            {others.map((name) => (
              <div key={name} className="flex items-center gap-2">
                <span className="w-28 shrink-0 truncate font-mono text-sm">{name}</span>
                <NameSelect
                  value={c.parents?.[name] ?? ""}
                  names={names.filter((n) => n !== name)}
                  placeholder="选择上级"
                  onChange={(parent) => onChange(setParent(c, name, parent))}
                />
              </div>
            ))}
          </div>
        </Field>
      )}
      {(c.type === "swarm" || c.type === "custom") && (
        <Field
          label={c.type === "swarm" ? "交接关系" : "联系关系"}
          hint={c.type === "swarm" ? "每个实例可以把任务转交给哪些实例。" : "每个实例可以联系哪些实例：派活、回答追问、转交任务。"}
        >
          <div className="space-y-2">
            {names.map((from) => (
              <div key={from} className="flex flex-wrap items-center gap-x-4 gap-y-1">
                <span className="w-28 shrink-0 truncate font-mono text-sm">{from} →</span>
                {names
                  .filter((to) => to !== from)
                  .map((to) => (
                    <label key={to} className="flex items-center gap-1.5 font-mono text-sm">
                      <Checkbox
                        checked={c.links?.[from]?.includes(to) ?? false}
                        onCheckedChange={(on) => onChange(setLink(c, from, to, on === true))}
                      />
                      {to}
                    </label>
                  ))}
              </div>
            ))}
          </div>
        </Field>
      )}
      {c.type === "bus" && <TopicsEditor collaboration={c} names={names} onChange={onChange} />}
      <Overview collaboration={c} names={names} />
    </div>
  )
}

function EntryField({
  collaboration: c,
  names,
  onChange,
}: {
  collaboration: CollaborationSpec
  names: string[]
  onChange: (c: CollaborationSpec) => void
}) {
  if (c.type === "") return null
  const optional = c.type === "custom"
  return (
    <Field
      label={collaborationTypes[c.type].entryLabel}
      hint={optional ? "测试运行默认把输入交给它；不指定就在每次测试时选。" : "用户的输入交给它，最后也由它回答用户。"}
    >
      <div className="flex items-center gap-2">
        <NameSelect
          value={c.entry ?? ""}
          names={names}
          placeholder={optional ? "不指定" : "选择实例"}
          onChange={(entry) => onChange(setEntry(c, entry))}
        />
        {optional && c.entry && (
          <Button type="button" variant="ghost" size="sm" onClick={() => onChange(setEntry(c, ""))}>
            不指定
          </Button>
        )}
      </div>
    </Field>
  )
}

function TopicsEditor({
  collaboration: c,
  names,
  onChange,
}: {
  collaboration: CollaborationSpec
  names: string[]
  onChange: (c: CollaborationSpec) => void
}) {
  const [draft, setDraft] = useState("")
  const topics = c.topics ?? {}
  const draftProblem =
    draft === "" ? undefined : !topicName.test(draft) ? "只能用 a-z、0-9、_、. 和 -" : draft in topics ? "已有这个话题" : undefined
  const add = () => {
    if (draft && !draftProblem) {
      onChange(addTopic(c, draft))
      setDraft("")
    }
  }
  return (
    <Field label="话题" hint="发布者往话题上发布消息，订阅者在下一波被唤醒处理。">
      <div className="space-y-3">
        {Object.entries(topics).map(([name, topic]) => (
          <div key={name} className="space-y-2 rounded-md border p-3">
            <div className="flex items-center justify-between">
              <span className="font-mono text-sm font-medium">{name}</span>
              <Button
                type="button"
                variant="ghost"
                size="icon"
                aria-label={`删除话题 ${name}`}
                onClick={() => onChange(removeTopic(c, name))}
              >
                <Trash2 />
              </Button>
            </div>
            {(["publishers", "subscribers"] as (keyof TopicSpec)[]).map((side) => (
              <div key={side} className="flex flex-wrap items-center gap-x-4 gap-y-1">
                <span className="w-16 shrink-0 text-xs text-muted-foreground">{side === "publishers" ? "发布者" : "订阅者"}</span>
                {names.map((n) => (
                  <label key={n} className="flex items-center gap-1.5 font-mono text-sm">
                    <Checkbox
                      checked={topic[side].includes(n)}
                      onCheckedChange={(on) => onChange(setTopicMember(c, name, side, n, on === true))}
                    />
                    {n}
                  </label>
                ))}
              </div>
            ))}
          </div>
        ))}
        <div className="flex items-start gap-2">
          <div className="flex-1 space-y-1">
            <Input
              className="font-mono"
              placeholder="新话题名"
              value={draft}
              onChange={(e) => setDraft(e.target.value.trim())}
              onKeyDown={(e) => {
                if (e.key === "Enter") {
                  e.preventDefault()
                  add()
                }
              }}
            />
            {draftProblem && <p className="text-xs text-destructive">{draftProblem}</p>}
          </div>
          <Button type="button" variant="outline" onClick={add} disabled={!draft || !!draftProblem}>
            <Plus />
            添加话题
          </Button>
        </div>
      </div>
    </Field>
  )
}

/** Who reaches whom, and how, as the structure says. */
function Overview({ collaboration, names }: { collaboration: CollaborationSpec; names: string[] }) {
  const list = edges(collaboration, names)
  return (
    <Field label="结构一览">
      {list.length === 0 ? (
        <p className="text-sm text-muted-foreground">实例之间没有任何联系。</p>
      ) : (
        <ul className="space-y-1 text-sm">
          {list.map((e) => (
            <li key={`${e.from}>${e.to}>${e.label}`} className="flex items-center gap-2">
              <span className="font-mono">{e.from}</span>
              <span className="text-muted-foreground">→</span>
              <span className="font-mono">{e.to}</span>
              <span className="text-xs text-muted-foreground">{e.label}</span>
            </li>
          ))}
        </ul>
      )}
    </Field>
  )
}

function NameSelect({
  value,
  names,
  placeholder,
  onChange,
}: {
  value: string
  names: string[]
  placeholder: string
  onChange: (name: string) => void
}) {
  return (
    <Select value={value} onValueChange={onChange}>
      <SelectTrigger className="w-full font-mono">
        <SelectValue placeholder={placeholder} />
      </SelectTrigger>
      <SelectContent>
        {names.map((n) => (
          <SelectItem key={n} value={n} className="font-mono">
            {n}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}

function Names({ names }: { names: string[] }) {
  return names.length === 0 ? (
    <p className="text-sm text-muted-foreground">还没有。</p>
  ) : (
    <p className="font-mono text-sm">{names.join("、")}</p>
  )
}
