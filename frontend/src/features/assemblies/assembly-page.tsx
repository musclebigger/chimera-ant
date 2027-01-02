import { ArrowLeft, Copy, Rocket, Save, Server, Trash2 } from "lucide-react"
import { useState } from "react"
import { Link, useBlocker, useNavigate, useParams } from "react-router"
import { toast } from "sonner"

import { ApiError } from "@/api/client"
import { useAssembly, useCreateAssembly, useDeleteAssembly, useKinds, useProblems, usePublish, useUpdateAssembly } from "@/api/queries"
import type { Assembly } from "@/api/types"
import { ConfirmButton } from "@/components/confirm-button"
import { PageHeader } from "@/components/page-header"
import { Loading, LoadError } from "@/components/query-state"
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { ProblemsCard } from "@/features/assemblies/problems-card"
import { spaceInstances } from "@/features/assemblies/space"
import { SpaceCard } from "@/features/assemblies/space-card"
import { normalizeSpec } from "@/features/assemblies/spec"
import { SpecForm } from "@/features/assemblies/spec-form"
import { StatusBadge } from "@/features/assemblies/status-badge"
import { TestRunPanel } from "@/features/runs/test-run-panel"
import { formatTime } from "@/lib/format"

export function AssemblyPage() {
  const { id = "" } = useParams()
  const assembly = useAssembly(id)
  return (
    <>
      <Button asChild variant="link" className="mb-2 px-0 text-muted-foreground">
        <Link to="/assemblies">
          <ArrowLeft />
          组装列表
        </Link>
      </Button>
      {assembly.isPending ? (
        <Loading />
      ) : assembly.isError ? (
        <LoadError error={assembly.error} />
      ) : (
        // Saving or publishing changes updated_at, so the editor restarts from what is stored.
        <AssemblyEditor key={assembly.data.updated_at} assembly={assembly.data} />
      )}
    </>
  )
}

function AssemblyEditor({ assembly }: { assembly: Assembly }) {
  const [saved] = useState(() => ({ name: assembly.name, spec: normalizeSpec(assembly.spec) }))
  const [draft, setDraft] = useState(saved)
  const dirty = JSON.stringify(draft) !== JSON.stringify(saved)
  const published = assembly.status === "published"
  const problems = useProblems(assembly.id)
  const kinds = useKinds()
  const provided = spaceInstances(draft.spec, kinds.data ?? {})
  const testable = provided.length === 0
  const ready = published || problems.data?.length === 0

  const update = useUpdateAssembly(assembly.id)
  const publish = usePublish(assembly.id)
  const remove = useDeleteAssembly()
  const create = useCreateAssembly()
  const navigate = useNavigate()

  const save = () =>
    update.mutate(
      { name: draft.name.trim(), spec: draft.spec },
      {
        onSuccess: () => toast.success("已保存"),
        onError: (error) => toast.error("保存失败", { description: error.message }),
      },
    )
  const publishNow = () =>
    publish.mutate(undefined, {
      onSuccess: () => toast.success("已发布"),
      onError: (error) =>
        toast.error("发布失败", {
          description: error instanceof ApiError && error.problems.length > 0 ? error.problems.join("\n") : error.message,
        }),
    })
  const deleteNow = () =>
    remove.mutate(assembly.id, {
      onSuccess: () => navigate("/assemblies"),
      onError: (error) => toast.error("删除失败", { description: error.message }),
    })
  const copyAsDraft = () =>
    create.mutate(
      { name: `${assembly.name} 副本`, spec: assembly.spec },
      {
        onSuccess: (copy) => navigate(`/assemblies/${copy.id}`),
        onError: (error) => toast.error("复制失败", { description: error.message }),
      },
    )

  const testBlocked = !testable
    ? `实例 ${provided.join("、")} 由运行空间提供，不调用模型：含有它们的组装只能在 Evaluation 里作为 Semantic Agents 空间运行，不能独立测试运行。`
    : !kinds.data
      ? kinds.isError
        ? "读取实例类型失败，不能确定这个组装能不能独立测试运行。"
        : "正在读取实例类型。"
      : dirty
        ? "有未保存的修改。测试运行使用已保存的配置，请先保存。"
        : !ready
          ? "组装还没有就绪，请先处理「配置」里检查出的问题。"
          : undefined

  return (
    <>
      <PageHeader
        title={
          <>
            {assembly.name}
            <StatusBadge status={assembly.status} />
          </>
        }
        description={
          published && assembly.published_at
            ? `发布于 ${formatTime(assembly.published_at)}，不能再修改。`
            : `草稿：修改后保存，通过就绪检查后可以${testable ? "测试运行和" : ""}发布。`
        }
        actions={
          published ? (
            <>
              <ConfirmButton
                variant="ghost"
                destructive
                title="删除这个已发布的组装？"
                description="它的测试运行会一起删除，不能恢复。有部署在运行它时不能删除，要先删除那些部署。"
                confirm="删除"
                onConfirm={deleteNow}
                disabled={remove.isPending}
              >
                <Trash2 />
                删除
              </ConfirmButton>
              <Button variant="outline" onClick={copyAsDraft} disabled={create.isPending}>
                <Copy />
                复制为新草稿
              </Button>
              <Button asChild>
                <Link to={`/deployments?assembly=${assembly.id}`}>
                  <Server />
                  部署
                </Link>
              </Button>
            </>
          ) : (
            <>
              <ConfirmButton
                variant="ghost"
                destructive
                title="删除这个草稿？"
                description="它的测试运行会一起删除，不能恢复。"
                confirm="删除"
                onConfirm={deleteNow}
                disabled={remove.isPending}
              >
                <Trash2 />
                删除
              </ConfirmButton>
              <Button variant="outline" onClick={save} disabled={!dirty || !draft.name.trim() || update.isPending}>
                <Save />
                保存
              </Button>
              <ConfirmButton
                title="发布这个组装？"
                description="发布后不能修改；它用到的 prompt 片段内容会一起定版，之后再改片段也不影响它。"
                confirm="发布"
                onConfirm={publishNow}
                disabled={dirty || !ready || publish.isPending}
              >
                <Rocket />
                发布
              </ConfirmButton>
            </>
          )
        }
      />

      <Tabs defaultValue="config">
        <TabsList>
          <TabsTrigger value="config">配置</TabsTrigger>
          <TabsTrigger value="test">测试运行</TabsTrigger>
        </TabsList>
        <TabsContent value="config" className="mt-4 space-y-4">
          {!published && <ProblemsCard id={assembly.id} dirty={dirty} testable={testable} />}
          {!testable && <SpaceCard spec={draft.spec} />}
          <fieldset disabled={published} className="min-w-0">
            <SpecForm
              name={draft.name}
              spec={draft.spec}
              onNameChange={(name) => setDraft({ ...draft, name })}
              onSpecChange={(spec) => setDraft({ ...draft, spec })}
            />
          </fieldset>
          {published && <FrozenPrompts fragments={assembly.fragments ?? {}} />}
        </TabsContent>
        <TabsContent value="test" className="mt-4">
          <TestRunPanel assembly={assembly} blocked={testBlocked} />
        </TabsContent>
      </Tabs>

      <LeaveGuard when={dirty} />
    </>
  )
}

/** The prompt fragments frozen with a published assembly. */
function FrozenPrompts({ fragments }: { fragments: Record<string, string> }) {
  const names = Object.keys(fragments).sort()
  return (
    <Card>
      <CardHeader>
        <CardTitle>定版的 prompt 片段</CardTitle>
        <CardDescription>发布时定下的内容。之后修改这些片段，不影响这个组装。</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        {names.length === 0 ? (
          <p className="text-sm text-muted-foreground">这个组装没有使用 prompt 片段。</p>
        ) : (
          names.map((name) => (
            <div key={name}>
              <div className="mb-1 font-mono text-sm font-medium">{name}</div>
              <pre className="rounded-md bg-muted p-3 text-sm whitespace-pre-wrap">{fragments[name]}</pre>
            </div>
          ))
        )}
      </CardContent>
    </Card>
  )
}

/** Asks before leaving the page with unsaved changes. */
function LeaveGuard({ when }: { when: boolean }) {
  const blocker = useBlocker(({ currentLocation, nextLocation }) => when && currentLocation.pathname !== nextLocation.pathname)
  return (
    <AlertDialog open={blocker.state === "blocked"}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>离开这个页面？</AlertDialogTitle>
          <AlertDialogDescription>有未保存的修改，离开后会丢失。</AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel onClick={() => blocker.reset?.()}>留在这里</AlertDialogCancel>
          <AlertDialogAction variant="destructive" onClick={() => blocker.proceed?.()}>
            放弃修改并离开
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}
