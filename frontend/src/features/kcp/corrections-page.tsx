import { useState } from "react"

import { Loading, LoadError } from "@/components/query-state"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardHeader } from "@/components/ui/card"
import { type CorrectionRecord, useKcpCorrections } from "@/features/kcp/api"
import { CorrectionDialog } from "@/features/kcp/correction-dialog"
import { correctionStatusLabels, correctionTypeLabels, kindLabels } from "@/features/kcp/labels"
import { ChangeView, Empty, ObjectLink } from "@/features/kcp/parts"
import { usePerson } from "@/features/kcp/person"
import { useVersion } from "@/features/kcp/version"

/**
 * The formal records of people's corrections, latest first, from Knowledge
 * Runtime's change log: who, of what, against which version and to which,
 * why, what it changed, and what came of it. A correction in effect can be
 * taken back by another.
 */
export function CorrectionsPage() {
  const corrections = useKcpCorrections()
  const [revoking, setRevoking] = useState<CorrectionRecord>()

  if (corrections.isPending) return <Loading />
  if (corrections.isError) return <LoadError error={corrections.error} />
  if (corrections.data.length === 0) return <Empty>还没有人工纠正。人在语义对象上发现问题时，从对象页的「纠正」开始。</Empty>
  return (
    <div className="space-y-3">
      {corrections.data.toReversed().map((c) => (
        <CorrectionCard key={c.ID} record={c} onRevoke={() => setRevoking(c)} />
      ))}
      {revoking && (
        <CorrectionDialog
          target={revoking.Target}
          base={revoking.Result}
          type={revoking.Type}
          revokes={revoking.ID}
          onClose={() => setRevoking(undefined)}
        />
      )}
    </div>
  )
}

function CorrectionCard({ record: c, onRevoke }: { record: CorrectionRecord; onRevoke: () => void }) {
  const person = usePerson()
  const historical = useVersion() !== undefined
  const bad = c.Status === "conflict" || c.Status === "refused" || c.Status === "failed"
  return (
    <Card>
      <CardHeader className="space-y-2 pb-3">
        <div className="flex flex-wrap items-center gap-2 text-sm">
          <Badge variant={bad ? "destructive" : c.Status === "effective" ? "default" : "secondary"}>
            {correctionStatusLabels[c.Status] ?? c.Status}
          </Badge>
          <Badge variant="outline">{correctionTypeLabels[c.Type] ?? (c.Type || "不按纠正契约")}</Badge>
          {c.Target.ID && (
            <span>
              {kindLabels[c.Target.Kind] ?? c.Target.Kind} <ObjectLink kind={c.Target.Kind} id={c.Target.ID} />
            </span>
          )}
          <span className="text-muted-foreground">{c.Actor.Name}</span>
          <span className="text-muted-foreground">
            基于 v{c.Base}
            {c.Status === "effective" || c.Status === "revoked" ? ` → v${c.Result}` : ""}
          </span>
          <span className="ml-auto font-mono text-xs text-muted-foreground">{c.ID}</span>
        </div>
        <p className="text-sm">{c.Reason}</p>
        {c.Revokes && <p className="text-xs text-muted-foreground">撤销了 {c.Revokes}</p>}
        {c.RevokedBy && <p className="text-xs text-muted-foreground">被 {c.RevokedBy} 撤销</p>}
        {c.Detail && <p className="text-xs text-destructive">{c.Detail}</p>}
      </CardHeader>
      <CardContent className="space-y-2">
        {(c.Changes ?? []).map((ch) => (
          <ChangeView key={ch.ID} change={ch} />
        ))}
        {c.Status === "effective" && c.Type && (
          <Button
            size="sm"
            variant="outline"
            disabled={!person || historical}
            title={historical ? "正在看历史版本，只读：回到当前版本再撤销" : !person ? "先在右上角填上你的名字" : undefined}
            onClick={onRevoke}
          >
            撤销这次纠正
          </Button>
        )}
      </CardContent>
    </Card>
  )
}
