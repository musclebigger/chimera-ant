import { useMatches } from "react-router"

/**
 * What a route says of how it is laid out: a workspace fills the window, as
 * wide and as high as it is, and scrolls inside its own parts; a page reads in
 * a column of its own, the window scrolling it.
 */
export interface RouteHandle {
  workspace?: boolean
}

/** Whether the route shown is a workspace. */
export function useWorkspace(): boolean {
  return useMatches().some((m) => (m.handle as RouteHandle | undefined)?.workspace === true)
}
