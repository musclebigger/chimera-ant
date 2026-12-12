import { CircleAlert, Play } from "lucide-react"
import { type SubmitEvent, useState } from "react"
import { toast } from "sonner"

import { ApiError } from "@/api/client"
import { useStartTestRun, useTestRuns } from "@/api/queries"
import type { Assembly } from "@/api/types"
import { CountInput, Field } from "@/components/field"
import { LoadError, Loading } from "@/components/query-state"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Textarea } from "@/components/ui/textarea"
import { StateBadge } from "@/features/test-runs/state-badge"
import { TestRunView } from "@/features/test-runs/test-run-view"
import { formatTime } from "@/lib/format"
import { cn } from "@/lib/utils"

/**
 * Starts test runs of an assembly and shows them. A test run works in a
 * private copy of the workspace, so it never changes the real one.
 */
export function TestRunPanel({ assembly, blocked }: { assembly: Assembly; blocked?: string }) {
  const runs = useTestRuns(assembly.id)
  const [selected, setSelected] = useState<string>()
  const shown = selected ?? runs.data?.at(-1)?.id

  return (
    <div className="grid items-start gap-4 lg:grid-cols-[22rem_minmax(0,1fr)]">
      <div className="space-y-4">
        <StartForm assembly={assembly} blocked={blocked} onStarted={setSelected} />
        <Card>
          <CardHeader>
            <CardTitle>记录</CardTitle>
            <CardDescription>本次服务运行期间的测试运行，服务重启后清空。</CardDescription>
          </CardHeader>
          <CardContent>
            {runs.isPending ? (
              <Loading />
            ) : runs.isError ? (
              <LoadError error={runs.error} />
            ) : runs.data.length === 0 ? (
              <p className="text-sm text-muted-foreground">还没有测试运行。</p>
            ) : (
              <ul className="space-y-1">
                {runs.data.toReversed().map((run) => (
                  <li key={run.id}>
                    <button
                      type="button"
                      onClick={() => setSelected(run.id)}
                      className={cn(
                        "flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-sm hover:bg-muted",
                        run.id === shown && "bg-muted",
                      )}
                    >
                      <StateBadge state={run.state} />
                      <span className="truncate font-mono">{run.harness}</span>
                      <span className="ml-auto shrink-0 text-xs text-muted-foreground">{formatTime(run.started_at)}</span>
                    </button>
                  </li>
                ))}
              </ul>
            )}
          </CardContent>
        </Card>
      </div>
      {shown ? (
        <TestRunView key={shown} runID={shown} />
      ) : (
        <div className="rounded-lg border border-dashed bg-background py-16 text-center text-sm text-muted-foreground">
          在左边选一个 agent 实例，输入任务，开始测试运行。
        </div>
      )}
    </div>
  )
}

function StartForm({
  assembly,
  blocked,
  onStarted,
}: {
  assembly: Assembly
  blocked?: string
  onStarted: (runID: string) => void
}) {
  const instances = Object.keys(assembly.spec.harnesses ?? {})
  const entry = assembly.spec.collaboration?.entry
  const [instance, setInstance] = useState(entry ?? "")
  const [input, setInput] = useState("")
  const [timeout, setTimeout] = useState(600)
  const start = useStartTestRun(assembly.id)

  const submit = (event: SubmitEvent<HTMLFormElement>) => {
    event.preventDefault()
    start.mutate(
      { harness: instance, input, timeoutSeconds: timeout },
      {
        onSuccess: (run) => onStarted(run.id),
        onError: (error) =>
          toast.error("无法开始测试运行", {
            description: error instanceof ApiError && error.problems.length > 0 ? error.problems.join("\n") : error.message,
          }),
      },
    )
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>新的测试运行</CardTitle>
        <CardDescription>在 workspace 的临时副本里运行，结束后列出改动的文件。</CardDescription>
      </CardHeader>
      <CardContent>
        <form onSubmit={submit} className="space-y-4">
          {blocked && (
            <div className="flex items-start gap-2 rounded-md bg-amber-50 p-3 text-sm text-amber-900">
              <CircleAlert className="mt-0.5 size-4 shrink-0" />
              {blocked}
            </div>
          )}
          <Field label="交给哪个实例" hint={entry ? "默认交给协作的入口；交给别的实例，就是从它开始单独测试。" : "这个组装没有默认入口，选一个实例开始。"}>
            <Select value={instance} onValueChange={setInstance}>
              <SelectTrigger className="w-full font-mono">
                <SelectValue placeholder={instances.length === 0 ? "组装里还没有实例" : "选择实例"} />
              </SelectTrigger>
              <SelectContent>
                {instances.map((name) => (
                  <SelectItem key={name} value={name} className="font-mono">
                    {name}
                    {name === entry && <span className="font-sans text-muted-foreground">（入口）</span>}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
          <Field label="任务" htmlFor="test-input">
            <Textarea
              id="test-input"
              rows={6}
              placeholder="比如：审查 src/auth 下的改动"
              value={input}
              onChange={(e) => setInput(e.target.value)}
            />
          </Field>
          <Field label="超时（秒）" htmlFor="test-timeout" hint="0 表示不限">
            <CountInput id="test-timeout" value={timeout} onChange={setTimeout} />
          </Field>
          <Button type="submit" className="w-full" disabled={!!blocked || !instance || start.isPending}>
            <Play />
            开始测试运行
          </Button>
        </form>
      </CardContent>
    </Card>
  )
}
