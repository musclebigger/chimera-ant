import { useEffect, useState } from "react"

import { api } from "@/api/client"
import type { RunEvent } from "@/api/types"

interface RunEvents {
  events: RunEvent[]
  /** The run has ended and every event has arrived. */
  ended: boolean
}

/**
 * Follows a test run's event stream. The backend replays every event on each
 * connection, so the list restarts whenever the browser (re)connects.
 */
export function useRunEvents(runID: string): RunEvents {
  const [state, setState] = useState<RunEvents & { runID: string }>({ runID, events: [], ended: false })

  useEffect(() => {
    const source = new EventSource(api.testRunEventsURL(runID))
    let events: RunEvent[] = []
    source.onopen = () => {
      events = []
    }
    source.onmessage = (message) => {
      events = [...events, JSON.parse(message.data) as RunEvent]
      setState({ runID, events, ended: false })
    }
    source.addEventListener("end", () => {
      source.close()
      setState({ runID, events, ended: true })
    })
    return () => source.close()
  }, [runID])

  // Until the new stream delivers, do not show the previous run's events.
  return state.runID === runID ? state : { events: [], ended: false }
}
