import { useMemo, useState } from 'react'
import {
  protoSeriesMeta,
  type ProbeMetricKind,
  type ProbeScatterPoint,
  type ProbeSeriesBucket,
  type TimeRange,
} from './helpers'
import { probeGapThreshold, telemetryGapThreshold } from './math'
import { TimeSeriesChart, type ChartSeries } from './TimeSeriesChart'

export function ProbeCompareChart({
  series,
  bulkSeries = [],
  scatter,
  range,
  metric,
  stepSec = 5,
  singleProtocol = false,
  emptyLabel = '所选窗口内暂无探测记录',
  loading = false,
  onZoomRange,
  isZoomed = false,
  onResetZoom,
}: {
  series: ProbeSeriesBucket[]
  bulkSeries?: ProbeSeriesBucket[]
  scatter: ProbeScatterPoint[]
  range: TimeRange
  metric: ProbeMetricKind
  stepSec?: number
  singleProtocol?: boolean
  emptyLabel?: string
  loading?: boolean
  onZoomRange?: (range: TimeRange) => void
  isZoomed?: boolean
  onResetZoom?: () => void
}) {
  const [showTailCurve, setShowTailCurve] = useState(false)
  const isThroughput = metric === 'throughput'
  const activeSeries = isThroughput ? (bulkSeries ?? []) : (series ?? [])
  const safeScatter = scatter ?? []

  const hasMultipleFamilies = useMemo(() => {
    const fams = new Set([
      ...activeSeries.map(b => b.ip_family || 'ipv4'),
      ...safeScatter.map(p => p.ip_family || 'ipv4'),
    ])
    return fams.size > 1
  }, [activeSeries, safeScatter])

  const unit = metric === 'rtt' || metric === 'jitter' ? 'ms' : metric === 'throughput' ? 'Mbps' : '%'
  const decimals = metric === 'rtt' || metric === 'jitter' ? 2 : 1

  const chartSeries = useMemo<ChartSeries[]>(() => {
    const map = new Map<string, Map<number, { ts: number; sum: number; p99Max: number; n: number }>>()
    const effectiveStep = isThroughput ? Math.max(stepSec, 60) : stepSec
    const inRange = activeSeries.filter(b => b.ts >= range.from - effectiveStep && b.ts <= range.to + effectiveStep)

    const push = (skey: string, ts: number, val: number, p99: number) => {
      let pm = map.get(skey)
      if (!pm) {
        pm = new Map()
        map.set(skey, pm)
      }
      const cur = pm.get(ts) ?? { ts, sum: 0, p99Max: 0, n: 0 }
      cur.sum += val
      if (p99 > cur.p99Max) cur.p99Max = p99
      cur.n += 1
      pm.set(ts, cur)
    }

    for (const b of inRange) {
      const fam = b.ip_family || 'ipv4'
      const skey = hasMultipleFamilies ? `${b.protocol}|${fam}` : b.protocol
      const jitterVal =
        b.rtt_jitter_ms !== undefined && b.rtt_jitter_ms > 0
          ? b.rtt_jitter_ms
          : Math.max(0, b.rtt_p95_ms - b.rtt_p50_ms)
      const val =
        metric === 'rtt'
          ? b.rtt_p50_ms
          : metric === 'jitter'
            ? jitterVal
            : metric === 'throughput'
              ? b.throughput_mbps
              : b.success_rate
      push(skey, b.ts, val, b.rtt_p99_ms)
    }

    const order = ['tcp', 'quic', 'tls']
    const keys = [...map.keys()].sort((a, b) => {
      const [pa, fa = ''] = a.split('|')
      const [pb, fb = ''] = b.split('|')
      if (fa !== fb) return fa.localeCompare(fb)
      const ia = order.indexOf(pa)
      const ib = order.indexOf(pb)
      return (ia === -1 ? 99 : ia) - (ib === -1 ? 99 : ib)
    })

    return keys.map(skey => {
      const meta = protoSeriesMeta(skey)
      const pts = [...(map.get(skey)?.values() ?? [])]
        .sort((a, b) => a.ts - b.ts)
        .map(x => ({
          ts: x.ts,
          value: x.sum / x.n,
          overlay: metric === 'rtt' ? x.p99Max : undefined,
          extra: (metric === 'rtt' || metric === 'jitter') && x.p99Max > 0 ? `P99 ${x.p99Max.toFixed(1)}` : undefined,
        }))
      return { id: skey, label: meta.label, color: meta.color, points: pts }
    })
  }, [activeSeries, range.from, range.to, stepSec, isThroughput, metric, hasMultipleFamilies])

  const failureTimestamps = useMemo(
    () => (isThroughput ? [] : safeScatter.filter(sc => !sc.success && sc.ts >= range.from && sc.ts <= range.to).map(sc => sc.ts)),
    [safeScatter, range.from, range.to, isThroughput],
  )

  const isSingleView = singleProtocol || chartSeries.length === 1
  const renderTailOverlay = metric === 'rtt' && isSingleView && showTailCurve

  const footnoteHint =
    metric === 'rtt'
      ? (renderTailOverlay ? '实线 P50，虚线 P99 长尾，红/绿虚线标示最高与最低值' : '高频小包实时 RTT，红/绿虚线标示最高与最低值')
      : metric === 'jitter'
        ? '基于高频小包连续延迟差值（ms），越低越稳定'
        : metric === 'throughput'
          ? '周期 / 手动大包自适应吞吐测速（Mbps）'
          : '高频小包可达率（%），红点标示丢包/超时'

  const gapSec = isThroughput
    ? probeGapThreshold(Math.max(stepSec, 600))
    : (stepSec <= 10 ? telemetryGapThreshold(stepSec) : probeGapThreshold(stepSec))

  return (
    <TimeSeriesChart
      ariaLabel="传输层探测趋势图"
      series={chartSeries}
      range={range}
      stepSec={stepSec}
      gapSec={gapSec}
      fixedMax={metric === 'success' ? 100 : undefined}
      padLeft={56}
      height={240}
      showPeakBands
      showLegend
      allowFocus={!singleProtocol}
      showOverlay={renderTailOverlay}
      failureTimestamps={failureTimestamps}
      footnoteHint={footnoteHint}
      emptyLabel={emptyLabel}
      loading={loading}
      onZoomRange={onZoomRange}
      isZoomed={isZoomed}
      onResetZoom={onResetZoom}
      headerAction={
        metric === 'rtt' && isSingleView ? (
          <button
            type="button"
            className="filter-pill"
            aria-pressed={showTailCurve}
            onClick={() => setShowTailCurve(v => !v)}
          >
            叠加 P99 长尾
          </button>
        ) : undefined
      }
      formatValue={v => `${v.toFixed(decimals)} ${unit}`}
      formatAxisValue={v => `${v >= 10 ? Math.round(v) : Math.round(v * 100) / 100}${unit === '%' ? '%' : ''}`}
    />
  )
}
