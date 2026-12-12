import { describe, expect, it } from "vitest"

import type { CollaborationSpec } from "@/api/types"
import {
  changeType,
  collaborationTypes,
  contactsOf,
  edges,
  instanceAdded,
  instanceRemoved,
  instanceRenamed,
  roleOf,
  setEntry,
  setLink,
  setTopicMember,
  structure,
  typeOrder,
} from "@/features/assemblies/collaboration"

describe("collaboration types", () => {
  it("offers every type, each starting from a valid structure", () => {
    expect([...typeOrder].sort()).toEqual(Object.keys(collaborationTypes).sort())
    for (const type of typeOrder) {
      const starter = collaborationTypes[type].starter
      const c = structure(type, starter)
      expect(c.type).toBe(type)
      if (type !== "custom") expect(c.entry).toBe(starter[0])
    }
  })

  it("builds each structure from the instances, the first being the entry", () => {
    const names = ["lead", "a", "b"]
    expect(structure("hierarchy", names).parents).toEqual({ a: "lead", b: "lead" })
    expect(structure("swarm", names).links).toEqual({ lead: ["a", "b"], a: ["lead"], b: ["lead"] })
    expect(structure("bus", names).topics).toEqual({
      tasks: { publishers: ["lead"], subscribers: ["a", "b"] },
      results: { publishers: ["a", "b"], subscribers: ["lead"] },
    })
    expect(structure("custom", names)).toEqual({ type: "custom", links: {} })
  })

  it("keeps the entry when the type changes", () => {
    const c = changeType({ type: "supervisor", entry: "b" }, "hierarchy", ["a", "b", "c"])
    expect(c).toEqual({ type: "hierarchy", entry: "b", parents: { a: "b", c: "b" } })
  })
})

describe("structure edits", () => {
  it("keeps one tree when a hierarchy gets a new root", () => {
    const tree: CollaborationSpec = { type: "hierarchy", entry: "ceo", parents: { cto: "ceo", dev: "cto" } }
    expect(setEntry(tree, "dev")).toEqual({ type: "hierarchy", entry: "dev", parents: { cto: "ceo", ceo: "dev" } })
  })

  it("links and unlinks", () => {
    const linked = setLink({ type: "swarm", links: {} }, "a", "b", true)
    expect(linked.links).toEqual({ a: ["b"] })
    expect(setLink(linked, "a", "b", false).links).toEqual({ a: [] })
  })

  it("edits the members of a topic", () => {
    const c = setTopicMember({ type: "bus", topics: {} }, "news", "subscribers", "a", true)
    expect(c.topics).toEqual({ news: { publishers: [], subscribers: ["a"] } })
    expect(setTopicMember(c, "news", "subscribers", "a", false).topics?.news.subscribers).toEqual([])
  })

  it("fits a new instance in", () => {
    expect(instanceAdded({ type: "supervisor" }, "x").entry).toBe("x")
    expect(instanceAdded({ type: "swarm", entry: "a", links: { a: [] } }, "x").links).toEqual({ a: ["x"], x: ["a"] })
    expect(instanceAdded({ type: "custom" }, "x")).toEqual({ type: "custom" })
  })

  it("renames an instance everywhere", () => {
    const c: CollaborationSpec = {
      type: "bus",
      entry: "a",
      topics: { t: { publishers: ["a"], subscribers: ["b"] } },
    }
    expect(instanceRenamed(c, "b", "z").topics).toEqual({ t: { publishers: ["a"], subscribers: ["z"] } })
    expect(instanceRenamed(c, "a", "y").entry).toBe("y")
  })

  it("removes an instance everywhere, moving its subordinates up", () => {
    const tree: CollaborationSpec = { type: "hierarchy", entry: "ceo", parents: { cto: "ceo", dev: "cto" } }
    expect(instanceRemoved(tree, "cto").parents).toEqual({ dev: "ceo" })
    expect(instanceRemoved(tree, "ceo")).toEqual({ type: "hierarchy", parents: { dev: "cto" } })
    expect(instanceRemoved({ type: "swarm", entry: "a", links: { a: ["b"], b: ["a"] } }, "b").links).toEqual({ a: [] })
  })
})

describe("what follows from a structure", () => {
  const names = ["lead", "b", "a"]

  it("names each instance's part", () => {
    const sup: CollaborationSpec = { type: "supervisor", entry: "lead" }
    expect(roleOf(sup, "lead")).toBe("主控")
    expect(roleOf(sup, "a")).toBe("worker")
    expect(roleOf({ type: "hierarchy", entry: "lead", parents: { a: "lead" } }, "a")).toBe("上级：lead")
    expect(roleOf({ type: "" }, "a")).toBeUndefined()
  })

  it("works out the contacts as the backend does", () => {
    expect(contactsOf({ type: "supervisor", entry: "lead" }, names)).toEqual({ lead: ["a", "b"] })
    expect(contactsOf({ type: "hierarchy", entry: "lead", parents: { b: "lead", a: "b" } }, names)).toEqual({
      lead: ["b"],
      b: ["a"],
    })
    expect(contactsOf({ type: "bus", entry: "lead" }, names)).toEqual({})
  })

  it("lists the edges of the overview", () => {
    expect(edges({ type: "group_chat", entry: "lead" }, names)).toEqual([
      { from: "lead", to: "a", label: "发言权" },
      { from: "lead", to: "b", label: "发言权" },
    ])
    expect(edges({ type: "bus", topics: { t: { publishers: ["a"], subscribers: ["a", "b"] } } }, names)).toEqual([
      { from: "a", to: "b", label: "话题 t" },
    ])
  })
})
