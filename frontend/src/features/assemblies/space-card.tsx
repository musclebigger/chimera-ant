import { CircleAlert } from "lucide-react"

import type { Spec } from "@/api/types"
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { receiptProblems } from "@/features/assemblies/space"

/** What holds for an assembly with instances its space provides, and where its topics of receipts do not match. */
export function SpaceCard({ spec }: { spec: Spec }) {
  const problems = receiptProblems(spec)
  return (
    <Card>
      <CardHeader>
        <CardTitle>作为 Semantic Agents 空间运行</CardTitle>
      </CardHeader>
      <CardContent className="space-y-3">
        <ul className="list-disc space-y-0.5 pl-5 text-sm text-muted-foreground">
          <li>这个组装含有由运行空间提供的实例，只能在 Evaluation 里作为 Semantic Agents 空间运行，不能独立测试运行。</li>
          <li>
            能发布不等于能启动 Evaluation：话题和提示词是否合乎 Semantic Agents
            的约定，在服务用 <code>-semantic</code> 指定它启动时才检查，不合约定服务就不启动，并写明原因。
          </li>
        </ul>
        {problems.length > 0 && (
          <div className="space-y-1.5 rounded-md bg-amber-50 p-3 text-sm text-amber-900">
            <p>回执话题和实例对不上。发布和服务启动时不会拦下，到运行时空间才会拒绝：</p>
            <ul className="space-y-1">
              {problems.map((problem) => (
                <li key={problem} className="flex items-start gap-2">
                  <CircleAlert className="mt-0.5 size-4 shrink-0" />
                  <span className="break-all">{problem}</span>
                </li>
              ))}
            </ul>
          </div>
        )}
      </CardContent>
    </Card>
  )
}
