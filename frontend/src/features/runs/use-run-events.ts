import { useEffect, useState } from "react"

import type { RunEvent } from "@/api/types"

interface RunEvents {
  events: RunEvent[]
  /** The run has ended and every event has arrived. */
  ended: boolean
}

/**
 * Follows a run's event stream at url. The backend replays every event on
 * each connection, so the list restarts whenever the browser (re)connects.
 */
export function useRunEvents(url: string): RunEvents {
  const [state, setState] = useState<RunEvents & { url: string }>({ url, events: [], ended: false })

  useEffect(() => {
    const source = new EventSource(url)
    let events: RunEvent[] = []
    source.onopen = () => {
      events = []
    }
    source.onmessage = (message) => {
      events = [...events, JSON.parse(message.data) as RunEvent]
      setState({ url, events, ended: false })
    }
    source.addEventListener("end", () => {
      source.close()
      setState({ url, events, ended: true })
    })
    return () => source.close()
  }, [url])

  // Until the new stream delivers, do not show the previous run's events.
  return state.url === url ? state : { events: [], ended: false }
}
