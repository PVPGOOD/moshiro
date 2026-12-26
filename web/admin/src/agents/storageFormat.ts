import type { BadgeTone } from '../components'

export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let idx = 0
  let v = bytes
  while (v >= 1024 && idx < units.length - 1) {
    v /= 1024
    idx++
  }
  return `${v >= 100 || idx === 0 ? v.toFixed(0) : v.toFixed(2)} ${units[idx]}`
}

export function pctLabel(part: number, total: number): string {
  if (total <= 0 || part <= 0) return '0%'
  const p = (part * 100) / total
  return `${p >= 10 ? p.toFixed(1) : p.toFixed(2)}%`
}

export function managedTone(state: string): BadgeTone {
  if (state === 'managed') return 'success'
  if (state === 'legacy') return 'warning'
  return 'neutral'
}
