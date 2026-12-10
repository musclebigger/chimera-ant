import { Plus } from "lucide-react"
import { type SubmitEvent, useState } from "react"
import { useNavigate } from "react-router"
import { toast } from "sonner"

import { useAssemblies, useCreateAssembly } from "@/api/queries"
import { PageHeader } from "@/components/page-header"
import { Loading, LoadError } from "@/components/query-state"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { emptySpec } from "@/features/assemblies/spec"
import { StatusBadge } from "@/features/assemblies/status-badge"
import { formatTime } from "@/lib/format"

export function AssembliesPage() {
  const assemblies = useAssemblies()
  const navigate = useNavigate()

  return (
    <>
      <PageHeader
        title="组装"
        description="组装描述一套 agent 编排：用哪些 agent、各自的 prompt 和权限。草稿测试通过后发布，发布后不能再修改。"
        actions={<CreateAssemblyButton />}
      />
      {assemblies.isPending ? (
        <Loading />
      ) : assemblies.isError ? (
        <LoadError error={assemblies.error} />
      ) : assemblies.data.length === 0 ? (
        <div className="rounded-lg border border-dashed bg-background py-16 text-center text-sm text-muted-foreground">
          还没有组装，点击右上角新建一个。
        </div>
      ) : (
        <div className="rounded-lg border bg-background">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>名称</TableHead>
                <TableHead>状态</TableHead>
                <TableHead>agent 实例</TableHead>
                <TableHead>更新时间</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {assemblies.data
                .toReversed()
                .map((a) => (
                  <TableRow key={a.id} className="cursor-pointer" onClick={() => navigate(`/assemblies/${a.id}`)}>
                    <TableCell className="font-medium">{a.name}</TableCell>
                    <TableCell>
                      <StatusBadge status={a.status} />
                    </TableCell>
                    <TableCell className="text-muted-foreground">
                      {Object.keys(a.spec.harnesses ?? {}).join("、") || "—"}
                    </TableCell>
                    <TableCell className="text-muted-foreground">{formatTime(a.updated_at)}</TableCell>
                  </TableRow>
                ))}
            </TableBody>
          </Table>
        </div>
      )}
    </>
  )
}

function CreateAssemblyButton() {
  const [open, setOpen] = useState(false)
  const [name, setName] = useState("")
  const create = useCreateAssembly()
  const navigate = useNavigate()

  const submit = (event: SubmitEvent<HTMLFormElement>) => {
    event.preventDefault()
    create.mutate(
      { name: name.trim(), spec: emptySpec() },
      {
        onSuccess: (created) => navigate(`/assemblies/${created.id}`),
        onError: (error) => toast.error("新建失败", { description: error.message }),
      },
    )
  }

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button>
          <Plus />
          新建组装
        </Button>
      </DialogTrigger>
      <DialogContent>
        <form onSubmit={submit} className="space-y-4">
          <DialogHeader>
            <DialogTitle>新建组装</DialogTitle>
            <DialogDescription>先起个名字，配置在下一步填写。</DialogDescription>
          </DialogHeader>
          <div className="space-y-2">
            <Label htmlFor="assembly-name">名称</Label>
            <Input id="assembly-name" value={name} onChange={(e) => setName(e.target.value)} autoFocus />
          </div>
          <DialogFooter>
            <Button type="submit" disabled={!name.trim() || create.isPending}>
              创建
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
