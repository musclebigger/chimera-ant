import { Repeat } from "lucide-react"
import { useState } from "react"

import type { CollaborationSpec, CollaborationType } from "@/api/types"
import { Button } from "@/components/ui/button"
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { CollaborationEditor } from "@/features/assemblies/collaboration-editor"
import { changeType, collaborationTypes } from "@/features/assemblies/collaboration"
import { TypePicker } from "@/features/assemblies/type-picker"

/** How the instances work together: the type, its rules and the structure, editable. */
export function CollaborationCard({
  collaboration: c,
  names,
  onChange,
}: {
  collaboration: CollaborationSpec
  names: string[]
  onChange: (c: CollaborationSpec) => void
}) {
  const [picking, setPicking] = useState(false)
  const info = c.type === "" ? undefined : collaborationTypes[c.type]

  return (
    <Card>
      <CardHeader>
        <CardTitle>协作方式{info && `：${info.label}`}</CardTitle>
        <CardDescription>{info ? info.summary : "还没有选择协作方式：先定 agent 之间怎么配合，再配置各个实例。"}</CardDescription>
        {info && (
          <CardAction>
            <Button type="button" variant="outline" size="sm" onClick={() => setPicking(true)}>
              <Repeat />
              更换类型
            </Button>
          </CardAction>
        )}
      </CardHeader>
      <CardContent className="space-y-5">
        {info ? (
          <>
            <ul className="list-disc space-y-0.5 pl-5 text-sm text-muted-foreground">
              {info.rules.map((rule) => (
                <li key={rule}>{rule}</li>
              ))}
            </ul>
            <CollaborationEditor collaboration={c} names={names} onChange={onChange} />
          </>
        ) : (
          <TypePicker value="" onSelect={(type) => onChange(changeType(c, type, names))} />
        )}
      </CardContent>
      <ChangeTypeDialog
        open={picking}
        current={c.type}
        onOpenChange={setPicking}
        onConfirm={(type) => {
          onChange(changeType(c, type, names))
          setPicking(false)
        }}
      />
    </Card>
  )
}

function ChangeTypeDialog({
  open,
  current,
  onOpenChange,
  onConfirm,
}: {
  open: boolean
  current: CollaborationType | ""
  onOpenChange: (open: boolean) => void
  onConfirm: (type: CollaborationType) => void
}) {
  const [chosen, setChosen] = useState<CollaborationType | "">(current)
  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (next) setChosen(current)
        onOpenChange(next)
      }}
    >
      <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-3xl">
        <DialogHeader>
          <DialogTitle>更换协作类型</DialogTitle>
          <DialogDescription>实例和入口保留，上级、交接关系、话题这些结构按新类型重新生成。</DialogDescription>
        </DialogHeader>
        <TypePicker value={chosen} onSelect={setChosen} />
        <DialogFooter>
          <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
            取消
          </Button>
          <Button type="button" disabled={chosen === "" || chosen === current} onClick={() => chosen && onConfirm(chosen)}>
            更换
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
