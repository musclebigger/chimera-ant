import { Blocks, Boxes, ClipboardList, FileText, Folder, Network, Play, Server, Shield, Telescope } from "lucide-react"
import { NavLink, Outlet } from "react-router"

import { cn } from "@/lib/utils"
import { useWorkspace } from "@/lib/workspace"

const nav = [
  { to: "/assemblies", label: "组装", icon: Boxes },
  { to: "/deployments", label: "部署", icon: Server },
  { to: "/kcp", label: "语义面板", icon: Telescope },
  { to: "/taskboard", label: "Task Board", icon: ClipboardList },
  { to: "/components", label: "组件", icon: Blocks, end: true },
  { to: "/components/collaboration", label: "协作", icon: Network, nested: true },
  { to: "/components/harness", label: "Agent 执行器", icon: Play, nested: true },
  { to: "/components/permission", label: "权限", icon: Shield, nested: true },
  { to: "/components/prompts", label: "Prompt 片段", icon: FileText, nested: true },
  { to: "/components/workspace", label: "工作区", icon: Folder, nested: true },
]

export function Layout() {
  const workspace = useWorkspace()
  return (
    <div className="flex min-h-svh bg-muted/30">
      <aside className="sticky top-0 flex h-svh w-56 shrink-0 flex-col border-r bg-background">
        <div className="px-5 py-4 text-lg font-semibold tracking-tight">fuwalls</div>
        <nav className="flex flex-col gap-1 px-3">
          {nav.map(({ to, label, icon: Icon, end, nested }) => (
            <NavLink
              key={to}
              to={to}
              end={end}
              className={({ isActive }) =>
                cn(
                  "flex items-center gap-2 rounded-md px-3 py-2 text-sm text-muted-foreground transition-colors hover:bg-muted hover:text-foreground",
                  nested && "ml-5",
                  isActive && "bg-muted font-medium text-foreground",
                )
              }
            >
              <Icon className="size-4" />
              {label}
            </NavLink>
          ))}
        </nav>
      </aside>
      {workspace ? (
        // On a narrow window its parts stack, and the window scrolls them.
        <main className="flex min-w-0 flex-1 flex-col px-4 py-3 lg:h-svh lg:overflow-hidden">
          <Outlet />
        </main>
      ) : (
        <main className="min-w-0 flex-1 px-8 py-6">
          <div className="mx-auto max-w-6xl">
            <Outlet />
          </div>
        </main>
      )}
    </div>
  )
}
