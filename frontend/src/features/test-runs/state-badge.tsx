import type { RunState } from "@/api/types"
import { Badge } from "@/components/ui/badge"
import { runStates } from "@/features/test-runs/run-states"

export function StateBadge({ state }: { state: RunState }) {
  const { label, variant } = runStates[state] ?? runStates.unknown
  return <Badge variant={variant}>{label}</Badge>
}
