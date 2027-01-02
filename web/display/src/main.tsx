import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { createRoot } from 'react-dom/client'
import { AnimatePresence, motion, MotionConfig } from 'motion/react'
import { applyTheme, initTheme, THEME_OPTIONS, type ThemePalette } from '@shared/theme'
import { MOTION_CONFIG, sectionMotion } from '@shared/motion'
import { formatBytesRate, formatRangeReadout, resolveTimeRange, type ProbeMetricKind, type TimeRange, type TimeSelection } from './charts'
import { DiagDetailView } from './components/DiagDetailView'
import { NodeCard } from './components/NodeCard'
import { NodeDetailView } from './components/NodeDetailView'
import { SessionLink } from './components/SessionLink'
import { SetupForm } from './components/SetupForm'
import { TaskDetailView } from './components/TaskDetailView'
import { backendTone, formatBytes } from './format'
import {
  computeFetchRange,
  isCacheValid,
  sliceDiagHistory,
  sliceNodeHistory,
  sliceTaskHistory,
  type CachedHistory,
} from './historyCache'
import { DisplayIcon } from './Icon'
import { useAppearanceVars } from './scene/appearance'
import { AppearancePanel } from './scene/AppearancePanel'
import { useBackgroundParallax } from './scene/parallax'
import { SnowCanvas } from './scene/weather'
import type {
  AgentsResponse,
  DiagHistoryResponse,
  DiagTasksResponse,
  NodeHistoryResponse,
  NodeMetricCategory,
  PublicProbeLightTick,
  Selection,
  TaskHistoryResponse,
  TasksResponse,
} from './types'
import './style.css'

const initialPalette = initTheme()

function App() {
  const bgRef = useRef<HTMLDivElement>(null)
  useBackgroundParallax(bgRef)
  useAppearanceVars()

  const [theme, setTheme] = useState<ThemePalette>(initialPalette)
  const [backendState, setBackendState] = useState('checking')
  const [backendLabel, setBackendLabel] = useState('检查中')
  const [agentsData, setAgentsData] = useState<AgentsResponse | null>(null)
  const [tasksData, setTasksData] = useState<TasksResponse | null>(null)
  const [diagTasksData, setDiagTasksData] = useState<DiagTasksResponse | null>(null)
  const [selection, setSelection] = useState<Selection>(null)
  const [refreshing, setRefreshing] = useState(false)

  const [timeSelection, setTimeSelection] = useState<TimeSelection>({ mode: 'recent', windowSec: 300 })
  const [refreshTick, setRefreshTick] = useState(0)
  const [nodeCategory, setNodeCategory] = useState<NodeMetricCategory>('cpu')
  const [probeMetric, setProbeMetric] = useState<ProbeMetricKind>('rtt')
  const [probeDir, setProbeDir] = useState('')
  const [probeFamily, setProbeFamily] = useState<'' | 'ipv4' | 'ipv6'>('')

  const [nodeHistory, setNodeHistory] = useState<NodeHistoryResponse | null>(null)
  const [taskHistory, setTaskHistory] = useState<TaskHistoryResponse | null>(null)
  const [liveProbeTicks, setLiveProbeTicks] = useState<PublicProbeLightTick[]>([])
  const [diagHistory, setDiagHistory] = useState<DiagHistoryResponse | null>(null)
  const [historyLoading, setHistoryLoading] = useState(false)
  const [historyError, setHistoryError] = useState<string | null>(null)
  const [historyRetrySeq, setHistoryRetrySeq] = useState(0)
  const [initialLoaded, setInitialLoaded] = useState(false)
  const historyCacheRef = useRef<{
    node: Map<string, CachedHistory<NodeHistoryResponse>>
    task: Map<string, CachedHistory<TaskHistoryResponse>>
    diag: Map<string, CachedHistory<DiagHistoryResponse>>
  }>({
    node: new Map(),
    task: new Map(),
    diag: new Map(),
  })
  const lastRefreshTickRef = useRef(0)
  const lastRetrySeqRef = useRef(0)
  const lastSelectionKeyRef = useRef<string | null>(null)
  const zoomStackRef = useRef<TimeSelection[]>([])

  function pickTheme(next: ThemePalette) {
    setTheme(next)
    applyTheme(next)
  }

  const setupActive = useRef(false)
  const activeRefresh = useRef<AbortController | null>(null)
  const refresh = useCallback(async () => {
    if (activeRefresh.current) return
    const controller = new AbortController()
    activeRefresh.current = controller
    const { signal } = controller
    const timeout = window.setTimeout(() => controller.abort(), 15000)
    setRefreshing(true)
    try {
      const hRes = await fetch('/api/v1/display/healthz', { signal })
      if (!hRes.ok) throw new Error('health')
      const health = await hRes.json()
      if (activeRefresh.current !== controller) return
      if (health.status !== 'ok') throw new Error('health')
      setupActive.current = health.state === 'initializing'
      setBackendState(health.state)
      setBackendLabel(health.state_label)
      if (health.state === 'initializing') {
        setAgentsData(null)
        setTasksData(null)
        setDiagTasksData(null)
        setSelection(null)
        setLiveProbeTicks([])
        return
      }
      const [aRes, tRes, dRes] = await Promise.all([
        fetch('/api/v1/display/agents', { signal }),
        fetch('/api/v1/display/tasks', { signal }),
        fetch('/api/v1/display/diag-tasks', { signal }),
      ])
      if (aRes.ok) setAgentsData((await aRes.json()) as AgentsResponse)
      if (tRes.ok) setTasksData((await tRes.json()) as TasksResponse)
      if (dRes.ok) setDiagTasksData((await dRes.json()) as DiagTasksResponse)
    } catch {
      if (activeRefresh.current === controller && !setupActive.current) {
        setBackendState('offline')
        setBackendLabel('连接失败')
      }
    } finally {
      window.clearTimeout(timeout)
      if (activeRefresh.current === controller) {
        activeRefresh.current = null
        setRefreshing(false)
        setInitialLoaded(true)
      }
    }
  }, [])

  useEffect(() => {
    void refresh()
    return () => {
      activeRefresh.current?.abort()
      activeRefresh.current = null
    }
  }, [refresh])

  const waitingForSetup = backendState === 'initializing'
  useEffect(() => {
    const timer = window.setInterval(() => {
      void refresh()
      setRefreshTick(v => v + 1)
    }, waitingForSetup ? 5000 : 30000)
    return () => window.clearInterval(timer)
  }, [refresh, waitingForSetup])

  const streamEnabled = !['checking', 'initializing', 'offline'].includes(backendState)
  useEffect(() => {
    if (!streamEnabled) return
    let sseHealthy = false
    let es: EventSource | null = null
    let fallbackTimer: number | null = null
    if (typeof EventSource !== 'undefined') {
      es = new EventSource('/api/v1/display/stream')
      es.addEventListener('agents', evt => {
        sseHealthy = true
        if (fallbackTimer !== null) {
          window.clearInterval(fallbackTimer)
          fallbackTimer = null
        }
        try {
          const payload = JSON.parse((evt as MessageEvent<string>).data) as AgentsResponse
          setAgentsData(payload)
          setInitialLoaded(true)
        } catch {
          // ignore malformed frame
        }
      })
      es.addEventListener('probe_ticks', evt => {
        sseHealthy = true
        try {
          const batch = JSON.parse((evt as MessageEvent<string>).data) as PublicProbeLightTick[]
          if (Array.isArray(batch) && batch.length > 0) {
            setLiveProbeTicks(prev => {
              const merged = [...prev, ...batch]
              return merged.length > 1800 ? merged.slice(merged.length - 1800) : merged
            })
          }
        } catch {
          // ignore malformed frame
        }
      })
      es.onerror = () => {
        sseHealthy = false
        if (fallbackTimer === null) {
          fallbackTimer = window.setInterval(() => {
            if (!sseHealthy) void refresh()
          }, 5000)
        }
      }
    } else {
      fallbackTimer = window.setInterval(() => void refresh(), 5000)
    }

    return () => {
      if (fallbackTimer !== null) window.clearInterval(fallbackTimer)
      if (es) es.close()
    }
  }, [refresh, streamEnabled])

  const resolvedRange = useMemo(
    () => resolveTimeRange(timeSelection),
    [timeSelection, refreshTick],
  )

  useEffect(() => {
    if (!selection) {
      lastSelectionKeyRef.current = null
      setNodeHistory(null)
      setTaskHistory(null)
      setDiagHistory(null)
      setHistoryLoading(false)
      setHistoryError(null)
      return
    }
    const selKey =
      selection.kind === 'node'
        ? `node:${selection.name}`
        : selection.kind === 'task'
          ? `task:${selection.id}:${probeDir}:${probeFamily}`
          : `diag:${selection.id}`
    const selectionChanged = selKey !== lastSelectionKeyRef.current
    lastSelectionKeyRef.current = selKey

    const periodicRefresh = refreshTick !== lastRefreshTickRef.current
    lastRefreshTickRef.current = refreshTick
    const manualRetry = historyRetrySeq !== lastRetrySeqRef.current
    lastRetrySeqRef.current = historyRetrySeq
    const forceRefresh = periodicRefresh || manualRetry
    const needed = resolveTimeRange(timeSelection)
    const cache = historyCacheRef.current

    let cachedCovers = false
    // Serve cached envelope immediately (zero wait while dragging slider or switching CPU/memory/disk/health tabs).
    if (selection.kind === 'node') {
      const key = selection.name
      const cached = cache.node.get(key)
      cachedCovers = Boolean(cached && cached.from <= needed.from + 5 && cached.to >= needed.to - 5)
      setNodeHistory(cached ? sliceNodeHistory(cached.payload, needed) : null)
      if (isCacheValid(cached, needed, forceRefresh)) {
        setHistoryLoading(false)
        setHistoryError(null)
        return
      }
    } else if (selection.kind === 'task') {
      const key = `${selection.id}:${probeDir}:${probeFamily}`
      const cached = cache.task.get(key)
      cachedCovers = Boolean(cached && cached.from <= needed.from + 5 && cached.to >= needed.to - 5)
      setTaskHistory(cached ? sliceTaskHistory(cached.payload, needed) : null)
      if (isCacheValid(cached, needed, forceRefresh)) {
        setHistoryLoading(false)
        setHistoryError(null)
        return
      }
    } else {
      const key = String(selection.id)
      const cached = cache.diag.get(key)
      cachedCovers = Boolean(cached && cached.from <= needed.from + 5 && cached.to >= needed.to - 5)
      setDiagHistory(cached ? sliceDiagHistory(cached.payload, needed) : null)
      if (isCacheValid(cached, needed, forceRefresh)) {
        setHistoryLoading(false)
        setHistoryError(null)
        return
      }
    }

    // Only keep loading silent when refreshing an already-covered range in the background;
    // otherwise mark loading immediately so slow networks never flash "无数据".
    const showLoading = !cachedCovers || manualRetry
    if (showLoading) {
      setHistoryLoading(true)
      setHistoryError(null)
    }

    const controller = new AbortController()
    const delayMs = selectionChanged || manualRetry ? 0 : 120
    const timer = window.setTimeout(() => {
      const fetchEnv = computeFetchRange(timeSelection, needed)
      if (selection.kind === 'node') {
        const key = selection.name
        const url = `/api/v1/display/agents/${encodeURIComponent(selection.name)}/history?from=${fetchEnv.from}&to=${fetchEnv.to}`
        fetch(url, { signal: controller.signal })
          .then(res => {
            if (!res.ok) throw new Error(`HTTP ${res.status}`)
            return res.json() as Promise<NodeHistoryResponse>
          })
          .then(payload => {
            if (controller.signal.aborted || !payload) return
            cache.node.set(key, { from: fetchEnv.from, to: fetchEnv.to, fetchedAt: Date.now(), isLive: fetchEnv.isLive, payload })
            setNodeHistory(sliceNodeHistory(payload, needed))
            setHistoryError(null)
          })
          .catch(() => {
            if (!controller.signal.aborted && showLoading) {
              setHistoryError('历史指标加载失败，请检查网络连接后重试。')
            }
          })
          .finally(() => {
            if (!controller.signal.aborted) setHistoryLoading(false)
          })
      } else if (selection.kind === 'task') {
        const key = `${selection.id}:${probeDir}:${probeFamily}`
        const q = new URLSearchParams({ from: String(fetchEnv.from), to: String(fetchEnv.to) })
        if (probeDir) q.set('direction', probeDir)
        if (probeFamily) q.set('ip_family', probeFamily)
        fetch(`/api/v1/display/tasks/${selection.id}/history?${q.toString()}`, { signal: controller.signal })
          .then(res => {
            if (!res.ok) throw new Error(`HTTP ${res.status}`)
            return res.json() as Promise<TaskHistoryResponse>
          })
          .then(payload => {
            if (controller.signal.aborted || !payload) return
            cache.task.set(key, { from: fetchEnv.from, to: fetchEnv.to, fetchedAt: Date.now(), isLive: fetchEnv.isLive, payload })
            setTaskHistory(sliceTaskHistory(payload, needed))
            setHistoryError(null)
          })
          .catch(() => {
            if (!controller.signal.aborted && showLoading) {
              setHistoryError('互测历史数据加载失败，请检查网络连接后重试。')
            }
          })
          .finally(() => {
            if (!controller.signal.aborted) setHistoryLoading(false)
          })
      } else {
        const key = String(selection.id)
        const q = new URLSearchParams({ from: String(fetchEnv.from), to: String(fetchEnv.to) })
        fetch(`/api/v1/display/diag-tasks/${selection.id}/history?${q.toString()}`, { signal: controller.signal })
          .then(res => {
            if (!res.ok) throw new Error(`HTTP ${res.status}`)
            return res.json() as Promise<DiagHistoryResponse>
          })
          .then(payload => {
            if (controller.signal.aborted || !payload) return
            cache.diag.set(key, { from: fetchEnv.from, to: fetchEnv.to, fetchedAt: Date.now(), isLive: fetchEnv.isLive, payload })
            setDiagHistory(sliceDiagHistory(payload, needed))
            setHistoryError(null)
          })
          .catch(() => {
            if (!controller.signal.aborted && showLoading) {
              setHistoryError('单测历史数据加载失败，请检查网络连接后重试。')
            }
          })
          .finally(() => {
            if (!controller.signal.aborted) setHistoryLoading(false)
          })
      }
    }, delayMs)
    return () => {
      window.clearTimeout(timer)
      controller.abort()
    }
  }, [selection, timeSelection, refreshTick, historyRetrySeq, probeDir, probeFamily])

  const nodeSummary = agentsData?.summary ?? { total: 0, online: 0, degraded: 0, offline: 0, pending: 0 }
  const nodes = agentsData?.items ?? []
  const mutualTasks = (tasksData?.items ?? []).filter(t => t.kind === 'mutual')
  const diagTasks = diagTasksData?.items ?? []

  const netOverview = useMemo(() => {
    let txTotal = 0
    let rxTotal = 0
    let txBps = 0
    let rxBps = 0
    let hasNet = false
    for (const n of nodes) {
      const t = n.telemetry
      if (!t) continue
      if (t.net_tx_total_bytes !== undefined || t.net_rx_total_bytes !== undefined || t.net_tx_bytes_per_sec !== undefined) {
        hasNet = true
        txTotal += t.net_tx_total_bytes ?? 0
        rxTotal += t.net_rx_total_bytes ?? 0
        txBps += t.net_tx_bytes_per_sec ?? 0
        rxBps += t.net_rx_bytes_per_sec ?? 0
      }
    }
    return { hasNet, txTotal, rxTotal, txBps, rxBps }
  }, [nodes])

  const selectedNode = selection?.kind === 'node' ? nodes.find(n => n.name === selection.name) ?? null : null
  const relatedNodeTasks = selectedNode
    ? mutualTasks.filter(t => t.source_name === selectedNode.name || t.target_name === selectedNode.name)
    : []
  const relatedNodeDiags = selectedNode
    ? diagTasks.filter(d => d.agent_name === selectedNode.name || d.target_agent_name === selectedNode.name)
    : []

  function handleTimeSelectionChange(next: TimeSelection) {
    zoomStackRef.current = []
    setTimeSelection(next)
  }

  function handleZoomRange(range: TimeRange) {
    if (range.to - range.from < 5) return
    zoomStackRef.current = [...zoomStackRef.current.slice(-7), timeSelection]
    setTimeSelection({
      mode: 'history',
      from: range.from,
      to: range.to,
      label: formatRangeReadout(range.from, range.to),
      customZoom: true,
    })
  }

  function handleResetZoom() {
    const prev = zoomStackRef.current.pop()
    if (prev) {
      setTimeSelection(prev)
    } else {
      setTimeSelection({ mode: 'recent', windowSec: selection?.kind === 'diag' ? 86400 : 300 })
    }
  }

  const isZoomed = timeSelection.mode === 'history' && Boolean(timeSelection.customZoom)

  function openNode(name: string) {
    zoomStackRef.current = []
    const nextSel: TimeSelection = { mode: 'recent', windowSec: 300 }
    const needed = resolveTimeRange(nextSel)
    const cached = historyCacheRef.current.node.get(name)
    setNodeHistory(cached ? sliceNodeHistory(cached.payload, needed) : null)
    setHistoryLoading(!cached)
    setHistoryError(null)
    setTimeSelection(nextSel)
    setSelection({ kind: 'node', name })
  }

  function openTask(id: number) {
    zoomStackRef.current = []
    const nextSel: TimeSelection = { mode: 'recent', windowSec: 300 }
    const needed = resolveTimeRange(nextSel)
    const cached = historyCacheRef.current.task.get(`${id}::`)
    setProbeDir('')
    setProbeFamily('')
    setTaskHistory(cached ? sliceTaskHistory(cached.payload, needed) : null)
    setHistoryLoading(!cached)
    setHistoryError(null)
    setTimeSelection(nextSel)
    setSelection({ kind: 'task', id })
  }

  function openDiag(id: number) {
    zoomStackRef.current = []
    const nextSel: TimeSelection = { mode: 'recent', windowSec: 86400 }
    const needed = resolveTimeRange(nextSel)
    const cached = historyCacheRef.current.diag.get(String(id))
    setDiagHistory(cached ? sliceDiagHistory(cached.payload, needed) : null)
    setHistoryLoading(!cached)
    setHistoryError(null)
    setTimeSelection(nextSel)
    setSelection({ kind: 'diag', id })
  }

  function retryHistory() {
    setHistoryRetrySeq(v => v + 1)
  }

  if (backendState === 'checking' || waitingForSetup) {
    return (
      <>
        <div ref={bgRef} className="bg-layer" hidden aria-hidden="true" />
        {backendState === 'checking' ? (
          <main className="setup-pending" role="status"><p className="muted-note">{backendLabel}…</p></main>
        ) : (
          <SetupForm />
        )}
      </>
    )
  }

  return (
    <>
      <div ref={bgRef} className="bg-layer" aria-hidden="true" />
      <SnowCanvas />

      <div className="display-frame">
        <header className="display-topbar">
          <div className="topbar-left">
            <button type="button" className="brand-btn" onClick={() => setSelection(null)}>Moshiro</button>
            <span className="summary-divider" aria-hidden="true" />
            <dl className="topbar-stats">
              <div><dt><DisplayIcon name="dns" size={14} />在线</dt><dd>{nodeSummary.online} / {nodeSummary.total}</dd></div>
              {netOverview.hasNet && (
                <>
                  <div><dt><DisplayIcon name="swap_vert" size={14} />总流量</dt><dd>↑ {formatBytes(netOverview.txTotal)} / ↓ {formatBytes(netOverview.rxTotal)}</dd></div>
                  <div><dt><DisplayIcon name="speed" size={14} />实时网络</dt><dd>↑ {formatBytesRate(netOverview.txBps)} / ↓ {formatBytesRate(netOverview.rxBps)}</dd></div>
                </>
              )}
            </dl>
          </div>
          <div className="display-actions">
            <span className="badge" data-tone={backendTone(backendState)} role="status">后端 {backendLabel}</span>
            <div className="theme-dots" role="group" aria-label="亮色白系主题">
              {THEME_OPTIONS.map(t => (
                <button
                  key={t.code}
                  type="button"
                  className="theme-dot"
                  title={t.label}
                  aria-label={t.label}
                  aria-pressed={theme === t.code}
                  style={{ backgroundColor: t.dotColor }}
                  onClick={() => pickTheme(t.code)}
                />
              ))}
            </div>
            <button
              type="button"
              className="icon-btn"
              aria-label="刷新状态"
              title="刷新"
              disabled={refreshing}
              onClick={() => {
                void refresh()
                setRefreshTick(v => v + 1)
              }}
            >
              <DisplayIcon name="refresh" size={16} />
            </button>
            <SessionLink />
          </div>
        </header>

        <main className="display-main">
          <AnimatePresence mode="wait">
            {selection === null && (
              <motion.section key="nodes-grid" {...sectionMotion} aria-label="节点列表">
                {!agentsData && !initialLoaded ? (
                  <div className="empty-card" role="status">
                    <strong>正在加载节点状态…</strong>
                    <span>正在连接后端并获取实时遥测数据，请稍候。</span>
                  </div>
                ) : !agentsData ? (
                  <div className="empty-card" role="alert">
                    <strong>节点数据加载失败</strong>
                    <span>当前网络较慢或后端暂不可达，请稍后重试。</span>
                    <div style={{ marginTop: '0.5rem' }}>
                      <button type="button" className="tonal-btn" onClick={() => void refresh()}>重新加载</button>
                    </div>
                  </div>
                ) : nodes.length === 0 ? (
                  <div className="empty-card">
                    <strong>暂无在线节点</strong>
                    <span>节点接入后将自动在此平铺展示状态与实时指标。</span>
                  </div>
                ) : (
                  <div className="nodes-grid">
                    {nodes.map(node => (
                      <NodeCard key={node.name} node={node} onSelect={openNode} />
                    ))}
                  </div>
                )}
              </motion.section>
            )}

            {selection?.kind === 'node' && selectedNode && (
              <NodeDetailView
                node={selectedNode}
                history={nodeHistory}
                loading={historyLoading}
                error={historyError}
                onRetry={retryHistory}
                timeSelection={timeSelection}
                onTimeSelectionChange={handleTimeSelectionChange}
                resolvedRange={resolvedRange}
                isZoomed={isZoomed}
                onZoomRange={handleZoomRange}
                onResetZoom={handleResetZoom}
                category={nodeCategory}
                onCategoryChange={setNodeCategory}
                relatedTasks={relatedNodeTasks}
                relatedDiags={relatedNodeDiags}
                onBack={() => setSelection(null)}
                onOpenTask={openTask}
                onOpenDiag={openDiag}
              />
            )}

            {selection?.kind === 'task' && (
              <TaskDetailView
                taskId={selection.id}
                history={taskHistory}
                liveTicks={liveProbeTicks}
                loading={historyLoading}
                error={historyError}
                onRetry={retryHistory}
                timeSelection={timeSelection}
                onTimeSelectionChange={handleTimeSelectionChange}
                resolvedRange={resolvedRange}
                isZoomed={isZoomed}
                onZoomRange={handleZoomRange}
                onResetZoom={handleResetZoom}
                probeMetric={probeMetric}
                onProbeMetricChange={setProbeMetric}
                probeDir={probeDir}
                onProbeDirChange={setProbeDir}
                probeFamily={probeFamily}
                onProbeFamilyChange={setProbeFamily}
                onBack={() => setSelection(null)}
              />
            )}

            {selection?.kind === 'diag' && (
              <DiagDetailView
                diagId={selection.id}
                history={diagHistory}
                loading={historyLoading}
                error={historyError}
                onRetry={retryHistory}
                timeSelection={timeSelection}
                onTimeSelectionChange={handleTimeSelectionChange}
                resolvedRange={resolvedRange}
                isZoomed={isZoomed}
                onZoomRange={handleZoomRange}
                onResetZoom={handleResetZoom}
                onBack={() => setSelection(null)}
              />
            )}
          </AnimatePresence>
        </main>
      </div>

      <AppearancePanel />
    </>
  )
}

createRoot(document.getElementById('root')!).render(
  <MotionConfig {...MOTION_CONFIG}>
    <App />
  </MotionConfig>,
)
