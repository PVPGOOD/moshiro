import { useMemo } from 'react'
import { formatBytesRate, type NetRatePoint, type TimeRange } from './helpers'
import { telemetryGapThreshold } from './math'
import { TimeSeriesChart, type ChartSeries } from './TimeSeriesChart'

export function NetTrafficChart({
  points,
  range,
  stepSec,
  showPeakBands = false,
  loading = false,
  onZoomRange,
  isZoomed = false,
  onResetZoom,
}: {
  points: NetRatePoint[]
  range: TimeRange
  stepSec?: number
  showPeakBands?: boolean
  loading?: boolean
  onZoomRange?: (range: TimeRange) => void
  isZoomed?: boolean
  onResetZoom?: () => void
}) {
  const series = useMemo<ChartSeries[]>(
    () => [
      {
        id: 'tx',
        label: '出站',
        color: '#2d55a6',
        points: points.map(p => ({ ts: p.ts, value: p.txBps, max: p.txMaxBps })),
      },
      {
        id: 'rx',
        label: '入站',
        color: '#226344',
        points: points.map(p => ({ ts: p.ts, value: p.rxBps, max: p.rxMaxBps })),
      },
    ],
    [points],
  )

  return (
    <TimeSeriesChart
      title="主机网络速率"
      icon="speed"
      ariaLabel="主机网络上下行速率趋势图"
      series={series}
      range={range}
      stepSec={stepSec}
      gapSec={telemetryGapThreshold(stepSec)}
      minCeiling={1024}
      padLeft={64}
      height={228}
      showLegend
      showPeakBands={showPeakBands}
      loading={loading}
      onZoomRange={onZoomRange}
      isZoomed={isZoomed}
      onResetZoom={onResetZoom}
      formatValue={formatBytesRate}
      formatAxisValue={v => formatBytesRate(v).replace('/s', '')}
    />
  )
}
