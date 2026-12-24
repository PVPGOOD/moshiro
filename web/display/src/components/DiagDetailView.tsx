import { motion } from 'motion/react'
import { sectionMotion } from '@shared/motion'
import { TelemetryChart, TimeWindowScrubber, type ChartMode, type TimeRange } from '../charts'
import { DisplayIcon } from '../Icon'
import type { DiagHistoryResponse } from '../types'

type Props = {
  diagId: number
  history: DiagHistoryResponse | null
  loading: boolean
  timeRange: TimeRange
  onTimeRangeChange: (r: TimeRange) => void
  chartMode: ChartMode
  onChartModeChange: (m: ChartMode) => void
  onBack: () => void
}

export function DiagDetailView({
  diagId,
  history,
  loading,
  timeRange,
  onTimeRangeChange,
  chartMode,
  onChartModeChange,
  onBack,
}: Props) {
  return (
    <motion.div key={`diag-${diagId}`} {...sectionMotion} className="canvas-stack">
      <header className="detail-hero-card">
        <div className="detail-hero-top">
          <div className="detail-hero-left">
            <button type="button" className="tonal-btn" onClick={onBack}>
              <DisplayIcon name="arrow_back" size={14} />
              <span>返回节点</span>
            </button>
            <div className="detail-heading-row">
              <DisplayIcon name="radar" size={18} />
              <h1>{history?.task.name ?? '单测任务详情'}</h1>
              {history && (
                <span
                  className="badge"
                  data-tone={history.task.latest_success === undefined ? 'neutral' : history.task.latest_success ? 'success' : 'danger'}
                >
                  {history.task.latest_success === undefined ? '待探测' : history.task.latest_success ? '正常' : (history.task.latest_error_kind || '异常')}
                </span>
              )}
            </div>
          </div>
          <div className="segmented" role="group" aria-label="图表形态">
            {([['both', '折线+点'], ['line', '折线'], ['dots', '点状']] as const).map(([m, label]) => (
              <button key={m} type="button" aria-pressed={chartMode === m} onClick={() => onChartModeChange(m)}>{label}</button>
            ))}
          </div>
        </div>
        {history && (
          <div className="detail-hero-meta">
            <div className="detail-meta-group">
              <span><strong>{history.task.agent_name}</strong> → <strong>{history.task.target_agent_name || history.task.target}</strong></span>
              <span>· {history.task.kind_label}</span>
              <span>· 24h 连通率 <strong className="mono">{history.task.success_rate_24h}%</strong></span>
            </div>
          </div>
        )}
      </header>

      <TimeWindowScrubber
        range={timeRange}
        onChange={onTimeRangeChange}
        activityTimestamps={(history?.series ?? []).map(b => b.ts)}
        activeDays={history?.active_days}
      />

      {loading && !history ? (
        <div className="empty-card"><span>加载单测历史趋势…</span></div>
      ) : history ? (
        <>
          <TelemetryChart
            title={`${history.task.kind_label} 延迟趋势`}
            icon="radar"
            unit="ms"
            points={(history.series ?? []).map(b => ({ ts: b.ts, avg: b.latency_ms }))}
            range={timeRange}
            color="#2d55a6"
            mode={chartMode}
          />

          {history.latest?.pmtu && (
            <section className="surface-section">
              <h2 className="section-title">最新 PMTU / QUIC 1200B 检测</h2>
              <div className="proto-strip">
                <div className="proto-chip">
                  <span className="proto-chip-name">PMTU</span>
                  <span className="proto-chip-val">{String(history.latest.pmtu.pmtu_bytes ?? 0)} B</span>
                </div>
                <div className="proto-chip">
                  <span className="proto-chip-name">QUIC 1200B</span>
                  <span className="proto-chip-val">{history.latest.pmtu.quic_1200_ok ? '通过' : '阻断'}</span>
                </div>
                <div className="proto-chip">
                  <span className="proto-chip-name">1452B</span>
                  <span className="proto-chip-val">{history.latest.pmtu.quic_1452_ok ? '通过' : '未达'}</span>
                </div>
                <div className="proto-chip">
                  <span className="proto-chip-name">黑洞检测</span>
                  <span className="proto-chip-val">{history.latest.pmtu.blackhole_detected ? '疑似黑洞' : '正常'}</span>
                </div>
              </div>
            </section>
          )}

          {history.latest?.trace && Array.isArray(history.latest.trace.hops) && (
            <section className="surface-section">
              <h2 className="section-title">最新路由追踪路径（共 {String(history.latest.trace.total_hops ?? 0)} 跳）</h2>
              <div className="table-wrap">
                <table className="detail-table">
                  <thead>
                    <tr><th>#</th><th>IP / rDNS</th><th>ASN / 归属</th><th>Avg RTT</th><th>丢包</th></tr>
                  </thead>
                  <tbody>
                    {(history.latest.trace.hops as Array<Record<string, unknown>>).map((h, idx) => (
                      <tr key={idx}>
                        <td className="mono">{String(h.hop ?? idx + 1)}</td>
                        <td className="mono">{h.timeout ? '*' : String(h.ip || '—')}</td>
                        <td>{[h.asn, h.country ? `[${String(h.country)}]` : '', h.org].filter(Boolean).join(' ') || '—'}</td>
                        <td className="nowrap mono">{h.timeout ? '—' : `${String(h.avg_ms ?? 0)} ms`}</td>
                        <td className="mono">{(Number(h.loss_rate ?? 0) * 100).toFixed(0)}%</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </section>
          )}
        </>
      ) : (
        <div className="empty-card">
          <strong>暂无该单测历史数据</strong>
          <span>请稍后重试或返回节点列表。</span>
        </div>
      )}
    </motion.div>
  )
}
