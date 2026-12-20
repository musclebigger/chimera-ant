import { useCallback, useEffect, useRef, useState } from 'react'
import { createRoot } from 'react-dom/client'
import { ArchitectureScene } from './ArchitectureScene'
import { SandboxPanel } from './Sandbox'
import { ProjectApp } from './Progress.jsx'
import { tasks } from './tasks'
import { connections, covers, markersOf, modules, modulesInScope, places, regions, relationshipTypes, requiredParams, scopes } from './map'
import './style.css'

const groups = Object.keys(relationshipTypes)
const overviewOrder = ['30', '33', '68', '43', '70', '54', '55', '46', '18', '16']

function RelationTitle({ relation }) {
  const [from, to] = relation.read ? [relation.to, relation.from] : [relation.from, relation.to]
  return (
    <div className="relation-sentence">
      <strong>{places[from].name}</strong>
      <span>
        {relation.action && <em className="action-mark">action · {relation.action.name}</em>}
        {relation.verb}<span aria-hidden="true"> →</span>
      </span>
      <strong>{places[to].name}</strong>
    </div>
  )
}

function Markers({ id, choose }) {
  const { actions, links, comesFrom } = markersOf(id)
  const object = (other) => <button type="button" onClick={() => choose(other)}>{places[other].name}</button>
  const role = ({ relation, other, outgoing }) => (
    <li key={relation.id}>
      <span>{outgoing ? '→' : '←'}</span>{object(other)}<span>{relation.verb}</span>
    </li>
  )
  return (
    <dl className="markers" aria-label="对象标记">
      <dt>action</dt>
      <dd>{actions.length ? <ul>{actions.map((entry) => (
        <li key={entry.relation.id}>
          <em className="action-mark">{entry.relation.action.name}</em>
          <span>{entry.outgoing ? '作用于' : '由'}</span>{object(entry.other)}<span>{entry.outgoing ? '' : '发起'}</span>
        </li>
      ))}</ul> : <span className="marker-empty">无</span>}</dd>
      <dt>linked</dt>
      <dd>{links.length ? <ul>{links.map(role)}</ul> : <span className="marker-empty">无</span>}</dd>
      <dt>comes from</dt>
      <dd>{comesFrom.length ? <ul>{comesFrom.map((other) => <li key={other}>{object(other)}</li>)}</ul>
        : <span className="marker-empty">架构未定义来源</span>}</dd>
    </dl>
  )
}

function RequiredParams() {
  return (
    <section className="required-params" aria-label="组装必填参数">
      <h3>组装必填参数</h3>
      {requiredParams.map(({ agent, params }) => (
        <div key={agent}>
          <h4>{agent}</h4>
          <dl>{params.map(([name, meaning, example]) => (
            <div key={name}>
              <dt>{name}<span>必填</span></dt>
              <dd>{meaning}<em>例：{example}</em></dd>
            </div>
          ))}</dl>
        </div>
      ))}
    </section>
  )
}

function RelationshipPanel({ scope, setScope, active, setActive }) {
  const [type, setType] = useState('all')
  const [direction, setDirection] = useState('both')
  const scopedIds = modulesInScope(scope)
  const selectedModule = modules[scope]
  const selectedScope = scopes.find(({ id }) => id === scope)
  const relations = connections.filter(({ from, to, type: relationType }) => {
    if (type !== 'all' && relationType !== type) return false
    if (!scopedIds) return true
    return (direction !== 'in' && covers(scopedIds, from)) || (direction !== 'out' && covers(scopedIds, to))
  })

  function chooseScope(value) {
    setScope(value)
    setType('all')
    setDirection('both')
  }

  return (
    <aside className="relationships" aria-label="架构关系">
      <header className="panel-header">
        <div><h2>架构关系</h2><span>{relations.length} 条匹配 · {connections.length} 条关系</span></div>
        <label className="scope-control">
          <span>查看对象</span>
          <select value={scope} onChange={(event) => chooseScope(event.target.value)}>
            <option value="all">全局关系</option>
            <optgroup label="架构范围">
              {scopes.map(({ id, name }) => <option key={id} value={id}>{name}</option>)}
            </optgroup>
            {regions.filter(({ nodes }) => nodes.length).map(({ id, name, nodes }) => <optgroup key={id} label={`${name} 内的对象`}>
              {nodes.map((node) => <option key={node} value={node}>{modules[node].name}</option>)}
            </optgroup>)}
          </select>
        </label>
      </header>

      {selectedModule?.detail && <p className="node-description">{selectedModule.detail}</p>}
      {selectedModule && <Markers id={scope} choose={chooseScope} />}
      {(scope === 'components' || scope === '22') && <RequiredParams />}
      {selectedScope?.contains && (
        <div className="structure" aria-label="包含的域">
          <div className="structure-group">
            {selectedScope.contains.map((id) => <button key={id} className="structure-heading" type="button" onClick={() => chooseScope(id)}>{scopes.find((s) => s.id === id).name}</button>)}
            {selectedScope.nodes.length > 0 && <div className="structure-objects">
              {selectedScope.nodes.map((id) => <button key={id} type="button" onClick={() => chooseScope(id)}>{modules[id].name}</button>)}
            </div>}
          </div>
        </div>
      )}
      {selectedScope?.groups && (
        <div className="structure" aria-label="内部分类">
          {selectedScope.groups.map((group) => <div className="structure-group" key={group.id}>
            <button className="structure-heading" type="button" onClick={() => chooseScope(group.id)}>{group.name}</button>
            <div className="structure-objects">
              {group.nodes.map((id) => <button key={id} type="button" onClick={() => chooseScope(id)}>{modules[id].name}</button>)}
            </div>
          </div>)}
        </div>
      )}

      <div className="relation-filters">
        <label><span>关系类型</span><select value={type} onChange={(event) => {
          setType(event.target.value)
          setActive(null)
        }}>
          <option value="all">全部类型</option>
          {groups.map((key) => <option key={key} value={key}>{relationshipTypes[key].label}</option>)}
        </select></label>
        <label><span>方向</span><select value={direction} disabled={scope === 'all'} onChange={(event) => {
          setDirection(event.target.value)
          setActive(null)
        }}>
          <option value="both">全部方向</option>
          <option value="in">指向所选对象</option>
          <option value="out">从所选对象发出</option>
        </select></label>
      </div>

      {active && <section className="active-relation" aria-label="当前关系">
        <span className="relation-category">{relationshipTypes[active.type].label}{active.action && ' · action'}</span>
        <RelationTitle relation={active} />
        <p>{active.detail}</p>
        {active.read && <p className="read-direction">知识方向：Knowledge Runtime → Task Agents</p>}
        {active.probe && <p className="read-direction">探针：只记录，不干扰</p>}
        {active.tasks && <ul className="task-types" aria-label="任务类型">
          {active.tasks.map(({ name, detail }) => <li key={name}><strong>{name}</strong><span>{detail}</span></li>)}
        </ul>}
        <div className="relation-endpoints">
          <button type="button" onClick={() => chooseScope(active.from)}>查看起点</button>
          <button type="button" onClick={() => chooseScope(active.to)}>查看终点</button>
        </div>
      </section>}

      <div className="relation-results">
        {relations.length === 0 && <p className="empty-relations">该范围内没有符合条件的架构关系。</p>}
        {groups.map((group) => {
          const entries = relations.filter(({ type }) => type === group)
          if (!entries.length) return null
          if (scope === 'knowledge') entries.sort((a, b) => overviewOrder.indexOf(a.id) - overviewOrder.indexOf(b.id))
          return (
            <section className="relation-group" key={group} aria-label={relationshipTypes[group].label}>
              <h3>{relationshipTypes[group].label}</h3>
              {entries.map((relation) => (
                <button type="button" key={relation.id} className="relation-item" data-relation={relation.id}
                  aria-pressed={active?.id === relation.id} onClick={() => setActive(relation)}>
                  <RelationTitle relation={relation} />
                </button>
              ))}
            </section>
          )
        })}
      </div>
    </aside>
  )
}

function TaskMenu({ onChoose }) {
  const [open, setOpen] = useState(false)
  const menu = useRef(null)
  useEffect(() => {
    if (!open) return undefined
    const close = (event) => {
      if (event.type === 'keydown' ? event.key === 'Escape' : !menu.current.contains(event.target)) setOpen(false)
    }
    document.addEventListener('pointerdown', close)
    document.addEventListener('keydown', close)
    return () => {
      document.removeEventListener('pointerdown', close)
      document.removeEventListener('keydown', close)
    }
  }, [open])
  return (
    <div className="task-menu" ref={menu}>
      <button type="button" aria-expanded={open} aria-haspopup="true" onClick={() => setOpen(!open)}>
        任务样例 <span aria-hidden="true">▾</span>
      </button>
      {open && <ul>
        {tasks.map((task) => <li key={task.id}><button type="button" onClick={() => { setOpen(false); onChoose(task.id) }}>
          <span className="task-type">{task.type}</span>{task.title}
        </button></li>)}
      </ul>}
    </div>
  )
}

function App() {
  const [scope, setScope] = useState('knowledge')
  const [active, setActive] = useState(() => connections.find(({ id }) => id === '30'))
  const [tab, setTab] = useState('relations')
  const [taskId, setTaskId] = useState(tasks[0].id)
  const selectScope = useCallback((value) => {
    setScope(value)
    setActive(value === '48' ? connections.find(({ id }) => id === '55') : null)
  }, [])
  const startRun = useCallback(() => setScope('all'), [])
  const task = tasks.find(({ id }) => id === taskId)
  return (
    <main>
      <header className="page-header">
        <h1>系统架构图</h1>
        <div className="page-actions">
          <TaskMenu onChoose={(id) => { setTaskId(id); setTab('sandbox') }} />
        </div>
      </header>
      <div className="workspace">
        <ArchitectureScene scope={scope} relation={active} onSelect={selectScope} onClear={() => setActive(null)} />
        <div className="side">
          <div className="side-tabs" role="tablist" aria-label="右侧面板">
            <button type="button" role="tab" aria-selected={tab === 'relations'} onClick={() => setTab('relations')}>架构关系</button>
            <button type="button" role="tab" aria-selected={tab === 'sandbox'} onClick={() => setTab('sandbox')}>任务沙盘</button>
          </div>
          <div className="side-panel" hidden={tab !== 'relations'}>
            <RelationshipPanel key={scope} scope={scope} setScope={selectScope} active={active} setActive={setActive} />
          </div>
          {/* Kept mounted while hidden, so a run keeps its place when the other tab is open. */}
          <div className="side-panel" hidden={tab !== 'sandbox'}>
            <SandboxPanel key={task.id} task={task} onStep={setActive} onStart={startRun} />
          </div>
        </div>
      </div>
    </main>
  )
}

// /project shows the same architecture with how far the code is along it (see Progress.jsx).
const project = window.location.pathname.replace(/\/+$/, '') === '/project'
createRoot(document.getElementById('root')).render(project ? <ProjectApp /> : <App />)
