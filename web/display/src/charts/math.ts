import { bisector } from 'd3-array'
import { scaleBand, scaleLinear, scaleTime, type ScaleBand, type ScaleLinear, type ScaleTime } from 'd3-scale'
import { area, curveLinear, curveMonotoneX, line } from 'd3-shape'
import { formatAdaptiveTick, formatRelativeAgo, type TimeRange } from './helpers'

export type TimeAxisTick = {
  ts: number
  x: number
  label: string
  subLabel?: string
  anchor: 'start' | 'middle' | 'end'
  isEdge?: boolean
}

export type NoDataGap = {
  from: number
  to: number
}

export function createTimeScale(range: TimeRange, padL: number, innerW: number): ScaleTime<number, number> {
  const from = range.from * 1000
  const to = Math.max(from + 1000, range.to * 1000)
  return scaleTime()
    .domain([new Date(from), new Date(to)])
    .range([padL, padL + innerW])
}

export function createLinearScale(maxVal: number, padT: number, innerH: number, fixedMax?: number): ScaleLinear<number, number> {
  const hi = fixedMax !== undefined ? fixedMax : Math.max(0.1, maxVal)
  const scale = scaleLinear().domain([0, hi]).range([padT + innerH, padT])
  return fixedMax !== undefined ? scale : scale.nice(3)
}

export function createBandScale(keys: string[], padL: number, innerW: number, padding = 0.24): ScaleBand<string> {
  return scaleBand<string>().domain(keys).range([padL, padL + innerW]).padding(padding)
}

export function computeTimeTicks(
  xScale: ScaleTime<number, number>,
  range: TimeRange,
  padL: number,
  innerW: number,
  targetCount = 6,
  showSubLabel = true,
): TimeAxisTick[] {
  const nowSec = Math.floor(Date.now() / 1000)
  const isNearNow = showSubLabel && Math.abs(nowSec - range.to) <= 90

  const makeTick = (ts: number, x: number, anchor: 'start' | 'middle' | 'end', isEdge = false, isRight = false): TimeAxisTick => ({
    ts,
    x,
    label: formatAdaptiveTick(ts, range),
    subLabel: isNearNow ? (isRight ? '现在' : formatRelativeAgo(Math.max(1, range.to - ts))) : undefined,
    anchor,
    isEdge,
  })

  const leftEdge = makeTick(range.from, padL, 'start', true, false)
  const rightEdge = makeTick(range.to, padL + innerW, 'end', true, true)

  const raw = xScale.ticks(targetCount)
  const middle: TimeAxisTick[] = []
  const edgeClearancePx = innerW < 420 ? 52 : 68
  const minGapPx = innerW < 420 ? 64 : 78
  let prevX = padL + edgeClearancePx - minGapPx
  let prevLabel = leftEdge.label

  for (const d of raw) {
    const ts = Math.round(d.getTime() / 1000)
    const x = xScale(d)
    if (x < padL + edgeClearancePx || x > padL + innerW - edgeClearancePx) continue
    const label = formatAdaptiveTick(ts, range)
    if (label === prevLabel || label === rightEdge.label || x - prevX < minGapPx) continue
    prevLabel = label
    prevX = x
    middle.push(makeTick(ts, x, 'middle'))
  }

  return [leftEdge, ...middle, rightEdge]
}

export function telemetryGapThreshold(stepSec?: number): number {
  const s = stepSec && stepSec > 0 ? stepSec : 60
  if (s <= 5) return 45
  if (s < 60) return Math.max(s * 4, 60)
  return Math.max(s * 2.5, 180)
}

export function probeGapThreshold(stepSec?: number): number {
  const s = stepSec && stepSec > 0 ? stepSec : 300
  return Math.max(s * 3.5, 900)
}

// Splits sorted points into contiguous segments separated by gaps larger than gapThresholdSec.
export function splitSegments<T extends { ts: number }>(points: readonly T[], gapThresholdSec: number): T[][] {
  if (points.length === 0) return []
  const segments: T[][] = [[points[0]]]
  for (let i = 1; i < points.length; i++) {
    if (points[i].ts - points[i - 1].ts > gapThresholdSec) {
      segments.push([points[i]])
    } else {
      segments[segments.length - 1].push(points[i])
    }
  }
  return segments
}

// Computes leading, interior, and trailing intervals within range that have no samples.
export function computeNoDataGaps<T extends { ts: number }>(
  points: readonly T[],
  range: TimeRange,
  gapThresholdSec: number,
): NoDataGap[] {
  if (points.length === 0) {
    return range.to > range.from ? [{ from: range.from, to: range.to }] : []
  }
  const gaps: NoDataGap[] = []
  const firstTS = points[0].ts
  if (firstTS - range.from > gapThresholdSec) {
    gaps.push({ from: range.from, to: firstTS })
  }
  for (let i = 1; i < points.length; i++) {
    if (points[i].ts - points[i - 1].ts > gapThresholdSec) {
      gaps.push({ from: points[i - 1].ts, to: points[i].ts })
    }
  }
  const lastTS = points[points.length - 1].ts
  if (range.to - lastTS > gapThresholdSec) {
    gaps.push({ from: lastTS, to: range.to })
  }
  return gaps
}

// Largest-Triangle-Three-Buckets (LTTB) downsampling preserving visual contour without barcode sawtooth noise.
function lttbSegment<T extends { ts: number }>(
  data: readonly T[],
  threshold: number,
  getValue: (d: T) => number,
): T[] {
  const n = data.length
  if (threshold >= n || threshold <= 2) return [...data]

  const sampled: T[] = [data[0]]
  const bucketSize = (n - 2) / (threshold - 2)
  let a = 0

  for (let i = 0; i < threshold - 2; i++) {
    const avgStart = Math.floor((i + 1) * bucketSize) + 1
    const avgEnd = Math.min(Math.floor((i + 2) * bucketSize) + 1, n)
    const avgLen = Math.max(1, avgEnd - avgStart)
    let avgX = 0
    let avgY = 0
    for (let j = avgStart; j < avgEnd; j++) {
      avgX += data[j].ts
      avgY += getValue(data[j])
    }
    avgX /= avgLen
    avgY /= avgLen

    const rangeOffs = Math.floor(i * bucketSize) + 1
    const rangeTo = Math.min(Math.floor((i + 1) * bucketSize) + 1, n - 1)
    const pointAX = data[a].ts
    const pointAY = getValue(data[a])

    let maxArea = -1
    let nextA = rangeOffs
    for (let j = rangeOffs; j < rangeTo; j++) {
      const areaVal = Math.abs(
        (pointAX - avgX) * (getValue(data[j]) - pointAY) -
          (pointAX - data[j].ts) * (avgY - pointAY),
      )
      if (areaVal > maxArea) {
        maxArea = areaVal
        nextA = j
      }
    }
    sampled.push(data[nextA])
    a = nextA
  }
  sampled.push(data[n - 1])
  return sampled
}

// Prepares display-ready gapped points using pixel-proportional LTTB per continuous segment while pinning true global extrema.
export function decimateForDisplay<T extends { ts: number }>(
  points: readonly T[],
  range: TimeRange,
  innerW: number,
  gapThresholdSec: number,
  getValue: (d: T) => number,
  pxPerPoint = 3.2,
): Array<T | null> {
  if (points.length === 0) return []
  const segments = splitSegments(points, gapThresholdSec)
  const totalSpan = Math.max(1, range.to - range.from)

  let globalMaxTS = points[0].ts
  let globalMaxV = getValue(points[0])
  let globalMinTS = points[0].ts
  let globalMinV = globalMaxV
  for (const p of points) {
    const v = getValue(p)
    if (v > globalMaxV) {
      globalMaxV = v
      globalMaxTS = p.ts
    }
    if (v < globalMinV) {
      globalMinV = v
      globalMinTS = p.ts
    }
  }

  const out: Array<T | null> = []
  segments.forEach((seg, idx) => {
    if (idx > 0) out.push(null)
    if (seg.length <= 2) {
      out.push(...seg)
      return
    }
    const segSpan = Math.max(1, seg[seg.length - 1].ts - seg[0].ts)
    const segPx = (segSpan / totalSpan) * innerW
    const target = Math.max(16, Math.round(segPx / pxPerPoint))
    const reduced = lttbSegment(seg, target, getValue)

    const reducedSet = new Set(reduced.map(p => p.ts))
    const extras: T[] = []
    for (const p of seg) {
      if ((p.ts === globalMaxTS || p.ts === globalMinTS) && !reducedSet.has(p.ts)) {
        extras.push(p)
      }
    }
    if (extras.length > 0) {
      out.push(...[...reduced, ...extras].sort((a, b) => a.ts - b.ts))
    } else {
      out.push(...reduced)
    }
  })
  return out
}

export type SmoothedPoint = {
  ts: number
  value: number
}

// Applies a gentle centered Gaussian kernel per contiguous segment (never crossing null gaps,
// pinning endpoints, and clamping strictly within real [min, max]) so dense noisy waveforms
// render as a visibly smooth trend without overshoot or distortion.
export function smoothGappedValues<T extends { ts: number }>(
  points: readonly (T | null)[],
  getValue: (d: T) => number,
): Array<SmoothedPoint | null> {
  if (points.length === 0) return []
  const out: Array<SmoothedPoint | null> = []
  let seg: T[] = []

  const flush = () => {
    if (seg.length === 0) return
    const n = seg.length
    if (n <= 6) {
      for (const p of seg) out.push({ ts: p.ts, value: getValue(p) })
      seg = []
      return
    }
    const radius = n > 40 ? 2 : 1
    const kernel = radius === 2 ? [0.1, 0.2, 0.4, 0.2, 0.1] : [0.22, 0.56, 0.22]

    let segMin = Infinity
    let segMax = -Infinity
    for (const p of seg) {
      const v = getValue(p)
      if (v < segMin) segMin = v
      if (v > segMax) segMax = v
    }

    for (let i = 0; i < n; i++) {
      if (i === 0 || i === n - 1) {
        out.push({ ts: seg[i].ts, value: getValue(seg[i]) })
        continue
      }
      let num = 0
      let den = 0
      for (let k = -radius; k <= radius; k++) {
        const idx = i + k
        if (idx < 0 || idx >= n) continue
        const w = kernel[k + radius]
        num += getValue(seg[idx]) * w
        den += w
      }
      const val = Math.max(segMin, Math.min(segMax, den > 0 ? num / den : getValue(seg[i])))
      out.push({ ts: seg[i].ts, value: val })
    }
    seg = []
  }

  for (const p of points) {
    if (p === null) {
      flush()
      out.push(null)
    } else {
      seg.push(p)
    }
  }
  flush()
  return out
}

export function buildLinearLinePath<T extends { ts: number }>(
  points: readonly (T | null)[],
  xScale: ScaleTime<number, number>,
  yScale: ScaleLinear<number, number>,
  getValue: (d: T) => number,
  smooth = false,
): string {
  const gen = line<T | null>()
    .defined((d): d is T => d !== null && Number.isFinite(getValue(d)))
    .x(d => xScale(new Date(d!.ts * 1000)))
    .y(d => yScale(getValue(d!)))
    .curve(smooth ? curveMonotoneX : curveLinear)
  return gen(points) ?? ''
}

export function buildLinearAreaPath<T extends { ts: number }>(
  points: readonly (T | null)[],
  xScale: ScaleTime<number, number>,
  yScale: ScaleLinear<number, number>,
  y0: (d: T) => number,
  y1: (d: T) => number,
  smooth = false,
): string {
  const gen = area<T | null>()
    .defined((d): d is T => d !== null && Number.isFinite(y0(d)) && Number.isFinite(y1(d)))
    .x(d => xScale(new Date(d!.ts * 1000)))
    .y0(d => yScale(y0(d!)))
    .y1(d => yScale(y1(d!)))
    .curve(smooth ? curveMonotoneX : curveLinear)
  return gen(points) ?? ''
}

export function bisectNearestIndex<T extends { ts: number }>(points: readonly T[], targetTS: number): number {
  if (points.length === 0) return -1
  const b = bisector((d: T) => d.ts)
  const idx = b.center(points, targetTS)
  return Math.max(0, Math.min(points.length - 1, idx))
}

export function bisectNearestTS(timestamps: readonly number[], targetTS: number): number | null {
  if (timestamps.length === 0) return null
  const b = bisector((d: number) => d)
  const idx = b.center(timestamps, targetTS)
  return timestamps[Math.max(0, Math.min(timestamps.length - 1, idx))] ?? null
}
