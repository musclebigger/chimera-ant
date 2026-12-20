import { useCallback, useState } from 'react'
import { ArchitectureScene } from './ArchitectureScene'
import { connections, covers, groups, modules, places, regions } from './map'
import { asOf, basis, objects, objectsIn, relations, scopeProgress, statuses } from './implementation.js'
import './progress.css'

const order = Object.keys(statuses)
const scopeList = [...regions, ...groups]
const topRegions = regions.filter(({ id }) => !regions.some(({ contains }) => contains?.includes(id)))
const allObjects = Object.keys(modules)

// What the scene shows on each label.
const sceneProgress = {
  object: (id) => objects[id].percent,
  scope: (id) => scopeProgress(objectsIn(id)).percent,
}

function Badge({ status }) {
  const { label, color } = statuses[status]
  return <span className="progress-badge" style={{ '--c': color }}>{label}</span>
}

function Bar({ percent }) {
  return <span className="progress-bar" role="img" aria-label={`${percent}%`}><i style={{ width: `${percent}%` }} /></span>
}

// A percentage, its bar, and how many items are at each status.
function Summary({ progress, unit = '项' }) {
  return (
    <div className="progress-summary">
      <strong>{progress.percent}%</strong>
      <Bar percent={progress.percent} />
      <span>{order.map((s) => `${statuses[s].label} ${progress.counts[s]}`).join(' · ')} · 共 {progress.total} {unit}</span>
    </div>
  )
}

// Where a scope sits: the domains around it, outermost first.
function trail(id) {
  const out = []
  let at = id
  for (;;) {
    const parent = modules[at]
      ? groups.find(({ nodes }) => nodes.includes(at)) ?? regions.find(({ id: r }) => r === modules[at].region)
      : groups.some(({ id: g }) => g === at)
        ? regions.find(({ groups: gs }) => gs?.some(({ id: g }) => g === at))
        : regions.find(({ contains }) => contains?.includes(at))
    if (!parent) return out
    out.unshift(parent.id)
    at = parent.id
  }
}

function ScopeRow({ id, choose }) {
  const scope = scopeList.find((s) => s.id === id)
  const progress = scopeProgress(objectsIn(id))
  return (
    <button type="button" className="progress-item" onClick={() => choose(id)}>
      <div className="progress-row"><strong>{scope.name}</strong><span className="progress-percent">{progress.percent}%</span></div>
      <Bar percent={progress.percent} />
      <span>{objectsIn(id).length} 个组件 · {progress.total} 项</span>
    </button>
  )
}

function ObjectRow({ id, choose }) {
  const { percent, counts, total } = objects[id]
  return (
    <button type="button" className="progress-item" onClick={() => choose(id)}>
      <div className="progress-row">
        <strong>{modules[id].name}</strong>
        <span className="progress-percent">{percent}%</span>
      </div>
      <Bar percent={percent} />
      <span>{modules[id].kind} · 已实现 {counts.done} · 部分 {counts.partial} · 未开始 {counts.todo} / {total} 项</span>
    </button>
  )
}

function Overview({ choose }) {
  return (
    <>
      <section className="progress-head">
        <h3>全部组件</h3>
        <Summary progress={scopeProgress(allObjects)} />
      </section>
      <div className="progress-lists">
        <h4>各个域</h4>
        {topRegions.map(({ id, contains }) => (
          <div key={id}>
            <ScopeRow id={id} choose={choose} />
            {contains && <div className="progress-nested">{contains.map((c) => <ScopeRow key={c} id={c} choose={choose} />)}</div>}
          </div>
        ))}
      </div>
    </>
  )
}

function ScopeView({ id, choose }) {
  const scope = scopeList.find((s) => s.id === id)
  const grouped = new Set((scope.groups ?? []).flatMap(({ nodes }) => nodes))
  const loose = scope.nodes.filter((node) => !grouped.has(node))
  return (
    <>
      <section className="progress-head">
        <h3>{scope.name}</h3>
        <Summary progress={scopeProgress(objectsIn(id))} />
      </section>
      <div className="progress-lists">
        {scope.contains && <>
          <h4>包含的域</h4>
          {scope.contains.map((c) => <ScopeRow key={c} id={c} choose={choose} />)}
        </>}
        {loose.length > 0 && <>
          <h4>组件</h4>
          {loose.map((node) => <ObjectRow key={node} id={node} choose={choose} />)}
        </>}
        {(scope.groups ?? []).map((g) => (
          <div key={g.id}>
            <h4>
              <button type="button" className="progress-link" onClick={() => choose(g.id)}>{g.name}</button>
              <span>{scopeProgress(objectsIn(g.id)).percent}%</span>
            </h4>
            {g.nodes.map((node) => <ObjectRow key={node} id={node} choose={choose} />)}
          </div>
        ))}
      </div>
    </>
  )
}

function ObjectView({ id, active, setActive }) {
  const { sections, ...progress } = objects[id]
  const related = connections.filter(({ from, to }) => covers(new Set([id]), from) || covers(new Set([id]), to))
  return (
    <>
      <section className="progress-head">
        <h3>{modules[id].name}</h3>
        <span className="progress-kind">{modules[id].kind}</span>
        <Summary progress={progress} />
      </section>
      <div className="progress-lists">
        {sections.map(([title, items]) => {
          const part = scopeProgressOf(items)
          return (
            <section key={title} className="progress-section">
              <h4><span>{title}</span><span>{part}%</span></h4>
              <ul>
                {items.map(([name, status, note]) => (
                  <li key={name} data-status={status}>
                    <div className="progress-row"><span>{name}</span><Badge status={status} /></div>
                    {note && <small>{note}</small>}
                  </li>
                ))}
              </ul>
            </section>
          )
        })}
        <section className="progress-section">
          <h4><span>关联关系</span><span>{related.length} 条</span></h4>
          {related.map((relation) => {
            const r = relations[relation.id]
            return (
              <button type="button" key={relation.id} className="progress-item" aria-pressed={active?.id === relation.id}
                onClick={() => setActive(relation)}>
                <div className="progress-row">
                  <strong>{places[relation.from].name} → {places[relation.to].name}</strong>
                  <Badge status={r.status} />
                </div>
                <span>{relation.verb}</span>
                {active?.id === relation.id && <dl className="progress-detail">
                  {r.done && <><dt>已有</dt><dd>{r.done}</dd></>}
                  {r.gap && <><dt>缺口</dt><dd>{r.gap}</dd></>}
                </dl>}
              </button>
            )
          })}
        </section>
      </div>
    </>
  )
}

function scopeProgressOf(items) {
  const score = items.reduce((n, [, status]) => n + statuses[status].weight, 0)
  return Math.round((score / items.length) * 100)
}

function ProgressPanel({ scope, choose, active, setActive }) {
  const crumbs = scope === 'all' ? [] : [...trail(scope), scope]
  return (
    <aside className="progress" aria-label="实现进度">
      <header className="panel-header">
        <div><h2>实现进度</h2><span>截至 {asOf}</span></div>
      </header>
      <p className="progress-basis">依据：{basis}</p>
      <nav className="progress-trail" aria-label="所在位置">
        <button type="button" onClick={() => choose('all')} disabled={scope === 'all'}>全部</button>
        {crumbs.map((id) => (
          <span key={id}>
            <span aria-hidden="true">›</span>
            <button type="button" onClick={() => choose(id)} disabled={id === scope}>{places[id]?.name ?? scopeList.find((s) => s.id === id).name}</button>
          </span>
        ))}
      </nav>
      {scope === 'all' ? <Overview choose={choose} />
        : modules[scope] ? <ObjectView key={scope} id={scope} active={active} setActive={setActive} />
          : <ScopeView key={scope} id={scope} choose={choose} />}
    </aside>
  )
}

// The architecture space with how far the code is along it: every domain and object shows its progress,
// and the panel opens a domain into its objects, and an object into its items.
export function ProjectApp() {
  const [scope, setScope] = useState('all')
  const [active, setActive] = useState(null)
  const choose = useCallback((value) => {
    setScope(value)
    setActive(null)
  }, [])
  return (
    <main>
      <header className="page-header">
        <h1>系统架构图 · 实现进度</h1>
        <div className="page-actions"><a href="/">返回架构图</a></div>
      </header>
      <div className="workspace">
        <ArchitectureScene scope={scope} relation={active} onSelect={choose} onClear={() => setActive(null)} progress={sceneProgress} />
        <div className="side progress-side">
          <ProgressPanel scope={scope} choose={choose} active={active} setActive={setActive} />
        </div>
      </div>
    </main>
  )
}
