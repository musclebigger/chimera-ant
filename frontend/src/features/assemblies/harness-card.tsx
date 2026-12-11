import { Trash2 } from "lucide-react"
import { useId, useState } from "react"

import type { HarnessSpec, Kind } from "@/api/types"
import { CountInput, Field } from "@/components/field"
import { Button } from "@/components/ui/button"
import { Card, CardAction, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { Checkbox } from "@/components/ui/checkbox"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Separator } from "@/components/ui/separator"
import { GrantsEditor } from "@/features/assemblies/grants-editor"
import { PromptPicker } from "@/features/assemblies/prompt-picker"
import { changeKind, setWarehouse } from "@/features/assemblies/spec"

/** Edits one agent instance of an assembly. */
export function HarnessCard({
  name,
  harness,
  others,
  kinds,
  credentials,
  fragments,
  renameProblem,
  onRename,
  onChange,
  onRemove,
}: {
  name: string
  harness: HarnessSpec
  /** The other instances, which this one may delegate to. */
  others: string[]
  kinds: Record<string, Kind>
  credentials: string[]
  fragments: string[]
  renameProblem: (to: string) => string | undefined
  onRename: (to: string) => void
  onChange: (harness: HarnessSpec) => void
  onRemove: () => void
}) {
  const id = useId()
  const [newName, setNewName] = useState(name)
  const nameError = renameProblem(newName.trim())
  const commitName = () => {
    if (!nameError && newName.trim() !== name) onRename(newName.trim())
  }

  const policy = harness.policy
  const setPolicy = (patch: Partial<HarnessSpec["policy"]>) => onChange({ ...harness, policy: { ...policy, ...patch } })
  const kindOptions = kinds[harness.kind]?.options ?? []
  const delegates = policy.delegate_to ?? []

  return (
    <Card>
      <CardHeader>
        <CardTitle className="font-mono">{name}</CardTitle>
        <CardAction>
          <Button type="button" variant="ghost" size="icon" onClick={onRemove} aria-label={`删除实例 ${name}`}>
            <Trash2 />
          </Button>
        </CardAction>
      </CardHeader>
      <CardContent className="space-y-5">
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label="实例名" htmlFor={`${id}-name`} error={nameError}>
            <Input
              id={`${id}-name`}
              className="font-mono"
              value={newName}
              onChange={(e) => setNewName(e.target.value)}
              onBlur={commitName}
              onKeyDown={(e) => {
                if (e.key === "Enter") {
                  e.preventDefault()
                  commitName()
                }
              }}
            />
          </Field>
          <Field label="类型">
            <Select value={harness.kind} onValueChange={(kind) => onChange(changeKind(harness, kind, kinds))}>
              <SelectTrigger className="w-full">
                <SelectValue placeholder="选择 agent 类型" />
              </SelectTrigger>
              <SelectContent>
                {Object.keys(kinds)
                  .sort()
                  .map((kind) => (
                    <SelectItem key={kind} value={kind}>
                      {kind}
                    </SelectItem>
                  ))}
              </SelectContent>
            </Select>
          </Field>
          <Field label="凭证" hint="接口地址和 key 在后端配置，这里只选用哪一个。">
            <Select value={harness.credential} onValueChange={(credential) => onChange({ ...harness, credential })}>
              <SelectTrigger className="w-full">
                <SelectValue placeholder={credentials.length === 0 ? "后端还没有配置凭证" : "选择凭证"} />
              </SelectTrigger>
              <SelectContent>
                {credentials.map((credential) => (
                  <SelectItem key={credential} value={credential}>
                    {credential}
                  </SelectItem>
                ))}
                {harness.credential && !credentials.includes(harness.credential) && (
                  <SelectItem value={harness.credential}>{harness.credential}（不存在）</SelectItem>
                )}
              </SelectContent>
            </Select>
          </Field>
          <Field label="模型" htmlFor={`${id}-model`}>
            <Input
              id={`${id}-model`}
              value={harness.model}
              onChange={(e) => onChange({ ...harness, model: e.target.value })}
            />
          </Field>
          {kindOptions.map((option) => (
            <Field key={option} label={`选项：${option}`} htmlFor={`${id}-option-${option}`} hint="留空表示使用默认值">
              <Input
                id={`${id}-option-${option}`}
                value={harness.options?.[option] ?? ""}
                onChange={(e) => {
                  const options = { ...harness.options, [option]: e.target.value }
                  if (!e.target.value) delete options[option]
                  onChange({ ...harness, options })
                }}
              />
            </Field>
          ))}
        </div>

        <Separator />
        <Field label="System prompt" hint="按顺序拼接这些片段，追加在 agent 内置的 system prompt 之后。">
          <PromptPicker
            value={harness.prompt ?? []}
            available={fragments}
            onChange={(prompt) => onChange({ ...harness, prompt })}
          />
        </Field>

        <Separator />
        <Field label="文件权限" hint="授权一个路径，等于授权它下面的所有内容；没有授权的路径不可见。">
          <GrantsEditor
            value={policy.files ?? []}
            onChange={(files) => setPolicy({ files })}
            empty="看不到 workspace 的任何部分。"
            placeholder=". 表示整个 workspace"
            newPath="."
            addLabel="添加路径"
          />
        </Field>

        <Separator />
        <div className="space-y-4">
          <Field
            label="数仓"
            htmlFor={`${id}-warehouse`}
            hint="agent 自己的数据空间，它在里面自由建库，内容跨运行保留。只能用小写字母、数字、_ 和 -；留空表示没有。"
          >
            <Input
              id={`${id}-warehouse`}
              className="font-mono"
              value={harness.warehouse ?? ""}
              onChange={(e) => onChange(setWarehouse(harness, e.target.value))}
            />
          </Field>
          <Field label="可访问的其他数仓" hint="按整个数仓授权：只读能查询，可写还能建库、写数据。">
            <GrantsEditor
              value={policy.warehouses ?? []}
              onChange={(warehouses) => setPolicy({ warehouses })}
              empty="看不到其他数仓。"
              placeholder="数仓名"
              newPath=""
              addLabel="添加数仓"
            />
          </Field>
        </div>

        <Separator />
        <div className="space-y-3">
          <Field label="可委派给" hint="运行时可以把子任务交给哪些实例。">
            {others.length === 0 ? (
              <p className="text-sm text-muted-foreground">组装里没有其他实例。</p>
            ) : (
              <div className="flex flex-wrap gap-x-5 gap-y-2">
                {others.map((other) => (
                  <label key={other} className="flex items-center gap-2 font-mono text-sm">
                    <Checkbox
                      checked={delegates.includes(other)}
                      onCheckedChange={(checked) =>
                        setPolicy({
                          delegate_to: checked ? [...delegates, other] : delegates.filter((d) => d !== other),
                        })
                      }
                    />
                    {other}
                  </label>
                ))}
              </div>
            )}
          </Field>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label="最多委派子任务数" htmlFor={`${id}-children`} hint="0 表示不限">
              <CountInput
                id={`${id}-children`}
                value={policy.max_children}
                onChange={(max_children) => setPolicy({ max_children })}
              />
            </Field>
            <Field label="委派链最大深度" htmlFor={`${id}-depth`} hint="0 表示不限">
              <CountInput id={`${id}-depth`} value={policy.max_depth} onChange={(max_depth) => setPolicy({ max_depth })} />
            </Field>
          </div>
        </div>
      </CardContent>
    </Card>
  )
}
