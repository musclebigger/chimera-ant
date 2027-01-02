// Browser acceptance of the assembly editor; TestE2EAssemblyEditorBrowser
// (backend/host) starts the host, whose agents are scripted, and reads back
// what this script lays out. Run npm run build first.
import assert from "node:assert/strict"
import { readFile, writeFile } from "node:fs/promises"
import { Agent } from "node:http"
import path from "node:path"
import { fileURLToPath } from "node:url"
import { chromium } from "playwright-core"
import { preview } from "vite"

const [backend, specPath, workspace, dir] = process.argv.slice(2)
assert(backend && specPath && workspace && dir, "usage: node assembly-e2e.mjs HOST SPEC WORKSPACE RUN_DIR")
const spec = JSON.parse(await readFile(specPath, "utf8"))
const { entry, topics } = spec.collaboration
const names = Object.keys(spec.harnesses)
const kindOf = (name) => spec.harnesses[name].kind
const intake = names.find((name) => kindOf(name) === "knowledge-runtime")
const members = names.filter((name) => name !== entry && name !== intake)

// Connections to the host are kept: made anew for each request, some time out on Windows.
const agent = new Agent({ keepAlive: true })
const server = await preview({
  configFile: false,
  root: path.resolve(path.dirname(fileURLToPath(import.meta.url)), ".."),
  preview: { host: "127.0.0.1", port: 0, proxy: { "/api": { target: backend, agent } } },
})
let browser
let page
try {
  browser = await chromium.launch({ channel: "msedge", headless: true })
  page = await browser.newPage({ viewport: { width: 1400, height: 1000 } })
  page.setDefaultTimeout(10_000)
  const errors = []
  page.on("pageerror", (error) => errors.push(error.message))
  const testRunsAsked = []
  page.on("request", (request) => {
    if (request.method() === "POST" && request.url().endsWith("/test-runs")) testRunsAsked.push(request.url())
  })
  const base = `http://127.0.0.1:${server.httpServer.address().port}`

  const button = (name) => page.getByRole("button", { name, exact: true })
  const shot = (name) => page.screenshot({ path: path.join(dir, `${name}.png`), fullPage: true, animations: "disabled" })
  const idHere = () => page.url().split("/").at(-1)
  const kept = async (id) => (await fetch(`${backend}/api/assemblies/${id}`)).json()
  const card = (name) => page.locator("[data-slot=card]").filter({ has: button(`删除实例 ${name}`) })
  const topic = (name) =>
    page.locator("div.rounded-md.border").filter({ has: button(`删除话题 ${name}`) })
  const pick = async (trigger, option) => {
    await trigger.click()
    await page.getByRole("option", { name: option }).click()
  }
  const pickKind = (name, kind) => pick(card(name).getByRole("combobox").first(), new RegExp(`^${kind}( ?（|$)`))
  const rename = async (input, to) => {
    await input.fill(to)
    await input.press("Enter")
  }
  const wire = async (name, side, member) => {
    const row = topic(name).locator("div.flex-wrap").filter({ hasText: side === "publishers" ? "发布者" : "订阅者" })
    await row.locator("label").filter({ hasText: new RegExp(`^${member}$`) }).getByRole("checkbox").click()
  }
  const create = async (name, type) => {
    await page.goto(`${base}/assemblies/new`)
    await page.getByLabel("名称").fill(name)
    await button("下一步").click()
    await page.getByRole("button", { name: new RegExp(`^${type}`) }).click()
    await button("下一步").click()
  }
  const created = async () => {
    await button("创建并配置实例").click()
    await page.waitForURL(/\/assemblies\/(?!new$)[^/]+$/)
    await page.getByText("就绪检查", { exact: true }).waitFor()
    return idHere()
  }
  const save = async () => {
    // Saved, the editor is made anew from what is stored: its button is another.
    const old = await button("保存").elementHandle()
    await old.click()
    await page.waitForFunction((el) => !el.isConnected, old)
  }
  const refused = async (why) => {
    await save()
    await page.getByText(why).first().waitFor()
    assert(await button("发布").isDisabled(), `publishing is offered though: ${why}`)
  }
  const publish = async () => {
    await page.getByText("已就绪", { exact: true }).waitFor()
    await button("发布").click()
    await page.getByRole("alertdialog").getByRole("button", { name: "发布" }).click()
    await button("复制为新草稿").waitFor()
  }
  const noAgentFields = async (name) => {
    for (const field of ["凭证", "模型", "选项：level", "System prompt", "文件权限", "数仓", "可访问的其他数仓"]) {
      assert.equal(await card(name).getByText(field, { exact: true }).count(), 0, `${name} shows ${field}`)
    }
  }

  // Semantic Agents, laid out from nothing.
  await create("semantic", "总线")
  const named = (name) => page.getByLabel(`实例 ${name} 的名称`)
  await rename(named("lead"), entry)
  await rename(named("worker"), intake)
  for (const member of members) {
    await button("添加实例").click()
    await rename(named("agent-1"), member)
  }
  for (const starter of ["tasks", "results"]) await button(`删除话题 ${starter}`).click()
  for (const [name, { publishers, subscribers }] of Object.entries(topics)) {
    await page.getByPlaceholder("新话题名").fill(name)
    await button("添加话题").click()
    for (const member of publishers) await wire(name, "publishers", member)
    for (const member of subscribers) await wire(name, "subscribers", member)
  }
  const semantic = await created()

  for (const member of members) {
    const { kind, credential, model, prompt } = spec.harnesses[member]
    await pickKind(member, kind)
    await pick(card(member).getByRole("combobox").nth(1), credential)
    await card(member).getByLabel("模型").fill(model)
    for (const fragment of prompt) await pick(card(member).getByRole("combobox").nth(2), fragment)
  }

  // An agent set up in full, turned into Knowledge Runner's: told what is lost, first kept, then dropped.
  await pickKind(entry, "tuned")
  await pick(card(entry).getByRole("combobox").nth(1), "local")
  await card(entry).getByLabel("模型").fill("m")
  await card(entry).getByLabel("选项：level").fill("3")
  await pick(card(entry).getByRole("combobox").nth(2), "semantic/tasks/verify")
  await card(entry).getByRole("button", { name: "添加路径" }).click()
  await card(entry).getByLabel("职责说明").fill(spec.harnesses[entry].description)
  await pickKind(entry, "knowledge-runner")
  const asked = page.getByRole("alertdialog")
  await asked.getByText("已经填的凭证、模型、选项、提示词、权限会被清除").waitFor()
  await shot("asked")
  await asked.getByRole("button", { name: "取消" }).click()
  assert.equal(await card(entry).getByLabel("模型").inputValue(), "m", "cancelled, the setup is kept")
  await pickKind(entry, "knowledge-runner")
  await asked.getByRole("button", { name: "清除并更换" }).click()
  await asked.waitFor({ state: "hidden" })
  await pickKind(intake, "knowledge-runtime")
  assert.equal(await asked.count(), 0, "nothing set up, nothing is asked")
  await noAgentFields(entry)
  await noAgentFields(intake)
  await save()
  assert.deepEqual((await kept(semantic)).spec, spec, "saved")

  // Renamed, a member keeps its wiring, and its topic of receipts is told not to match; renamed back, it does.
  const [member] = members
  await rename(card(member).getByLabel("实例名"), "sorter")
  await page.getByText(`话题 receipts.${member} 没有对应的实例 ${member}`).waitFor()
  await page.getByText("sorter 往话题 changes 发布变更请求，但没有听回执的话题 receipts.sorter").waitFor()
  await shot("receipts")
  await rename(card("sorter").getByLabel("实例名"), member)
  await page.getByText("回执话题和实例对不上").waitFor({ state: "detached" })

  // Opened again, it holds the same.
  await page.reload()
  await card(entry).waitFor()
  assert.match(await card(entry).getByRole("combobox").first().innerText(), /^knowledge-runner/)
  assert.match(await card(intake).getByRole("combobox").first().innerText(), /^knowledge-runtime/)
  await noAgentFields(entry)
  await page.getByText("能发布不等于能启动 Evaluation").waitFor()

  const notTestRun = async () => {
    await page.getByRole("tab", { name: "测试运行" }).click()
    await page.getByText("不能独立测试运行").waitFor()
    await page.getByLabel("Workspace").fill(workspace)
    await page.getByLabel("任务", { exact: true }).fill("go")
    assert(await button("开始测试运行").isDisabled(), "a test run is offered")
    await page.getByText("还没有测试运行。").waitFor()
  }
  await notTestRun()
  await page.getByRole("tab", { name: "配置" }).click()
  await publish()
  await shot("published")
  await notTestRun()
  await shot("not-test-run")
  assert.deepEqual((await kept(semantic)).spec, spec, "published")

  // Not knowing the kinds, the page offers no test run either.
  await page.route("**/api/kinds", (route) => route.abort())
  await page.reload()
  await page.getByRole("tab", { name: "测试运行" }).click()
  await page.getByText("读取实例类型失败").waitFor({ timeout: 20_000 })
  await page.getByLabel("Workspace").fill(workspace)
  assert(await button("开始测试运行").isDisabled(), "a test run is offered")
  await page.unroute("**/api/kinds")
  await page.reload()

  // Copied, it is the same; without one of the topics, it still publishes.
  await button("复制为新草稿").click()
  await page.getByRole("heading", { name: "semantic 副本" }).waitFor()
  const missing = idHere()
  assert.deepEqual((await kept(missing)).spec, spec, "copied")
  await button("删除话题 tasks.verify").click()
  await save()
  await publish()

  // Without one of the members, its topic of receipts is left to no one, which the host refuses.
  await button("复制为新草稿").click()
  await page.getByRole("heading", { name: "semantic 副本 副本" }).waitFor()
  await button(`删除实例 ${member}`).click()
  await page.getByText(`话题 receipts.${member} 没有对应的实例 ${member}`).waitFor()
  await refused(`collaboration.topics.receipts.${member}: needs a subscriber`)

  // What the host refuses of these instances is told, and is not published.
  await create("refused", "总线")
  await created()
  await pickKind("lead", "knowledge-runner")
  await refused("is of a space with all of")
  await pickKind("worker", "knowledge-runtime")
  await save()
  await page.getByText("已就绪", { exact: true }).waitFor()
  const entryField = page.getByRole("combobox").first()
  await pick(entryField, "worker")
  await refused("the knowledge-runner lead is the entry")
  await pick(entryField, "lead")
  await button("添加实例").click()
  await pickKind("agent-1", "knowledge-runtime")
  await wire("tasks", "subscribers", "agent-1")
  await refused("one knowledge-runtime at most, not agent-1, worker")
  await shot("refused")
  await button("删除实例 agent-1").click()
  await save()
  await page.getByText("已就绪", { exact: true }).waitFor()
  assert.deepEqual((await kept(idHere())).spec.collaboration.topics.tasks.subscribers, ["worker"], "removed with its wiring")
  await button("更换类型").click()
  await page.getByRole("dialog").getByRole("button", { name: /^主控/ }).click()
  await page.getByRole("dialog").getByRole("button", { name: "更换", exact: true }).click()
  await refused("a knowledge-runner is only of a bus")

  // An agent's assembly is edited, test-run and published as ever.
  assert.deepEqual(testRunsAsked, [], "a test run of a space was asked for")
  await create("ordinary", "单 agent")
  const ordinary = await created()
  await pickKind("agent", "editor")
  await pick(card("agent").getByRole("combobox").nth(1), "local")
  await card("agent").getByLabel("模型").fill("m")
  await card("agent").getByRole("button", { name: "添加路径" }).click()
  await pick(card("agent").getByRole("combobox").nth(3), "可写")
  await save()
  await card("agent").getByLabel("模型").fill("m2")
  await save()
  await page.getByRole("tab", { name: "测试运行" }).click()
  await page.getByLabel("Workspace").fill(workspace)
  await page.getByLabel("任务", { exact: true }).fill("write it down")
  const answered = page.waitForResponse((r) => r.request().method() === "POST" && r.url().endsWith("/test-runs"))
  await button("开始测试运行").click()
  assert.equal((await answered).status(), 201)
  const { id: run } = await (await answered).json()
  assert.equal(testRunsAsked.length, 1)
  // The host tells how it ended: the page reads of an ended run the changes the host no longer gives, and breaks.
  for (const until = Date.now() + 10_000; ; await new Promise((resolve) => setTimeout(resolve, 100))) {
    const { ended_at, state } = await (await fetch(`${backend}/api/test-runs/${run}`)).json()
    if (ended_at) {
      assert.equal(state, "succeeded")
      break
    }
    assert(Date.now() < until, "the test run does not end")
  }
  await page.goto(`${base}/assemblies/${ordinary}`)
  await publish()

  assert.deepEqual(errors, [], "errors of the page")
  await writeFile(path.join(dir, "result.json"), JSON.stringify({ semantic, missing, ordinary }, null, 2))
  console.log(`Laid out ${names.length} instances and ${Object.keys(topics).length} topics; all as expected.`)
} catch (error) {
  await page?.screenshot({ path: path.join(dir, "failed.png"), fullPage: true })
  throw error
} finally {
  await browser?.close()
  agent.destroy()
  await new Promise((resolve) => server.httpServer.close(resolve))
}
