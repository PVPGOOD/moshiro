import { useMemo } from 'react'
import type { DisplayIconName } from '../Icon'
import type { SeriesPoint, TimeRange } from './helpers'
import { telemetryGapThreshold } from './math'
import { TimeSeriesChart, type ChartSeries } from './TimeSeriesChart'

export function TelemetryChart({
  title,
  icon,
  unit,
  color,
  points,
  range,
  stepSec,
  fixedMax,
  decimals = 1,
  showPeakBands = false,
  compact = false,
}: {
  title: string
  icon?: DisplayIconName
  unit: string
  color: string
  points: SeriesPoint[]
  range: TimeRange
  stepSec?: number
  fixedMax?: number
  decimals?: number
  showPeakBands?: boolean
  compact?: boolean
}) {
  const series = useMemo<ChartSeries[]>(
    () => [
      {
        id: 'primary',
        label: title,
        color,
        points: points.map(p => ({ ts: p.ts, value: p.avg, min: p.min, max: p.max })),
      },
    ],
    [title, color, points],
  )

  return (
    <TimeSeriesChart
      title={title}
      icon={icon}
      ariaLabel={`${title} 趋势图`}
      series={series}
      range={range}
      stepSec={stepSec}
      gapSec={telemetryGapThreshold(stepSec)}
      fixedMax={fixedMax}
      padLeft={54}
      height={compact ? 182 : 228}
      showPeakBands={showPeakBands}
      formatValue={v => `${v.toFixed(decimals)}${unit}`}
      formatAxisValue={v => `${v >= 10 ? Math.round(v) : Math.round(v * 100) / 100}${unit}`}
    />
  )
}
