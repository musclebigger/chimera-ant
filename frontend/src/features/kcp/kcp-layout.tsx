import { History, UserRound } from "lucide-react"
import { type FormEvent, useState } from "react"
import { Link, NavLink, Outlet, useLocation, useNavigate } from "react-router"

import { PageHeader } from "@/components/page-header"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { useKcpOverview } from "@/features/kcp/api"
import { setPerson, usePerson } from "@/features/kcp/person"
import { atVersion, parseVersion, useVersion } from "@/features/kcp/version"
import { cn } from "@/lib/utils"

// The knowledge graph is the way in. It and the list are read at the version
// chosen; the other pages say how things stand now, so going to them leaves
// the history.
const tabs = [
  { to: "/kcp", label: "知识图谱", end: true, versioned: true },
  { to: "/kcp/diff", label: "语义变更" },
  { to: "/kcp/corrections", label: "纠正记录" },
  { to: "/kcp/runs", label: "Semantic Run" },
  { to: "/kcp/list", label: "列表", versioned: true },
]

/** Knowledge Control Plane: the version being read, who is at the panel, and its pages. */
export function KcpLayout() {
  const overview = useKcpOverview()
  const version = useVersion()
  const location = useLocation()

  return (
    <>
      <PageHeader
        title={
          <>
            语义面板
            {overview.data && <Badge variant="secondary">当前版本 v{overview.data.Version}</Badge>}
          </>
        }
        description="看语义层的每个概念、节点和关系，以及它们来自知识产出层的哪些字段。人在回路中观测，不是审批关口：Agent 的提交直接生效；发现问题时，在这里纠正。"
        actions={
          <>
            {versioned(location.pathname) && overview.data && <VersionPicker key={version ?? "current"} current={overview.data.Version} />}
            <PersonField />
          </>
        }
      />
      {version !== undefined && <HistoryBanner version={version} />}
      <nav className="mb-6 flex flex-wrap gap-1 border-b">
        {tabs.map(({ to, label, end, versioned }) => (
          <NavLink
            key={to}
            to={versioned ? atVersion(to, version) : to}
            end={end}
            className={({ isActive }) =>
              cn(
                "-mb-px border-b-2 border-transparent px-3 py-2 text-sm text-muted-foreground hover:text-foreground",
                isActive && "border-primary font-medium text-foreground",
              )
            }
          >
            {label}
          </NavLink>
        ))}
      </nav>
      <Outlet />
    </>
  )
}

/** Whether the page at path reads the version chosen: the graph, the list and an object's page. */
const versioned = (path: string) => path === "/kcp" || path === "/kcp/list" || path.startsWith("/kcp/objects/")

/** Goes to an earlier version of the page, history, read only; empty is the current one. */
function VersionPicker({ current }: { current: number }) {
  const version = useVersion()
  const location = useLocation()
  const navigate = useNavigate()
  const [text, setText] = useState(version === undefined ? "" : String(version))
  const go = (event: FormEvent) => {
    event.preventDefault()
    const params = new URLSearchParams(location.search)
    const v = parseVersion(text.trim())
    if (v === undefined || v >= current) params.delete("version")
    else params.set("version", String(v))
    navigate(`${location.pathname}${params.size ? `?${params}` : ""}`)
  }
  return (
    <form className="flex items-center gap-1.5" onSubmit={go}>
      <History className="size-4 text-muted-foreground" />
      <Input
        className="h-8 w-28"
        inputMode="numeric"
        placeholder={`当前 v${current}`}
        defaultValue={version === undefined ? "" : String(version)}
        onChange={(event) => setText(event.target.value)}
        aria-label="查看的语义版本"
      />
      <Button size="sm" variant="outline" type="submit">
        查看
      </Button>
    </form>
  )
}

/** Says the version read is history, read only, and leads back to the latest. */
function HistoryBanner({ version }: { version: number }) {
  const location = useLocation()
  const params = new URLSearchParams(location.search)
  params.delete("version")
  const latest = `${location.pathname}${params.size ? `?${params}` : ""}`
  return (
    <div className="mb-4 flex flex-wrap items-center justify-between gap-2 rounded-lg border border-amber-300 bg-amber-50 px-4 py-2 text-sm text-amber-900">
      <span className="flex items-center gap-2">
        <History className="size-4" />
        正在查看历史版本 v{version}，只读。纠正总是针对当前版本提交，并由 Knowledge Runtime 校验冲突。
      </span>
      <Button asChild size="sm" variant="outline">
        <Link to={latest}>回到当前版本</Link>
      </Button>
    </div>
  )
}

/** Who is at the panel: corrections and the behavior trace name them by it. */
function PersonField() {
  const person = usePerson()
  const [editing, setEditing] = useState(!person)
  const [name, setName] = useState(person)

  if (!editing) {
    return (
      <Button variant="outline" size="sm" onClick={() => setEditing(true)}>
        <UserRound className="size-4" />
        {person}
      </Button>
    )
  }
  return (
    <form
      className="flex items-center gap-2"
      onSubmit={(event) => {
        event.preventDefault()
        setPerson(name)
        setEditing(!name.trim())
      }}
    >
      <Input
        className="h-8 w-40"
        placeholder="你的名字"
        value={name}
        onChange={(event) => setName(event.target.value)}
        aria-label="操作者"
      />
      <Button size="sm" type="submit" disabled={!name.trim()}>
        确定
      </Button>
    </form>
  )
}
