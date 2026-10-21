import { Maximize, Minus, Plus, RotateCcw, Server } from 'lucide-react'
import { useEffect, useId, useRef, useState, type PointerEvent } from 'react'
import { Link } from 'react-router-dom'
import type { LinkDto, LinkMatrixDto } from '@shared/api/types'
import { getBase } from '@shared/api/source'
import { runtimeStatusLabel, RuntimeStatusChip } from '@shared/nodes'
import { Chip, Empty } from '@shared/ui'

type Point = { x: number; y: number }
type View = Point & { scale: number }
type Positions = Record<string, Point>
type Drag = { pointer: number; origin: Point; start: Point; node?: string }
const WIDTH = 216
const HEIGHT = 108
const keyOf = (link: LinkDto) => `${link.dialer_id}/${link.listener_id}`
const clampScale = (scale: number) => Math.max(0.25, Math.min(2, scale))

function labelOf(link: LinkDto) {
  if (!link.linked) return '已关闭'
  if (link.connected) return '已连接'
  const states: Record<string, string> = {
    waiting_report: '等待上报', control_connecting: '控制连接中', control_down: '控制连接断开',
    task_connecting: 'QUIC 连接中', task_retrying: 'QUIC 重试中',
    dialer_unavailable: '来源不可用', listener_unavailable: '目标不可用',
  }
  return states[link.connection_state] ?? '连接中'
}

function readPositions(key: string): Positions {
  try {
    const saved: unknown = JSON.parse(localStorage.getItem(key) ?? '{}')
    if (!saved || typeof saved !== 'object' || Array.isArray(saved)) return {}
    return Object.fromEntries(Object.entries(saved).filter(([, p]) => p && typeof p === 'object' && Number.isFinite(p.x) && Number.isFinite(p.y)))
  } catch {
    return {}
  }
}

export function LinkBoard({ data, busy, onSet, onRetry }: {
  data: LinkMatrixDto
  busy: boolean
  onSet: (link: LinkDto, enabled: boolean | null) => Promise<void>
  onRetry: (link: LinkDto) => Promise<void>
}) {
  const storageKey = `moshiro.link-board:${getBase() || window.location.origin}`
  const [positions, setPositions] = useState<Positions>(() => readPositions(storageKey))
  const [view, setView] = useState<View>({ x: 0, y: 0, scale: 1 })
  const [size, setSize] = useState({ width: 0, height: 0 })
  const [selected, setSelected] = useState<string | null>(null)
  const [dragging, setDragging] = useState(false)
  const viewport = useRef<HTMLDivElement>(null)
  const drag = useRef<Drag | null>(null)
  const initialized = useRef(false)
  const marker = useId().replaceAll(':', '')
  const nodes = data.nodes
  const focused = data.items.find((link) => keyOf(link) === selected)
  const nodeIds = nodes.map((node) => node.id).join(',')

  function pointOf(id: string, layout = positions): Point {
    if (layout[id]) return layout[id]
    const index = nodes.findIndex((node) => node.id === id)
    const angle = Math.PI + index * Math.PI * 2 / Math.max(1, nodes.length)
    const radius = nodes.length > 1 ? Math.max(250, nodes.length * 45) : 0
    return { x: Math.cos(angle) * radius - WIDTH / 2, y: Math.sin(angle) * radius - HEIGHT / 2 }
  }

  function fit(layout = positions) {
    if (!nodes.length || !size.width || !size.height) return
    const points = nodes.map((node) => pointOf(node.id, layout))
    const left = Math.min(...points.map((p) => p.x)) - 64
    const top = Math.min(...points.map((p) => p.y)) - 88
    const width = Math.max(...points.map((p) => p.x + WIDTH)) + 64 - left
    const height = Math.max(...points.map((p) => p.y + HEIGHT)) + 88 - top
    const scale = Math.min(1, clampScale(Math.min(size.width / width, size.height / height)))
    setView({ x: (size.width - width * scale) / 2 - left * scale, y: (size.height - height * scale) / 2 - top * scale, scale })
  }

  useEffect(() => {
    const element = viewport.current
    if (!element) return
    const observer = new ResizeObserver(([entry]) => setSize({ width: entry.contentRect.width, height: entry.contentRect.height }))
    observer.observe(element)
    return () => observer.disconnect()
  }, [])

  useEffect(() => {
    if (!initialized.current && size.width && size.height && nodes.length) {
      fit()
      initialized.current = true
    }
  }, [size.width, size.height, nodeIds])

  useEffect(() => {
    const timer = window.setTimeout(() => {
      try { localStorage.setItem(storageKey, JSON.stringify(positions)) } catch { /* 浏览器禁用存储时继续使用当前布局。 */ }
    }, 250)
    return () => window.clearTimeout(timer)
  }, [positions, storageKey])

  useEffect(() => {
    const element = viewport.current
    if (!element) return
    const wheel = (event: WheelEvent) => {
      event.preventDefault()
      if (drag.current) return
      const rect = element.getBoundingClientRect()
      const x = event.clientX - rect.left
      const y = event.clientY - rect.top
      setView((current) => {
        const scale = clampScale(current.scale * Math.exp(-event.deltaY * 0.0015))
        const ratio = scale / current.scale
        return { x: x - (x - current.x) * ratio, y: y - (y - current.y) * ratio, scale }
      })
    }
    element.addEventListener('wheel', wheel, { passive: false })
    return () => element.removeEventListener('wheel', wheel)
  }, [])

  function start(event: PointerEvent, node?: string) {
    if (event.button !== 0 || drag.current || (event.target as Element).closest('a, button, [data-edge]')) return
    event.stopPropagation()
    event.preventDefault()
    viewport.current?.setPointerCapture(event.pointerId)
    drag.current = { pointer: event.pointerId, origin: { x: event.clientX, y: event.clientY }, start: node ? pointOf(node) : view, node }
    setDragging(true)
  }

  function move(event: PointerEvent) {
    const current = drag.current
    if (!current || current.pointer !== event.pointerId) return
    const x = event.clientX - current.origin.x
    const y = event.clientY - current.origin.y
    if (current.node) {
      setPositions((layout) => ({ ...layout, [current.node!]: { x: current.start.x + x / view.scale, y: current.start.y + y / view.scale } }))
    } else {
      setView((old) => ({ ...old, x: current.start.x + x, y: current.start.y + y }))
    }
  }

  function end(event: PointerEvent) {
    if (drag.current?.pointer !== event.pointerId) return
    drag.current = null
    setDragging(false)
    if (viewport.current?.hasPointerCapture(event.pointerId)) viewport.current.releasePointerCapture(event.pointerId)
  }

  function zoom(factor: number) {
    setView((current) => {
      const scale = clampScale(current.scale * factor)
      const ratio = scale / current.scale
      return { x: size.width / 2 - (size.width / 2 - current.x) * ratio, y: size.height / 2 - (size.height / 2 - current.y) * ratio, scale }
    })
  }

  return (
    <div className="link-board-layout">
      <section className="link-board" aria-label="Agent 节点画板">
        <div className="link-board-tools">
          <span className="muted">拖动节点排布 · 拖动空白平移 · 滚轮缩放</span>
          <div className="row">
            <button type="button" className="btn small" aria-label="缩小画板" onClick={() => zoom(1 / 1.2)}><Minus size={16} /></button>
            <span className="link-board-scale">{Math.round(view.scale * 100)}%</span>
            <button type="button" className="btn small" aria-label="放大画板" onClick={() => zoom(1.2)}><Plus size={16} /></button>
            <button type="button" className="btn small" title="显示全部节点" aria-label="显示全部节点" onClick={() => fit()}><Maximize size={16} /></button>
            <button type="button" className="btn small" onClick={() => { setPositions({}); fit({}) }}><RotateCcw size={14} />重置布局</button>
          </div>
        </div>
        <div ref={viewport} className={`link-board-viewport${dragging ? ' dragging' : ''}`} onPointerDown={(event) => start(event)} onPointerMove={move} onPointerUp={end} onPointerCancel={end} onLostPointerCapture={end}>
          {!nodes.length ? <div className="link-board-empty"><Empty>还没有已启用的 Agent，请先添加并启用节点。</Empty></div> : null}
          <div className="link-board-world" style={{ transform: `translate(${view.x}px, ${view.y}px) scale(${view.scale})` }}>
            <svg className="link-board-edges" width="1" height="1" aria-label="有向线路">
              <defs>{['connected', 'pending', 'disabled', 'selected'].map((tone) => <marker key={tone} id={`${marker}-${tone}`} markerWidth="8" markerHeight="8" refX="9" refY="5" viewBox="0 0 10 10" orient="auto"><path d="M 0 0 L 10 5 L 0 10 Z" className={`link-board-arrow ${tone}`} /></marker>)}</defs>
              {data.items.map((link) => {
                const source = pointOf(link.dialer_id)
                const target = pointOf(link.listener_id)
                const dx = target.x - source.x
                const dy = target.y - source.y
                const length = Math.hypot(dx, dy) || 1
                const ux = dx / length
                const uy = dy / length
                const margin = Math.min((WIDTH / 2 + 12) / Math.max(Math.abs(ux), 0.001), (HEIGHT / 2 + 12) / Math.max(Math.abs(uy), 0.001))
                const bend = 76
                const startX = source.x + WIDTH / 2 + ux * margin
                const startY = source.y + HEIGHT / 2 + uy * margin
                const endX = target.x + WIDTH / 2 - ux * margin
                const endY = target.y + HEIGHT / 2 - uy * margin
                const controlX = (startX + endX) / 2 - uy * bend
                const controlY = (startY + endY) / 2 + ux * bend
                const path = `M ${startX} ${startY} Q ${controlX} ${controlY} ${endX} ${endY}`
                const labelX = (startX + 2 * controlX + endX) / 4
                const labelY = (startY + 2 * controlY + endY) / 4
                const active = selected === keyOf(link)
                return (
                  <g key={keyOf(link)} data-edge className={`link-board-edge ${link.connected ? 'connected' : link.linked ? 'pending' : 'disabled'}${active ? ' selected' : ''}`} role="button" tabIndex={0} aria-label={`${link.dialer_name} → ${link.listener_name}：${labelOf(link)}`} aria-pressed={active} onClick={() => setSelected(keyOf(link))} onKeyDown={(event) => { if (event.key === 'Enter' || event.key === ' ') { event.preventDefault(); setSelected(keyOf(link)) } }}>
                    <title>{link.dialer_name} → {link.listener_name}：{labelOf(link)}</title>
                    <path className="link-board-edge-hit" d={path} />
                    <path className="link-board-edge-line" d={path} markerEnd={`url(#${marker}-${active ? 'selected' : link.connected ? 'connected' : link.linked ? 'pending' : 'disabled'})`} />
                    <g className="link-board-edge-label" transform={`translate(${labelX}, ${labelY})`}>
                      <rect x="-52" y="-13" width="104" height="26" rx="13" />
                      <text textAnchor="middle" dominantBaseline="central">{labelOf(link)}</text>
                    </g>
                  </g>
                )
              })}
            </svg>
            {nodes.map((node) => {
              const point = pointOf(node.id)
              const outgoing = data.items.filter((link) => link.dialer_id === node.id && link.connected).length
              const incoming = data.items.filter((link) => link.listener_id === node.id && link.connected).length
              return (
                <div key={node.id} className={`link-board-node${node.online ? '' : ' offline'}`} style={{ left: point.x, top: point.y }} tabIndex={0} role="group" aria-label={`${node.name} 节点，方向键移动`} onPointerDown={(event) => start(event, node.id)} onKeyDown={(event) => {
                  if (event.target !== event.currentTarget || !['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown'].includes(event.key)) return
                  event.preventDefault()
                  setPositions((layout) => ({ ...layout, [node.id]: { x: point.x + (event.key === 'ArrowRight' ? 20 : event.key === 'ArrowLeft' ? -20 : 0), y: point.y + (event.key === 'ArrowDown' ? 20 : event.key === 'ArrowUp' ? -20 : 0) } }))
                }}>
                  <div className="link-board-node-head"><Server size={18} /><strong title={node.name}>{node.name}</strong><Link to={`/agents/${encodeURIComponent(node.id)}`} className="link-board-detail">详情</Link></div>
                  <div className="row"><RuntimeStatusChip status={node.runtime_status} /><span className="faint">{node.online ? '在线' : '离线'}</span></div>
                  <div className="link-board-node-counts"><span>拨出 <b>{outgoing}</b></span><span>接入 <b>{incoming}</b></span><span>{node.listens ? '监听已开启' : '监听已关闭'}</span></div>
                </div>
              )
            })}
          </div>
          <div className="link-board-legend"><span className="connected">已连接</span><span className="pending">连接中</span><span className="disabled">已关闭</span></div>
        </div>
      </section>
      <aside className="link-board-inspector" aria-label="线路操作">
        <div className="card-title">线路详情</div>
        <select className="input" aria-label="选择线路" value={selected ?? ''} onChange={(event) => setSelected(event.target.value || null)}>
          <option value="">选择来源 → 目标</option>
          {data.items.map((link) => <option key={keyOf(link)} value={keyOf(link)}>{link.dialer_name} → {link.listener_name}</option>)}
        </select>
        {focused ? (
          <div className="stack">
            <div className="link-board-route"><Link to={`/agents/${focused.dialer_id}`}>{focused.dialer_name}</Link><span>→</span><Link to={`/agents/${focused.listener_id}`}>{focused.listener_name}</Link></div>
            <div className="row wrap"><Chip tone={focused.connected ? 'ok' : focused.linked ? 'warn' : ''}>{labelOf(focused)}</Chip><span className="muted">{focused.override == null ? '跟随自动' : '手动设置'}</span></div>
            <dl className="kv"><dt>来源节点</dt><dd>{runtimeStatusLabel(focused.dialer_runtime_status)}</dd><dt>目标节点</dt><dd>{runtimeStatusLabel(focused.listener_runtime_status)}</dd><dt>重试次数</dt><dd>{focused.retry_attempt}</dd></dl>
            {focused.connection_reason ? <p className="muted">{focused.connection_reason}</p> : null}
            {focused.last_error ? <p className="notice warn">{focused.last_error}</p> : null}
            {focused.retry_in_ms ? <p className="muted">约 {Math.ceil(focused.retry_in_ms / 1000)} 秒后重试</p> : null}
            <button type="button" className={`btn${focused.linked ? '' : ' primary'}`} disabled={busy} onClick={() => onSet(focused, !focused.linked)}>{focused.linked ? '关闭此方向' : '开启此方向'}</button>
            <button type="button" className="btn" disabled={busy || focused.override == null} onClick={() => onSet(focused, null)}>恢复自动</button>
            <button type="button" className="btn" disabled={busy} onClick={() => onRetry(focused)}>立即重试</button>
            <span className="faint">操作只影响当前方向。</span>
          </div>
        ) : <Empty>点击画板中的连线，查看状态或调整测量方向。</Empty>}
        <p className="link-board-storage faint">节点位置仅保存在当前浏览器。</p>
      </aside>
    </div>
  )
}
