import { createContext, useContext } from "react"

import { evaluationPage } from "@/features/evaluations/api"

// Which semantic layer the panel looks at: the one the service is given, or
// that of an Evaluation's submission (#64). What is read, kept and linked to
// is of one source, and never stands in for another's.

export interface KcpSource {
  /** Names the source among others: what is read of it is kept under it. */
  key: string
  /** Where its reads are, in the API. */
  api: string
  /** Where its pages are. */
  page: string
  /**
   * Whether it is only looked at: nothing is corrected, asked of the
   * assistant or recorded in the behavior trace, whose records are all of
   * the layer the service is given.
   */
  readOnly: boolean
}

/** The layer of the knowledge database the service is given. */
export const serviceSource: KcpSource = { key: "service", api: "/kcp", page: "/kcp", readOnly: false }

/** The layer of the submission of the Evaluation with id, as seen from it. */
export function evaluationSource(id: string): KcpSource {
  const path = `${evaluationPage(id)}/kcp`
  return { key: `evaluation:${id}`, api: path, page: path, readOnly: true }
}

export const KcpSourceContext = createContext<KcpSource>(serviceSource)

/** The source the panel here looks at. */
export const useSource = () => useContext(KcpSourceContext)

/**
 * The last version whose records are shown beside the version chosen. Of an
 * Evaluation, no later than it: other tasks of the submission move the layer
 * on, which an earlier version is not to be taken for. Of the service's own,
 * all there are.
 */
export const recordsUntil = (source: KcpSource, version: number | undefined) => (source.readOnly ? version : undefined)
