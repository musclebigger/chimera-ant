import type { Assembly, Fragment, Kind, Spec, TestRun } from "@/api/types"

/** An error answered by the API. */
export class ApiError extends Error {
  readonly status: number
  /** For 422: everything that keeps an assembly from being ready. */
  readonly problems: string[]

  constructor(status: number, message: string, problems: string[] = []) {
    super(message)
    this.name = "ApiError"
    this.status = status
    this.problems = problems
  }
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const response = await fetch(`/api${path}`, {
    method,
    headers: body === undefined ? undefined : { "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  if (response.status === 204) {
    return undefined as T
  }
  const payload = await response.json().catch(() => null)
  if (!response.ok) {
    const message = payload?.error ?? `${response.status} ${response.statusText}`
    throw new ApiError(response.status, message, payload?.problems ?? [])
  }
  return payload as T
}

const path = (name: string) => name.split("/").map(encodeURIComponent).join("/")

export const api = {
  kinds: () => request<Record<string, Kind>>("GET", "/kinds"),
  credentials: () => request<string[]>("GET", "/credentials"),

  prompts: () => request<string[]>("GET", "/prompts"),
  prompt: (name: string) => request<Fragment>("GET", `/prompts/${path(name)}`),
  putPrompt: (name: string, text: string) => request<Fragment>("PUT", `/prompts/${path(name)}`, { text }),
  deletePrompt: (name: string) => request<void>("DELETE", `/prompts/${path(name)}`),

  assemblies: () => request<Assembly[]>("GET", "/assemblies"),
  assembly: (id: string) => request<Assembly>("GET", `/assemblies/${id}`),
  createAssembly: (name: string, spec: Spec) => request<Assembly>("POST", "/assemblies", { name, spec }),
  updateAssembly: (id: string, name: string, spec: Spec) =>
    request<Assembly>("PUT", `/assemblies/${id}`, { name, spec }),
  deleteAssembly: (id: string) => request<void>("DELETE", `/assemblies/${id}`),
  problems: (id: string) => request<{ problems: string[] }>("GET", `/assemblies/${id}/problems`),
  publish: (id: string) => request<Assembly>("POST", `/assemblies/${id}/publish`),

  testRuns: (assembly: string) => request<TestRun[]>("GET", `/test-runs?assembly=${assembly}`),
  testRun: (id: string) => request<TestRun>("GET", `/test-runs/${id}`),
  startTestRun: (assembly: string, workspace: string, harness: string, input: string, timeoutSeconds: number) =>
    request<TestRun>("POST", `/assemblies/${assembly}/test-runs`, {
      workspace,
      harness,
      input,
      timeout_seconds: timeoutSeconds,
    }),
  cancelTestRun: (id: string) => request<void>("POST", `/test-runs/${id}/cancel`),
  deleteTestRun: (id: string) => request<void>("DELETE", `/test-runs/${id}`),

  /** The URL of a test run's server-sent event stream. */
  testRunEventsURL: (id: string) => `/api/test-runs/${id}/events`,
}
