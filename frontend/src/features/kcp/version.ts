import { useSearchParams } from "react-router"

// The panel reads one semantic version at a time: the latest unless ?version=
// names another, which is history, read only.

/** The version ?version= names, or undefined for the latest. */
export function useVersion(): number | undefined {
  const [params] = useSearchParams()
  return parseVersion(params.get("version"))
}

/** A version given as text, or undefined if it names none. */
export function parseVersion(text: string | null): number | undefined {
  if (text === null || !/^\d+$/.test(text)) return undefined
  return Number(text)
}

/** path, reading the version given, if any. */
export function atVersion(path: string, version: number | undefined): string {
  if (version === undefined) return path
  return `${path}${path.includes("?") ? "&" : "?"}version=${version}`
}

/**
 * The panel's path of an object: its ID one path segment, escaped whole, so
 * that slashes, empty and dot segments in it are not taken for path
 * structure and normalized away.
 */
export const objectPath = (kind: string, id: string, version?: number) =>
  atVersion(`/kcp/objects/${kind}/${encodeURIComponent(id)}`, version)
