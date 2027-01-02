import { describe, expect, it } from "vitest"

import type { Spec } from "@/api/types"
import { receiptProblems, spaceInstances } from "@/features/assemblies/space"
import { removeHarness, renameHarness } from "@/features/assemblies/spec"

const instance = (kind: string) => ({ kind, credential: "", model: "", policy: {} })

const semantic = (): Spec => ({
  collaboration: {
    type: "bus",
    entry: "runner",
    topics: {
      "tasks.classify": { publishers: ["runner"], subscribers: ["classifier"] },
      changes: { publishers: ["classifier"], subscribers: ["intake"] },
      "receipts.classifier": { publishers: ["intake"], subscribers: ["classifier"] },
    },
  },
  harnesses: {
    runner: instance("knowledge-runner"),
    classifier: instance("pi"),
    intake: instance("knowledge-runtime"),
  },
})

describe("instances a space provides", () => {
  it("are told by their kind alone", () => {
    const kinds = {
      pi: { options: [] },
      "knowledge-runner": { options: [], space: true },
      "knowledge-runtime": { options: [], space: true },
    }
    expect(spaceInstances(semantic(), kinds)).toEqual(["runner", "intake"])
    expect(spaceInstances(semantic(), {})).toEqual([])
  })
})

describe("topics of receipts", () => {
  it("match when each member alone hears its own", () => {
    expect(receiptProblems(semantic())).toEqual([])
  })

  it("no longer match once a member is renamed, its wiring kept", () => {
    const spec = renameHarness(semantic(), "classifier", "sorter")
    expect(spec.collaboration.topics?.["receipts.classifier"].subscribers).toEqual(["sorter"])
    expect(receiptProblems(spec)).toEqual([
      expect.stringContaining("receipts.classifier 没有对应的实例 classifier"),
      expect.stringContaining("没有听回执的话题 receipts.sorter"),
    ])
  })

  it("say a name no topic can hold", () => {
    const spec = renameHarness(semantic(), "classifier", "分类员")
    expect(receiptProblems(spec)).toContainEqual(expect.stringContaining("分类员 往话题 changes 发布变更请求，但它的名字不能写进"))
  })

  it("no longer match once a member is removed or another listens in", () => {
    expect(receiptProblems(removeHarness(semantic(), "classifier"))).toEqual([
      "话题 receipts.classifier 没有对应的实例 classifier：实例改名或删除后，话题名不会跟着改。",
    ])
    const spec = semantic()
    spec.collaboration.topics!["receipts.classifier"].subscribers.push("runner")
    expect(receiptProblems(spec)).toEqual([expect.stringContaining("由 classifier 订阅")])
  })
})
