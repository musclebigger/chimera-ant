import { Plus } from "lucide-react"
import { type SubmitEvent, useState } from "react"
import { useNavigate, useSearchParams } from "react-router"
import { toast } from "sonner"

import { useAssemblies, useCreateDeployment, useDeployments } from "@/api/queries"
import { Field } from "@/components/field"
import { PageHeader } from "@/components/page-header"
import { Loading, LoadError } from "@/components/query-state"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { formatTime } from "@/lib/format"

/** The deployments, and a form that deploys a published assembly, preselected by ?assembly=. */
export function DeploymentsPage() {
  const deployments = useDeployments()
  const assemblies = useAssemblies()
  const navigate = useNavigate()
  const names = new Map(assemblies.data?.map((a) => [a.id, a.name]))

  return (
    <>
      <PageHeader
        title="部署"
        description="部署把一个已发布的组装放进它自己的空间里：任务一个接一个地在这里运行，数仓和 workspace 一直保留，前一个任务留下的东西，后一个任务接着用。"
      />
      <div className="grid items-start gap-4 lg:grid-cols-[minmax(0,1fr)_22rem]">
        {deployments.isPending ? (
          <Loading />
        ) : deployments.isError ? (
          <LoadError error={deployments.error} />
        ) : deployments.data.length === 0 ? (
          <div className="rounded-lg border border-dashed bg-background py-16 text-center text-sm text-muted-foreground">
            还没有部署，在右边选一个已发布的组装部署。
          </div>
        ) : (
          <div className="rounded-lg border bg-background">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>名称</TableHead>
                  <TableHead>组装</TableHead>
                  <TableHead>创建时间</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {deployments.data.toReversed().map((d) => (
                  <TableRow key={d.id} className="cursor-pointer" onClick={() => navigate(`/deployments/${d.id}`)}>
                    <TableCell className="font-medium">{d.name}</TableCell>
                    <TableCell className="text-muted-foreground">{names.get(d.assembly) ?? d.assembly}</TableCell>
                    <TableCell className="text-muted-foreground">{formatTime(d.created_at)}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        )}
        <NewDeployment />
      </div>
    </>
  )
}

function NewDeployment() {
  const [params] = useSearchParams()
  const assemblies = useAssemblies()
  const published = assemblies.data?.filter((a) => a.status === "published") ?? []
  const [assembly, setAssembly] = useState(params.get("assembly") ?? "")
  const [name, setName] = useState<string>()
  const [workspace, setWorkspace] = useState("")
  const create = useCreateDeployment()
  const navigate = useNavigate()
  const chosen = published.find((a) => a.id === assembly)
  const shownName = name ?? chosen?.name ?? ""

  const submit = (event: SubmitEvent<HTMLFormElement>) => {
    event.preventDefault()
    create.mutate(
      { name: shownName.trim(), assembly, workspace: workspace.trim() },
      {
        onSuccess: (created) => navigate(`/deployments/${created.id}`),
        onError: (error) => toast.error("部署失败", { description: error.message }),
      },
    )
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>新的部署</CardTitle>
        <CardDescription>只有已发布的组装能部署，它的定义在部署里不会再变。</CardDescription>
      </CardHeader>
      <CardContent>
        <form onSubmit={submit} className="space-y-4">
          <Field label="组装">
            <Select value={assembly} onValueChange={setAssembly}>
              <SelectTrigger className="w-full">
                <SelectValue placeholder={published.length === 0 ? "还没有已发布的组装" : "选择已发布的组装"} />
              </SelectTrigger>
              <SelectContent>
                {published.map((a) => (
                  <SelectItem key={a.id} value={a.id}>
                    {a.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
          <Field label="名称" htmlFor="deployment-name">
            <Input id="deployment-name" value={shownName} onChange={(e) => setName(e.target.value)} />
          </Field>
          <Field
            label="Workspace"
            htmlFor="deployment-workspace"
            hint="可选：复制哪个目录作为部署的 workspace，填绝对路径；不填就从空目录开始。原目录不会被改动。"
          >
            <Input
              id="deployment-workspace"
              className="font-mono"
              placeholder="D:/projects/my-repo"
              value={workspace}
              onChange={(e) => setWorkspace(e.target.value)}
            />
          </Field>
          <Button type="submit" className="w-full" disabled={!chosen || !shownName.trim() || create.isPending}>
            <Plus />
            部署
          </Button>
        </form>
      </CardContent>
    </Card>
  )
}
