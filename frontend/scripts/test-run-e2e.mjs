// Browser acceptance of a test run's results; TestE2ETestRunResultsBrowser
// (backend/host) starts the host, whose agents are scripted, and restarts it
// when this script asks. Run npm run build first.
import assert from "node:assert/strict"
import { access, writeFile } from "node:fs/promises"
import path from "node:path"
import { fileURLToPath } from "node:url"
import { chromium } from "playwright-core"

const [backend, assembly, workspace, dir] = process.argv.slice(2)
assert(backend && assembly && workspace && dir, "usage: node test-run-e2e.mjs HOST ASSEMBLY WORKSPACE RUN_DIR")

const dist = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../dist")
const errors = []
let browser
let page
try {
  browser = await chromium.launch({ channel: "msedge", headless: true })
  page = await browser.newPage({ viewport: { width: 1400, height: 1000 } })
  page.setDefaultTimeout(30_000)
  page.on("pageerror", (error) => errors.push(error.message))
  // The page is the host's, as far as it knows: what is not the host's to answer is given from the build, with no server
  // in between, as transfers from one now and then hang on Windows.
  await page.route((url) => !url.pathname.startsWith("/api/"), (route) => {
    const { pathname } = new URL(route.request().url())
    return route.fulfill({ path: path.join(dist, pathname.startsWith("/assets/") ? pathname : "index.html") })
  })

  const button = (name) => page.getByRole("button", { name, exact: true })
  const shot = (name) => page.screenshot({ path: path.join(dir, `${name}.png`), fullPage: true, animations: "disabled" })
  // Read by the page's own means, past what it shows.
  const asked = (url) => page.evaluate(async (url) => {
    const response = await fetch(url)
    return { status: response.status, text: await response.text() }
  }, url)
  const kept = async (id) => JSON.parse((await asked(`/api/test-runs/${id}`)).text)
  const view = page.locator("[data-slot=card]").filter({ hasText: "开始于" })
  const section = (title) => view.getByText(title, { exact: true }).locator("xpath=following-sibling::pre")
  // The records, the newest first.
  const records = page.locator("[data-slot=card]").filter({ hasText: "每次测试运行的现场" }).locator("li")

  const listed = async (n) => {
    if (n > 0) await records.nth(n - 1).waitFor()
    await records.nth(n).waitFor({ state: "detached" })
  }

  const open = async () => {
    await page.goto(`${backend}/assemblies/${assembly}`)
    await page.getByRole("tab", { name: "测试运行" }).click()
  }
  const start = async (instance, input, timeout = 600) => {
    await page.getByRole("combobox").click()
    await page.getByRole("option", { name: new RegExp(`^${instance}`) }).click()
    await page.getByLabel("Workspace").fill(workspace)
    await page.getByLabel("任务", { exact: true }).fill(input)
    await page.getByLabel("超时（秒）").fill(String(timeout))
    const answered = page.waitForResponse((r) => r.request().method() === "POST" && r.url().endsWith("/test-runs"))
    await button("开始测试运行").click()
    return (await (await answered).json()).id
  }
  // The page shows the ended run as the host keeps it: how it ended, how long it took, what it answered, why it failed
  // and what happened.
  const shows = async (id, label) => {
    await view.getByText(label, { exact: true }).first().waitFor()
    await view.getByText(/，用时 [\d.]+ 秒/).waitFor()
    const run = await kept(id)
    assert.equal(await section("任务").innerText(), run.input)
    assert.equal(await section("回复").innerText(), run.output || "（空）")
    if (run.error) assert.equal(await section("错误").innerText(), run.error)
    else assert.equal(await section("错误").count(), 0)
    const events = (await asked(`/api/test-runs/${id}/events`)).text.match(/^data: \{"/gm).length
    await view.getByRole("tab", { name: `运行过程（${events}）` }).click()
    await view.getByText(`状态：${label}`).last().waitFor()
    assert.deepEqual((await view.getByRole("tab").allInnerTexts()).map((tab) => tab.replace(/（\d+）$/, "")), ["对话", "运行过程"])
    for (const gone of ["文件改动", "数仓", "列出改动的文件"]) {
      assert.equal(await page.getByText(gone).count(), 0, `the page speaks of ${gone}`)
    }
  }

  // Each way a run ends, seen as it does.
  await open()
  await page.getByText("还没有测试运行。").waitFor()
  const succeeded = await start("writer", "write it down")
  await shows(succeeded, "成功")
  assert.match((await kept(succeeded)).output, /^done/)
  await shot("succeeded")
  const failed = await start("faulty", "break")
  await shows(failed, "失败")
  assert.match((await kept(failed)).error, /the agent broke/)
  await shot("failed")
  const timedOut = await start("sleeper", "take long", 1)
  await shows(timedOut, "超时")
  const cancelled = await start("sleeper", "be stopped")
  await view.getByText("运行中…").waitFor()
  await view.getByRole("button", { name: "取消" }).click()
  await shows(cancelled, "已取消")
  await shot("cancelled")

  const history = [[cancelled, "已取消"], [timedOut, "超时"], [failed, "失败"], [succeeded, "成功"]]
  const through = async () => {
    await listed(history.length)
    for (const [i, [id, label]] of history.entries()) {
      await records.nth(i).getByRole("button").click()
      await shows(id, label)
    }
  }
  await through()

  // Opened again, the page shows the latest by itself, and every other when asked.
  await open()
  await shows(...history[0])
  await through()
  await page.getByRole("link", { name: "组装", exact: true }).first().click()
  await view.waitFor({ state: "detached" })
  await page.goBack()
  await page.getByRole("tab", { name: "测试运行" }).click()
  await shows(...history[0])

  // The host restarts, a run still going: the page left open tells it was cancelled; opened again, it has every run.
  const interrupted = await start("sleeper", "be interrupted")
  await view.getByText("运行中…").waitFor()
  await writeFile(path.join(dir, "restart"), "")
  for (const until = Date.now() + 30_000; ; await new Promise((resolve) => setTimeout(resolve, 100))) {
    if (await access(path.join(dir, "restarted")).then(() => true, () => false)) break
    assert(Date.now() < until, "the host does not restart")
  }
  history.unshift([interrupted, "已取消"])
  await view.getByText("已取消", { exact: true }).first().waitFor()
  await open()
  await shows(...history[0])
  await through()
  await shot("restarted")

  // Deleted one by one: first one picked, then each time the latest, which the page shows by itself.
  const remove = async (id) => {
    await view.getByRole("button", { name: "删除" }).click()
    const dialog = page.getByRole("alertdialog")
    await dialog.getByText("都会被删除，不能恢复").waitFor()
    assert.equal(await dialog.getByText(/文件改动|数仓/).count(), 0, "deleting speaks of what is no longer kept")
    await shot("deleting")
    await dialog.getByRole("button", { name: "删除" }).click()
    const left = history.filter(([other]) => other !== id)
    await listed(left.length)
    assert.equal((await asked(`/api/test-runs/${id}`)).status, 404)
    history.splice(0, history.length, ...left)
    if (left.length > 0) await shows(...left[0])
  }
  await records.nth(2).getByRole("button").click()
  await shows(...history[2])
  await remove(history[2][0])
  await through()
  await open()
  while (history.length > 0) await remove(history[0][0])
  await page.getByText("还没有测试运行。").waitFor()
  await page.getByText("在左边选一个 agent 实例").waitFor()
  const anew = await start("writer", "once more")
  await shows(anew, "成功")
  history.push([anew, "成功"])
  await remove(anew)

  // Knowledge Control Plane's changes keep their line diffs.
  await page.goto(`${backend}/kcp/objects/node?${new URLSearchParams({ id: "N/1" })}`)
  const change = page.locator("[data-slot=card]").filter({ hasText: "到这个版本为止它的每次变化" }).locator("details")
  await change.locator("summary").click()
  await change.getByText('+   "Statement": "Crossfit_Hanna",').waitFor()
  await shot("kcp-diff")

  assert.deepEqual(errors, [], "errors of the page")
  console.log("Runs that succeeded, failed, timed out and were cancelled are read, switched between and deleted, the host restarted on the way.")
} catch (error) {
  // Why the script stopped comes first: a page that hangs may be neither read nor pictured before the test gives up.
  console.error(error)
  process.exitCode = 1
  const unseen = (why) => console.error("The page cannot be seen:", why.message)
  await page?.locator("body").innerText().then((text) => console.error("The page says:", text.slice(0, 500)), unseen)
  await page?.screenshot({ path: path.join(dir, "stopped.png"), fullPage: true }).catch(unseen)
  console.error("Its errors:", errors)
} finally {
  await browser?.close()
}
