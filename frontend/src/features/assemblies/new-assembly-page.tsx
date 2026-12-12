import { ArrowLeft, ArrowRight, Check, Plus, Trash2 } from "lucide-react"
import { useState } from "react"
import { Link, useNavigate } from "react-router"
import { toast } from "sonner"

import { useCreateAssembly } from "@/api/queries"
import type { CollaborationType, Spec } from "@/api/types"
import { Field } from "@/components/field"
import { PageHeader } from "@/components/page-header"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { collaborationTypes } from "@/features/assemblies/collaboration"
import { CollaborationEditor } from "@/features/assemblies/collaboration-editor"
import { addHarness, newSpec, removeHarness, renameHarness, renameProblem } from "@/features/assemblies/spec"
import { TypePicker } from "@/features/assemblies/type-picker"
import { cn } from "@/lib/utils"

const steps = ["基本信息", "协作类型", "实例和结构"]

/**
 * Creates an assembly in three steps: its name and workspace, how its agents
 * collaborate, then its instances and the structure the type is built from.
 * The instances are configured afterwards, on the assembly's page.
 */
export function NewAssemblyPage() {
  const [step, setStep] = useState(0)
  const [name, setName] = useState("")
  const [workspace, setWorkspace] = useState("")
  const [spec, setSpec] = useState<Spec>()
  const create = useCreateAssembly()
  const navigate = useNavigate()

  const chooseType = (type: CollaborationType) => {
    if (spec?.collaboration.type !== type) setSpec(newSpec("", type, collaborationTypes[type].starter))
  }
  const finish = () => {
    if (!spec) return
    create.mutate(
      { name: name.trim(), spec: { ...spec, workspace: workspace.trim() } },
      {
        onSuccess: (created) => navigate(`/assemblies/${created.id}`),
        onError: (error) => toast.error("新建失败", { description: error.message }),
      },
    )
  }
  const canGoOn = step === 0 ? name.trim() !== "" : step === 1 ? spec !== undefined : true

  return (
    <>
      <Button asChild variant="link" className="mb-2 px-0 text-muted-foreground">
        <Link to="/assemblies">
          <ArrowLeft />
          组装列表
        </Link>
      </Button>
      <PageHeader title="新建组装" description="先定好名字和协作方式，再配置每个实例。" />
      <ol className="mb-4 flex flex-wrap items-center gap-2 text-sm">
        {steps.map((label, i) => (
          <li key={label} className="flex items-center gap-2">
            {i > 0 && <span className="h-px w-6 bg-border" />}
            <span
              className={cn(
                "flex size-6 items-center justify-center rounded-full border text-xs",
                i < step && "border-primary bg-primary text-primary-foreground",
                i === step && "border-primary text-primary",
              )}
            >
              {i < step ? <Check className="size-3.5" /> : i + 1}
            </span>
            <span className={cn(i !== step && "text-muted-foreground")}>{label}</span>
          </li>
        ))}
      </ol>

      {step === 0 && (
        <Card>
          <CardHeader>
            <CardTitle>基本信息</CardTitle>
          </CardHeader>
          <CardContent className="grid gap-4 sm:grid-cols-2">
            <Field label="名称" htmlFor="new-name">
              <Input id="new-name" value={name} onChange={(e) => setName(e.target.value)} autoFocus />
            </Field>
            <Field label="Workspace" htmlFor="new-workspace" hint="agent 干活的目录，填绝对路径；也可以之后再填。">
              <Input
                id="new-workspace"
                className="font-mono"
                placeholder="D:/projects/my-repo"
                value={workspace}
                onChange={(e) => setWorkspace(e.target.value)}
              />
            </Field>
          </CardContent>
        </Card>
      )}
      {step === 1 && (
        <Card>
          <CardHeader>
            <CardTitle>协作类型</CardTitle>
            <CardDescription>agent 之间怎么配合。每种类型有自己的结构规则，之后的配置都在这个规则里进行。</CardDescription>
          </CardHeader>
          <CardContent>
            <TypePicker value={spec?.collaboration.type ?? ""} onSelect={chooseType} />
          </CardContent>
        </Card>
      )}
      {step === 2 && spec && <InstancesStep spec={spec} onChange={setSpec} />}

      <div className="mt-4 flex justify-between">
        <Button type="button" variant="outline" disabled={step === 0} onClick={() => setStep(step - 1)}>
          <ArrowLeft />
          上一步
        </Button>
        {step < steps.length - 1 ? (
          <Button type="button" disabled={!canGoOn} onClick={() => setStep(step + 1)}>
            下一步
            <ArrowRight />
          </Button>
        ) : (
          <Button type="button" disabled={create.isPending} onClick={finish}>
            <Check />
            创建并配置实例
          </Button>
        )}
      </div>
    </>
  )
}

function InstancesStep({ spec, onChange }: { spec: Spec; onChange: (spec: Spec) => void }) {
  const names = Object.keys(spec.harnesses)
  const type = spec.collaboration.type
  const info = type === "" ? undefined : collaborationTypes[type]
  return (
    <Card>
      <CardHeader>
        <CardTitle>实例和结构{info && `：${info.label}`}</CardTitle>
        <CardDescription>给实例起名，按类型的规则定好结构。每个实例用什么 agent、模型和权限，创建后再配置。</CardDescription>
      </CardHeader>
      <CardContent className="space-y-5">
        {info && (
          <ul className="list-disc space-y-0.5 pl-5 text-sm text-muted-foreground">
            {info.rules.map((rule) => (
              <li key={rule}>{rule}</li>
            ))}
          </ul>
        )}
        <Field label="实例">
          <div className="space-y-2">
            {names.map((n) => (
              <NameRow
                key={n}
                name={n}
                problem={(to) => renameProblem(spec, n, to)}
                onRename={(to) => onChange(renameHarness(spec, n, to))}
                onRemove={names.length > 1 ? () => onChange(removeHarness(spec, n)) : undefined}
              />
            ))}
            {type !== "solo" && (
              <Button type="button" variant="outline" size="sm" onClick={() => onChange(addHarness(spec))}>
                <Plus />
                添加实例
              </Button>
            )}
          </div>
        </Field>
        <CollaborationEditor
          collaboration={spec.collaboration}
          names={names}
          onChange={(collaboration) => onChange({ ...spec, collaboration })}
        />
      </CardContent>
    </Card>
  )
}

/** An instance's name, renamed when the field loses focus or Enter is pressed. */
function NameRow({
  name,
  problem,
  onRename,
  onRemove,
}: {
  name: string
  problem: (to: string) => string | undefined
  onRename: (to: string) => void
  onRemove?: () => void
}) {
  const [draft, setDraft] = useState(name)
  const error = problem(draft.trim())
  const commit = () => {
    if (!error && draft.trim() !== name) onRename(draft.trim())
  }
  return (
    <div className="space-y-1">
      <div className="flex items-center gap-2">
        <Input
          className="font-mono"
          aria-label={`实例 ${name} 的名称`}
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          onBlur={commit}
          onKeyDown={(e) => {
            if (e.key === "Enter") {
              e.preventDefault()
              commit()
            }
          }}
        />
        {onRemove && (
          <Button type="button" variant="ghost" size="icon" aria-label={`删除实例 ${name}`} onClick={onRemove}>
            <Trash2 />
          </Button>
        )}
      </div>
      {error && <p className="text-xs text-destructive">{error}</p>}
    </div>
  )
}
