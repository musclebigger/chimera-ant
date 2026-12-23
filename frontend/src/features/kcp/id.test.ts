import { describe, expect, it } from "vitest"

import { newID } from "@/features/kcp/id"

describe("newID", () => {
  it("is 32 hex digits, a different one each time", () => {
    const ids = new Set(Array.from({ length: 100 }, newID))
    expect(ids.size).toBe(100)
    for (const id of ids) expect(id).toMatch(/^[0-9a-f]{32}$/)
  })
})
