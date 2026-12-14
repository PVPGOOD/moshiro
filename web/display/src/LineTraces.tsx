import { Fragment, useState } from 'react'
import { api } from '@shared/api/client'
import type { Page, TraceDto, TraceSummaryDto } from '@shared/api/types'
import { fmtAgo, fmtMs } from '@shared/format'
import { useQuery } from '@shared/hooks'
import { Chip, Segmented, Spinner } from '@shared/ui'
import { HopTable, LineChip, sourceLabel } from './RouteView'

const WINDOWS = [
  { value: '24h', label: '24 小时' },
  { value: '48h', label: '48 小时' },
  { value: '7d', label: '7 天' },
  { value: '30d', label: '30 天' },
] as const
type Window = (typeof WINDOWS)[number]['value']

const timeOf = (iso: string) => {
  const d = new Date(iso)
  return `${d.getMonth() + 1}/${d.getDate()} ${d.toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit', hour12: false })}`
}

/** 展开一条记录：取逐跳详情并显示。 */
function Detail({ id }: { id: number }) {
  const detail = useQuery(() => api.get<TraceDto>(`/api/public/traces/${id}`), [id])
  if (detail.loading && !detail.data) return <Spinner />
  if (!detail.data) return <span className="muted">取不到这条记录</span>
  return <HopTable hops={detail.data.hops} />
}

/**
 * 线路的自动 trace：高峰时段每 15 分钟、质量变差时、平时每小时一次，拨号方到监听方（正向）和监听方回到拨号方（回程）各一条。
 * 列表标出同一方向的路由变化，点一行看逐跳时延和丢包。
 */
export function LineTraces({ lineId }: { lineId: string }) {
  const [window, setWindow] = useState<Window>('48h')
  const [direction, setDirection] = useState<'' | 'fwd' | 'rev'>('')
  const [open, setOpen] = useState<number | null>(null)
  const query = useQuery(() => api.get<Page<TraceSummaryDto>>(`/api/public/lines/${encodeURIComponent(lineId)}/traces`, { range: window, direction, limit: 300 }), [lineId, window, direction], 60_000)
  const items = query.data?.items ?? []
  // 每个方向按时间从旧到新比较路由标识。
  const changed = new Set<number>()
  for (const dir of ['fwd', 'rev'] as const) {
    let previous: string | null = null
    for (const t of items.filter((x) => x.direction === dir).reverse()) {
      if (previous !== null && t.route_key !== null && t.route_key !== previous) changed.add(t.id)
      previous = t.route_key
    }
  }
  const latest = (dir: 'fwd' | 'rev') => items.find((t) => t.direction === dir && t.route_key !== null)
  return (
    <section className="card trace-card">
      <div className="adaptive-head">
        <b>路由追踪</b>
        <span className="faint">实际走的线路；高峰时段、质量变差时自动 trace，两个方向各一条</span>
        <span className="right row">
          <Segmented<'' | 'fwd' | 'rev'> options={[{ value: '', label: '全部' }, { value: 'fwd', label: '正向' }, { value: 'rev', label: '回程' }]} value={direction} onChange={setDirection} />
          <Segmented<Window> options={WINDOWS.map((w) => ({ value: w.value, label: w.label }))} value={window} onChange={setWindow} />
        </span>
      </div>
      {items.length === 0 ? (
        <p className="muted">{query.loading ? '加载中…' : '这段时间没有记录：节点还没升级到会 trace 的版本，或者还没到 trace 的时间'}</p>
      ) : (
        <>
          <div className="trace-latest">
            {(['fwd', 'rev'] as const).map((dir) => {
              const t = latest(dir)
              return t ? (
                <div key={dir} className="trace-now">
                  <span className="faint">{dir === 'fwd' ? '正向（拨号方 → 监听方）' : '回程（监听方 → 拨号方）'}</span>
                  <div>
                    {t.line ? <LineChip line={t.line} name={t.line_name} /> : <span className="faint">无已知线路分类</span>}
                  </div>
                  <span className="faint">
                    {fmtAgo(t.at)}
                    {t.final_rtt_ms !== null ? ` · ${fmtMs(t.final_rtt_ms)}` : ''}
                  </span>
                </div>
              ) : null
            })}
          </div>
          <table className="table trace-table">
            <thead>
              <tr>
                <th>时间</th>
                <th>方向</th>
                <th>来源</th>
                <th>路由</th>
                <th>时延</th>
              </tr>
            </thead>
            <tbody>
              {items.map((t) => (
                <Fragment key={t.id}>
                  <tr className={`trace-row${open === t.id ? ' open' : ''}`} onClick={() => setOpen(open === t.id ? null : t.id)}>
                    <td>{timeOf(t.at)}</td>
                    <td>{t.direction === 'fwd' ? '正向' : '回程'}</td>
                    <td>
                      <Chip tone={t.source === 'quality' ? 'warn' : ''}>{sourceLabel(t.source)}</Chip>
                    </td>
                    <td>
                      <LineChip line={t.line} name={t.line_name} />
                      {changed.has(t.id) ? <Chip tone="bad">路由变化</Chip> : null}
                      {!t.reached ? <span className="faint"> 未到达目标</span> : null}
                    </td>
                    <td className="num">{t.final_rtt_ms === null ? '—' : fmtMs(t.final_rtt_ms)}</td>
                  </tr>
                  {open === t.id ? (
                    <tr className="trace-detail">
                      <td colSpan={5}>
                        <Detail id={t.id} />
                      </td>
                    </tr>
                  ) : null}
                </Fragment>
              ))}
            </tbody>
          </table>
        </>
      )}
    </section>
  )
}
