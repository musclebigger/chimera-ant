import type { ComponentProps } from "react"

import type { TaskState } from "@/api/types"
import type { Badge } from "@/components/ui/badge"

/** How each task state is shown. */
export const taskStates: Record<TaskState, { label: string; variant: ComponentProps<typeof Badge>["variant"] }> = {
  unknown: { label: "未知", variant: "outline" },
  queued: { label: "排队中", variant: "outline" },
  running: { label: "运行中", variant: "secondary" },
  paused: { label: "已暂停", variant: "outline" },
  settling: { label: "收尾中", variant: "secondary" },
  succeeded: { label: "成功", variant: "default" },
  failed: { label: "失败", variant: "destructive" },
  timed_out: { label: "超时", variant: "destructive" },
  cancelled: { label: "已取消", variant: "outline" },
}

/** The Chinese name of a task state; unknown states are shown as they are. */
export const stateLabel = (state: string) => taskStates[state as TaskState]?.label ?? state
