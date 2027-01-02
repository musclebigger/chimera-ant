import { useMutation, useQueryClient } from "@tanstack/react-query"

import { type Correction, kcpApi } from "@/features/kcp/api"
import { correctionEvent } from "@/features/kcp/correction"
import { useSource } from "@/features/kcp/source"
import { record } from "@/features/kcp/trace"

/** A correction to submit, and the assistant conversation that proposed it, if one did. */
export interface Submitted {
  correction: Correction
  assistedBy?: string
}

/**
 * Submits a correction. Whatever came of it, what is read of the layer is
 * read again; one on record is recorded in the behavior trace, from the
 * mutation itself, so that closing the dialog while it is sent loses nothing.
 * Corrections are of the service's own layer: looking at another, none is sent.
 */
export function useKcpCorrect() {
  const client = useQueryClient()
  const { readOnly } = useSource()
  return useMutation({
    mutationFn: async ({ correction }: Submitted) => {
      if (readOnly) throw new Error("这个语义层只读，不接受纠正")
      return kcpApi.correct(correction)
    },
    onSuccess: (receipt, { correction, assistedBy }) => record(correction.Person, correctionEvent(correction, receipt.Request, assistedBy)),
    onSettled: () => client.invalidateQueries({ queryKey: ["kcp"] }),
  })
}
