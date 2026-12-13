import { type QueryClient, useMutation, useQuery, useQueryClient } from "@tanstack/react-query"

import { api } from "@/api/client"
import type { DeploymentTree, Spec } from "@/api/types"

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
  deployments: ["deployments"],
  deployment: (id: string) => ["deployments", id],
  tasks: (deployment: string) => ["deployments", deployment, "tasks"],
  task: (deployment: string, id: string) => ["deployments", deployment, "tasks", id],
  files: (deployment: string, tree: DeploymentTree) => ["deployments", deployment, "files", tree],
  file: (deployment: string, tree: DeploymentTree, name: string) => ["deployments", deployment, "files", tree, name],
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

// An assembly goes with its test runs.
export function useDeleteAssembly() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: api.deleteAssembly,
    onSuccess: (_, id) => {
      client.removeQueries({ queryKey: keys.testRuns(id) })
      return client.invalidateQueries({ queryKey: keys.assemblies })
    },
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

export const useDeployments = () => useQuery({ queryKey: keys.deployments, queryFn: api.deployments })
export const useDeployment = (id: string) =>
  useQuery({ queryKey: keys.deployment(id), queryFn: () => api.deployment(id) })

// While a task is queued or running, the tasks are refreshed every second.
export const useTasks = (deployment: string) =>
  useQuery({
    queryKey: keys.tasks(deployment),
    queryFn: () => api.tasks(deployment),
    refetchInterval: (query) => (query.state.data?.some((t) => !t.ended_at) ? 1000 : false),
  })
export const useTask = (deployment: string, id: string) =>
  useQuery({
    queryKey: keys.task(deployment, id),
    queryFn: () => api.task(deployment, id),
    refetchInterval: (query) => (query.state.data?.ended_at ? false : 1000),
  })

export const useFiles = (deployment: string, tree: DeploymentTree) =>
  useQuery({ queryKey: keys.files(deployment, tree), queryFn: () => api.files(deployment, tree) })
export const useFile = (deployment: string, tree: DeploymentTree, name: string | undefined) =>
  useQuery({
    queryKey: keys.file(deployment, tree, name ?? ""),
    queryFn: () => api.file(deployment, tree, name!),
    enabled: !!name,
  })

export function useCreateDeployment() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: ({ name, assembly, workspace }: { name: string; assembly: string; workspace: string }) =>
      api.createDeployment(name, assembly, workspace),
    onSuccess: () => client.invalidateQueries({ queryKey: keys.deployments }),
  })
}

export function useDeleteDeployment() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: api.deleteDeployment,
    onSuccess: (_, id) => {
      client.removeQueries({ queryKey: keys.deployment(id) })
      return client.invalidateQueries({ queryKey: keys.deployments, exact: true })
    },
  })
}

export function useSubmitTask(deployment: string) {
  const client = useQueryClient()
  return useMutation({
    mutationFn: ({ harness, input, timeoutSeconds }: { harness: string; input: string; timeoutSeconds: number }) =>
      api.submitTask(deployment, harness, input, timeoutSeconds),
    onSuccess: () => client.invalidateQueries({ queryKey: keys.tasks(deployment) }),
  })
}

export function useCancelTask(deployment: string) {
  const client = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => api.cancelTask(deployment, id),
    onSuccess: (_, id) =>
      Promise.all([
        client.invalidateQueries({ queryKey: keys.task(deployment, id) }),
        client.invalidateQueries({ queryKey: keys.tasks(deployment), exact: true }),
      ]),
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
