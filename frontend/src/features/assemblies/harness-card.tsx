import { Trash2 } from "lucide-react"
import { useId, useState } from "react"

import type { HarnessSpec, Kind } from "@/api/types"
import { Field } from "@/components/field"
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import { Button } from "@/components/ui/button"
import { Badge } from "@/components/ui/badge"
import { Card, CardAction, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Separator } from "@/components/ui/separator"
import { Textarea } from "@/components/ui/textarea"
import { GrantsEditor } from "@/features/assemblies/grants-editor"
import { PromptPicker } from "@/features/assemblies/prompt-picker"
import { agentSetup, changeKind, setDescription, setWarehouse } from "@/features/assemblies/spec"

/** Edits one instance of an assembly: an agent, or one its space provides, which has no agent to set up. */
export function HarnessCard({
  name,
  harness,
  role,
  contacts,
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
  /** The part it plays in the collaboration, if it has one of its own. */
  role?: string
  /** Whom it may contact, as the collaboration says. */
  contacts: string[]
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
  const provided = kinds[harness.kind]?.space ?? false
  const setup = agentSetup(harness)
  // Asks before a kind chosen drops the setup it does not take; what it asked stays while it closes.
  const [asking, setAsking] = useState({ open: false, kind: "", setup })
  const chooseKind = (kind: string) => {
    if (kinds[kind]?.space && setup.length > 0) setAsking({ open: true, kind, setup })
    else onChange(changeKind(harness, kind, kinds))
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <span className="font-mono">{name}</span>
          {role && <Badge variant="secondary">{role}</Badge>}
        </CardTitle>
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
            <Select value={harness.kind} onValueChange={chooseKind}>
              <SelectTrigger className="w-full">
                <SelectValue placeholder="选择 agent 类型" />
              </SelectTrigger>
              <SelectContent>
                {Object.keys(kinds)
                  .sort()
                  .map((kind) => (
                    <SelectItem key={kind} value={kind}>
                      {kind}
                      {kinds[kind].space && <span className="text-muted-foreground">（空间提供，不调用模型）</span>}
                    </SelectItem>
                  ))}
              </SelectContent>
            </Select>
          </Field>
          {!provided && (
            <>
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
            </>
          )}
        </div>

        {provided ? (
          <div className="space-y-2 text-sm text-muted-foreground">
            <p>
              由运行空间提供，不调用模型，没有凭证、模型、选项、提示词、权限和数仓可配。只能用在总线组装里：knowledge-runner 和
              knowledge-runtime 各一个、缺一不可，knowledge-runner 必须是入口，否则不能发布。
            </p>
            {setup.length > 0 && (
              <p className="flex flex-wrap items-center gap-2 text-destructive">
                还带着{setup.join("、")}，不清除就不能发布。
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  onClick={() => onChange(changeKind(harness, harness.kind, kinds))}
                >
                  清除
                </Button>
              </p>
            )}
          </div>
        ) : (
          <>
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
          </>
        )}

        <Separator />
        <div className="space-y-4">
          <Field
            label="职责说明"
            htmlFor={`${id}-description`}
            hint="和它协作的 agent 看到的介绍，说明它能做什么。"
          >
            <Textarea
              id={`${id}-description`}
              rows={2}
              value={harness.description ?? ""}
              onChange={(e) => onChange(setDescription(harness, e.target.value))}
            />
          </Field>
          <Field label="可联系" hint="由上面的协作方式决定，在那里修改。">
            <p className="font-mono text-sm">
              {contacts.length > 0 ? contacts.join("、") : <span className="font-sans text-muted-foreground">不联系其他实例</span>}
            </p>
          </Field>
        </div>
      </CardContent>
      <AlertDialog open={asking.open} onOpenChange={(open) => setAsking({ ...asking, open })}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              把 {name} 换成 {asking.kind}？
            </AlertDialogTitle>
            <AlertDialogDescription>
              这种类型由运行空间提供，不调用模型。已经填的{asking.setup.join("、")}会被清除，换回来也不会恢复；职责说明和话题连线保留。
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>取消</AlertDialogCancel>
            <AlertDialogAction variant="destructive" onClick={() => onChange(changeKind(harness, asking.kind, kinds))}>
              清除并更换
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </Card>
  )
}
