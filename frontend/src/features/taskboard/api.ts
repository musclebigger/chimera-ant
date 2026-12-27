import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"

import { request } from "@/api/client"

import { type Board, refreshEvery, type Submission, submitQuery } from "./board"

const boardKey = ["taskboard"]

export const useBoard = () =>
  useQuery({
    queryKey: boardKey,
    queryFn: () => request<Board>("GET", "/taskboard/submissions"),
    // Read again even while it cannot be: a board down comes back.
    refetchInterval: (query) => (query.state.data ? refreshEvery(query.state.data) : 30000),
  })

/**
 * Submits a zip, a Harbor task or a dataset, as by, under name if given. An
 * answer of success that is not a submission fails: the board may have
 * registered it all the same.
 */
async function submit(zip: File, by: string, name: string): Promise<Submission> {
  const sub = await request<Submission | null>("POST", `/taskboard/submissions?${submitQuery(by, name)}`, zip, "application/zip")
  if (typeof sub?.id !== "string" || !Array.isArray(sub.tasks)) {
    throw new Error("the board answered with what is not a submission")
  }
  return sub
}

export function useSubmit() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: ({ zip, by, name }: { zip: File; by: string; name: string }) => submit(zip, by, name),
    // Whatever came of it, the board is read again, and again as it is
    // refreshed: a submission whose answer was lost shows there once it is
    // registered, which may be after this read.
    onSettled: () => client.invalidateQueries({ queryKey: boardKey }),
  })
}
