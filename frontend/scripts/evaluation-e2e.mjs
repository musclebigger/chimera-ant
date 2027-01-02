// Real-model browser acceptance; the Go test creates a fresh host, three
// published assemblies and the Harbor package. This script uses the actual
// Task Board form and Evaluation route against that host, never fake events.
import assert from "node:assert/strict"
import { writeFile, mkdir } from "node:fs/promises"
import path from "node:path"
import { fileURLToPath } from "node:url"
import { chromium } from "playwright-core"
import { preview } from "vite"

const [backend, zip, data, gateZip] = process.argv.slice(2)
assert(backend && zip && data, "usage: node evaluation-e2e.mjs HOST ZIP RUN_DIR")
const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..")
await mkdir(data, { recursive: true })
const live = new Set()
const server = await preview({
  configFile: false,
  root,
  preview: {
    host: "127.0.0.1",
    port: 0,
    proxy: {
      "/api": {
        target: backend,
        configure(proxy) {
          proxy.on("proxyRes", (_upstream, req, response) => {
            if (/^\/api\/evaluations\/[^/]+\/events(?:\?|$)/.test(req.url ?? "")) {
              live.add(response)
              response.once("close", () => live.delete(response))
            }
          })
        },
      },
    },
  },
})
let browser
try {
  const addr = server.httpServer.address()
  assert(addr && typeof addr === "object")
  browser = await chromium.launch({ channel: "msedge", headless: true })
  const context = await browser.newContext({ viewport: { width: 1600, height: 1000 } })
  const page = await context.newPage()
  const errors = []
  const requests = []
  page.on("pageerror", (error) => errors.push(error.message))
  page.on("request", (request) => {
    const url = new URL(request.url())
    if (/^\/api\/evaluations\/[^/]+\/events$/.test(url.pathname)) requests.push(url.search)
  })
  const base = "http://127.0.0.1:" + addr.port
  // Chromium may evict the response body for a large uploaded zip. The
  // successful POST is authoritative; read the uniquely named registration
  // back from the real board, rather than submitting a second time.
  async function submissionNamed(name, by) {
    const response = await fetch(backend + "/api/taskboard/submissions")
    assert(response.ok, "could not read board after successful submission")
    const board = await response.json()
    const matches = board.submissions.filter((s) => s.name === name && s.by === by)
    assert.equal(matches.length, 1, "expected exactly one matching submission")
    return matches[0]
  }
  // The events the service keeps of the Evaluation, and those the page shows.
  async function kept(id) {
    const stream = await fetch(backend + "/api/evaluations/" + encodeURIComponent(id) + "/events")
    assert(stream.ok)
    return (await stream.text()).split("\n").filter((line) => line.startsWith("data: ")).map((line) => JSON.parse(line.slice(6))).filter((event) => Number.isSafeInteger(event.seq))
  }
  const snapshot = async () => page.locator("[data-seq]").evaluateAll((rows) =>
    rows.map((row) => ({
      seq: Number(row.getAttribute("data-seq")),
      kind: row.getAttribute("data-event-kind"),
      space: row.getAttribute("data-event-space"),
      collaboration: row.getAttribute("data-event-collaboration"),
      round: row.getAttribute("data-event-round"),
      agent: row.getAttribute("data-event-agent"),
      evaluation: row.getAttribute("data-event-evaluation"),
      text: row.textContent,
    })).sort((a, b) => a.seq - b.seq),
  )
  function compare(rows, events) {
    assert.equal(rows.length, events.length)
    for (let i = 0; i < events.length; i++) {
      assert.equal(rows[i].seq, i + 1)
      for (const key of ["kind", "space", "collaboration", "round", "agent", "evaluation"]) assert.equal(rows[i][key], events[i][key] ?? "", key + " at " + events[i].seq)
    }
  }
  if (gateZip === "--outage") {
    const id = zip
    const attr = (name) => page.locator("[" + name + "]").getAttribute(name)
    await page.goto(base + "/evaluations/" + encodeURIComponent(id))
    await page.waitForFunction(() => document.querySelector("[data-connection-state]")?.getAttribute("data-connection-state") === "connected" &&
      document.querySelector("[data-evaluation-state]")?.getAttribute("data-evaluation-state") === "running" &&
      Number(document.querySelector("[data-event-count]")?.getAttribute("data-event-count")) === 2, {}, { timeout: 30000 })
    await page.evaluate(() => { window.neverReloaded = true })
    const asked = requests.length
    const began = Date.now()
    await context.setOffline(true)
    for (const response of live) response.destroy()
    await writeFile(path.join(data, "offline"), "the page is cut off after event 2")
    // Longer than the 15.5 s all five retries of a damaged record take.
    await page.waitForTimeout(32000)
    const offlineMs = Date.now() - began
    const attempts = requests.length - asked
    assert.equal(await attr("data-connection-state"), "reconnecting", "an outage must not end the stream")
    assert.equal(await attr("data-event-count"), "2", "what was shown must stay")
    assert.equal(await attr("data-evaluation-state"), "running", "the last overview read must stay")
    assert((await page.getByRole("alert").textContent()).includes("保留最后一次读取"))
    assert(attempts > 5, "only " + attempts + " retries in the outage")
    await page.screenshot({ path: path.join(data, "outage.png"), animations: "disabled" })
    // All that is left happened while the page was cut off.
    const ended = await (await fetch(backend + "/api/evaluations/" + encodeURIComponent(id))).json()
    assert.equal(ended.state, "scored")
    assert.equal(ended.record.state, "complete")
    await context.setOffline(false)
    await page.waitForFunction(() => document.querySelector("[data-connection-state]")?.getAttribute("data-connection-state") === "ended" &&
      document.querySelector("[data-evaluation-state]")?.getAttribute("data-evaluation-state") === "scored", {}, { timeout: 30000 })
    const events = await kept(id)
    assert.equal(events.length, ended.record.events)
    assert(events.length > 2)
    compare(await snapshot(), events)
    assert.equal(await attr("data-record-state"), "complete")
    assert.equal(await page.getByRole("alert").count(), 0, "a recovered overview must clear its error")
    assert(requests.slice(asked).every((q) => q === "?after=2"), "retries must resume after the last contiguous event")
    assert.equal(await page.evaluate(() => window.neverReloaded), true)
    assert.equal(errors.length, 0, errors.join("\n"))
    await page.screenshot({ path: path.join(data, "recovered.png"), animations: "disabled" })
    await writeFile(path.join(data, "outage.json"), JSON.stringify({ evaluation: id, offlineMs, attempts, events: events.length, pageErrors: errors }, null, 2))
    console.log("Cut off for " + offlineMs + " ms and " + attempts + " retries, the page resumed after #2 and filled in " + events.length + " events and the final score.")
  } else if (gateZip === "--upstream") {
    // The connections break between the proxy and the host: the proxy keeps
    // the page's own stream open, and the page is given no error.
    const id = zip
    const shows = (want) => page.waitForFunction((want) => Object.entries(want).every(([name, value]) =>
      document.querySelector("[" + name + "]")?.getAttribute(name) === value), want, { timeout: 30000 })
    await page.goto(base + "/evaluations/" + encodeURIComponent(id))
    await shows({ "data-connection-state": "connected", "data-evaluation-state": "running", "data-event-count": "2" })
    await page.evaluate(() => { window.neverReloaded = true })
    await writeFile(path.join(data, "watching"), "the page shows event 2")
    // Too short a break for the overview to fail.
    await shows({ "data-connection-state": "connected", "data-evaluation-state": "running", "data-event-count": "3" })
    await writeFile(path.join(data, "caught-up"), "the page shows event 3")
    await page.getByRole("alert").waitFor({ timeout: 30000 })
    assert.equal(await page.locator("[data-event-count]").getAttribute("data-event-count"), "3")
    await writeFile(path.join(data, "down"), "the overview failed")
    await shows({ "data-connection-state": "ended", "data-evaluation-state": "scored", "data-record-state": "complete" })
    const events = await kept(id)
    assert(events.length > 3)
    compare(await snapshot(), events)
    assert.equal(await page.getByRole("alert").count(), 0)
    assert(requests.includes("?after=2") && requests.includes("?after=3"), "resumed by " + requests.join(" "))
    assert.equal(await page.evaluate(() => window.neverReloaded), true)
    assert.equal(errors.length, 0, errors.join("\n"))
    await page.screenshot({ path: path.join(data, "recovered.png"), animations: "disabled" })
    console.log("With the host gone behind the proxy twice, the page resumed by " + requests.slice(1).join(" ") + " and filled in " + events.length + " events and the final score.")
  } else if (gateZip === "--layer") {
    // From watching an Evaluation to the semantic layer it organizes, and back.
    const id = zip
    const run = base + "/evaluations/" + encodeURIComponent(id)
    const writes = []
    page.on("request", (request) => { if (request.method() !== "GET") writes.push(request.method() + " " + request.url()) })
    const shows = (want) => page.waitForFunction((want) => Object.entries(want).every(([name, value]) =>
      document.querySelector("[" + name + "]")?.getAttribute(name) === value), want, { timeout: 30000 })
    const follow = async (name, url) => {
      await page.getByRole("link", { name, exact: true }).click()
      await page.waitForURL(url)
    }
    const says = (text) => page.getByText(text).first().waitFor({ timeout: 30000 })
    await page.goto(run)
    await shows({ "data-connection-state": "connected", "data-evaluation-state": "running", "data-event-count": "2" })
    // Still asked, unreadable or refused, the page leads back as well.
    const layer = "**/api/evaluations/" + encodeURIComponent(id) + "/kcp"
    let answer
    const held = new Promise((resolve) => { answer = resolve })
    await page.route(layer, async (route) => { await held; await route.continue().catch(() => {}) })
    await follow("查看语义产出", run + "/kcp")
    await follow("查看过程", run)
    answer()
    await page.unroute(layer)
    await page.route(layer, async (route) => {
      const response = await route.fetch().catch(() => undefined)
      if (!response) return route.abort()
      await route.fulfill({ response, json: { ...await response.json(), layer: "unreadable", problem: "scripted damage" } })
    })
    await follow("查看语义产出", run + "/kcp")
    await says("scripted damage")
    await follow("查看过程", run)
    await page.unroute(layer)
    await follow("查看语义产出", run + "/kcp")
    await says("等待首次构建")
    // What was read last stays, said to be so, until it can be read again.
    await page.route(layer, (route) => route.abort())
    await says("保留最后一次读取")
    await says("等待首次构建")
    await page.unroute(layer)
    await page.getByRole("alert").waitFor({ state: "detached", timeout: 30000 })
    await follow("查看过程", run)
    await shows({ "data-connection-state": "connected", "data-evaluation-state": "running", "data-event-count": "2" })
    await follow("查看语义产出", run + "/kcp")
    await says("等待首次构建")
    await writeFile(path.join(data, "waiting"), "the page waits for the layer")
    // The layer shows by itself, then the version the answer read.
    await says("提交当前版本 v1")
    await follow("v1", run + "/kcp?version=1")
    await says("正在查看历史版本 v1")
    await says("已判分")
    await page.screenshot({ path: path.join(data, "layer.png"), animations: "disabled" })
    await follow("查看过程", run)
    await shows({ "data-connection-state": "ended", "data-evaluation-state": "scored", "data-record-state": "complete" })
    compare(await snapshot(), await kept(id))
    await page.screenshot({ path: path.join(data, "run.png"), animations: "disabled" })
    // Over as the submission is, a read that failed is tried again.
    await page.route(layer, (route) => route.abort())
    await page.goBack()
    await says("正在查看历史版本 v1")
    await says("保留最后一次读取")
    await page.unroute(layer)
    await page.getByRole("alert").waitFor({ state: "detached", timeout: 30000 })
    await follow("返回 Task Board", base + "/taskboard")
    await page.locator('a[href="/evaluations/' + encodeURIComponent(id) + '"]').click()
    await page.waitForURL(run)
    // Refused, it shows no other layer.
    await page.goto(base + "/evaluations/unregistered/kcp")
    await says("加载失败")
    assert.equal(await page.getByText("提交当前版本").count(), 0)
    await follow("查看过程", base + "/evaluations/unregistered")
    assert.deepEqual(writes, [])
    assert.equal(errors.length, 0, errors.join("\n"))
    console.log("Went from the run to its semantic layer and back: asked, waiting, unreadable, out of reach, organized, at a version, and refused.")
  } else if (gateZip === "--replay") {
    const id = zip
    await page.goto(base + "/evaluations/" + encodeURIComponent(id))
    await page.waitForFunction(() => document.querySelector("[data-connection-state]")?.getAttribute("data-connection-state") === "ended", {}, { timeout: 60000 })
    const overview = await (await fetch(backend + "/api/evaluations/" + encodeURIComponent(id))).json()
    assert.equal(overview.state, "scored")
    assert.equal(overview.record.state, "complete")
    const events = await kept(id)
    assert.equal(events.length, overview.record.events)
    compare(await snapshot(), events)
    assert((await page.locator("[data-event-count]").textContent()).includes("记录快照 " + events.length + " 条"))
    assert.equal(errors.length, 0, errors.join("\n"))
    await page.locator("[data-space] > details").evaluateAll((nodes) => {
      for (const node of nodes) if (node instanceof HTMLDetailsElement) node.open = true
    })
    await page.screenshot({ path: path.join(data, "browser-final-replay.png"), animations: "disabled" })
    await writeFile(path.join(data, "browser-final-replay.json"), JSON.stringify({ evaluation: id, events: events.length, replayMatches: true, pageErrors: errors }, null, 2))
    console.log("Final frontend replayed all " + events.length + " actual events.")
  } else if (gateZip) {
    for (const test of [{ zip, name: "gated-success", terminal: "scored" }, { zip: gateZip, name: "gated-failure", terminal: "failed" }]) {
      await page.goto(base + "/taskboard")
      await page.locator("#taskboard-zip").setInputFiles(test.zip)
      await page.locator("#taskboard-by").fill("browser-gate")
      await page.locator("#taskboard-name").fill(test.name)
      const pending = page.waitForResponse((r) => r.url().includes("/api/taskboard/submissions?") && r.request().method() === "POST")
      await page.getByRole("button", { name: "提交", exact: true }).click()
      const response = await pending
      assert(response.ok(), "gated submission failed")
      const sub = await submissionNamed(test.name, "browser-gate")
      await page.waitForFunction(async (submission) => {
        const data = await (await fetch("/api/taskboard/submissions/" + submission)).json()
        return !!data.tasks[0].evaluation
      }, sub.id)
      const registered = await (await fetch(backend + "/api/taskboard/submissions/" + sub.id)).json()
      const id = registered.tasks[0].evaluation
      await page.locator('a[href="/evaluations/' + encodeURIComponent(id) + '"]').click()
      await page.waitForFunction(() => {
        return document.querySelector("[data-evaluation-state]")?.getAttribute("data-evaluation-state") === "answered" &&
          document.querySelector("[data-connection-state]")?.getAttribute("data-connection-state") === "ended" &&
          document.querySelector("[data-record-state]")?.getAttribute("data-record-state") === "complete"
      }, {}, { timeout: 30000 })
      assert((await page.locator("[data-evaluation-state]").textContent()).includes("判分中"))
      const returned = page.locator('[data-event-kind="taskagents.returned"]')
      assert((await returned.textContent()).includes("退回再做"))
      assert((await returned.textContent()).includes("scripted correction"))
      const sourceLink = returned.getByRole("link", { name: /协作 / })
      await sourceLink.click()
      const target = await sourceLink.getAttribute("href")
      assert(await page.locator(target).evaluate((detail) => detail.open))
      assert((await page.locator('[data-event-kind="taskagents.accepted"]').textContent()).includes("验收"))
      await writeFile(path.join(data, test.name), "observed answered with completed stream")
      await page.waitForFunction((terminal) => document.querySelector("[data-evaluation-state]")?.getAttribute("data-evaluation-state") === terminal, test.terminal, { timeout: 30000 })
      assert.equal(await page.locator("[data-record-state]").getAttribute("data-record-state"), "complete")
      await page.screenshot({ path: path.join(data, test.name + ".png") })
    }
    assert.equal(errors.length, 0, errors.join("\n"))
    console.log("Browser observed answered/record-complete before both released verifier outcomes.")
  } else {
    await page.goto(base + "/taskboard")
    await page.locator("#taskboard-zip").setInputFiles(zip)
    await page.locator("#taskboard-by").fill("browser-e2e")
    await page.locator("#taskboard-name").fill("DABstep browser acceptance")
    const responsePromise = page.waitForResponse((r) => r.url().includes("/api/taskboard/submissions?") && r.request().method() === "POST", { timeout: 600000 })
    await page.getByRole("button", { name: "提交", exact: true }).click()
    const response = await responsePromise
    assert(response.ok(), "submission failed: " + response.status())
    const submission = await submissionNamed("DABstep browser acceptance", "browser-e2e")
    assert.equal(typeof submission.id, "string")
    await writeFile(path.join(data, "browser-submission.json"), JSON.stringify({ id: submission.id }))
    await page.getByRole("link", { name: "查看过程" }).click({ timeout: 120000 })
    await page.waitForURL("**/evaluations/*")
    const id = decodeURIComponent(new URL(page.url()).pathname.split("/").at(-1))
    assert(id)
    const count = async () => Number(await page.locator("[data-event-count]").getAttribute("data-event-count"))
    const conn = () => page.locator("[data-connection-state]").getAttribute("data-connection-state")
    await page.waitForFunction(() => Number(document.querySelector("[data-event-count]")?.getAttribute("data-event-count")) >= 20, { }, { timeout: 600000 })
    assert.equal(await conn(), "connected", "real stream must still be live when disconnected")
    const before = await count()
    assert(live.size > 0, "no live proxy connection to disconnect")
    await context.setOffline(true)
    // Chromium may leave an already-open local TCP stream alive when it
    // emulates offline. Tear down *only this test proxy's* existing response
    // so a real transport failure occurs, not a mocked EventSource callback.
    for (const response of live) response.destroy()
    await page.waitForFunction(() => document.querySelector("[data-connection-state]")?.getAttribute("data-connection-state") === "reconnecting", {}, { timeout: 10000 })
    await context.setOffline(false)
    await page.waitForFunction((n) => {
      const state = document.querySelector("[data-connection-state]")?.getAttribute("data-connection-state")
      return ["connected", "ended"].includes(state) && Number(document.querySelector("[data-event-count]")?.getAttribute("data-event-count")) >= n
    }, before, { timeout: 60000 })
    assert(requests.some((q) => Number(new URLSearchParams(q).get("after")) >= before), "reconnect did not use contiguous cursor")

    const expectedSpaces = ["task-agents", "workers", "semantic"]
    await page.waitForFunction((spaces) => spaces.every((space) => document.querySelector('[data-space="' + space + '"] [data-seq]')), expectedSpaces, { timeout: 7200000 })
    await page.locator("[data-space] > details").evaluateAll((nodes) => {
      for (const node of nodes) if (node instanceof HTMLDetailsElement) node.open = true
    })
    await page.screenshot({ path: path.join(data, "browser-live.png"), animations: "disabled" })
    assert.equal(await conn(), "connected", "three spaces must be visible before recording is complete")
    await page.waitForFunction(() => ["scored", "unscored", "failed"].includes(document.querySelector("[data-evaluation-state]")?.getAttribute("data-evaluation-state")), {}, { timeout: 7200000 })
    await page.waitForFunction(() => document.querySelector("[data-connection-state]")?.getAttribute("data-connection-state") === "ended", {}, { timeout: 60000 })
    const overview = await (await fetch(backend + "/api/evaluations/" + encodeURIComponent(id))).json()
    assert.equal(overview.state, "scored", JSON.stringify(overview.reason ?? "not scored"))
    assert.equal(overview.record.state, "complete")
    const events = await kept(id)
    assert.equal(events.length, overview.record.events)
    const checked = await snapshot()
    compare(checked, events)
    const examples = {}
    for (const kind of ["text", "tool", "tool.result", "a2a.status", "taskagents.returned", "taskagents.accepted"]) {
      const e = events.find((e) => e.kind === kind && e.data)
      if (!e) { examples[kind] = "not naturally emitted"; continue }
      const row = checked[e.seq - 1]
      let expected
      if (kind === "text") expected = e.data
      else {
        const parsed = JSON.parse(e.data)
        if (kind === "tool") expected = parsed.name
        if (kind === "tool.result") expected = parsed.output || parsed.name
        if (kind === "a2a.status") expected = parsed.status?.message?.parts?.map((p) => p.text ?? "").join("") || "A2A"
        if (kind.startsWith("taskagents.")) expected = parsed.detail || parsed.collaboration || (kind.endsWith("accepted") ? "验收" : "退回")
      }
      assert(row.text.includes(expected), "rendered content differs for " + kind + " #" + e.seq)
      examples[kind] = e.seq
    }
    await page.reload()
    await page.waitForFunction(() => document.querySelector("[data-connection-state]")?.getAttribute("data-connection-state") === "ended", {}, { timeout: 60000 })
    compare(await snapshot(), events)
    await page.locator("[data-space] > details").evaluateAll((nodes) => {
      for (const node of nodes) if (node instanceof HTMLDetailsElement) node.open = true
    })
    await page.screenshot({ path: path.join(data, "browser-replay.png"), animations: "disabled" })
    assert.equal(errors.length, 0, errors.join("\n"))
    await writeFile(path.join(data, "browser-result.json"), JSON.stringify({
      evaluation: id, submission: submission.id, events: events.length, disconnectedAfter: before,
      resumedRequests: requests, spaces: expectedSpaces, examples, finalState: overview.state,
      replayMatches: true, pageErrors: errors,
    }, null, 2))
    console.log("Browser watched " + events.length + " events, disconnected after " + before + ", all identities and replay match.")
  }
} finally {
  for (const response of live) response.destroy()
  await browser?.close()
  await new Promise((resolve) => server.httpServer.close(resolve))
}
