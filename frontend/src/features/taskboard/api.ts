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

/** Submits a zip, a Harbor task or a dataset, as by, under name if given. */
const submit = (zip: File, by: string, name: string) =>
  request<Submission>("POST", `/taskboard/submissions?${submitQuery(by, name)}`, zip, "application/zip")

export function useSubmit() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: ({ zip, by, name }: { zip: File; by: string; name: string }) => submit(zip, by, name),
    onSuccess: () => client.invalidateQueries({ queryKey: boardKey }),
  })
}
