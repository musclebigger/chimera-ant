import { useCallback } from "react"

import { kcpApi, type TraceEvent } from "@/features/kcp/api"
import { newID } from "@/features/kcp/id"
import { usePerson } from "@/features/kcp/person"
import { useSource } from "@/features/kcp/source"

/** What a person did, without who, when or its ID, which recording adds. */
export type Done = Omit<TraceEvent, "id" | "actor" | "plane" | "at" | "reason"> & { reason?: string; id?: string }

/**
 * The events given an ID that were sent from this page, by ID: one sent
 * again is sent as it was, when it happened, so that the trace takes it for
 * the same event and not for another under its ID.
 */
const sent = new Map<string, TraceEvent>()

/**
 * Records in Human Behavior Trace what person did. It never gets in their
 * way: nothing is recorded for no one, and a failure to record is the
 * trace's to count, not the person's to see. An event given an ID is recorded
 * once however often it is sent.
 */
export function record(person: string, done: Done) {
  if (!person) return
  const { reason, id, ...rest } = done
  const again = id === undefined ? undefined : sent.get(`${person}:${id}`)
  if (again) {
    kcpApi.record(again).catch(() => {
      // The probe must not interfere with what it records.
    })
    return
  }
  const event: TraceEvent = {
    ...rest,
    id: id ?? newID(),
    actor: person,
    plane: "kcp",
    reason: reason ? { stated: true, text: reason } : { stated: false },
    at: new Date().toISOString(),
  }
  if (id !== undefined) sent.set(`${person}:${id}`, event)
  kcpApi.record(event).catch(() => {
    // The probe must not interfere with what it records.
  })
}

/**
 * Records what the person at the panel does; nothing before they say who they
 * are, nor of a layer only looked at, whose objects the trace cannot tell from
 * the service's own.
 */
export function useTrace() {
  const person = usePerson()
  const { readOnly } = useSource()
  return useCallback((done: Done) => (readOnly ? undefined : record(person, done)), [person, readOnly])
}
