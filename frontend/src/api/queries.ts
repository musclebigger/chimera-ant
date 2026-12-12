import { type QueryClient, useMutation, useQuery, useQueryClient } from "@tanstack/react-query"

import { api } from "@/api/client"
import type { Spec } from "@/api/types"

const keys = {
  kinds: ["kinds"],
  credentials: ["credentials"],
  prompts: ["prompts"],
  prompt: (name: string) => ["prompts", name],
  assemblies: ["assemblies"],
  assembly: (id: string) => ["assemblies", id],
  problems: (id: string) => ["assemblies", id, "problems"],
  testRuns: (assembly: string) => ["test-runs", { assembly }],
  testRun: (id: string) => ["test-runs", id],
}

/** A draft's readiness depends on its spec and on the prompt fragments. */
const invalidateProblems = (client: QueryClient, id?: string) =>
  client.invalidateQueries(
    id ? { queryKey: keys.problems(id) } : { predicate: (query) => query.queryKey.at(-1) === "problems" },
  )

export const useKinds = () => useQuery({ queryKey: keys.kinds, queryFn: api.kinds })
export const useCredentials = () => useQuery({ queryKey: keys.credentials, queryFn: api.credentials })

export const usePrompts = () => useQuery({ queryKey: keys.prompts, queryFn: api.prompts })
export const usePrompt = (name: string | undefined) =>
  useQuery({ queryKey: keys.prompt(name ?? ""), queryFn: () => api.prompt(name!), enabled: !!name })

export const useAssemblies = () => useQuery({ queryKey: keys.assemblies, queryFn: api.assemblies })
export const useAssembly = (id: string) => useQuery({ queryKey: keys.assembly(id), queryFn: () => api.assembly(id) })
export const useProblems = (id: string) =>
  useQuery({ queryKey: keys.problems(id), queryFn: () => api.problems(id).then((r) => r.problems) })

// While a test run is going, its state is refreshed every second.
export const useTestRuns = (assembly: string) =>
  useQuery({
    queryKey: keys.testRuns(assembly),
    queryFn: () => api.testRuns(assembly),
    refetchInterval: (query) => (query.state.data?.some((run) => !run.ended_at) ? 1000 : false),
  })
export const useTestRun = (id: string) =>
  useQuery({
    queryKey: keys.testRun(id),
    queryFn: () => api.testRun(id),
    refetchInterval: (query) => (query.state.data?.ended_at ? false : 1000),
  })

export function useCreateAssembly() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: ({ name, spec }: { name: string; spec: Spec }) => api.createAssembly(name, spec),
    onSuccess: () => client.invalidateQueries({ queryKey: keys.assemblies }),
  })
}

export function useUpdateAssembly(id: string) {
  const client = useQueryClient()
  return useMutation({
    mutationFn: ({ name, spec }: { name: string; spec: Spec }) => api.updateAssembly(id, name, spec),
    onSuccess: (saved) => {
      client.setQueryData(keys.assembly(id), saved)
      return Promise.all([client.invalidateQueries({ queryKey: keys.assemblies }), invalidateProblems(client, id)])
    },
  })
}

export function useDeleteAssembly() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: api.deleteAssembly,
    onSuccess: () => client.invalidateQueries({ queryKey: keys.assemblies }),
  })
}

export function usePublish(id: string) {
  const client = useQueryClient()
  return useMutation({
    mutationFn: () => api.publish(id),
    onSuccess: (published) => {
      client.setQueryData(keys.assembly(id), published)
      return client.invalidateQueries({ queryKey: keys.assemblies })
    },
  })
}

interface TestRunRequest {
  workspace: string
  harness: string
  input: string
  timeoutSeconds: number
}

export function useStartTestRun(assembly: string) {
  const client = useQueryClient()
  return useMutation({
    mutationFn: ({ workspace, harness, input, timeoutSeconds }: TestRunRequest) =>
      api.startTestRun(assembly, workspace, harness, input, timeoutSeconds),
    onSuccess: () => client.invalidateQueries({ queryKey: keys.testRuns(assembly) }),
  })
}

export function useCancelTestRun() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: api.cancelTestRun,
    onSuccess: (_, id) => client.invalidateQueries({ queryKey: keys.testRun(id) }),
  })
}

export function useDeleteTestRun(assembly: string) {
  const client = useQueryClient()
  return useMutation({
    mutationFn: api.deleteTestRun,
    onSuccess: (_, id) => {
      client.removeQueries({ queryKey: keys.testRun(id) })
      return client.invalidateQueries({ queryKey: keys.testRuns(assembly) })
    },
  })
}

export function usePutPrompt() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: ({ name, text }: { name: string; text: string }) => api.putPrompt(name, text),
    onSuccess: (fragment) => {
      client.setQueryData(keys.prompt(fragment.name), fragment)
      return Promise.all([client.invalidateQueries({ queryKey: keys.prompts }), invalidateProblems(client)])
    },
  })
}

export function useDeletePrompt() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: api.deletePrompt,
    onSuccess: (_, name) => {
      client.removeQueries({ queryKey: keys.prompt(name) })
      return Promise.all([client.invalidateQueries({ queryKey: keys.prompts }), invalidateProblems(client)])
    },
  })
}
