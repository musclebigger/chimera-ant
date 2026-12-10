import { useState, type FormEvent } from "react"
import { toast } from "sonner"

import { api, ApiError } from "@/api/client"
import { useDeletePrompt, usePrompt, usePrompts, usePutPrompt } from "@/api/queries"
import { ConfirmButton } from "@/components/confirm-button"
import { Field } from "@/components/field"
import { PageHeader } from "@/components/page-header"
import { LoadError, Loading } from "@/components/query-state"
import { Button } from "@/components/ui/button"
import { Card, CardContent } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { Textarea } from "@/components/ui/textarea"

export function PromptsPage() {
  const prompts = usePrompts()
  const [selected, setSelected] = useState<string>()
  const [creating, setCreating] = useState(false)
  const prompt = usePrompt(selected)

  return (
    <>
      <PageHeader
        title="Prompt 片段"
        description="管理可在组装中复用的 Markdown 片段。"
        actions={
          <Button aria-pressed={creating} onClick={() => { setSelected(undefined); setCreating(true) }}>
            新建片段
          </Button>
        }
      />
      {prompts.isPending ? <Loading /> : prompts.isError ? <LoadError error={prompts.error} /> : (
        <div className="grid items-start gap-4 md:grid-cols-[minmax(0,1fr)_minmax(0,2fr)]">
          <Card>
            <CardContent className="grid gap-1">
              {prompts.data.length === 0 && <p className="text-sm text-muted-foreground">还没有片段。</p>}
              {prompts.data.map((name) => (
                <Button
                  key={name}
                  variant={selected === name ? "secondary" : "ghost"}
                  aria-pressed={selected === name}
                  className="h-auto min-w-0 justify-start whitespace-normal text-left [overflow-wrap:anywhere]"
                  onClick={() => { setCreating(false); setSelected(name) }}
                >
                  {name}
                </Button>
              ))}
            </CardContent>
          </Card>
          {creating ? (
            <PromptEditor key="new" onSaved={(name) => { setCreating(false); setSelected(name) }} />
          ) : selected ? (
            prompt.isPending ? <Loading /> : prompt.isError ? <LoadError error={prompt.error} /> : (
              <PromptEditor
                key={`edit:${selected}`}
                existingName={selected}
                savedText={prompt.data.text}
                onDeleted={() => setSelected((current) => current === selected ? undefined : current)}
              />
            )
          ) : (
            <p className="text-sm text-muted-foreground">选择一个片段查看内容，或新建片段。</p>
          )}
        </div>
      )}
    </>
  )
}

function PromptEditor({
  existingName,
  savedText = "",
  onSaved,
  onDeleted,
}: {
  existingName?: string
  savedText?: string
  onSaved?: (name: string) => void
  onDeleted?: () => void
}) {
  const [name, setName] = useState(existingName ?? "")
  const [draft, setDraft] = useState<string>()
  const [checkingName, setCheckingName] = useState(false)
  const [error, setError] = useState<string>()
  const save = usePutPrompt()
  const remove = useDeletePrompt()
  const content = draft ?? savedText
  const busy = checkingName || save.isPending || remove.isPending

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (busy || !name.trim() || !content.trim()) return
    const target = existingName ?? name.trim()
    setError(undefined)
    setCheckingName(true)
    try {
      if (!existingName) {
        if (
          target.includes("\\") ||
          target.endsWith(".md") ||
          target.split("/").some((part) => !part || part === "." || part === "..")
        ) {
          throw new Error("请输入有效的片段名称，例如 roles/reviewer。")
        }
        const exists = await api.prompt(target).then(
          () => true,
          (error: unknown) => {
            if (error instanceof ApiError && error.status === 404) return false
            throw error
          },
        )
        if (exists) throw new Error("同名片段已存在，请换一个名称，或从列表打开它。")
      }
      const saved = await save.mutateAsync({ name: target, text: content })
      setDraft(undefined)
      onSaved?.(saved.name)
      toast.success("片段已保存")
    } catch (error) {
      setError(error instanceof Error ? error.message : "保存失败")
    } finally {
      setCheckingName(false)
    }
  }

  return (
    <Card>
      <CardContent>
        <form className="space-y-4" onSubmit={submit}>
          <Field label="片段名称" htmlFor="prompt-name" hint={existingName ? undefined : "可用 / 分组，例如 roles/reviewer。"}>
            <Input id="prompt-name" value={name} onChange={(event) => setName(event.target.value)} readOnly={!!existingName} disabled={busy} required />
          </Field>
          <Field label="Markdown 内容" htmlFor="prompt-text">
            <Textarea
              id="prompt-text"
              className="min-h-64 font-mono"
              value={content}
              onChange={(event) => setDraft(event.target.value)}
              disabled={busy}
              required
            />
          </Field>
          {error && <p role="alert" className="break-words text-sm text-destructive">{error}</p>}
          <div className="flex flex-wrap items-center gap-2">
            <Button type="submit" disabled={busy || !name.trim() || !content.trim() || (!!existingName && content === savedText)}>
              {save.isPending || checkingName ? "保存中…" : "保存片段"}
            </Button>
            {existingName && (
              <ConfirmButton
                type="button"
                variant="outline"
                disabled={busy}
                title="删除片段？"
                description={`删除「${existingName}」后，引用它的草稿需要更新。`}
                confirm="删除片段"
                destructive
                onConfirm={() => {
                  setError(undefined)
                  remove.mutate(existingName, {
                    onSuccess: () => { onDeleted?.(); toast.success("片段已删除") },
                    onError: (error) => setError(error.message),
                  })
                }}
              >
                {remove.isPending ? "删除中…" : "删除"}
              </ConfirmButton>
            )}
          </div>
        </form>
      </CardContent>
    </Card>
  )
}
