import { QueryClient, QueryObserver } from "@tanstack/react-query"
import { matchRoutes } from "react-router"
import { afterEach, describe, expect, it, vi } from "vitest"

import { ApiError } from "@/api/client"
import { evaluationPage } from "@/features/evaluations/api"
import { type Diff, type Graph, kcpReads, type Layer, type Listing } from "@/features/kcp/api"
import { answerRead, nothingYet } from "@/features/kcp/layer"
import { evaluationSource, recordsUntil, serviceSource } from "@/features/kcp/source"
import { objectPath } from "@/features/kcp/version"

/** A request the test answers when it will, unless it is aborted first. */
interface Asked {
  url: string
  signal: AbortSignal
  answer: (body: unknown) => void
}

/** Takes the requests made from here on, in order, for the test to answer; obeying says whether an abort ends one. */
function asking(obeying = true): Asked[] {
  const asked: Asked[] = []
  vi.stubGlobal("fetch", (url: string, init: RequestInit) => {
    const signal = init.signal!
    return new Promise<Response>((resolve, reject) => {
      asked.push({ url, signal, answer: (body) => resolve(new Response(JSON.stringify(body))) })
      if (obeying) signal.addEventListener("abort", () => reject(signal.reason))
    })
  })
  return asked
}

const settle = () => new Promise((resolve) => setTimeout(resolve, 0))

afterEach(() => vi.unstubAllGlobals())

describe("a source", () => {
  const a = evaluationSource("aa-1")
  const b = evaluationSource("bb-1")

  it("reads its own layer and links to its own pages", async () => {
    const asked = asking()
    const client = new QueryClient()
    for (const s of [serviceSource, a]) {
      void client.fetchQuery(kcpReads.overview(s))
      void client.fetchQuery(kcpReads.object(s, "node", "N/1", 2))
    }
    await settle()
    expect(asked.map((r) => r.url)).toEqual([
      "/api/kcp/overview",
      "/api/kcp/object?kind=node&id=N%2F1&version=2",
      "/api/evaluations/aa-1/kcp/overview",
      "/api/evaluations/aa-1/kcp/object?kind=node&id=N%2F1&version=2",
    ])
    for (const r of asked) r.answer({})
    expect(objectPath(a.page, "node", "N1", 4)).toBe("/evaluations/aa-1/kcp/objects/node?id=N1&version=4")
  })

  it("keeps an odd ID within its own segment", () => {
    for (const id of ["a/../b", "a?x=1", "a#b", "%2e%2e"]) {
      const { page } = evaluationSource(id)
      const [match] = matchRoutes([{ path: "/evaluations/:id/kcp" }], page) ?? []
      expect(match?.params.id).toBe(id)
      const [back] = matchRoutes([{ path: "/evaluations/:id" }], evaluationPage(id)) ?? []
      expect(back?.params.id).toBe(id)
    }
  })

  // The same read of two sources, the second looked at before the first is
  // answered, as when a person goes from one Evaluation to another.
  for (const obeying of [true, false]) {
    it(`is not shown what comes late of another${obeying ? "" : ", even if the request could not be dropped"}`, async () => {
      const asked = asking(obeying)
      const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
      const observer = new QueryObserver(client, kcpReads.graph(a, {}))
      const shown: unknown[] = []
      const stop = observer.subscribe((result) => shown.push(result.data))
      await settle()
      observer.setOptions(kcpReads.graph(b, {}))
      await settle()
      expect(asked.map((r) => r.url)).toEqual(["/api/evaluations/aa-1/kcp/graph", "/api/evaluations/bb-1/kcp/graph"])
      expect(asked[0].signal.aborted).toBe(true)
      expect(asked[1].signal.aborted).toBe(false)
      asked[1].answer({ of: "b" })
      await settle()
      asked[0].answer({ of: "a" })
      await settle()
      expect(observer.getCurrentResult().data).toEqual({ of: "b" })
      expect(shown).not.toContainEqual({ of: "a" })
      stop()
      client.clear()
    })
  }

  it("shows what was read last while it reads more, never another source's", async () => {
    const asked = asking()
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    const observer = new QueryObserver(client, kcpReads.graph(a, {}))
    const stop = observer.subscribe(() => undefined)
    await settle()
    asked[0].answer({ of: "a" })
    await settle()
    observer.setOptions(kcpReads.graph(a, { domain: "D" }))
    expect(observer.getCurrentResult()).toMatchObject({ data: { of: "a" }, isPlaceholderData: true })
    for (const other of [b, serviceSource]) {
      observer.setOptions(kcpReads.graph(other, { domain: "D" }))
      expect(observer.getCurrentResult().data).toBeUndefined()
    }
    stop()
    client.clear()
  })

  // What was read at the latest version, v2, then v1 chosen, not answered yet.
  it("shows nothing later while an earlier version of an Evaluation's layer is read", async () => {
    const changing = [
      (s: typeof a, v?: number) => kcpReads.graph(s, { version: v ?? 2 }),
      (s: typeof a, v?: number) => kcpReads.objects(s, { kind: "unresolved", version: v }),
      (s: typeof a, v?: number) => kcpReads.diff(s, { until: v }),
    ]
    for (const source of [a, serviceSource]) {
      for (const reads of changing) {
        const asked = asking()
        const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
        const observer = new QueryObserver<Graph | Listing | Diff>(client, reads(source) as never)
        const stop = observer.subscribe(() => undefined)
        await settle()
        asked[0].answer({ Version: 2 })
        await settle()
        observer.setOptions(reads(source, 1) as never)
        expect(observer.getCurrentResult().data).toEqual(source === a ? undefined : { Version: 2 })
        stop()
        client.clear()
      }
    }
  })

  it("keeps what is shown as the layer moves on, and as more of an earlier version is read", async () => {
    for (const [first, next] of [
      [kcpReads.graph(a, { version: 2 }), kcpReads.graph(a, { version: 3 })],
      [kcpReads.diff(a, { until: 1, limit: 30 }), kcpReads.diff(a, { until: 1, limit: 60 })],
    ]) {
      const asked = asking()
      const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
      const observer = new QueryObserver<Graph | Diff>(client, first as never)
      const stop = observer.subscribe(() => undefined)
      await settle()
      asked[0].answer({ Version: 2 })
      await settle()
      observer.setOptions(next as never)
      expect(observer.getCurrentResult()).toMatchObject({ data: { Version: 2 }, isPlaceholderData: true })
      stop()
      client.clear()
    }
  })

  it("bounds the records beside an earlier version of an Evaluation's layer, and not the service's", () => {
    expect(recordsUntil(a, 3)).toBe(3)
    expect(recordsUntil(a, undefined)).toBeUndefined()
    expect(recordsUntil(serviceSource, 3)).toBeUndefined()
  })
})

describe("an Evaluation's layer", () => {
  const layer: Layer = {
    evaluation: "aa-1",
    submission: "aa",
    submission_name: "pair",
    task: "pack/q1",
    state: "running",
    going: true,
    layer: "ready",
    version: 7,
    answer_read: null,
  }

  it("is read again while it may move on or could not be read", () => {
    const { refetchInterval } = kcpReads.layer(evaluationSource("aa-1"))
    const again = (data: Partial<Layer>, error: Error | null = null) =>
      (refetchInterval as (q: unknown) => number | false)({ state: { data: { ...layer, ...data }, error } })
    expect(again({})).toBeGreaterThan(0)
    expect(again({ going: false, layer: "unreadable" })).toBeGreaterThan(0)
    expect(again({ going: false })).toBe(false)
    expect(again({ going: false }, new TypeError("Failed to fetch"))).toBeGreaterThan(0)
    expect(again({ going: false }, new ApiError(503, "busy"))).toBeGreaterThan(0)
    expect(again({}, new ApiError(404, "no such Evaluation"))).toBe(false)
  })

  it("says why there is nothing to look at, and whether there may be", () => {
    expect(nothingYet(layer)).toBeUndefined()
    expect(nothingYet({ ...layer, layer: "unreadable" })).toBeUndefined()
    const none = nothingYet({ ...layer, layer: "none" })
    const empty = nothingYet({ ...layer, layer: "empty" })
    expect(none?.title).toBe("等待首次构建")
    expect(empty?.title).toBe("等待首次构建")
    expect(none?.detail).not.toBe(empty?.detail)
    for (const state of ["none", "empty"] as const) {
      expect(nothingYet({ ...layer, layer: state, going: false })?.title).toBe("没有语义产出")
    }
  })

  it("does not take the version it is at for what the answer read", () => {
    expect(answerRead(layer)).toBe("未知")
    expect(answerRead({ ...layer, answer_read: 3 })).toBe("v3")
    expect(answerRead({ ...layer, answer_read: 0 })).toContain("空的")
  })
})
