import { matchRoutes } from "react-router"
import { describe, expect, it } from "vitest"

import { atVersion, objectPath, parseVersion, revokePath } from "@/features/kcp/version"

describe("objectPath", () => {
  it("gives back any ID exactly, slashes, dots and escapes in it included", () => {
    for (const id of ["N/1", "x/../y//z", ".", "..", "N%2F1", "a&b=c", "C-商户"]) {
      const url = new URL(objectPath("/kcp", "node", id), "http://panel")
      const [match] = matchRoutes([{ path: "/kcp/objects/:kind" }], url.pathname) ?? []
      expect(match?.params).toEqual({ kind: "node" })
      expect(url.searchParams.get("id")).toBe(id)
    }
  })

  it("opens a revocation on the object's page, its ID kept", () => {
    const url = new URL(revokePath("/kcp", "node", "a&revoke=x", "CR-1", "classification"), "http://panel")
    expect(url.pathname).toBe("/kcp/objects/node")
    expect(Object.fromEntries(url.searchParams)).toEqual({ id: "a&revoke=x", revoke: "CR-1", type: "classification" })
  })

  it("reads the version given", () => {
    expect(objectPath("/kcp", "node", "N1", 4)).toBe("/kcp/objects/node?id=N1&version=4")
  })
})

describe("versions", () => {
  it("parses only whole numbers", () => {
    expect(parseVersion("12")).toBe(12)
    expect(parseVersion("-1")).toBeUndefined()
    expect(parseVersion("x")).toBeUndefined()
    expect(parseVersion(null)).toBeUndefined()
  })

  it("adds the version to a path with or without a query", () => {
    expect(atVersion("/kcp", undefined)).toBe("/kcp")
    expect(atVersion("/kcp/list?kind=node", 3)).toBe("/kcp/list?kind=node&version=3")
  })
})
