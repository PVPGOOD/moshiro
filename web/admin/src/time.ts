const beijingFormatter = new Intl.DateTimeFormat('sv-SE', {
  timeZone: 'Asia/Shanghai',
  year: 'numeric',
  month: '2-digit',
  day: '2-digit',
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hour12: false,
})

function formatRelative(date: Date): string {
  const diffSeconds = Math.floor((Date.now() - date.getTime()) / 1000)
  if (diffSeconds < 60) return '刚刚'
  const totalMinutes = Math.floor(diffSeconds / 60)
  if (totalMinutes < 60) return `${totalMinutes} 分钟前`
  const totalHours = Math.floor(totalMinutes / 60)
  if (totalHours < 24) return `${totalHours} 小时前`
  const days = Math.floor(totalHours / 24)
  const hours = totalHours % 24
  return hours > 0 ? `${days} 天 ${hours} 小时前` : `${days} 天前`
}

/** Formats an RFC 3339 UTC timestamp in Beijing Time (UTC+8) with a relative suffix. */
export function formatLocalTime(iso: string): string {
  const date = new Date(iso)
  if (Number.isNaN(date.getTime())) return iso
  const stamp = beijingFormatter.format(date)
  return `${stamp}（${formatRelative(date)}）`
}

/** Formats an RFC 3339 UTC timestamp compactly as MM-DD HH:mm:ss in Beijing Time (UTC+8). */
export function formatCompactTime(iso: string): string {
  const date = new Date(iso)
  if (Number.isNaN(date.getTime())) return iso
  const stamp = beijingFormatter.format(date)
  return stamp.slice(5)
}
