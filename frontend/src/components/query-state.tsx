import { CircleAlert } from "lucide-react"

import { Skeleton } from "@/components/ui/skeleton"

export function Loading() {
  return (
    <div className="space-y-3">
      <Skeleton className="h-8 w-1/3" />
      <Skeleton className="h-32 w-full" />
    </div>
  )
}

export function LoadError({ error }: { error: Error }) {
  return (
    <div className="flex items-start gap-2 rounded-lg border border-destructive/40 bg-destructive/5 p-4 text-sm text-destructive">
      <CircleAlert className="mt-0.5 size-4 shrink-0" />
      <div>
        <div className="font-medium">加载失败</div>
        <div className="mt-1 break-all">{error.message}</div>
      </div>
    </div>
  )
}
