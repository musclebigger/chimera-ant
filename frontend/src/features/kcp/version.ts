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
 * The path of an object in the panel whose pages are at page: its ID in the query, where any string comes
 * back exactly as it went in. In the path, ".", ".." and escapes in an ID
 * would be normalized or decoded into another.
 */
export const objectPath = (page: string, kind: string, id: string, version?: number) =>
  atVersion(`${page}/objects/${kind}?${new URLSearchParams({ id })}`, version)

/** The page of an object, opening the revocation of the correction of it, of type. */
export const revokePath = (page: string, kind: string, id: string, correction: string, type: string) =>
  `${objectPath(page, kind, id)}&${new URLSearchParams({ revoke: correction, type })}`
