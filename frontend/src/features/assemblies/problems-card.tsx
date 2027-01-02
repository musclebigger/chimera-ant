import { CircleAlert, CircleCheck } from "lucide-react"

import { useProblems } from "@/api/queries"
import { LoadError } from "@/components/query-state"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Skeleton } from "@/components/ui/skeleton"

/** The readiness check of a draft's saved spec; testable: once ready, it can be test-run, not only published. */
export function ProblemsCard({ id, dirty, testable }: { id: string; dirty: boolean; testable: boolean }) {
  const problems = useProblems(id)
  return (
    <Card>
      <CardHeader>
        <CardTitle>就绪检查</CardTitle>
        <CardDescription>
          {testable ? "测试运行和发布前" : "发布前"}，组装必须通过检查。{dirty && "检查的是已保存的配置，当前有未保存的修改。"}
        </CardDescription>
      </CardHeader>
      <CardContent>
        {problems.isPending ? (
          <Skeleton className="h-5 w-1/2" />
        ) : problems.isError ? (
          <LoadError error={problems.error} />
        ) : problems.data.length === 0 ? (
          <div className="flex items-center gap-2 text-sm text-emerald-700">
            <CircleCheck className="size-4" />
            已就绪
          </div>
        ) : (
          <ul className="space-y-1.5">
            {problems.data.map((problem) => (
              <li key={problem} className="flex items-start gap-2 text-sm text-destructive">
                <CircleAlert className="mt-0.5 size-4 shrink-0" />
                <span className="break-all">{problem}</span>
              </li>
            ))}
          </ul>
        )}
      </CardContent>
    </Card>
  )
}
