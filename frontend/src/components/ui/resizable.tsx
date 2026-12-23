import { GripVertical } from "lucide-react"
import type { ComponentProps } from "react"
import { Group, Panel, Separator } from "react-resizable-panels"

import { cn } from "@/lib/utils"

// Panels a person resizes by dragging what parts them, on react-resizable-panels.

function ResizablePanelGroup({ className, ...props }: ComponentProps<typeof Group>) {
  return <Group className={cn("flex size-full", className)} {...props} />
}

const ResizablePanel = Panel

/** What parts two panels, dragged to resize them, with a grip to show it can be. */
function ResizableHandle({ className, ...props }: ComponentProps<typeof Separator>) {
  return (
    <Separator
      className={cn(
        "group relative flex w-3 shrink-0 items-center justify-center outline-none",
        "after:absolute after:inset-y-0 after:left-1/2 after:w-px after:-translate-x-1/2 after:bg-border after:transition-colors",
        "hover:after:bg-primary/60 focus-visible:after:bg-primary data-[separator=active]:after:bg-primary",
        className,
      )}
      {...props}
    >
      <div className="z-10 flex h-8 w-3 items-center justify-center rounded-sm border bg-background shadow-xs">
        <GripVertical className="size-3 text-muted-foreground" />
      </div>
    </Separator>
  )
}

export { ResizableHandle, ResizablePanel, ResizablePanelGroup }
