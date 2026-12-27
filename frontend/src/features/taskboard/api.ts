import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"

import { ApiError, request } from "@/api/client"

import { type Board, changing, type Submission, submitQuery } from "./board"

const boardKey = ["taskboard"]

// While a task is still to change, the board is read again every few seconds.
export const useBoard = () =>
  useQuery({
    queryKey: boardKey,
    queryFn: () => request<Board>("GET", "/taskboard/submissions"),
    refetchInterval: (query) => (query.state.data && changing(query.state.data) ? 3000 : false),
  })

/** Submits a zip, a Harbor task or a dataset, as by, under name if given. */
async function submit(zip: File, by: string, name: string): Promise<Submission> {
  const response = await fetch(`/api/taskboard/submissions?${submitQuery(by, name)}`, {
    method: "POST",
    headers: { "Content-Type": "application/zip" },
    body: zip,
  })
  const payload = await response.json().catch(() => null)
  if (!response.ok) {
    throw new ApiError(response.status, payload?.error ?? `${response.status} ${response.statusText}`)
  }
  return payload as Submission
}

export function useSubmit() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: ({ zip, by, name }: { zip: File; by: string; name: string }) => submit(zip, by, name),
    onSuccess: () => client.invalidateQueries({ queryKey: boardKey }),
  })
}
