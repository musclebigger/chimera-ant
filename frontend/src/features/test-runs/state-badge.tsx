import type { TaskState } from "@/api/types"
import { Badge } from "@/components/ui/badge"
import { taskStates } from "@/features/test-runs/task-states"

export function StateBadge({ state }: { state: TaskState }) {
  const { label, variant } = taskStates[state] ?? taskStates.unknown
  return <Badge variant={variant}>{label}</Badge>
}
