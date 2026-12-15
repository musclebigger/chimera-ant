import { useEffect, useRef, useState } from 'react'
import { connections, places } from './map'
import { metricNames } from './tasks'

const pace = 2600
const count = new Intl.NumberFormat('zh-CN')

// Scanned data is counted in TB; model tokens in units of 10,000 (万).
function formatMetric(key, value) {
  if (key === 'scanned') return `${value} TB`
  if (key === 'llmTokens') return value ? `${count.format(value)} 万` : '0'
  return count.format(value)
}

// What the run has built up to a step: metrics carried forward, memory, findings.
function stateAt(run, index) {
  const metrics = Object.fromEntries(Object.keys(metricNames).map((key) => [key, 0]))
  const memory = [...run.memory]
  const learned = []
  const findings = []
  const unresolved = []
  for (const entry of run.steps.slice(0, index + 1)) {
    Object.assign(metrics, entry.set)
    if (entry.memory) learned.push(entry.memory)
    if (entry.finding) findings.push(entry.finding)
    if (entry.unresolved) unresolved.push(entry.unresolved)
  }
  return { metrics, memory, learned, findings, unresolved }
}

export function TaskDetail({ task, open, onClose }) {
  const dialog = useRef(null)
  useEffect(() => {
    if (open && !dialog.current.open) dialog.current.showModal()
    if (!open && dialog.current.open) dialog.current.close()
  }, [open])

  return (
    <dialog ref={dialog} className="task-dialog" onClose={onClose} aria-labelledby="task-dialog-title">
      <header>
        <div>
          <span className="task-type">{task.type}</span>
          <h2 id="task-dialog-title">{task.title}</h2>
        </div>
        <button type="button" onClick={onClose} aria-label="关闭任务详情">×</button>
      </header>
      <div className="task-dialog-body">
        <p className="sandbox-note">沙盘样例：公司、子公司和全部数据都是虚构的。</p>
        <section><h3>背景</h3><p>{task.background}</p></section>
        <section><h3>审计目标</h3><p>{task.goal}</p></section>
        <section><h3>为什么需要这套架构</h3><p>{task.why}</p></section>
        <section>
          <h3>测试包提供的执行环境</h3>
          <p className="sandbox-note">Agent 组合不内置这些，任务进来时随外部测试任务包提供。</p>
          <table>
            <tbody>{task.environment.map(([name, value]) => <tr key={name}><th scope="row">{name}</th><td>{value}</td></tr>)}</tbody>
          </table>
        </section>
        <section>
          <h3>数据规模</h3>
          <table>
            <tbody>{task.dataScale.map(([name, size]) => <tr key={name}><th scope="row">{name}</th><td>{size}</td></tr>)}</tbody>
            <tfoot><tr><th scope="row">合计</th><td>约 2.6 TB · 约 171 亿 token</td></tr></tfoot>
          </table>
        </section>
        <section>
          <h3>20 家子公司</h3>
          <table className="subsidiaries">
            <thead><tr><th scope="col">编号</th><th scope="col">业务</th><th scope="col">年营收（亿）</th></tr></thead>
            <tbody>{task.subsidiaries.map(({ code, business, revenue }) => (
              <tr key={code}><td>{code}</td><td>{business}</td><td>{revenue.toFixed(1)}</td></tr>
            ))}</tbody>
          </table>
        </section>
        <details className="answer-key">
          <summary>测试集答案（仅 Evaluation 可见，Agent 看不到）</summary>
          <p><strong>{task.answer.scheme}</strong></p>
          <ul>{task.answer.detail.map((line) => <li key={line}>{line}</li>)}</ul>
          <table><tbody>{task.answer.figures.map(([name, value]) => <tr key={name}><th scope="row">{name}</th><td>{value}</td></tr>)}</tbody></table>
        </details>
      </div>
    </dialog>
  )
}

export function SandboxPanel({ task, onStep, onStart }) {
  const [runIndex, setRunIndex] = useState(0)
  const [index, setIndex] = useState(-1)
  const [playing, setPlaying] = useState(false)
  const [speed, setSpeed] = useState(1)
  const [detailOpen, setDetailOpen] = useState(false)
  const current = useRef(null)
  const run = task.runs[runIndex]
  const entry = run.steps[index]
  const finished = index === run.steps.length - 1
  const state = stateAt(run, index)
  const relation = entry && connections.find(({ id }) => id === entry.relation)

  // Only a run drives the scene; before one starts, the panel leaves the selection alone.
  useEffect(() => {
    if (relation) onStep({ ...relation, caption: entry.caption })
  }, [relation, entry, onStep])

  useEffect(() => {
    if (!playing) return undefined
    if (finished) {
      setPlaying(false)
      return undefined
    }
    const timer = setTimeout(() => setIndex((value) => value + 1), pace / speed)
    return () => clearTimeout(timer)
  }, [playing, index, finished, speed])

  // Keep the current step in view inside the step list, without moving the panel or the page.
  useEffect(() => {
    const item = current.current
    if (!item) return
    const list = item.parentElement
    list.scrollTop = item.offsetTop - list.clientHeight / 2
  }, [index])

  function start(next) {
    setRunIndex(next)
    setIndex(0)
    setPlaying(true)
    onStart()
  }

  function reset() {
    setPlaying(false)
    setIndex(-1)
    onStep(null)
  }

  return (
    <section className="sandbox" aria-label="任务沙盘">
      <article className="task-card">
        <span className="task-type">{task.type}</span>
        <h3>{task.title}</h3>
        <p>{task.summary}</p>
        <dl className="task-stats">
          {task.stats.map(([name, value]) => <div key={name}><dt>{name}</dt><dd>{value}</dd></div>)}
        </dl>
        <div className="task-actions">
          <button type="button" onClick={() => setDetailOpen(true)}>查看任务详情</button>
          {task.runs.map((option, position) => (
            <button type="button" key={option.id} className="run-button" onClick={() => start(position)}>
              ▶ Run · {option.name}
            </button>
          ))}
        </div>
        <p className="sandbox-note">沙盘推演：按当前架构模拟任务怎么流转，不调用真实模型。</p>
      </article>

      {index >= 0 && <>
        <div className="run-controls">
          <strong>{run.name}</strong>
          <button type="button" onClick={() => setPlaying(!playing)} disabled={finished}>{playing ? '暂停' : '继续'}</button>
          <button type="button" onClick={() => { setPlaying(false); setIndex(Math.max(0, index - 1)) }} disabled={index === 0}>上一步</button>
          <button type="button" onClick={() => { setPlaying(false); setIndex(index + 1) }} disabled={finished}>下一步</button>
          <label><span className="visually-hidden">速度</span><select value={speed} onChange={(event) => setSpeed(Number(event.target.value))}>
            <option value={0.5}>0.5×</option><option value={1}>1×</option><option value={2}>2×</option>
          </select></label>
          <button type="button" onClick={reset}>重置</button>
        </div>
        <p className="run-note">{run.note}</p>

        <ol className="rounds" aria-label="轮次">
          {run.rounds.map((name, round) => (
            <li key={name} className={round === entry.round ? 'current' : round < entry.round ? 'done' : ''}>{name}</li>
          ))}
        </ol>

        <section className={entry.bypass ? 'current-step bypass' : 'current-step'} aria-live="polite">
          <span>步骤 {index + 1} / {run.steps.length} · {run.rounds[entry.round]}{entry.bypass && ' · 旁路，主线不等待'}</span>
          <h4>{entry.caption}</h4>
          <div className="step-route">{places[relation.from].name} <span aria-hidden="true">→</span> {places[relation.to].name}</div>
          <p>{entry.detail}</p>
        </section>

        <dl className="metrics" aria-label="运行指标">
          {Object.entries(metricNames).map(([key, name]) => (
            <div key={key}><dt>{name}</dt><dd>{formatMetric(key, state.metrics[key])}</dd></div>
          ))}
        </dl>

        <section className="run-list">
          <h4>Agent 记忆 <span>{state.memory.length + state.learned.length} 条经验</span></h4>
          {state.memory.length + state.learned.length === 0 && <p className="empty">还没有经验。</p>}
          <ul>
            {state.memory.map((line) => <li key={line} className="carried">{line}<em>上次带入</em></li>)}
            {state.learned.map((line) => <li key={line}>{line}<em>本次新增</em></li>)}
          </ul>
        </section>

        <section className="run-list">
          <h4>发现</h4>
          {state.findings.length === 0 && <p className="empty">还没有结论。</p>}
          <ul>
            {state.findings.map((line) => <li key={line}>{line}</li>)}
            {state.unresolved.map((line) => <li key={line} className="unresolved">{line}<em>未解决项</em></li>)}
          </ul>
        </section>

        {finished && <section className="run-list evaluation">
          <h4>Evaluation：对照测试集答案</h4>
          <table>
            <tbody>{run.evaluation.map(([name, result, note]) => (
              <tr key={name}><th scope="row">{name}</th><td>{result}</td><td>{note}</td></tr>
            ))}</tbody>
          </table>
        </section>}

        <section className="run-list">
          <h4>全部步骤</h4>
          <ol className="timeline">
            {run.steps.map((item, position) => (
              <li key={`${run.id}-${position}`} ref={position === index ? current : null}>
                <button type="button" aria-current={position === index ? 'step' : undefined}
                  className={[position < index && 'done', item.bypass && 'bypass'].filter(Boolean).join(' ')}
                  onClick={() => { setPlaying(false); setIndex(position) }}>
                  <span>{position + 1}</span>{item.caption}
                </button>
              </li>
            ))}
          </ol>
        </section>
      </>}

      <TaskDetail task={task} open={detailOpen} onClose={() => setDetailOpen(false)} />
    </section>
  )
}
