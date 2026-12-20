import { useEffect, useRef, useState } from 'react'
import * as THREE from 'three'
import { OrbitControls } from 'three/addons/controls/OrbitControls.js'
import { CSS2DObject, CSS2DRenderer } from 'three/addons/renderers/CSS2DRenderer.js'
import { groups, modules, modulesInScope, places, regions, relationshipTypes, scopes } from './map'

const anchors = new Set(['7', '9', '22', '32', '36', '49', '52', '53', '57', '58'])
const wideNodes = new Set(['32', '36', '57', '53'])
const containerScopes = { 7: 'agents', 9: 'knowledge', 22: 'components' }
const black = '#252522'
const yellow = '#ffe600'

function slab(parent, { width, height, depth, color, line, position }) {
  const geometry = new THREE.BoxGeometry(width, height, depth)
  const solid = new THREE.Mesh(geometry, new THREE.MeshBasicMaterial({ color }))
  solid.position.set(...position)
  parent.add(solid)
  const border = new THREE.LineSegments(
    new THREE.EdgesGeometry(geometry),
    new THREE.LineBasicMaterial({ color: line, transparent: true, opacity: 0.75 }),
  )
  solid.add(border)
  return { solid, border }
}

function dispose(group) {
  group.traverse((object) => {
    object.geometry?.dispose()
    object.material?.dispose()
  })
  group.clear()
}

// A label's progress, when the scene shows how far the code is along the architecture (see Progress.jsx).
function addProgress(tag, percent) {
  const meter = document.createElement('span')
  meter.className = 'scene-progress'
  meter.style.setProperty('--percent', `${percent}%`)
  meter.textContent = `${percent}%`
  tag.append(meter)
}

// The details a selected object's label opens into: [label, value] rows.
function detailOf(rows) {
  const box = document.createElement('span')
  box.className = 'scene-detail'
  for (const [label, value] of rows) {
    const row = document.createElement('span')
    const name = document.createElement('span')
    name.textContent = label
    const amount = document.createElement('b')
    amount.textContent = value
    row.append(name, amount)
    box.append(row)
  }
  return box
}

// progress, when given, says how far each object and domain is: progress.object(id) and progress.scope(id)
// return a percentage, which its label shows, progress.detail(id) the rows a selected object's label opens
// into, and progress.extra objects the architecture does not have yet, by id, each placed like an object
// of map.js.
function mountScene(host, onSelect, progress) {
  const extra = progress?.extra ?? {}
  const nodes = { ...modules, ...extra }
  const placeOf = (id) => places[id] ?? extra[id]
  const renderer = new THREE.WebGLRenderer({ antialias: true, alpha: false })
  renderer.setPixelRatio(Math.min(window.devicePixelRatio, 2))
  renderer.domElement.setAttribute('aria-label', '可旋转的 3D 架构视图')
  const labels = new CSS2DRenderer()
  labels.domElement.className = 'scene-labels'
  host.append(renderer.domElement, labels.domElement)
  const scene = new THREE.Scene()
  scene.background = new THREE.Color('#141414')
  const camera = new THREE.OrthographicCamera(-15, 15, 12, -12, 0.1, 140)
  const controls = new OrbitControls(camera, renderer.domElement)
  controls.minZoom = 0.55
  controls.maxZoom = 3
  controls.maxPolarAngle = Math.PI * 0.48
  const render = () => {
    renderer.render(scene, camera)
    labels.render(scene, camera)
  }
  controls.addEventListener('change', render)

  const grid = new THREE.GridHelper(38, 38, '#47433a', '#2d2c28')
  grid.position.y = -0.38
  scene.add(grid)

  const decks = new Map()
  const targets = new Map()
  for (const { id, name, nodes, contains, deck } of regions) {
    if (!deck) continue
    const [x, y, z, width, depth] = deck
    const outer = Boolean(contains)
    const view = slab(scene, { width, height: outer ? 0.18 : 0.22, depth, color: outer ? '#1b1b18' : '#24231b', line: '#635b31', position: [x, y, z] })
    decks.set(id, view)
    targets.set(view.solid, id)
    // A domain with no container object of its own is named on its deck.
    if (nodes.some((node) => node in containerScopes)) continue
    const tag = document.createElement('button')
    tag.type = 'button'
    tag.className = 'scene-layer'
    tag.textContent = name
    if (progress) addProgress(tag, progress.scope(id))
    tag.addEventListener('click', () => onSelect(id))
    const domain = new CSS2DObject(tag)
    domain.position.set(x - width / 2 + 1.1, 0.22, z + depth / 2 - 0.35)
    scene.add(domain)
  }
  for (const { id, name, deck } of groups) {
    if (!deck) continue
    const [x, y, z, width, depth] = deck
    const view = slab(scene, { width, height: 0.015, depth, color: '#34301c', line: '#85723d', position: [x, y, z] })
    decks.set(id, view)
    targets.set(view.solid, id)
    if (id === 'task-agents' || id === 'semantic-organization') continue
    const tag = document.createElement('button')
    tag.type = 'button'
    tag.className = 'scene-layer'
    tag.textContent = name
    if (progress) addProgress(tag, progress.scope(id))
    tag.addEventListener('click', () => onSelect(id))
    const layer = new CSS2DObject(tag)
    layer.position.set(x + width / 3, 0.22, z + depth / 2 - 0.3)
    scene.add(layer)
  }

  const nodeViews = new Map()
  for (const module of Object.values(nodes)) {
    const isAnchor = anchors.has(module.id)
    const isComponent = module.kind === '组件对象'
    const width = isComponent ? 1.72 : wideNodes.has(module.id) ? 3.45 : isAnchor ? 2.75 : 2.25
    const target = containerScopes[module.id] ?? module.id
    const { solid, border } = slab(scene, {
      width, height: isAnchor ? 0.42 : 0.29, depth: isAnchor ? 1.15 : 0.9,
      color: black, line: '#74705e', position: module.position,
    })
    targets.set(solid, target)
    const button = document.createElement('button')
    button.type = 'button'
    button.dataset.node = module.id
    button.className = 'scene-node'
    button.textContent = module.name
    // A container object stands for its domain, and shows the domain's progress.
    if (progress) addProgress(button, target === module.id ? progress.object(module.id) : progress.scope(target))
    button.addEventListener('click', () => onSelect(target))
    const label = new CSS2DObject(button)
    label.position.set(0, isAnchor ? 0.71 : 0.46, 0)
    solid.add(label)
    nodeViews.set(module.id, { solid, border, button, label })
  }

  const edge = new THREE.Group()
  scene.add(edge)
  const tag = document.createElement('span')
  tag.className = 'scene-relation'
  const tagObject = new CSS2DObject(tag)
  scene.add(tagObject)

  const ray = new THREE.Raycaster()
  const pointer = new THREE.Vector2()
  const pickable = [...targets.keys()]
  const canvas = renderer.domElement
  let down = null
  canvas.addEventListener('pointerdown', (event) => {
    down = event.isPrimary && event.button === 0 ? { x: event.clientX, y: event.clientY } : null
  })
  canvas.addEventListener('pointermove', (event) => {
    if (down && Math.hypot(down.x - event.clientX, down.y - event.clientY) > 5) down = null
  })
  canvas.addEventListener('pointercancel', () => { down = null })
  canvas.addEventListener('pointerup', (event) => {
    if (!down) return
    down = null
    const { left, top, width, height } = canvas.getBoundingClientRect()
    pointer.set((event.clientX - left) / width * 2 - 1, 1 - (event.clientY - top) / height * 2)
    ray.setFromCamera(pointer, camera)
    const [hit] = ray.intersectObjects(pickable, false)
    if (hit) onSelect(targets.get(hit.object))
  })

  // A pulse runs along the highlighted relation, so a run reads as something flowing through it.
  const still = window.matchMedia('(prefers-reduced-motion: reduce)').matches
  let flow = null
  let frame = 0
  function animate(time) {
    flow.pulse.position.copy(flow.curve.getPoint((time / 1500) % 1))
    render()
    frame = requestAnimationFrame(animate)
  }

  function setSelection(scope, relation) {
    cancelAnimationFrame(frame)
    flow = null
    const relevant = modulesInScope(scope)
    const endpoints = new Set(relation ? [relation.from, relation.to] : [])
    const compareRuntimes = ['all', 'agents', 'knowledge'].includes(scope)
    for (const [id, { solid, border, button, label }] of nodeViews) {
      const endpoint = endpoints.has(id)
      const isRuntimeModule = nodes[id].region === 'agents' || nodes[id].region === 'knowledge'
      const isComponent = nodes[id].kind === '组件对象'
      // Showing progress, every object stays labelled, so a neighbour can be chosen where the view has moved to.
      const visible = Boolean(progress) || endpoint || relevant?.has(id) || anchors.has(id) || isComponent || (compareRuntimes && isRuntimeModule)
      label.visible = visible
      button.tabIndex = visible ? 0 : -1
      button.classList.toggle('endpoint', endpoint)
      button.classList.toggle('scoped', Boolean(relevant?.has(id)))
      solid.material.color.set(endpoint ? '#8a751b' : relevant?.has(id) ? '#3a3320' : black)
      border.material.color.set(endpoint ? yellow : relevant?.has(id) ? '#b8a348' : '#74705e')
      if (progress) {
        button.querySelector('.scene-detail')?.remove()
        if (id === scope) button.append(detailOf(progress.detail(id)))
      }
    }
    for (const [id, { solid, border }] of decks) {
      const active = scope === id || endpoints.has(id)
      const { contains } = scopes.find((scope) => scope.id === id)
      const sublayer = groups.some((group) => group.id === id)
      solid.material.color.set(active ? (contains ? '#38330f' : '#504717') : sublayer ? '#34301c' : contains ? '#1b1b18' : '#24231b')
      border.material.color.set(active ? yellow : '#635b31')
    }

    dispose(edge)
    tagObject.visible = Boolean(relation)
    if (relation) {
      const start = new THREE.Vector3(...places[relation.from].position)
      const finish = new THREE.Vector3(...places[relation.to].position)
      const span = start.distanceTo(finish)
      const color = relationshipTypes[relation.type].color
      start.y += 0.27
      finish.y += 0.27
      const center = start.clone().lerp(finish, 0.5)
      center.y += Math.min(1.35, span * 0.2)
      const curve = new THREE.QuadraticBezierCurve3(start, center, finish)
      edge.add(new THREE.Mesh(new THREE.TubeGeometry(curve, 32, 0.035, 6),
        new THREE.MeshBasicMaterial({ color })))
      const direction = curve.getTangent(0.91).normalize()
      const arrow = new THREE.Mesh(new THREE.ConeGeometry(0.13, 0.34, 9), new THREE.MeshBasicMaterial({ color }))
      arrow.position.copy(curve.getPoint(0.91))
      arrow.quaternion.setFromUnitVectors(new THREE.Vector3(0, 1, 0), direction)
      edge.add(arrow)
      if (!still) {
        const pulse = new THREE.Mesh(new THREE.SphereGeometry(0.12, 12, 8), new THREE.MeshBasicMaterial({ color: '#fffbe0' }))
        edge.add(pulse)
        flow = { curve, pulse }
        frame = requestAnimationFrame(animate)
      }
      const verb = relation.read ? 'Task Agents 读取知识' : relation.verb
      // A caption, as a run step gives, says what passes along the relation this time.
      tag.textContent = relation.caption ?? (relation.action ? `action · ${relation.action.name} · ${verb}` : verb)
      tag.style.setProperty('--relation-color', color)
      tagObject.position.copy(curve.getPoint(0.47))
      tagObject.position.y += 0.58
    }
    render()
  }

  function setView(view, scope, relation) {
    const top = view === 'top'
    const focus = view === 'focus'
    const target = new THREE.Vector3(-1.1, 0, 0.1)
    let zoom = 1
    if (focus) {
      const ids = relation ? [relation.from, relation.to] : [...(modulesInScope(scope) ?? [])]
      if (ids.length) {
        const box = new THREE.Box3().setFromPoints(ids.map((id) => new THREE.Vector3(...placeOf(id).position)))
        box.getCenter(target)
        zoom = Math.min(2, 19 / (box.getSize(new THREE.Vector3()).length() + 6))
      }
    }
    controls.target.copy(target)
    camera.position.copy(target).add(top ? new THREE.Vector3(0, 26, 0.01) : new THREE.Vector3(6, 14, 23))
    camera.zoom = zoom
    camera.updateProjectionMatrix()
    controls.update()
    render()
  }

  const resize = new ResizeObserver(() => {
    const width = host.clientWidth
    const height = host.clientHeight
    if (!width || !height) return
    const aspect = width / height
    const span = Math.max(11, 14.5 / aspect)
    camera.left = -span * aspect
    camera.right = span * aspect
    camera.top = span
    camera.bottom = -span
    camera.updateProjectionMatrix()
    renderer.setSize(width, height)
    labels.setSize(width, height)
    render()
  })
  resize.observe(host)

  return {
    setSelection,
    setView,
    destroy() {
      cancelAnimationFrame(frame)
      resize.disconnect()
      controls.dispose()
      dispose(scene)
      renderer.dispose()
      renderer.domElement.remove()
      labels.domElement.remove()
    },
  }
}

export function ArchitectureScene({ scope, relation, onSelect, onClear, progress }) {
  const host = useRef(null)
  const scene = useRef(null)
  const [available, setAvailable] = useState(true)

  useEffect(() => {
    try {
      scene.current = mountScene(host.current, onSelect, progress)
      scene.current.setView('overview', 'all', null)
    } catch {
      setAvailable(false)
    }
    return () => {
      scene.current?.destroy()
      scene.current = null
    }
  }, [onSelect, progress])

  useEffect(() => {
    scene.current?.setSelection(scope, relation)
    // Showing progress, the view moves to what is chosen, so its details can be read there.
    if (progress) scene.current?.setView(scope === 'all' && !relation ? 'overview' : 'focus', scope, relation)
  }, [scope, relation, progress])

  return (
    <section className="viewport" aria-label="3D 架构场景">
      <div className="viewport-toolbar">
        <strong>架构空间</strong>
        {available && <div className="view-actions">
          <button type="button" onClick={() => scene.current?.setView('overview', scope, relation)}>总览</button>
          <button type="button" onClick={() => scene.current?.setView('top', scope, relation)}>俯视</button>
          <button type="button" onClick={() => scene.current?.setView('focus', scope, relation)}>聚焦关系</button>
        </div>}
      </div>
      <div className="scene-stage" ref={host} />
      {!available && <p className="scene-fallback">此浏览器未能启动 WebGL。仍可在关系列表逐条查看架构关系。</p>}
      <div className="viewport-footer">
        <span>{available ? '拖动旋转 · 滚轮缩放 · 右键平移' : '关系浏览可用'}</span>
        {relation && <button type="button" onClick={onClear}>清除场景高亮</button>}
      </div>
    </section>
  )
}
