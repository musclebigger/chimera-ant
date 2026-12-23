import { useCallback } from "react"

import { kcpApi, type TraceEvent } from "@/features/kcp/api"
import { newID } from "@/features/kcp/id"
import { usePerson } from "@/features/kcp/person"

/** What a person did, without who, when or its ID, which recording adds. */
export type Done = Omit<TraceEvent, "id" | "actor" | "plane" | "at" | "reason"> & { reason?: string; id?: string }

/**
 * Records in Human Behavior Trace what person did. It never gets in their
 * way: nothing is recorded for no one, and a failure to record is the
 * trace's to count, not the person's to see. An event given an ID is recorded
 * once however often it is sent.
 */
export function record(person: string, done: Done) {
  if (!person) return
  const { reason, id, ...rest } = done
  const event: TraceEvent = {
    ...rest,
    id: id ?? newID(),
    actor: person,
    plane: "kcp",
    reason: reason ? { stated: true, text: reason } : { stated: false },
    at: new Date().toISOString(),
  }
  kcpApi.record(event).catch(() => {
    // The probe must not interfere with what it records.
  })
}

/** Records what the person at the panel does; nothing before they say who they are. */
export function useTrace() {
  const person = usePerson()
  return useCallback((done: Done) => record(person, done), [person])
}
