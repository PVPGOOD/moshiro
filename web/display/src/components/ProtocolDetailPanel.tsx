import { useMemo, useState } from 'react'
import { TelemetryChart, formatHoverStamp, protoSeriesMeta, type ProbeScatterPoint, type ProbeSeriesBucket, type SeriesPoint, type TimeRange } from '../charts'
import { createBandScale, createLinearScale } from '../charts/math'
import { formatBytes } from '../format'
import type { ProtocolComparison, PublicProbeRun } from '../types'

type Props = {
  protocol: string
  protocolLabel: string
  groups: ProtocolComparison[]
  series: ProbeSeriesBucket[]
  scatter: ProbeScatterPoint[]
  recent: PublicProbeRun[]
  range: TimeRange
  stepSec: number
  loading?: boolean
  onZoomRange?: (range: TimeRange) => void
  isZoomed?: boolean
  onResetZoom?: () => void
}

function tailTone(ratio: number): 'success' | 'warning' | 'danger' | 'neutral' {
  if (ratio <= 0) return 'neutral'
  if (ratio <= 2.0) return 'success'
  if (ratio <= 4.0) return 'warning'
  return 'danger'
}

function tailLabel(ratio: number): string {
  if (ratio <= 0) return '—'
  if (ratio <= 2.0) return '稳定'
  if (ratio <= 4.0) return '轻度长尾'
  return '显著长尾'
}

export function ProtocolDetailPanel({
  protocol,
  protocolLabel,
  groups,
  series,
  scatter,
  recent,
  range,
  stepSec,
  loading = false,
  onZoomRange,
  isZoomed = false,
  onResetZoom,
}: Props) {
  const [hoverSpikeIdx, setHoverSpikeIdx] = useState<number | null>(null)
  const color = protoSeriesMeta(protocol).color

  const agg = useMemo(() => {
    if (groups.length === 0) return null
    let runs = 0
    let okRuns = 0
    let minRTT = Infinity
    let maxRTT = 0
    let p50Sum = 0
    let p95Sum = 0
    let p99Max = 0
    let jitterSum = 0
    let connSum = 0
    let connP95Max = 0
    let tlsSum = 0
    let ttfbSum = 0
    let ttfbP95Max = 0
    let tpSum = 0
    let lossSum = 0
    let retrans = 0
    let samples = 0
    for (const g of groups) {
      runs += g.runs
      okRuns += g.success_runs
      if (g.rtt_min_ms > 0 && g.rtt_min_ms < minRTT) minRTT = g.rtt_min_ms
      if (g.rtt_max_ms > maxRTT) maxRTT = g.rtt_max_ms
      p50Sum += g.rtt_p50_ms
      p95Sum += g.rtt_p95_ms
      if (g.rtt_p99_ms > p99Max) p99Max = g.rtt_p99_ms
      jitterSum += g.avg_jitter_ms
      connSum += g.avg_connect_ms
      if ((g.p95_connect_ms ?? 0) > connP95Max) connP95Max = g.p95_connect_ms ?? 0
      tlsSum += g.avg_tls_ms
      ttfbSum += g.avg_ttfb_ms
      if ((g.p95_ttfb_ms ?? 0) > ttfbP95Max) ttfbP95Max = g.p95_ttfb_ms ?? 0
      tpSum += g.avg_throughput_mbps
      lossSum += g.avg_loss_rate
      retrans += g.total_retransmits
      samples += g.rtt_sample_count
    }
    const n = groups.length
    const p50 = p50Sum / n
    const p95 = p95Sum / n
    const p99 = p99Max
    const tailRatio = p50 > 0 && p99 > 0 ? p99 / p50 : 0
    return {
      runs,
      okRuns,
      successRate: runs > 0 ? (okRuns / runs) * 100 : 0,
      minRTT: Number.isFinite(minRTT) ? minRTT : 0,
      p50,
      p95,
      p99,
      maxRTT: Math.max(maxRTT, p99),
      tailRatio,
      avgJitter: jitterSum / n,
      avgConn: connSum / n,
      p95Conn: connP95Max,
      avgTLS: tlsSum / n,
      avgTTFB: ttfbSum / n,
      p95TTFB: ttfbP95Max,
      avgTp: tpSum / n,
      avgLoss: lossSum / n,
      retrans,
      samples,
    }
  }, [groups])

  // Extract latest transport details from recent runs (CWND, PMTU, congestion control, ALPN, TLS).
  const transport = useMemo(() => {
    let cwnd = 0
    let maxCwnd = 0
    let pmtu = 0
    let cc = ''
    let alpn = ''
    let tlsVer = ''
    let delivery = 0
    for (const r of recent) {
      if (r.cwnd_bytes && cwnd === 0) cwnd = r.cwnd_bytes
      if (r.max_cwnd_bytes && r.max_cwnd_bytes > maxCwnd) maxCwnd = r.max_cwnd_bytes
      if (r.pmtu_bytes && pmtu === 0) pmtu = r.pmtu_bytes
      if (r.congestion_algo && !cc) cc = r.congestion_algo
      if (r.alpn && !alpn) alpn = r.alpn
      if (r.tls_version && !tlsVer) tlsVer = r.tls_version
      if (r.delivery_rate_mbps && r.delivery_rate_mbps > delivery) delivery = r.delivery_rate_mbps
    }
    return { cwnd, maxCwnd, pmtu, cc, alpn, tlsVer, delivery }
  }, [recent])

  // Build jitter series and long-tail spike bars from current window points.
  const { jitterPoints, tailSpikes } = useMemo(() => {
    const inRangeSeries = series.filter(b => b.ts >= range.from - stepSec && b.ts <= range.to + stepSec)
    const inRangeScatter = scatter.filter(sc => sc.ts >= range.from && sc.ts <= range.to)
    const useScatter = inRangeSeries.length < 2 && inRangeScatter.length > 0

    const byTS = new Map<number, { ts: number; jSum: number; jMin: number; jMax: number; p50Sum: number; p99Max: number; n: number }>()
    const push = (ts: number, jitter: number, p50: number, p99: number) => {
      const cur = byTS.get(ts) ?? { ts, jSum: 0, jMin: jitter, jMax: jitter, p50Sum: 0, p99Max: 0, n: 0 }
      cur.jSum += jitter
      if (jitter < cur.jMin) cur.jMin = jitter
      if (jitter > cur.jMax) cur.jMax = jitter
      cur.p50Sum += p50
      if (p99 > cur.p99Max) cur.p99Max = p99
      cur.n += 1
      byTS.set(ts, cur)
    }

    if (useScatter) {
      for (const sc of inRangeScatter) {
        if (!sc.success) continue
        const j = sc.rtt_jitter_ms && sc.rtt_jitter_ms > 0
          ? sc.rtt_jitter_ms
          : Math.max(0, (sc.rtt_p95_ms ?? sc.rtt_p99_ms) - sc.rtt_p50_ms)
        push(sc.ts, j, sc.rtt_p50_ms, sc.rtt_p99_ms)
      }
    } else {
      for (const b of inRangeSeries) {
        if (b.success_runs <= 0) continue
        const j = b.rtt_jitter_ms && b.rtt_jitter_ms > 0
          ? b.rtt_jitter_ms
          : Math.max(0, b.rtt_p95_ms - b.rtt_p50_ms)
        push(b.ts, j, b.rtt_p50_ms, b.rtt_p99_ms)
      }
    }

    const sorted = [...byTS.values()].sort((a, b) => a.ts - b.ts)
    const jPts: SeriesPoint[] = sorted.map(x => ({
      ts: x.ts,
      avg: x.jSum / x.n,
      min: x.jMin,
      max: x.jMax,
    }))
    const spikes = sorted.slice(-40).map(x => {
      const p50 = x.p50Sum / x.n
      const ratio = p50 > 0 && x.p99Max > 0 ? x.p99Max / p50 : 1
      return { ts: x.ts, p50, p99: x.p99Max, ratio }
    })
    return { jitterPoints: jPts, tailSpikes: spikes }
  }, [series, scatter, range.from, range.to, stepSec])

  if (!agg) return null

  const scaleMax = Math.max(0.1, agg.maxRTT)
  const pctOf = (v: number) => Math.max(0, Math.min(100, (v / scaleMax) * 100))
  const maxSpikeRatio = Math.max(2, ...tailSpikes.map(s => s.ratio))

  const isTCP = protocol === 'tcp'
  const isQUIC = protocol === 'quic'

  return (
    <div className="proto-detail-stack">
      <section className="surface-section">
        <div className="sidebar-card-head">
          <h2 className="section-title">{protocolLabel} 长尾延迟剖面与传输层明细</h2>
          <span className="badge" data-tone={tailTone(agg.tailRatio)}>
            长尾比 {agg.tailRatio.toFixed(2)}x · {tailLabel(agg.tailRatio)}
          </span>
        </div>

        <div className="tail-profile-box">
          <div className="tail-bar-track" aria-label="延迟分位分布">
            <span
              className="tail-bar-whisker"
              style={{ left: `${pctOf(agg.minRTT)}%`, width: `${Math.max(1, pctOf(agg.maxRTT) - pctOf(agg.minRTT))}%` }}
            />
            <span
              className="tail-bar-core"
              style={{
                left: `${pctOf(agg.p50)}%`,
                width: `${Math.max(1.5, pctOf(agg.p95) - pctOf(agg.p50))}%`,
                backgroundColor: color,
              }}
            />
            <span
              className="tail-bar-tail"
              style={{
                left: `${pctOf(agg.p95)}%`,
                width: `${Math.max(1, pctOf(agg.p99) - pctOf(agg.p95))}%`,
              }}
            />
            <span className="tail-bar-marker is-p50" style={{ left: `${pctOf(agg.p50)}%`, borderColor: color }} title={`P50 ${agg.p50.toFixed(2)} ms`} />
            <span className="tail-bar-marker is-p99" style={{ left: `${pctOf(agg.p99)}%` }} title={`P99 ${agg.p99.toFixed(2)} ms`} />
          </div>

          <div className="tail-quantile-grid">
            <div className="tail-q-item"><span>Min</span><strong className="tabular">{agg.minRTT.toFixed(2)} ms</strong></div>
            <div className="tail-q-item"><span>P50 中位</span><strong className="tabular">{agg.p50.toFixed(2)} ms</strong></div>
            <div className="tail-q-item"><span>P95</span><strong className="tabular">{agg.p95.toFixed(2)} ms</strong></div>
            <div className="tail-q-item"><span>P99 长尾</span><strong className="tabular">{agg.p99.toFixed(2)} ms</strong></div>
            <div className="tail-q-item"><span>Max 峰值</span><strong className="tabular">{agg.maxRTT.toFixed(2)} ms</strong></div>
            <div className="tail-q-item"><span>平均抖动</span><strong className="tabular">{agg.avgJitter.toFixed(2)} ms</strong></div>
          </div>
        </div>

        <div className="proto-strip">
          <div className="proto-chip">
            <span className="proto-chip-name">{isQUIC ? 'QUIC 建连' : '建连耗时'}</span>
            <span className="proto-chip-val">
              {agg.avgConn.toFixed(2)} ms
              {agg.p95Conn > 0 ? <small className="cell-sub"> (P95 {agg.p95Conn.toFixed(1)})</small> : null}
            </span>
          </div>

          {!isTCP && (
            <div className="proto-chip">
              <span className="proto-chip-name">{isQUIC ? 'TLS / ALPN' : 'TLS / TTFB'}</span>
              <span className="proto-chip-val">
                {isQUIC
                  ? (transport.alpn || transport.tlsVer || `${agg.avgTLS.toFixed(2)} ms`)
                  : `${agg.avgTLS.toFixed(2)} / ${agg.avgTTFB.toFixed(2)} ms`}
              </span>
            </div>
          )}

          <div className="proto-chip">
            <span className="proto-chip-name">重传 / 丢包</span>
            <span className="proto-chip-val">{agg.retrans} / {(agg.avgLoss * 100).toFixed(2)}%</span>
          </div>

          <div className="proto-chip">
            <span className="proto-chip-name">平均吞吐</span>
            <span className="proto-chip-val">{agg.avgTp.toFixed(1)} Mbps</span>
          </div>

          {(isTCP || transport.cwnd > 0 || transport.maxCwnd > 0) && (
            <div className="proto-chip">
              <span className="proto-chip-name">拥塞窗口 CWND</span>
              <span className="proto-chip-val">
                {transport.cwnd > 0 ? formatBytes(transport.cwnd) : '—'}
                {transport.maxCwnd > 0 ? <small className="cell-sub"> / 峰 {formatBytes(transport.maxCwnd)}</small> : null}
              </span>
            </div>
          )}

          {(transport.cc || transport.pmtu > 0 || agg.samples > 0) && (
            <div className="proto-chip">
              <span className="proto-chip-name">{transport.cc ? '拥塞算法 / PMTU' : 'RTT 采样数'}</span>
              <span className="proto-chip-val">
                {transport.cc
                  ? `${transport.cc}${transport.pmtu > 0 ? ` · ${transport.pmtu}B` : ''}`
                  : transport.pmtu > 0
                    ? `${transport.pmtu} B`
                    : `${agg.samples} 次`}
              </span>
            </div>
          )}
        </div>
      </section>

      <div className="proto-detail-charts">
        <section className="surface-section">
          <TelemetryChart
            title={`${protocolLabel} 延迟抖动曲线`}
            unit=" ms"
            color={color}
            points={jitterPoints}
            range={range}
            stepSec={stepSec}
            decimals={2}
            loading={loading}
            onZoomRange={onZoomRange}
            isZoomed={isZoomed}
            onResetZoom={onResetZoom}
          />
        </section>

        {tailSpikes.length > 0 && (() => {
          const barW = 720
          const barH = 128
          const bPadL = 42
          const bPadR = 14
          const bPadT = 12
          const bPadB = 22
          const bInnerW = barW - bPadL - bPadR
          const bInnerH = barH - bPadT - bPadB
          const keys = tailSpikes.map((s, i) => `${s.ts}-${i}`)
          const xBand = createBandScale(keys, bPadL, bInnerW, 0.25)
          const yBar = createLinearScale(maxSpikeRatio * 1.12, bPadT, bInnerH)
          const hovered = hoverSpikeIdx !== null ? tailSpikes[hoverSpikeIdx] : tailSpikes[tailSpikes.length - 1]
          const warnY = yBar(2.5)
          return (
            <section className="surface-section">
              <div className="sidebar-card-head">
                <h2 className="section-title">{protocolLabel} 长尾倍率尖峰（P99 / P50）</h2>
                {hovered && (
                  <span className="chart-readout tabular">
                    {formatHoverStamp(hovered.ts, stepSec)} · P50 {hovered.p50.toFixed(2)} / P99 {hovered.p99.toFixed(2)} ms · <strong>{hovered.ratio.toFixed(2)}x</strong>
                  </span>
                )}
              </div>
              <svg
                className="chart-svg"
                viewBox={`0 0 ${barW} ${barH}`}
                role="img"
                aria-label={`${protocolLabel} 长尾倍率分布`}
                onMouseLeave={() => setHoverSpikeIdx(null)}
              >
                {yBar.ticks(3).map(v => {
                  const y = yBar(v)
                  return (
                    <g key={v}>
                      <line x1={bPadL} y1={y} x2={barW - bPadR} y2={y} className="chart-grid" />
                      <text x={bPadL - 6} y={y + 3.5} textAnchor="end" className="chart-axis-text">{v}x</text>
                    </g>
                  )
                })}
                {warnY >= bPadT && warnY <= bPadT + bInnerH && (
                  <line x1={bPadL} y1={warnY} x2={barW - bPadR} y2={warnY} className="chart-extrema-line is-max" />
                )}
                {tailSpikes.map((sp, idx) => {
                  const x = xBand(keys[idx]) ?? bPadL
                  const w = Math.max(2, xBand.bandwidth())
                  const y = yBar(sp.ratio)
                  const h = Math.max(2, bPadT + bInnerH - y)
                  const tone = sp.ratio >= 4 ? 'danger' : sp.ratio >= 2.5 ? 'warning' : 'normal'
                  return (
                    <rect
                      key={keys[idx]}
                      x={x}
                      y={y}
                      width={w}
                      height={h}
                      rx={2}
                      className={`tail-spike-rect is-${tone}${hoverSpikeIdx === idx ? ' is-hovered' : ''}`}
                      onMouseEnter={() => setHoverSpikeIdx(idx)}
                    />
                  )
                })}
                <text x={bPadL} y={barH - 5} textAnchor="start" className="chart-axis-text">
                  {formatHoverStamp(tailSpikes[0].ts, stepSec)}
                </text>
                <text x={barW - bPadR} y={barH - 5} textAnchor="end" className="chart-axis-text">
                  {formatHoverStamp(tailSpikes[tailSpikes.length - 1].ts, stepSec)}
                </text>
              </svg>
            </section>
          )
        })()}
      </div>
    </div>
  )
}
