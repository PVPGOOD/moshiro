import { api } from '@shared/api/client'
import type { OverviewDto } from '@shared/api/types'
import { useQuery } from '@shared/hooks'
import type { LinkDto } from '@shared/api/types'

/** 线路质量：摘要里的 RTT 中位数（毫秒）和总丢包率（百分比，0.5 就是 0.5%）。 */
export type LineQuality = { rtt: number | null; loss: number | null }

/** 线路 id 是 <监听方>~<拨号方>。 */
export const lineIdOf = (link: LinkDto) => `${link.listener_id}~${link.dialer_id}`

/** 每条线路近 3 小时的 RTT 中位数和丢包（百分比），键是线路 id（<监听方>~<拨号方>）；没有数据的线路不在里面。 */
export function useLineQuality(): Record<string, LineQuality> {
  const overview = useQuery(() => api.get<OverviewDto>('/api/public/overview', { range: '3h', metrics: 'rtt.p50,loss.total', ip_version: 'ipv4' }), [], 30_000)
  return Object.fromEntries((overview.data?.lines ?? []).map((line) => [line.id, { rtt: line.summary.metrics['rtt.p50'] ?? null, loss: line.summary.metrics['loss.total'] ?? null }]))
}
