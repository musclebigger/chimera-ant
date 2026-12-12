import { Plus } from "lucide-react"

import { useCredentials, useKinds, usePrompts } from "@/api/queries"
import type { Spec } from "@/api/types"
import { CountInput, Field } from "@/components/field"
import { LoadError, Loading } from "@/components/query-state"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { contactsOf, roleOf } from "@/features/assemblies/collaboration"
import { CollaborationCard } from "@/features/assemblies/collaboration-card"
import { HarnessCard } from "@/features/assemblies/harness-card"
import { addHarness, removeHarness, renameHarness, renameProblem, updateHarness } from "@/features/assemblies/spec"

/** Edits an assembly's name and spec. */
export function SpecForm({
  name,
  spec,
  onNameChange,
  onSpecChange,
}: {
  name: string
  spec: Spec
  onNameChange: (name: string) => void
  onSpecChange: (spec: Spec) => void
}) {
  const kinds = useKinds()
  const credentials = useCredentials()
  const prompts = usePrompts()
  const error = kinds.error ?? credentials.error ?? prompts.error
  const loaded =
    kinds.data && credentials.data && prompts.data
      ? { kinds: kinds.data, credentials: credentials.data, fragments: prompts.data }
      : undefined
  const names = Object.keys(spec.harnesses)
  const contacts = contactsOf(spec.collaboration, names)

  return (
    <div className="space-y-4">
      <Card>
        <CardHeader>
          <CardTitle>基本信息</CardTitle>
        </CardHeader>
        <CardContent className="grid gap-4 sm:grid-cols-2">
          <Field label="名称" htmlFor="spec-name">
            <Input id="spec-name" value={name} onChange={(e) => onNameChange(e.target.value)} />
          </Field>
          <Field label="Workspace" htmlFor="spec-workspace" hint="agent 干活的目录，填绝对路径。">
            <Input
              id="spec-workspace"
              className="font-mono"
              placeholder="D:/projects/my-repo"
              value={spec.workspace}
              onChange={(e) => onSpecChange({ ...spec, workspace: e.target.value })}
            />
          </Field>
          <Field label="并发上限" htmlFor="spec-concurrency" hint="同时干活的任务数，0 表示默认（4）">
            <CountInput
              id="spec-concurrency"
              value={spec.concurrency}
              onChange={(concurrency) => onSpecChange({ ...spec, concurrency })}
            />
          </Field>
          <Field label="最多尝试次数" htmlFor="spec-attempts" hint="失败后最多尝试几次，0 表示默认（1，不重试）">
            <CountInput
              id="spec-attempts"
              value={spec.max_attempts}
              onChange={(max_attempts) => onSpecChange({ ...spec, max_attempts })}
            />
          </Field>
          <Field
            label="协作轮次上限"
            htmlFor="spec-rounds"
            hint="一次协作里所有 agent 加起来最多运行几轮，防止互相发消息停不下来；0 表示默认（50）"
          >
            <CountInput
              id="spec-rounds"
              value={spec.max_rounds}
              onChange={(max_rounds) => onSpecChange({ ...spec, max_rounds })}
            />
          </Field>
        </CardContent>
      </Card>

      <CollaborationCard
        collaboration={spec.collaboration}
        names={names}
        onChange={(collaboration) => onSpecChange({ ...spec, collaboration })}
      />

      <div className="flex items-center justify-between pt-2">
        <h2 className="text-lg font-semibold">agent 实例</h2>
        <Button type="button" variant="outline" onClick={() => onSpecChange(addHarness(spec))}>
          <Plus />
          添加实例
        </Button>
      </div>
      {error ? (
        <LoadError error={error} />
      ) : !loaded ? (
        <Loading />
      ) : names.length === 0 ? (
        <div className="rounded-lg border border-dashed bg-background py-10 text-center text-sm text-muted-foreground">
          还没有 agent 实例。
        </div>
      ) : (
        names.map((harnessName) => (
          <HarnessCard
            key={harnessName}
            name={harnessName}
            harness={spec.harnesses[harnessName]}
            role={roleOf(spec.collaboration, harnessName)}
            contacts={contacts[harnessName] ?? []}
            kinds={loaded.kinds}
            credentials={loaded.credentials}
            fragments={loaded.fragments}
            renameProblem={(to) => renameProblem(spec, harnessName, to)}
            onRename={(to) => onSpecChange(renameHarness(spec, harnessName, to))}
            onChange={(harness) => onSpecChange(updateHarness(spec, harnessName, harness))}
            onRemove={() => onSpecChange(removeHarness(spec, harnessName))}
          />
        ))
      )}
    </div>
  )
}
