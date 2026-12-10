import type { ReactNode } from "react"

import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"

/** A labelled form control with an optional hint or error below it. */
export function Field({
  label,
  htmlFor,
  hint,
  error,
  children,
}: {
  label: ReactNode
  htmlFor?: string
  hint?: ReactNode
  error?: ReactNode
  children: ReactNode
}) {
  return (
    <div className="space-y-1.5">
      <Label htmlFor={htmlFor}>{label}</Label>
      {children}
      {error ? (
        <p className="text-xs text-destructive">{error}</p>
      ) : (
        hint && <p className="text-xs text-muted-foreground">{hint}</p>
      )}
    </div>
  )
}

/** A non-negative whole number input; empty reads as 0. */
export function CountInput({
  id,
  value,
  onChange,
}: {
  id?: string
  value: number | undefined
  onChange: (value: number) => void
}) {
  return (
    <Input
      id={id}
      type="number"
      min={0}
      step={1}
      value={value ?? 0}
      onChange={(e) => onChange(Math.max(0, Math.floor(Number(e.target.value) || 0)))}
    />
  )
}
