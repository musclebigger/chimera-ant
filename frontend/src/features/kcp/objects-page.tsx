import { Plus } from "lucide-react"
import { useState } from "react"
import { useSearchParams } from "react-router"

import { Loading, LoadError } from "@/components/query-state"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { type Kind, type Scope, useKcpObjects, useKcpScopes } from "@/features/kcp/api"
import { CorrectionDialog } from "@/features/kcp/correction-dialog"
import { browsed, kindLabels } from "@/features/kcp/labels"
import { Empty, ObjectLink, StateBadge } from "@/features/kcp/parts"
import { usePerson } from "@/features/kcp/person"
import { ObjectFilter } from "@/features/kcp/scope-filters"
import { useVersion } from "@/features/kcp/version"
import { cn } from "@/lib/utils"


/**
 * The objects of a kind as a list, found within a scope narrowed step by step:
 * a domain, an index and the indexes under it, a concept. The graph is the way
 * in; the list is for what it does not draw, such as rules, evidence and what
 * is left open, and for searching.
 */
export function ObjectsPage() {
  const [params, setParams] = useSearchParams()
  const version = useVersion()
  const kind = (params.get("kind") as Kind | null) ?? "node"
  const scopes = useKcpScopes()
  const allowed = scopes.data?.[kind] ?? []
  const scope = (name: Scope) => (allowed.includes(name) ? (params.get(name) ?? undefined) : undefined)
  const objects = useKcpObjects(
    { kind, version, domain: scope("domain"), index: scope("index"), concept: scope("concept"), q: params.get("q") ?? undefined },
    scopes.isSuccess,
  )

  const person = usePerson()
  // Where the rule dialog was opened: it is shown only there, at the current
  // version of the rules' list, and gone once the person goes elsewhere.
  const here = JSON.stringify([kind, version])
  const [settingRuleAt, setSettingRuleAt] = useState<string>()

  const set = (name: string, value: string | undefined) => {
    const next = new URLSearchParams(params)
    if (value) next.set(name, value)
    else next.delete(name)
    setParams(next, { replace: true })
  }

  return (
    <div className="space-y-4">
      {settingRuleAt === here && version === undefined && objects.data && (
        <CorrectionDialog base={objects.data.Version} onClose={() => setSettingRuleAt(undefined)} />
      )}
      <div className="flex flex-wrap items-center gap-2">
        <Select value={kind} onValueChange={(k) => set("kind", k)}>
          <SelectTrigger className="w-40 font-medium">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {browsed.map((k) => (
              <SelectItem key={k} value={k}>
                {kindLabels[k]}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <ObjectFilter kind="domain" scope="domain" version={version} value={scope("domain")} disabled={!allowed.includes("domain")} onChange={(v) => set("domain", v)} />
        <ObjectFilter kind="index" scope="index" version={version} value={scope("index")} disabled={!allowed.includes("index")} onChange={(v) => set("index", v)} />
        <ObjectFilter kind="concept" scope="concept" version={version} value={scope("concept")} disabled={!allowed.includes("concept")} onChange={(v) => set("concept", v)} />
        <Input
          className="w-56"
          placeholder="按 ID 或内容搜索"
          defaultValue={params.get("q") ?? ""}
          onKeyDown={(event) => event.key === "Enter" && set("q", event.currentTarget.value.trim())}
          onBlur={(event) => set("q", event.currentTarget.value.trim())}
        />
        {kind === "rule" && (
          <Button
            size="sm"
            variant="secondary"
            className="ml-auto"
            disabled={version !== undefined || !person || !objects.data}
            title={version !== undefined ? "历史版本只读" : !person ? "先在右上角填上你的名字" : undefined}
            onClick={() => setSettingRuleAt(here)}
          >
            <Plus className="size-4" />
            设立规则
          </Button>
        )}
      </div>
      {scopes.isError ? (
        <LoadError error={scopes.error} />
      ) : objects.isPending ? (
        <Loading />
      ) : objects.isError ? (
        <LoadError error={objects.error} />
      ) : objects.data.Items.length === 0 ? (
        <Empty>这个范围里没有{kindLabels[kind]}。</Empty>
      ) : (
        <div className={cn("rounded-lg border bg-background", objects.isPlaceholderData && "opacity-60")}>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead className="w-48">ID</TableHead>
                <TableHead>内容</TableHead>
                <TableHead className="w-32">语义域</TableHead>
                <TableHead className="w-24">状态</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {objects.data.Items.map((it) => (
                <TableRow key={it.ID}>
                  <TableCell className="max-w-48 truncate">
                    <ObjectLink kind={it.Kind} id={it.ID} version={version} />
                  </TableCell>
                  <TableCell className="whitespace-normal">{it.Label}</TableCell>
                  <TableCell className="font-mono text-xs text-muted-foreground">{it.Domain}</TableCell>
                  <TableCell>
                    <StateBadge state={it.State} />
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
          <p className="border-t px-4 py-2 text-xs text-muted-foreground">
            共 {objects.data.Items.length} 个，读自版本 v{objects.data.Version}
          </p>
        </div>
      )}
    </div>
  )
}
