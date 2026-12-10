import { diffLines } from "diff"

export type Line = { kind: "added" | "removed" | "same"; text: string }
/** A row of a diff: a line, or a run of unchanged lines folded away. */
export type Row = Line | { kind: "folded"; count: number }

/**
 * Lines of a diff from before to after (either may be absent), with unchanged
 * runs longer than twice `context` folded down to `context` lines on each side.
 */
export function diffRows(before: string | undefined, after: string | undefined, context = 3): Row[] {
  const lines: Line[] = []
  for (const part of diffLines(before ?? "", after ?? "")) {
    const kind = part.added ? "added" : part.removed ? "removed" : "same"
    for (const text of splitLines(part.value)) lines.push({ kind, text })
  }

  const rows: Row[] = []
  for (let i = 0; i < lines.length; ) {
    if (lines[i].kind !== "same") {
      rows.push(lines[i++])
      continue
    }
    let end = i
    while (end < lines.length && lines[end].kind === "same") end++
    const keepBefore = i === 0 ? 0 : context // nothing to show context for at the start
    const keepAfter = end === lines.length ? 0 : context // or at the end
    if (end - i > keepBefore + keepAfter) {
      rows.push(...lines.slice(i, i + keepBefore))
      rows.push({ kind: "folded", count: end - i - keepBefore - keepAfter })
      rows.push(...lines.slice(end - keepAfter, end))
    } else {
      rows.push(...lines.slice(i, end))
    }
    i = end
  }
  return rows
}

/** Splits text into lines, without the empty line after a final newline. */
function splitLines(text: string): string[] {
  const lines = text.split("\n")
  if (lines.at(-1) === "") lines.pop()
  return lines
}
