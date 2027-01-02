import { Upload } from "lucide-react"
import { type SubmitEvent, useEffect, useRef, useState } from "react"
import { toast } from "sonner"
import { Link } from "react-router"

import { ApiError } from "@/api/client"
import { Field } from "@/components/field"
import { PageHeader } from "@/components/page-header"
import { Loading, LoadError } from "@/components/query-state"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { evaluationPage } from "@/features/evaluations/api"
import { formatTime } from "@/lib/format"

import { useBoard, useSubmit } from "./api"
import { failureOf, maxUpload, type Submission, stateOf, type Task } from "./board"

/**
 * The Task Board: people submit Harbor tasks and datasets, zipped, and see
 * every task's state and score. How an Evaluation goes is not shown here: it
 * is the human-monitoring domain's.
 */
export function TaskBoardPage() {
  const board = useBoard()

  return (
    <>
      <PageHeader
        title="Task Board"
        description="交外部测试任务（一个 Harbor 任务或一个 dataset，压成 zip），看每道题的状态和分数。同一个 dataset 的题按顺序做，后一题继承前一题的记忆；带 verifier 的题由 verifier 判分。"
      />
      <div className="grid items-start gap-4 lg:grid-cols-[minmax(0,1fr)_22rem]">
        <div className="min-w-0 space-y-4">
          {board.isPending ? (
            <Loading />
          ) : board.isError ? (
            <LoadError error={board.error} />
          ) : (
            <>
              {!board.data.evaluation && (
                <div className="rounded-lg border border-dashed bg-background px-4 py-3 text-sm text-muted-foreground">
                  看板现在不转交任务，交来的题一直是「已登记」：服务没有带着 Evaluation 启动，或者转交已经停止（原因在服务日志里）。
                </div>
              )}
              {board.data.submissions.length === 0 ? (
                <div className="rounded-lg border border-dashed bg-background py-16 text-center text-sm text-muted-foreground">
                  还没有交过任务，在右边上传。
                </div>
              ) : (
                board.data.submissions.toReversed().map((s) => <SubmissionCard key={s.id} submission={s} />)
              )}
            </>
          )}
        </div>
        <SubmitCard />
      </div>
    </>
  )
}

function SubmissionCard({ submission }: { submission: Submission }) {
  return (
    <Card>
      <CardHeader>
        <CardTitle className="break-all">{submission.name}</CardTitle>
        <CardDescription>
          {submission.by} 交于 {formatTime(submission.at)}，共 {submission.tasks.length} 道题
        </CardDescription>
      </CardHeader>
      <CardContent className="overflow-x-auto">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>任务</TableHead>
              <TableHead>类型</TableHead>
              <TableHead>状态</TableHead>
              <TableHead className="text-right">分数</TableHead>
              <TableHead>回答 / 原因</TableHead>
              <TableHead>更新于</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {submission.tasks.map((t) => (
              <TaskRow key={t.dir} task={t} />
            ))}
          </TableBody>
        </Table>
      </CardContent>
    </Card>
  )
}

function TaskRow({ task }: { task: Task }) {
  const state = stateOf(task.state)
  return (
    <TableRow>
      <TableCell className="font-medium">
        <div className="break-all">{task.name}</div>
        {task.dir !== "." && <div className="font-mono text-xs text-muted-foreground">{task.dir}</div>}
      </TableCell>
      <TableCell className="text-muted-foreground">
        {task.task_type}
        {task.level && <span className="ml-1 text-xs">（{task.level}）</span>}
        {!task.scored && <div className="text-xs">盲测，无 verifier</div>}
      </TableCell>
      <TableCell>
        <Badge variant={state.variant}>{state.label}</Badge>
        {task.evaluation && <Link className="mt-1 block whitespace-nowrap text-xs underline underline-offset-2" to={evaluationPage(task.evaluation)}>查看过程</Link>}
      </TableCell>
      <TableCell className="text-right font-mono">{task.reward === undefined ? "—" : task.reward}</TableCell>
      <TableCell className="max-w-80">
        {task.reason ? (
          <span className="break-words text-destructive">{task.reason}</span>
        ) : (
          task.answer && <span className="break-words whitespace-pre-wrap">{task.answer}</span>
        )}
      </TableCell>
      <TableCell className="text-xs text-muted-foreground">{formatTime(task.updated)}</TableCell>
    </TableRow>
  )
}

function SubmitCard() {
  const [zip, setZip] = useState<File>()
  const [by, setBy] = useState("")
  const [name, setName] = useState("")
  // What came of the last submission that did not end in one, kept until the
  // form changes: the board's reasons for refusing it, one line for each
  // task that did not pass, or that whether it was registered is unknown.
  const [failure, setFailure] = useState<{ title: string; message: string }>()
  const file = useRef<HTMLInputElement>(null)
  const submit = useSubmit()
  const tooLarge = !!zip && zip.size > maxUpload

  // The form is held while a submission is checked, which takes the focus
  // from it: given back once the check ends, unless the person took it
  // elsewhere meanwhile.
  const checking = useRef(false)
  useEffect(() => {
    const lost = !document.activeElement || document.activeElement === document.body
    if (checking.current && !submit.isPending && lost) file.current?.focus()
    checking.current = submit.isPending
  }, [submit.isPending])

  const send = (event: SubmitEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (!zip || tooLarge) return
    setFailure(undefined)
    submit.mutate(
      { zip, by, name },
      {
        onSuccess: (sub) => {
          toast.success("已登记", { description: `${sub.name}，${sub.tasks.length} 道题` })
          setZip(undefined)
          setName("")
          if (file.current) file.current.value = ""
        },
        onError: (error) =>
          setFailure(
            failureOf(error instanceof ApiError ? error.status : undefined) === "refused"
              ? { title: "提交被拒", message: error.message }
              : {
                  title: "提交结果未知，请先刷新看板确认",
                  message: `没有拿到看板确定的答复（${error.message}）：这份提交可能已经登记了，也可能过一会儿才登记。看板会自己刷新，请稍等片刻再在看板上找一找它，确认没有这份提交再交，免得同一份任务做两次。`,
                },
          ),
      },
    )
  }
  const changed = <T,>(set: (value: T) => void) => (value: T) => {
    setFailure(undefined)
    set(value)
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>交任务</CardTitle>
        <CardDescription>
          看板先下载任务列出的数据、逐题校验，全部通过才登记；有一题不过就整份拒绝，并写明原因。
        </CardDescription>
      </CardHeader>
      <CardContent>
        <form onSubmit={send}>
          {/* Held while a submission is checked, which may take minutes: its answer is about the form as sent. */}
          <fieldset disabled={submit.isPending} className="space-y-4">
            <Field
              label="zip"
              htmlFor="taskboard-zip"
              hint="一个 Harbor 任务或一个 dataset，可以套在一个目录里；最多 256 MiB。"
              error={tooLarge && <span role="alert">超过 256 MiB，看板不收。</span>}
            >
              <Input
                id="taskboard-zip"
                ref={file}
                type="file"
                accept=".zip,application/zip"
                onChange={(e) => changed(setZip)(e.target.files?.[0])}
              />
            </Field>
            <Field label="提交人" htmlFor="taskboard-by">
              <Input id="taskboard-by" value={by} onChange={(e) => changed(setBy)(e.target.value)} />
            </Field>
            <Field label="名称" htmlFor="taskboard-name" hint="可选：不填就用任务或 dataset 自己的名字。">
              <Input id="taskboard-name" value={name} onChange={(e) => changed(setName)(e.target.value)} />
            </Field>
            {failure && (
              <div role="alert" className="rounded-md border border-destructive/40 bg-destructive/5 p-3 text-xs text-destructive">
                <div className="mb-1 font-medium">{failure.title}</div>
                <div className="break-words whitespace-pre-wrap">{failure.message}</div>
              </div>
            )}
            <Button type="submit" className="w-full" disabled={!zip || tooLarge || !by.trim() || submit.isPending}>
              <Upload />
              {submit.isPending ? "校验中…" : "提交"}
            </Button>
          </fieldset>
        </form>
      </CardContent>
    </Card>
  )
}
