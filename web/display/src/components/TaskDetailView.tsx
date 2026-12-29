import { useEffect, useMemo, useState } from 'react'
import { motion } from 'motion/react'
import { sectionMotion, tabIndicatorTransition } from '@shared/motion'
import {
  ProbeCompareChart,
  TimeWindowControl,
  type ProbeMetricKind,
  type ProbeScatterPoint,
  type ProbeSeriesBucket,
  type TimeRange,
  type TimeSelection,
} from '../charts'
import { directionLabel, shortTime } from '../format'
import { DisplayIcon } from '../Icon'
import { ProtocolDetailPanel } from './ProtocolDetailPanel'
import type { PublicProbeLightTick, TaskHistoryResponse } from '../types'

type ProtocolFilter = 'all' | 'tcp' | 'quic' | 'tls'
type DetailSection = 'overview' | 'profile' | 'bulk'

type Props = {
  taskId: number
  history: TaskHistoryResponse | null
  liveTicks: PublicProbeLightTick[]
  loading: boolean
  error?: string | null
  onRetry?: () => void
  timeSelection: TimeSelection
  onTimeSelectionChange: (s: TimeSelection) => void
  resolvedRange: TimeRange
  isZoomed?: boolean
  onZoomRange?: (range: TimeRange) => void
  onResetZoom?: () => void
  probeMetric: ProbeMetricKind
  onProbeMetricChange: (m: ProbeMetricKind) => void
  probeDir: string
  onProbeDirChange: (d: string) => void
  probeFamily: '' | 'ipv4' | 'ipv6'
  onProbeFamilyChange: (f: '' | 'ipv4' | 'ipv6') => void
  onBack: () => void
}

const METRIC_LABELS: Record<ProbeMetricKind, string> = {
  rtt: '延迟 RTT',
  jitter: '抖动 Jitter',
  success: '成功率 %',
  throughput: '大包吞吐 Mbps',
}

const SECTION_LABELS: Record<DetailSection, string> = {
  overview: '趋势总览',
  profile: '长尾与传输剖面',
  bulk: '大包测速明细',
}

const ALL_PROTOCOL_CATS: Array<{ id: ProtocolFilter; label: string }> = [
  { id: 'all', label: '全部协议' },
  { id: 'tcp', label: 'TCP' },
  { id: 'quic', label: 'QUIC' },
  { id: 'tls', label: 'TLS' },
]

const PAGE_SIZES = [10, 20, 50] as const

function formatBulkLabel(enabled?: boolean, sec?: number): string {
  if (enabled === false) return ''
  if (!sec || sec <= 0) return '大包 手动'
  if (sec >= 3600 && sec % 3600 === 0) return `大包 ${sec / 3600}h`
  if (sec >= 60 && sec % 60 === 0) return `大包 ${sec / 60}m`
  return `大包 ${sec}s`
}

function buildPageButtons(current: number, total: number): Array<number | 'ellipsis'> {
  if (total <= 7) {
    return Array.from({ length: total }, (_, i) => i + 1)
  }
  const pages: Array<number | 'ellipsis'> = [1]
  const start = Math.max(2, current - 1)
  const end = Math.min(total - 1, current + 1)
  if (start > 2) pages.push('ellipsis')
  for (let p = start; p <= end; p++) pages.push(p)
  if (end < total - 1) pages.push('ellipsis')
  pages.push(total)
  return pages
}

export function TaskDetailView({
  taskId,
  history,
  liveTicks,
  loading,
  error,
  onRetry,
  timeSelection,
  onTimeSelectionChange,
  resolvedRange,
  isZoomed = false,
  onZoomRange,
  onResetZoom,
  probeMetric,
  onProbeMetricChange,
  probeDir,
  onProbeDirChange,
  probeFamily,
  onProbeFamilyChange,
  onBack,
}: Props) {
  const [protoFilter, setProtoFilter] = useState<ProtocolFilter>('all')
  const [activeSection, setActiveSection] = useState<DetailSection>('overview')
  const [bulkPage, setBulkPage] = useState(1)
  const [bulkPageSize, setBulkPageSize] = useState<number>(10)

  // Reset pagination when filters or task change.
  useEffect(() => {
    setBulkPage(1)
  }, [taskId, protoFilter, probeDir, probeFamily, bulkPageSize])

  const isLiveStreamWindow = timeSelection.mode === 'recent' && timeSelection.windowSec <= 1800
  const shouldBlendLiveTicks = isLiveStreamWindow || (timeSelection.mode === 'history' && Boolean(timeSelection.customZoom))

  // Blend real-time SSE probe_ticks into the history series when viewing a live recent window or zoomed tail.
  const blended = useMemo(() => {
    const baseSeries = history?.series ?? []
    const baseBulk = history?.bulk_series ?? []
    const baseScatter = history?.scatter ?? []
    const stepSec = Math.max(1, history?.step_sec ?? 1)
    if (!shouldBlendLiveTicks || liveTicks.length === 0) {
      return { series: baseSeries, bulkSeries: baseBulk, scatter: baseScatter, range: resolvedRange }
    }

    const relevant = liveTicks.filter(t =>
      t.task_id === taskId &&
      (!probeDir || t.direction === probeDir) &&
      (!probeFamily || t.ip_family === probeFamily),
    )
    if (relevant.length === 0) {
      return { series: baseSeries, bulkSeries: baseBulk, scatter: baseScatter, range: resolvedRange }
    }

    let range: TimeRange = resolvedRange
    if (isLiveStreamWindow && timeSelection.mode === 'recent') {
      const latestTickTS = relevant.reduce((m, t) => Math.max(m, t.ts), 0)
      const rangeTo = Math.max(resolvedRange.to, latestTickTS)
      range = {
        from: rangeTo - timeSelection.windowSec,
        to: rangeTo,
      }
    }

    const map = new Map<string, ProbeSeriesBucket>()
    for (const b of baseSeries) {
      if (b.ts >= range.from - stepSec && b.ts <= range.to + stepSec) {
        map.set(`${b.ts}|${b.protocol}|${b.ip_family || 'ipv4'}|${b.direction}`, b)
      }
    }

    const prevRTT = new Map<string, number>()
    const extraFailures: ProbeScatterPoint[] = []
    type liveAcc = { ts: number; proto: string; fam: string; dir: string; runs: number; ok: number; rtts: number[]; jitterSum: number; jitterCnt: number; connSum: number; connCnt: number; retrans: number }
    const liveBuckets = new Map<string, liveAcc>()

    for (const tk of relevant) {
      if (tk.ts < range.from || tk.ts > range.to + 5) continue
      const fam = tk.ip_family || 'ipv4'
      const bts = tk.ts - (tk.ts % stepSec)
      const bk = `${bts}|${tk.protocol}|${fam}|${tk.direction}`
      let a = liveBuckets.get(bk)
      if (!a) {
        a = { ts: bts, proto: tk.protocol, fam, dir: tk.direction, runs: 0, ok: 0, rtts: [], jitterSum: 0, jitterCnt: 0, connSum: 0, connCnt: 0, retrans: 0 }
        liveBuckets.set(bk, a)
      }
      a.runs++
      if (tk.ok) {
        a.ok++
        a.rtts.push(tk.rtt_ms)
        const sk = `${tk.protocol}|${fam}|${tk.direction}`
        const prev = prevRTT.get(sk)
        if (prev !== undefined && prev > 0) {
          a.jitterSum += Math.abs(tk.rtt_ms - prev)
          a.jitterCnt++
        }
        prevRTT.set(sk, tk.rtt_ms)
      } else {
        extraFailures.push({
          ts: tk.ts,
          protocol: tk.protocol,
          ip_family: fam,
          direction: tk.direction,
          success: false,
          error_kind: 'loss',
          rtt_p50_ms: 0,
          rtt_p99_ms: 0,
          throughput_mbps: 0,
        })
      }
      if (tk.connect_ms && tk.connect_ms > 0) {
        a.connSum += tk.connect_ms
        a.connCnt++
      }
      if (tk.retrans) a.retrans += tk.retrans
    }

    for (const [bk, a] of liveBuckets.entries()) {
      const sorted = [...a.rtts].sort((x, y) => x - y)
      const p50 = sorted.length > 0 ? sorted[Math.floor(sorted.length / 2)] : 0
      const p95 = sorted.length > 0 ? sorted[Math.min(sorted.length - 1, Math.floor(sorted.length * 0.95))] : 0
      const p99 = sorted.length > 0 ? sorted[sorted.length - 1] : 0
      map.set(bk, {
        ts: a.ts,
        protocol: a.proto,
        ip_family: a.fam,
        direction: a.dir,
        runs: a.runs,
        success_runs: a.ok,
        success_rate: a.runs > 0 ? (a.ok * 100) / a.runs : 0,
        connect_ms: a.connCnt > 0 ? a.connSum / a.connCnt : 0,
        ttfb_ms: 0,
        rtt_p50_ms: p50,
        rtt_p95_ms: p95,
        rtt_p99_ms: p99,
        rtt_max_ms: p99,
        rtt_jitter_ms: a.jitterCnt > 0 ? a.jitterSum / a.jitterCnt : 0,
        tail_ratio: p50 > 0 && p99 > 0 ? p99 / p50 : 0,
        throughput_mbps: 0,
        loss_rate: a.runs > 0 ? (a.runs - a.ok) / a.runs : 0,
        retransmits: a.retrans,
      })
    }

    const mergedSeries = [...map.values()].sort((a, b) => a.ts - b.ts)
    const mergedScatter = [...baseScatter, ...extraFailures]
    return { series: mergedSeries, bulkSeries: baseBulk, scatter: mergedScatter, range }
  }, [history, liveTicks, taskId, probeDir, probeFamily, isLiveStreamWindow, shouldBlendLiveTicks, resolvedRange, timeSelection])

  const filteredData = useMemo(() => {
    if (!history) return null
    const groups = history.compare?.groups ?? []
    const recent = history.recent ?? []
    if (protoFilter === 'all') {
      return {
        series: blended.series,
        bulkSeries: blended.bulkSeries,
        scatter: blended.scatter,
        groups,
        recent,
      }
    }
    return {
      series: blended.series.filter(b => b.protocol === protoFilter),
      bulkSeries: blended.bulkSeries.filter(b => b.protocol === protoFilter),
      scatter: blended.scatter.filter(p => p.protocol === protoFilter),
      groups: groups.filter(g => g.protocol === protoFilter),
      recent: recent.filter(r => r.protocol === protoFilter),
    }
  }, [history, blended, protoFilter])

  const protoCounts = useMemo(() => {
    const counts: Record<ProtocolFilter, number> = { all: 0, tcp: 0, quic: 0, tls: 0 }
    if (!history) return counts
    for (const g of history.compare?.groups ?? []) {
      counts.all += g.runs
      const p = g.protocol as ProtocolFilter
      if (p in counts && p !== 'all') counts[p] += g.runs
    }
    return counts
  }, [history])

  const visibleCats = useMemo(() => {
    const taskProto = history?.task.protocol ?? 'tcp_quic'
    const taskProtos = history?.task.protocols
    return ALL_PROTOCOL_CATS.filter(cat => {
      if (cat.id === 'all') return true
      if (protoCounts[cat.id] > 0) return true
      if (taskProtos && taskProtos.length > 0) return taskProtos.includes(cat.id)
      if (taskProto === 'all') return true
      if (taskProto === 'tcp_quic') return cat.id === 'tcp' || cat.id === 'quic'
      if (taskProto === 'tcp_tls') return cat.id === 'tcp' || cat.id === 'tls'
      if (taskProto === 'tls_quic') return cat.id === 'tls' || cat.id === 'quic'
      return taskProto === cat.id
    })
  }, [history?.task.protocol, history?.task.protocols, protoCounts])

  const singleProtos = useMemo(
    () => visibleCats.filter(c => c.id !== 'all') as Array<{ id: Exclude<ProtocolFilter, 'all'>; label: string }>,
    [visibleCats],
  )

  // Concrete protocol used when rendering the tail-latency profile section.
  const profileProto: Exclude<ProtocolFilter, 'all'> =
    protoFilter !== 'all' ? protoFilter : (singleProtos[0]?.id ?? 'tcp')
  const profileProtoLabel =
    ALL_PROTOCOL_CATS.find(c => c.id === profileProto)?.label ?? profileProto.toUpperCase()

  const profileData = useMemo(() => {
    if (!history) return null
    return {
      groups: (history.compare?.groups ?? []).filter(g => g.protocol === profileProto),
      series: blended.series.filter(b => b.protocol === profileProto),
      scatter: blended.scatter.filter(p => p.protocol === profileProto),
      recent: (history.recent ?? []).filter(r => r.protocol === profileProto),
    }
  }, [history, blended, profileProto])

  const activeProtoLabel = ALL_PROTOCOL_CATS.find(c => c.id === protoFilter)?.label ?? '全部协议'
  const stackLabel = probeFamily === '' ? '全部栈' : probeFamily.toUpperCase()
  const dirLabel =
    probeDir === 'a_to_b' && history
      ? `${history.task.source_name} → ${history.task.target_name}`
      : probeDir === 'b_to_a' && history
        ? `${history.task.target_name} → ${history.task.source_name}`
        : '双向'

  const lightOn = history?.task.light_enabled !== false
  const allowSeconds = lightOn && probeMetric !== 'throughput'
  const emptyWindowHint =
    probeMetric === 'throughput'
      ? '所选窗口内暂无大包吞吐测速记录，可调大窗口查看周期测速'
      : '所选窗口内暂无探测记录'

  const rhythmParts: string[] = []
  if (history?.task.protocol_label) rhythmParts.push(history.task.protocol_label)
  if (history?.task.light_enabled) {
    rhythmParts.push(`小包 ${history.task.light_interval_sec ?? 1}s`)
  }
  const bulkStr = formatBulkLabel(history?.task.bulk_enabled, history?.task.interval_sec)
  if (bulkStr) rhythmParts.push(bulkStr)

  const totalBulkRuns = filteredData?.recent.length ?? 0
  const totalBulkPages = Math.max(1, Math.ceil(totalBulkRuns / bulkPageSize))
  const safeBulkPage = Math.min(bulkPage, totalBulkPages)
  const pagedBulkRuns = useMemo(() => {
    if (!filteredData) return []
    const start = (safeBulkPage - 1) * bulkPageSize
    return filteredData.recent.slice(start, start + bulkPageSize)
  }, [filteredData, safeBulkPage, bulkPageSize])

  const sectionItems: Array<{ id: DetailSection; label: string; meta: string }> = [
    { id: 'overview', label: '趋势总览', meta: METRIC_LABELS[probeMetric] },
    { id: 'profile', label: '长尾与传输剖面', meta: profileProtoLabel },
    { id: 'bulk', label: '大包测速明细', meta: totalBulkRuns > 0 ? `${totalBulkRuns} 条` : '—' },
  ]

  return (
    <motion.div key={`task-${taskId}`} {...sectionMotion} className="canvas-stack">
      <header className="detail-hero-card">
        <div className="detail-hero-top">
          <div className="detail-hero-left">
            <button type="button" className="tonal-btn" onClick={onBack}>
              <DisplayIcon name="arrow_back" size={14} />
              <span>返回节点</span>
            </button>
            <div className="detail-heading-row">
              <DisplayIcon name="hub" size={18} />
              <h1>{history?.task.name ?? '互测链路详情'}</h1>
              {history && <span className="badge" data-tone={history.task.status_tone}>{history.task.status_label}</span>}
            </div>
          </div>
          {rhythmParts.length > 0 && (
            <span className="muted-note">{rhythmParts.join(' · ')}</span>
          )}
        </div>
        {history && (
          <div className="detail-hero-meta">
            <div className="detail-meta-group">
              <span><strong>{history.task.source_name}</strong> {history.task.bidirectional ? '↔' : '→'} <strong>{history.task.target_name}</strong></span>
            </div>
            <div className="detail-meta-group">
              <span>{activeProtoLabel} · {SECTION_LABELS[activeSection]} · {dirLabel} · {stackLabel}</span>
            </div>
          </div>
        )}
      </header>

      <div className="detail-workspace-left">
        <aside className="detail-sidebar" aria-label="协议分类与页面导航">
          <section className="sidebar-card">
            <div className="sidebar-card-head">
              <h2 className="sidebar-card-title">传输协议</h2>
            </div>
            <nav className="live-metric-list" aria-label="按协议筛选">
              {visibleCats.map(item => {
                const active = protoFilter === item.id
                const cnt = protoCounts[item.id]
                return (
                  <button
                    key={item.id}
                    type="button"
                    aria-current={active ? 'page' : undefined}
                    className={active ? 'live-metric-btn is-active' : 'live-metric-btn'}
                    onClick={() => setProtoFilter(item.id)}
                  >
                    <div className="live-metric-head">
                      <span>{item.label}</span>
                      <span className="muted-note tabular">{cnt > 0 ? `${cnt} 次` : '—'}</span>
                    </div>
                  </button>
                )
              })}
            </nav>
          </section>

          <section className="sidebar-card">
            <div className="sidebar-card-head">
              <h2 className="sidebar-card-title">视图分类</h2>
            </div>
            <nav className="live-metric-list" aria-label="链路分析子视图">
              {sectionItems.map(item => {
                const active = activeSection === item.id
                return (
                  <button
                    key={item.id}
                    type="button"
                    aria-current={active ? 'page' : undefined}
                    className={active ? 'live-metric-btn is-active' : 'live-metric-btn'}
                    onClick={() => setActiveSection(item.id)}
                  >
                    <div className="live-metric-head">
                      <span>{item.label}</span>
                      <span className="muted-note tabular">{item.meta}</span>
                    </div>
                  </button>
                )
              })}
            </nav>
          </section>

          <section className="sidebar-card">
            <div className="sidebar-card-head">
              <h2 className="sidebar-card-title">筛选条件</h2>
            </div>

            {history?.task.bidirectional && (
              <div className="filter-group">
                <span className="filter-group-label">方向筛选</span>
                <div className="filter-pills" role="group" aria-label="方向筛选">
                  <button type="button" className="filter-pill" aria-pressed={probeDir === ''} onClick={() => onProbeDirChange('')}>双向</button>
                  <button type="button" className="filter-pill" aria-pressed={probeDir === 'a_to_b'} onClick={() => onProbeDirChange('a_to_b')}>
                    {history.task.source_name} → {history.task.target_name}
                  </button>
                  <button type="button" className="filter-pill" aria-pressed={probeDir === 'b_to_a'} onClick={() => onProbeDirChange('b_to_a')}>
                    {history.task.target_name} → {history.task.source_name}
                  </button>
                </div>
              </div>
            )}

            <div className="filter-group">
              <span className="filter-group-label">IP 协议族</span>
              <div className="filter-pills" role="group" aria-label="IP 协议族筛选">
                <button type="button" className="filter-pill" aria-pressed={probeFamily === ''} onClick={() => onProbeFamilyChange('')}>全部栈</button>
                <button type="button" className="filter-pill" aria-pressed={probeFamily === 'ipv4'} onClick={() => onProbeFamilyChange('ipv4')}>IPv4</button>
                <button type="button" className="filter-pill" aria-pressed={probeFamily === 'ipv6'} onClick={() => onProbeFamilyChange('ipv6')}>IPv6</button>
              </div>
            </div>
          </section>
        </aside>

        <section className="detail-primary" aria-label="互测链路内容">
          {loading && !history ? (
            <div className="empty-card" role="status">
              <strong>正在加载互测历史趋势…</strong>
              <span>网络较慢时请稍候，数据就绪后将自动渲染。</span>
            </div>
          ) : error && !history ? (
            <div className="empty-card" role="alert">
              <strong>{error}</strong>
              <span>可检查网络连接后点击重试。</span>
              {onRetry && (
                <div style={{ marginTop: '0.5rem' }}>
                  <button type="button" className="tonal-btn" onClick={onRetry}>重新加载</button>
                </div>
              )}
            </div>
          ) : history && filteredData ? (
            <>
              {error && (
                <div className="chart-error-box" role="alert">
                  <span>{error}</span>
                  {onRetry && (
                    <button type="button" className="tonal-btn" onClick={onRetry}>重新加载</button>
                  )}
                </div>
              )}
              {activeSection === 'overview' && (
                <>
                  <div className="telemetry-panel">
                    <div className="telemetry-panel-bar">
                      <div className="metric-tab-strip" role="tablist" aria-label="探测指标切换">
                        {([['rtt', '延迟 RTT'], ['jitter', '抖动 Jitter'], ['success', '成功率 %'], ['throughput', '大包吞吐 Mbps']] as const).map(([k, label]) => {
                          const active = probeMetric === k
                          return (
                            <button
                              key={k}
                              type="button"
                              role="tab"
                              aria-selected={active}
                              className={active ? 'metric-tab is-active' : 'metric-tab'}
                              onClick={() => onProbeMetricChange(k)}
                            >
                              {active && (
                                <motion.span
                                  layoutId="probe-metric-tab-pill"
                                  className="metric-tab-bg"
                                  transition={tabIndicatorTransition}
                                />
                              )}
                              <span className="metric-tab-inner">{label}</span>
                            </button>
                          )
                        })}
                      </div>

                      <span className="panel-status-pill">
                        {isLiveStreamWindow && probeMetric !== 'throughput' && (
                          <>
                            <span className="live-dot" aria-hidden="true" />
                            <span>实时小包</span>
                            <span>·</span>
                          </>
                        )}
                        <span>{dirLabel}</span>
                        <span>·</span>
                        <span>{stackLabel}</span>
                      </span>
                    </div>

                    <div className="telemetry-chart-stage">
                      <ProbeCompareChart
                        series={filteredData.series}
                        bulkSeries={filteredData.bulkSeries}
                        scatter={filteredData.scatter}
                        range={blended.range}
                        metric={probeMetric}
                        stepSec={history.step_sec}
                        singleProtocol={protoFilter !== 'all'}
                        emptyLabel={emptyWindowHint}
                        loading={loading}
                        onZoomRange={onZoomRange}
                        isZoomed={isZoomed}
                        onResetZoom={onResetZoom}
                      />
                    </div>

                    <div className="telemetry-scrubber-dock">
                      <TimeWindowControl
                        selection={timeSelection}
                        onChange={onTimeSelectionChange}
                        activeDays={history.active_days}
                        stepSec={history.step_sec}
                        showPeaks
                        allowSeconds={allowSeconds}
                        title={probeMetric === 'throughput' ? '测速窗口' : '探测窗口'}
                      />
                    </div>
                  </div>

                  {filteredData.groups.length > 0 ? (
                    <section className="surface-section">
                      <div className="section-head-row">
                        <h2 className="section-title">
                          {protoFilter === 'all' ? '窗口内协议对比（IPv4 / IPv6 分栈）' : `${activeProtoLabel} 窗口汇总`}
                        </h2>
                        <div className="filter-pills">
                          <button type="button" className="filter-pill" onClick={() => setActiveSection('profile')}>
                            查看长尾剖面
                          </button>
                          <button type="button" className="filter-pill" onClick={() => setActiveSection('bulk')}>
                            大包明细 ({totalBulkRuns})
                          </button>
                        </div>
                      </div>
                      <div className="table-wrap">
                        <table className="detail-table">
                          <thead>
                            <tr>
                              <th>协议</th>
                              <th>方向 / 栈</th>
                              <th>成功率</th>
                              <th>建连</th>
                              <th>RTT P50 / P95 / P99</th>
                              <th>长尾比</th>
                              <th>吞吐</th>
                              <th>重传 / 丢包</th>
                            </tr>
                          </thead>
                          <tbody>
                            {filteredData.groups.map(g => (
                              <tr key={`${g.protocol}-${g.ip_family}-${g.direction}`}>
                                <td><strong>{g.protocol_label}</strong></td>
                                <td className="nowrap">
                                  {directionLabel(g.direction, history.task.source_name, history.task.target_name)}
                                  <small className="cell-sub"> {(g.ip_family || 'ipv4').toUpperCase()}</small>
                                </td>
                                <td className="nowrap">{g.success_rate}% ({g.success_runs}/{g.runs})</td>
                                <td className="nowrap tabular">{g.avg_connect_ms} ms</td>
                                <td className="nowrap tabular">{g.rtt_p50_ms} / {g.rtt_p95_ms} / {g.rtt_p99_ms} ms</td>
                                <td className="nowrap tabular">{g.tail_ratio}x</td>
                                <td className="nowrap tabular">{g.avg_throughput_mbps > 0 ? `${g.avg_throughput_mbps} Mbps` : '—'}</td>
                                <td className="nowrap tabular">{g.total_retransmits} / {(g.avg_loss_rate * 100).toFixed(2)}%</td>
                              </tr>
                            ))}
                          </tbody>
                        </table>
                      </div>
                    </section>
                  ) : filteredData.series.length === 0 ? (
                    <div className="empty-card">
                      <strong>{activeProtoLabel} 在当前窗口暂无数据</strong>
                      <span>可切换左侧其他协议或调整时间范围。</span>
                    </div>
                  ) : null}
                </>
              )}

              {activeSection === 'profile' && profileData && (
                <>
                  {singleProtos.length > 1 && (
                    <div className="section-head-row">
                      <span className="muted-note">选择要分析长尾与传输层参数的协议：</span>
                      <div className="filter-pills" role="group" aria-label="剖面协议切换">
                        {singleProtos.map(p => (
                          <button
                            key={p.id}
                            type="button"
                            className="filter-pill"
                            aria-pressed={profileProto === p.id}
                            onClick={() => setProtoFilter(p.id)}
                          >
                            {p.label}
                          </button>
                        ))}
                      </div>
                    </div>
                  )}

                  {profileData.groups.length > 0 ? (
                    <ProtocolDetailPanel
                      protocol={profileProto}
                      protocolLabel={profileProtoLabel}
                      groups={profileData.groups}
                      series={profileData.series}
                      scatter={profileData.scatter}
                      recent={profileData.recent}
                      range={blended.range}
                      stepSec={history.step_sec}
                      loading={loading}
                      onZoomRange={onZoomRange}
                      isZoomed={isZoomed}
                      onResetZoom={onResetZoom}
                    />
                  ) : (
                    <div className="empty-card">
                      <strong>{profileProtoLabel} 暂无长尾剖面数据</strong>
                      <span>等待小包采样累积或调整时间窗口后查看。</span>
                    </div>
                  )}
                </>
              )}

              {activeSection === 'bulk' && (
                <section className="surface-section">
                  <div className="section-head-row">
                    <h2 className="section-title">
                      {protoFilter === 'all' ? '大包测速明细' : `${activeProtoLabel} 大包测速明细`}
                    </h2>
                    <span className="muted-note tabular">共 {totalBulkRuns} 条记录</span>
                  </div>

                  {pagedBulkRuns.length > 0 ? (
                    <>
                      <div className="table-wrap">
                        <table className="detail-table">
                          <thead>
                            <tr>
                              <th>时间</th>
                              <th>协议 / 栈</th>
                              <th>方向</th>
                              <th>状态</th>
                              <th>建连</th>
                              <th>RTT P50 / P95 / P99</th>
                              <th>抖动 / 长尾比</th>
                              <th>重传 / 丢包</th>
                              <th>吞吐</th>
                            </tr>
                          </thead>
                          <tbody>
                            {pagedBulkRuns.map(r => (
                              <tr key={r.id}>
                                <td className="nowrap tabular">{shortTime(r.created_at)}</td>
                                <td className="nowrap"><strong>{r.protocol.toUpperCase()}</strong> <small className="cell-sub">{(r.ip_family || 'ipv4').toUpperCase()}</small></td>
                                <td className="nowrap">{directionLabel(r.direction, history.task.source_name, history.task.target_name)}</td>
                                <td>
                                  <span className="badge" data-tone={r.success ? 'success' : 'danger'}>
                                    {r.success ? '正常' : (r.error_kind || '失败')}
                                  </span>
                                </td>
                                <td className="nowrap tabular">{r.connect_ms.toFixed(2)} ms</td>
                                <td className="nowrap tabular">
                                  {(r.rtt_p50_ms ?? 0).toFixed(2)} / {(r.rtt_p95_ms ?? 0).toFixed(2)} / {(r.rtt_p99_ms ?? 0).toFixed(2)} ms
                                </td>
                                <td className="nowrap tabular">
                                  {(r.rtt_jitter_ms ?? 0).toFixed(2)} ms · {(r.tail_ratio ?? 0).toFixed(2)}x
                                </td>
                                <td className="nowrap tabular">{r.retransmits ?? 0} / {((r.loss_rate ?? 0) * 100).toFixed(2)}%</td>
                                <td className="nowrap tabular">{r.throughput_mbps} Mbps</td>
                              </tr>
                            ))}
                          </tbody>
                        </table>
                      </div>

                      <div className="table-pager" role="navigation" aria-label="大包测速明细分页">
                        <div className="pager-meta">
                          <span className="tabular">第 {safeBulkPage} / {totalBulkPages} 页 · 共 {totalBulkRuns} 条</span>
                          <div className="pager-size" role="group" aria-label="每页条数">
                            {PAGE_SIZES.map(sz => (
                              <button
                                key={sz}
                                type="button"
                                className="filter-pill"
                                aria-pressed={bulkPageSize === sz}
                                onClick={() => setBulkPageSize(sz)}
                              >
                                {sz}/页
                              </button>
                            ))}
                          </div>
                        </div>

                        <div className="pager-controls">
                          <button
                            type="button"
                            className="pager-btn"
                            disabled={safeBulkPage <= 1}
                            onClick={() => setBulkPage(p => Math.max(1, p - 1))}
                          >
                            上一页
                          </button>
                          {buildPageButtons(safeBulkPage, totalBulkPages).map((item, idx) =>
                            item === 'ellipsis' ? (
                              <span key={`el-${idx}`} className="muted-note">…</span>
                            ) : (
                              <button
                                key={item}
                                type="button"
                                className={item === safeBulkPage ? 'pager-btn is-active' : 'pager-btn'}
                                aria-current={item === safeBulkPage ? 'page' : undefined}
                                onClick={() => setBulkPage(item)}
                              >
                                {item}
                              </button>
                            ),
                          )}
                          <button
                            type="button"
                            className="pager-btn"
                            disabled={safeBulkPage >= totalBulkPages}
                            onClick={() => setBulkPage(p => Math.min(totalBulkPages, p + 1))}
                          >
                            下一页
                          </button>
                        </div>
                      </div>
                    </>
                  ) : (
                    <div className="empty-card">
                      <strong>{activeProtoLabel} 暂无大包测速记录</strong>
                      <span>等待周期大包测速执行，或在管理端点击「测大包」触发一次。</span>
                    </div>
                  )}
                </section>
              )}
            </>
          ) : (
            <div className="empty-card">
              <strong>暂无该任务历史数据</strong>
              <span>请稍后重试或返回节点列表。</span>
            </div>
          )}
        </section>
      </div>
    </motion.div>
  )
}
