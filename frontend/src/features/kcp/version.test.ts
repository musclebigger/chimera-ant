import { matchRoutes } from "react-router"
import { describe, expect, it } from "vitest"

import { atVersion, objectPath, parseVersion } from "@/features/kcp/version"

describe("objectPath", () => {
  it("keeps an ID with slashes, empty and dot segments whole through the panel's route", () => {
    for (const id of ["N/1", "x/../y//z", "./a", "C-商户"]) {
      const path = objectPath("node", id)
      expect(path).not.toMatch(/\/\.\.?\//)
      const [match] = matchRoutes([{ path: "/kcp/objects/:kind/*" }], path) ?? []
      expect(match?.params).toEqual({ kind: "node", "*": id })
    }
  })

  it("reads the version given", () => {
    expect(objectPath("node", "N1", 4)).toBe("/kcp/objects/node/N1?version=4")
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
    expect(atVersion("/kcp/graph", undefined)).toBe("/kcp/graph")
    expect(atVersion("/kcp/objects?kind=node", 3)).toBe("/kcp/objects?kind=node&version=3")
  })
})
