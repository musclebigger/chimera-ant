/** A tool an agent called, as reported by a "tool" event. */
export interface ToolCall {
  id: string
  name: string
  /** The call's arguments as the agent gave them. */
  input?: unknown
}

/** What a tool call returned, as reported by a "tool.result" event. */
export interface ToolResult {
  id: string
  name: string
  output: string
  error?: boolean
  /** How many bytes of the output were left out. */
  truncated?: number
}

/** The kinds of event that report tool calls and their results. */
export const toolEventKind = "tool"
export const toolResultEventKind = "tool.result"

function parse<T>(data: string | undefined): T | undefined {
  if (!data) return undefined
  try {
    return JSON.parse(data) as T
  } catch {
    return undefined
  }
}

export const parseToolCall = (data: string | undefined) => parse<ToolCall>(data)
export const parseToolResult = (data: string | undefined) => parse<ToolResult>(data)

/**
 * What a tool call does, in a line: the command it runs or the path it
 * touches when its input has one, its input as JSON otherwise.
 */
export function toolSummary(call: ToolCall): string {
  const input = call.input
  if (input && typeof input === "object" && !Array.isArray(input)) {
    const fields = input as Record<string, unknown>
    for (const key of ["command", "path", "file_path"]) {
      if (typeof fields[key] === "string") return fields[key]
    }
  }
  return input === undefined ? "" : JSON.stringify(input)
}
