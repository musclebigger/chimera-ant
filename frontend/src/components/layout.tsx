import { Boxes, FileText } from "lucide-react"
import { NavLink, Outlet } from "react-router"

import { cn } from "@/lib/utils"

const nav = [
  { to: "/assemblies", label: "组装", icon: Boxes },
  { to: "/prompts", label: "Prompt 片段", icon: FileText },
]

export function Layout() {
  return (
    <div className="flex min-h-svh bg-muted/30">
      <aside className="sticky top-0 flex h-svh w-56 shrink-0 flex-col border-r bg-background">
        <div className="px-5 py-4 text-lg font-semibold tracking-tight">fuwalls</div>
        <nav className="flex flex-col gap-1 px-3">
          {nav.map(({ to, label, icon: Icon }) => (
            <NavLink
              key={to}
              to={to}
              className={({ isActive }) =>
                cn(
                  "flex items-center gap-2 rounded-md px-3 py-2 text-sm text-muted-foreground transition-colors hover:bg-muted hover:text-foreground",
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
      <main className="min-w-0 flex-1 px-8 py-6">
        <div className="mx-auto max-w-6xl">
          <Outlet />
        </div>
      </main>
    </div>
  )
}
