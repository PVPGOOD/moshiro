import { motion } from 'motion/react'
import { sectionMotion } from '@shared/motion'
import {
  TelemetryChart,
  TimeWindowControl,
  type TimeRange,
  type TimeSelection,
} from '../charts'
import { DisplayIcon } from '../Icon'
import type { DiagHistoryResponse } from '../types'

type Props = {
  diagId: number
  history: DiagHistoryResponse | null
  loading: boolean
  error?: string | null
  onRetry?: () => void
  timeSelection: TimeSelection
  onTimeSelectionChange: (s: TimeSelection) => void
  resolvedRange: TimeRange
  isZoomed?: boolean
  onZoomRange?: (range: TimeRange) => void
  onResetZoom?: () => void
  onBack: () => void
}

export function DiagDetailView({
  diagId,
  history,
  loading,
  error,
  onRetry,
  timeSelection,
  onTimeSelectionChange,
  resolvedRange,
  isZoomed = false,
  onZoomRange,
  onResetZoom,
  onBack,
}: Props) {
  const effectiveRange = resolvedRange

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
        </div>
        {history && (
          <div className="detail-hero-meta">
            <div className="detail-meta-group">
              <span><strong>{history.task.agent_name}</strong> → <strong>{history.task.target_agent_name || history.task.target}</strong></span>
              <span>· {history.task.kind_label}</span>
              <span>· 24h 连通率 <strong className="tabular">{history.task.success_rate_24h}%</strong></span>
            </div>
          </div>
        )}
      </header>

      {loading && !history ? (
        <div className="empty-card" role="status">
          <strong>正在加载单测历史趋势…</strong>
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
      ) : history ? (
        <>
          {error && (
            <div className="chart-error-box" role="alert">
              <span>{error}</span>
              {onRetry && (
                <button type="button" className="tonal-btn" onClick={onRetry}>重新加载</button>
              )}
            </div>
          )}
          <div className="telemetry-panel">
            <div className="telemetry-chart-stage">
              <TelemetryChart
                title={`${history.task.kind_label} 延迟趋势`}
                icon="radar"
                unit="ms"
                points={(history.series ?? []).map(b => ({ ts: b.ts, avg: b.latency_ms }))}
                range={effectiveRange}
                stepSec={history.step_sec}
                color="#2d55a6"
                showPeakBands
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
                allowSeconds={false}
                minMinute={Math.max(1, Math.ceil((history.task.interval_sec || 60) / 60))}
                title="探测窗口"
              />
            </div>
          </div>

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
                        <td className="tabular">{String(h.hop ?? idx + 1)}</td>
                        <td className="mono">{h.timeout ? '*' : String(h.ip || '—')}</td>
                        <td>{[h.asn, h.country ? `[${String(h.country)}]` : '', h.org].filter(Boolean).join(' ') || '—'}</td>
                        <td className="nowrap tabular">{h.timeout ? '—' : `${String(h.avg_ms ?? 0)} ms`}</td>
                        <td className="tabular">{(Number(h.loss_rate ?? 0) * 100).toFixed(0)}%</td>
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
