import type { AssemblyStatus } from "@/api/types"
import { Badge } from "@/components/ui/badge"

export function StatusBadge({ status }: { status: AssemblyStatus }) {
  return status === "published" ? <Badge>已发布</Badge> : <Badge variant="outline">草稿</Badge>
}
