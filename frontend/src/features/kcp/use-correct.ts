import { useMutation, useQueryClient } from "@tanstack/react-query"

import { kcpApi } from "@/features/kcp/api"
import { correctionEvent } from "@/features/kcp/correction"
import { record } from "@/features/kcp/trace"

/**
 * Submits a correction. Whatever came of it, what is read of the layer is
 * read again; one on record is recorded in the behavior trace, from the
 * mutation itself, so that closing the dialog while it is sent loses nothing.
 */
export function useKcpCorrect() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: kcpApi.correct,
    onSuccess: (receipt, correction) => record(correction.Person, correctionEvent(correction, receipt.Request)),
    onSettled: () => client.invalidateQueries({ queryKey: ["kcp"] }),
  })
}
