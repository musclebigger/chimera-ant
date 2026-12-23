import { useSyncExternalStore } from "react"

// Who is at the panel. There is no sign-in yet: a person says their name once,
// and it is kept in this browser. Corrections and the behavior trace name them
// by it.

const key = "kcp.person"
const listeners = new Set<() => void>()

const read = () => localStorage.getItem(key) ?? ""

function subscribe(listener: () => void) {
  listeners.add(listener)
  const fromElsewhere = (event: StorageEvent) => event.key === key && listener()
  window.addEventListener("storage", fromElsewhere)
  return () => {
    listeners.delete(listener)
    window.removeEventListener("storage", fromElsewhere)
  }
}

/** Keeps the person's name, or forgets it when empty. */
export function setPerson(name: string) {
  const trimmed = name.trim()
  if (trimmed) localStorage.setItem(key, trimmed)
  else localStorage.removeItem(key)
  for (const listener of listeners) listener()
}

/** The name of the person at the panel, "" until they say it. */
export const usePerson = () => useSyncExternalStore(subscribe, read)
