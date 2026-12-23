import { describe, expect, it } from "vitest"

import { anyValue, asValue, fromValue } from "@/features/kcp/choice"

describe("choice values", () => {
  it("keeps every ID apart from no choice, the sentinel's own text included", () => {
    for (const id of ["any", "__any__", "=", "", "D-pay"]) {
      expect(asValue(id)).not.toBe(anyValue)
      expect(fromValue(asValue(id))).toBe(id)
    }
    expect(fromValue(anyValue)).toBeUndefined()
  })
})
