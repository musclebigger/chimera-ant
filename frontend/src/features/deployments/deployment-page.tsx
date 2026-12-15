import { ArrowLeft, Play, Trash2 } from "lucide-react"
import { type SubmitEvent, useState } from "react"
import { Link, useNavigate, useParams } from "react-router"
import { toast } from "sonner"

import { useAssembly, useDeleteDeployment, useDeployment, useSubmitTask, useTasks } from "@/api/queries"
import type { Assembly, Deployment } from "@/api/types"
import { ConfirmButton } from "@/components/confirm-button"
import { CountInput, Field } from "@/components/field"
import { PageHeader } from "@/components/page-header"
import { LoadError, Loading } from "@/components/query-state"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { Textarea } from "@/components/ui/textarea"
import { FilesView } from "@/features/deployments/files-view"
import { TaskView } from "@/features/deployments/task-view"
import { StateBadge } from "@/features/runs/state-badge"
import { formatTime } from "@/lib/format"
import { cn } from "@/lib/utils"

export function DeploymentPage() {
  const { id = "" } = useParams()
  const deployment = useDeployment(id)
  return (
    <>
      <Button asChild variant="link" className="mb-2 px-0 text-muted-foreground">
        <Link to="/deployments">
          <ArrowLeft />
          部署列表
        </Link>
      </Button>
      {deployment.isPending ? (
        <Loading />
      ) : deployment.isError ? (
        <LoadError error={deployment.error} />
      ) : (
        <DeploymentDetail deployment={deployment.data} />
      )}
    </>
  )
}

function DeploymentDetail({ deployment }: { deployment: Deployment }) {
  const assembly = useAssembly(deployment.assembly)
  const remove = useDeleteDeployment()
  const navigate = useNavigate()

  return (
    <>
      <PageHeader
        title={deployment.name}
        description={
          <>
            运行已发布的组装{" "}
            <Link className="underline underline-offset-4" to={`/assemblies/${deployment.assembly}`}>
              {assembly.data?.name ?? deployment.assembly}
            </Link>
            ，创建于 {formatTime(deployment.created_at)}
            {deployment.workspace && (
              <>
                ，workspace 复制自 <span className="font-mono">{deployment.workspace}</span>
              </>
            )}
            。
          </>
        }
        actions={
          <ConfirmButton
            variant="ghost"
            destructive
            title="删除这个部署？"
            description="它的任务记录、数仓、workspace 和会话都会被删除，不能恢复。有任务在排队或运行时不能删除。"
            confirm="删除"
            disabled={remove.isPending}
            onConfirm={() =>
              remove.mutate(deployment.id, {
                onSuccess: () => navigate("/deployments"),
                onError: (error) => toast.error("删除失败", { description: error.message }),
              })
            }
          >
            <Trash2 />
            删除
          </ConfirmButton>
        }
      />
      <Tabs defaultValue="tasks">
        <TabsList>
          <TabsTrigger value="tasks">任务</TabsTrigger>
          <TabsTrigger value="files">文件</TabsTrigger>
        </TabsList>
        <TabsContent value="tasks" className="mt-4">
          {assembly.isPending ? (
            <Loading />
          ) : assembly.isError ? (
            <LoadError error={assembly.error} />
          ) : (
            <TaskPanel deployment={deployment} assembly={assembly.data} />
          )}
        </TabsContent>
        <TabsContent value="files" className="mt-4">
          <FilesView deployment={deployment.id} />
        </TabsContent>
      </Tabs>
    </>
  )
}

/** Gives the deployment tasks, which run one after another, and shows them. */
function TaskPanel({ deployment, assembly }: { deployment: Deployment; assembly: Assembly }) {
  const tasks = useTasks(deployment.id)
  const [selected, setSelected] = useState<string>()
  const shown = selected ?? tasks.data?.at(-1)?.id

  return (
    <div className="grid items-start gap-4 lg:grid-cols-[22rem_minmax(0,1fr)]">
      <div className="space-y-4">
        <SubmitForm deployment={deployment} assembly={assembly} onSubmitted={setSelected} />
        <Card>
          <CardHeader>
            <CardTitle>任务</CardTitle>
            <CardDescription>按派出的先后一个接一个运行。</CardDescription>
          </CardHeader>
          <CardContent>
            {tasks.isPending ? (
              <Loading />
            ) : tasks.isError ? (
              <LoadError error={tasks.error} />
            ) : tasks.data.length === 0 ? (
              <p className="text-sm text-muted-foreground">还没有任务。</p>
            ) : (
              <ul className="space-y-1">
                {tasks.data.toReversed().map((t) => (
                  <li key={t.id}>
                    <button
                      type="button"
                      onClick={() => setSelected(t.id)}
                      className={cn(
                        "flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-sm hover:bg-muted",
                        t.id === shown && "bg-muted",
                      )}
                    >
                      <StateBadge state={t.state} />
                      <span className="truncate">{t.input.split("\n")[0] || "（空）"}</span>
                      <span className="ml-auto shrink-0 text-xs text-muted-foreground">{formatTime(t.queued_at)}</span>
                    </button>
                  </li>
                ))}
              </ul>
            )}
          </CardContent>
        </Card>
      </div>
      {shown ? (
        <TaskView key={shown} deployment={deployment.id} taskID={shown} />
      ) : (
        <div className="rounded-lg border border-dashed bg-background py-16 text-center text-sm text-muted-foreground">
          在左边输入任务派给这个部署。
        </div>
      )}
    </div>
  )
}

function SubmitForm({
  deployment,
  assembly,
  onSubmitted,
}: {
  deployment: Deployment
  assembly: Assembly
  onSubmitted: (taskID: string) => void
}) {
  const instances = Object.keys(assembly.spec.harnesses ?? {})
  const entry = assembly.spec.collaboration?.entry
  const [instance, setInstance] = useState(entry ?? "")
  const [input, setInput] = useState("")
  const [timeout, setTimeout] = useState(0)
  const submit = useSubmitTask(deployment.id)

  const send = (event: SubmitEvent<HTMLFormElement>) => {
    event.preventDefault()
    submit.mutate(
      { harness: instance, input, timeoutSeconds: timeout },
      {
        onSuccess: (task) => {
          setInput("")
          onSubmitted(task.id)
        },
        onError: (error) => toast.error("派任务失败", { description: error.message }),
      },
    )
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>派任务</CardTitle>
        <CardDescription>前面还有任务时先排队；运行时用的是这个部署一直保留的数仓和 workspace。</CardDescription>
      </CardHeader>
      <CardContent>
        <form onSubmit={send} className="space-y-4">
          <Field label="交给哪个实例" hint={entry ? "默认交给协作的入口。" : "这个组装没有默认入口，选一个实例。"}>
            <Select value={instance} onValueChange={setInstance}>
              <SelectTrigger className="w-full font-mono">
                <SelectValue placeholder="选择实例" />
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
          <Field label="任务" htmlFor="task-input">
            <Textarea id="task-input" rows={6} value={input} onChange={(e) => setInput(e.target.value)} />
          </Field>
          <Field label="超时（秒）" htmlFor="task-timeout" hint="从开始运行算起，0 表示不限">
            <CountInput id="task-timeout" value={timeout} onChange={setTimeout} />
          </Field>
          <Button type="submit" className="w-full" disabled={!instance || submit.isPending}>
            <Play />
            派出
          </Button>
        </form>
      </CardContent>
    </Card>
  )
}
