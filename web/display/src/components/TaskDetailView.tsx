import { useMemo, useState } from 'react'
import { motion } from 'motion/react'
import { sectionMotion } from '@shared/motion'
import {
  ProbeCompareChart,
  TimeWindowScrubber,
  type ChartMode,
  type ProbeMetricKind,
  type TimeRange,
} from '../charts'
import { directionLabel, shortTime } from '../format'
import { DisplayIcon } from '../Icon'
import type { TaskHistoryResponse } from '../types'

type ProtocolFilter = 'all' | 'tcp' | 'quic' | 'h1' | 'h2' | 'h3'

type Props = {
  taskId: number
  history: TaskHistoryResponse | null
  loading: boolean
  timeRange: TimeRange
  onTimeRangeChange: (r: TimeRange) => void
  chartMode: ChartMode
  onChartModeChange: (m: ChartMode) => void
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
  throughput: '吞吐 Mbps',
  success: '成功率 %',
}

const PROTOCOL_CATS: Array<{ id: ProtocolFilter; label: string }> = [
  { id: 'all', label: '全部协议' },
  { id: 'tcp', label: 'Raw TCP' },
  { id: 'quic', label: 'Raw QUIC' },
  { id: 'h1', label: 'HTTP/1.1' },
  { id: 'h2', label: 'HTTP/2' },
  { id: 'h3', label: 'HTTP/3' },
]

export function TaskDetailView({
  taskId,
  history,
  loading,
  timeRange,
  onTimeRangeChange,
  chartMode,
  onChartModeChange,
  probeMetric,
  onProbeMetricChange,
  probeDir,
  onProbeDirChange,
  probeFamily,
  onProbeFamilyChange,
  onBack,
}: Props) {
  const [protoFilter, setProtoFilter] = useState<ProtocolFilter>('all')

  const filteredData = useMemo(() => {
    if (!history) return null
    const series = history.series ?? []
    const scatter = history.scatter ?? []
    const groups = history.compare?.groups ?? []
    const recent = history.recent ?? []
    if (protoFilter === 'all') {
      return { series, scatter, groups, recent }
    }
    return {
      series: series.filter(b => b.protocol === protoFilter),
      scatter: scatter.filter(p => p.protocol === protoFilter),
      groups: groups.filter(g => g.protocol === protoFilter),
      recent: recent.filter(r => r.protocol === protoFilter),
    }
  }, [history, protoFilter])

  const protoCounts = useMemo(() => {
    const counts: Record<ProtocolFilter, number> = { all: 0, tcp: 0, quic: 0, h1: 0, h2: 0, h3: 0 }
    if (!history) return counts
    for (const g of history.compare?.groups ?? []) {
      counts.all += g.runs
      const p = g.protocol as ProtocolFilter
      if (p in counts && p !== 'all') counts[p] += g.runs
    }
    return counts
  }, [history])

  const activeProtoLabel = PROTOCOL_CATS.find(c => c.id === protoFilter)?.label ?? '全部协议'
  const stackLabel = probeFamily === '' ? '全部栈' : probeFamily.toUpperCase()
  const dirLabel =
    probeDir === 'a_to_b' && history
      ? `${history.task.source_name} → ${history.task.target_name}`
      : probeDir === 'b_to_a' && history
        ? `${history.task.target_name} → ${history.task.source_name}`
        : '双向'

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
          {history && (
            <span className="muted-note">
              {history.task.protocol_label}
              {history.task.interval_sec > 0 ? ` · 每 ${history.task.interval_sec} 秒` : ''}
            </span>
          )}
        </div>
        {history && (
          <div className="detail-hero-meta">
            <div className="detail-meta-group">
              <span><strong>{history.task.source_name}</strong> {history.task.bidirectional ? '↔' : '→'} <strong>{history.task.target_name}</strong></span>
            </div>
            <div className="detail-meta-group">
              <span>{activeProtoLabel} · {METRIC_LABELS[probeMetric]} · {dirLabel} · {stackLabel}</span>
            </div>
          </div>
        )}
      </header>

      <div className="detail-workspace-left">
        <aside className="detail-sidebar" aria-label="协议分类与筛选">
          <section className="sidebar-card">
            <div className="sidebar-card-head">
              <h2 className="sidebar-card-title">协议分类</h2>
            </div>
            <nav className="live-metric-list" aria-label="按协议筛选">
              {PROTOCOL_CATS.map(item => {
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
                      <span className="muted-note mono">{cnt > 0 ? `${cnt} 次` : '—'}</span>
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
            <div className="empty-card"><span>加载互测历史趋势…</span></div>
          ) : history && filteredData ? (
            <>
              <div className="telemetry-panel">
                <div className="telemetry-panel-bar">
                  <div className="metric-tab-strip" role="tablist" aria-label="探测指标切换">
                    {([['rtt', '延迟 RTT'], ['throughput', '吞吐 Mbps'], ['success', '成功率 %']] as const).map(([k, label]) => (
                      <button
                        key={k}
                        type="button"
                        role="tab"
                        aria-selected={probeMetric === k}
                        className={probeMetric === k ? 'metric-tab is-active' : 'metric-tab'}
                        onClick={() => onProbeMetricChange(k)}
                      >
                        <span>{label}</span>
                      </button>
                    ))}
                  </div>
                  <div className="segmented" role="group" aria-label="图表形态">
                    {([['both', '折线+长尾点'], ['line', '折线'], ['dots', '散点']] as const).map(([m, label]) => (
                      <button key={m} type="button" aria-pressed={chartMode === m} onClick={() => onChartModeChange(m)}>{label}</button>
                    ))}
                  </div>
                </div>

                <div className="telemetry-chart-stage">
                  <ProbeCompareChart
                    series={filteredData.series}
                    scatter={filteredData.scatter}
                    range={timeRange}
                    metric={probeMetric}
                    mode={chartMode}
                  />
                </div>

                <div className="telemetry-scrubber-dock">
                  <TimeWindowScrubber
                    range={timeRange}
                    onChange={onTimeRangeChange}
                    activityTimestamps={(history.series ?? []).map(b => b.ts)}
                    activeDays={history.active_days}
                  />
                </div>
              </div>

              {filteredData.groups.length > 0 && (
                <section className="surface-section">
                  <h2 className="section-title">
                    {protoFilter === 'all' ? '窗口内协议对比（IPv4 / IPv6 分栈）' : `${activeProtoLabel} 窗口汇总`}
                  </h2>
                  <div className="table-wrap">
                    <table className="detail-table">
                      <thead>
                        <tr>
                          <th>协议</th>
                          <th>方向 / 栈</th>
                          <th>成功率</th>
                          <th>建连 / TTFB</th>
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
                            <td className="nowrap mono">{g.avg_connect_ms} / {g.avg_ttfb_ms} ms</td>
                            <td className="nowrap mono">{g.rtt_p50_ms} / {g.rtt_p95_ms} / {g.rtt_p99_ms} ms</td>
                            <td className="nowrap mono">{g.tail_ratio}x</td>
                            <td className="nowrap mono">{g.avg_throughput_mbps} Mbps</td>
                            <td className="nowrap mono">{g.total_retransmits} / {(g.avg_loss_rate * 100).toFixed(2)}%</td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                </section>
              )}

              {filteredData.recent.length > 0 && (
                <section className="surface-section">
                  <h2 className="section-title">
                    {protoFilter === 'all' ? '最近探测明细' : `${activeProtoLabel} 最近探测明细`}
                  </h2>
                  <div className="table-wrap">
                    <table className="detail-table">
                      <thead>
                        <tr>
                          <th>时间</th>
                          <th>协议 / 栈</th>
                          <th>方向</th>
                          <th>状态</th>
                          <th>RTT P50 / P99</th>
                          <th>吞吐</th>
                        </tr>
                      </thead>
                      <tbody>
                        {filteredData.recent.slice(0, 15).map(r => (
                          <tr key={r.id}>
                            <td className="nowrap mono">{shortTime(r.created_at)}</td>
                            <td className="nowrap"><strong>{r.protocol.toUpperCase()}</strong> <small className="cell-sub">{(r.ip_family || 'ipv4').toUpperCase()}</small></td>
                            <td className="nowrap">{directionLabel(r.direction, history.task.source_name, history.task.target_name)}</td>
                            <td>
                              <span className="badge" data-tone={r.success ? 'success' : 'danger'}>
                                {r.success ? `${r.http_status || 'ok'}` : (r.error_kind || '失败')}
                              </span>
                            </td>
                            <td className="nowrap mono">{r.rtt_p50_ms ?? 0} / {r.rtt_p99_ms ?? 0} ms</td>
                            <td className="nowrap mono">{r.throughput_mbps} Mbps</td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                </section>
              )}

              {filteredData.groups.length === 0 && filteredData.recent.length === 0 && (
                <div className="empty-card">
                  <strong>{activeProtoLabel} 在当前窗口暂无数据</strong>
                  <span>可切换左侧其他协议或调整时间范围。</span>
                </div>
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
