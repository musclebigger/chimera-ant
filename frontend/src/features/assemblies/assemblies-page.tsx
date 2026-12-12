import { Plus } from "lucide-react"
import { Link, useNavigate } from "react-router"

import { useAssemblies } from "@/api/queries"
import { PageHeader } from "@/components/page-header"
import { Loading, LoadError } from "@/components/query-state"
import { Button } from "@/components/ui/button"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { collaborationTypes } from "@/features/assemblies/collaboration"
import { StatusBadge } from "@/features/assemblies/status-badge"
import { formatTime } from "@/lib/format"

export function AssembliesPage() {
  const assemblies = useAssemblies()
  const navigate = useNavigate()

  return (
    <>
      <PageHeader
        title="组装"
        description="组装描述一套 agent 编排：agent 之间怎么协作、用哪些 agent、各自的 prompt 和权限。草稿测试通过后发布，发布后不能再修改。"
        actions={
          <Button asChild>
            <Link to="/assemblies/new">
              <Plus />
              新建组装
            </Link>
          </Button>
        }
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
                <TableHead>协作方式</TableHead>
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
                      {a.spec.collaboration?.type ? collaborationTypes[a.spec.collaboration.type].label : "未选择"}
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
