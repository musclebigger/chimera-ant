import { useQuery } from "@tanstack/react-query"
import { Hourglass } from "lucide-react"
import type { ReactNode } from "react"
import { Link, Outlet, useParams } from "react-router"

import { PageHeader } from "@/components/page-header"
import { Loading, LoadError } from "@/components/query-state"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { evaluationPage } from "@/features/evaluations/api"
import { kcpReads, type Layer, useKcpOverview } from "@/features/kcp/api"
import { HistoryBanner, VersionPicker } from "@/features/kcp/kcp-layout"
import { answerRead, nothingYet } from "@/features/kcp/layer"
import { evaluationSource, KcpSourceContext, useSource } from "@/features/kcp/source"
import { atVersion, useVersion } from "@/features/kcp/version"
import { stateOf } from "@/features/taskboard/board"
import { useWorkspace } from "@/lib/workspace"

/**
 * Knowledge Control Plane over the semantic layer of an Evaluation's
 * submission, only looked at. Another Evaluation is another page: nothing of
 * one, chosen or read, is carried over to the next.
 */
export function EvaluationKcpPage() {
  const { id } = useParams() as { id: string }
  return (
    <KcpSourceContext key={id} value={evaluationSource(id)}>
      <EvaluationKcp />
    </KcpSourceContext>
  )
}

/** The panel once there is a layer to look at; before, why there is none. No other layer stands in for it. */
function EvaluationKcp() {
  const { data: layer, error } = useQuery(kcpReads.layer(useSource()))
  if (layer?.layer === "ready") return <Panel layer={layer} error={error} />
  return (
    <>
      <PageHeader title="语义产出" actions={!layer && <WaysBack />} />
      {layer ? (
        <>
          <Whose layer={layer} error={error} />
          <NoLayer layer={layer} />
        </>
      ) : error ? (
        <LoadError error={error} />
      ) : (
        <Loading />
      )}
    </>
  )
}

/** Why there is no layer to look at. */
function NoLayer({ layer }: { layer: Layer }) {
  const nothing = nothingYet(layer)
  if (!nothing) return <LoadError error={new Error(`这份提交的知识库读不出来：${layer.problem}`)} />
  return (
    <div className="flex flex-col items-center gap-2 rounded-lg border border-dashed px-4 py-16 text-center">
      <Hourglass className="size-6 text-muted-foreground" />
      <p className="font-medium">{nothing.title}</p>
      <p className="text-sm text-muted-foreground">{nothing.detail}</p>
    </div>
  )
}

function Panel({ layer, error }: { layer: Layer; error: Error | null }) {
  const overview = useKcpOverview()
  const version = useVersion()
  const current = overview.data?.Version ?? layer.version
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <PageHeader
        compact={useWorkspace()}
        title={
          <>
            语义产出
            <Badge variant="secondary">提交当前版本 v{current}</Badge>
          </>
        }
        description="这份提交的语义层，只读：它的题共用一个知识库，当前版本里有同一提交其他题带来的变化，不等于本题的产出。"
        actions={<VersionPicker key={version ?? "current"} current={current} />}
      />
      <Whose layer={layer} error={error} />
      {version !== undefined && <HistoryBanner version={version} />}
      {/* Another version is another page: what was picked at one is not brought forward on the other. */}
      <Outlet key={version ?? "current"} />
    </div>
  )
}

/**
 * Whose layer is looked at, and the version the Evaluation's answer read, as
 * far as is known; with error, as last read, for it cannot be read now.
 */
function Whose({ layer: l, error }: { layer: Layer; error: Error | null }) {
  const { page } = useSource()
  const state = stateOf(l.state)
  return (
    <div className="mb-3 flex shrink-0 flex-wrap items-center gap-x-5 gap-y-1 rounded-lg border bg-background px-3 py-2 text-sm">
      <Said label="题目">
        {l.task} <Badge variant={state.variant}>{state.label}</Badge>
      </Said>
      <Said label="Evaluation">
        <span className="font-mono text-xs">{l.evaluation}</span>
      </Said>
      <Said label="提交">
        {l.submission_name} <span className="font-mono text-xs text-muted-foreground">{l.submission}</span>
      </Said>
      <Said label="本题回答所读版本">
        {l.answer_read ? (
          <Link to={atVersion(page, l.answer_read)} className="text-primary underline-offset-2 hover:underline">
            {answerRead(l)}
          </Link>
        ) : (
          answerRead(l)
        )}
      </Said>
      <div className="ml-auto flex items-center">
        <WaysBack />
      </div>
      {error && (
        <p role="alert" className="w-full break-words text-destructive">
          现在读不到这次 Evaluation 的语义层：{error.message}（保留最后一次读取）
        </p>
      )}
    </div>
  )
}

/** To where the Evaluation is watched, and to the board it is a task of. */
function WaysBack() {
  const { id } = useParams() as { id: string }
  return (
    <>
      <Button asChild size="sm" variant="ghost" className="h-7">
        <Link to={evaluationPage(id)}>查看过程</Link>
      </Button>
      <Button asChild size="sm" variant="ghost" className="h-7">
        <Link to="/taskboard">返回 Task Board</Link>
      </Button>
    </>
  )
}

function Said({ label, children }: { label: string; children: ReactNode }) {
  return (
    <span className="flex items-center gap-1.5">
      <span className="text-xs text-muted-foreground">{label}</span>
      {children}
    </span>
  )
}
