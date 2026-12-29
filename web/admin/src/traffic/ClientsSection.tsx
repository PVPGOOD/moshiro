import { type TrafficClients, type TrafficFilterParams } from '../api'
import { PaginationBar } from '../components'
import { formatLocalTime } from '../time'
import { type TrafficDeleteTarget } from './DeleteConfirmModal'

export function ClientsSection({
  data,
  scopeLabel,
  scopeRequest,
  query,
  sort,
  perPage,
  onQueryChange,
  onSortChange,
  onPerPageChange,
  onPageChange,
  onDrillDown,
  onRequestDelete,
  onBanIP,
}: {
  data: TrafficClients
  scopeLabel: string
  scopeRequest: Partial<TrafficFilterParams>
  query: string
  sort: string
  perPage: number
  onQueryChange: (q: string) => void
  onSortChange: (sort: string) => void
  onPerPageChange: (n: number) => void
  onPageChange: (page: number) => void
  onDrillDown: (patch: Partial<TrafficFilterParams>) => void
  onRequestDelete: (target: TrafficDeleteTarget) => void
  onBanIP: (ip: string) => void
}) {
  const totalPages = Math.max(1, Math.ceil(data.ip_total / Math.max(1, data.per_page || perPage)))
  const summaryText = data.ip_total > 0
    ? `第 ${data.page} / ${totalPages} 页 · 共 ${data.ip_total} 个来源 IP`
    : '共 0 个来源 IP'

  return (
    <div className="traffic-stack">
      <section className="traffic-card" aria-labelledby="traffic-ip-head">
        <div className="traffic-card-head">
          <h2 id="traffic-ip-head">来源 IP 排行</h2>
          <span className="traffic-muted">{data.ip_total} 个来源</span>
        </div>

        <div className="traffic-filter-bar">
          <input
            type="search"
            placeholder="搜索 IP、地区或 UA…"
            value={query}
            onChange={e => onQueryChange(e.target.value)}
          />
          <select aria-label="排序方式" value={sort} onChange={e => onSortChange(e.target.value)}>
            <option value="count">按请求数排序</option>
            <option value="errors">按异常数排序</option>
            <option value="last_seen">按最近访问排序</option>
          </select>
          <select aria-label="每页条数" value={perPage} onChange={e => onPerPageChange(Number(e.target.value))}>
            <option value={20}>20 条 / 页</option>
            <option value={30}>30 条 / 页</option>
            <option value={50}>50 条 / 页</option>
            <option value={100}>100 条 / 页</option>
          </select>
        </div>

        {data.ips.length === 0 ? (
          <p className="traffic-empty">当前筛选条件下暂无来源记录。</p>
        ) : (
          <div className="ui-table-card">
            <div className="traffic-table-wrap">
              <table className="traffic-table">
                <thead>
                  <tr>
                    <th>IP</th>
                    <th>地区</th>
                    <th className="is-num">请求数</th>
                    <th className="is-num">异常数</th>
                    <th className="is-num">最近访问</th>
                    <th className="is-num">操作</th>
                  </tr>
                </thead>
                <tbody>
                  {data.ips.map(row => (
                    <tr key={row.ip}>
                      <td className="traffic-nowrap"><code>{row.ip}</code></td>
                      <td>{row.country || '—'}</td>
                      <td className="is-num">{row.count}</td>
                      <td className="is-num">{row.errors}</td>
                      <td className="is-num traffic-nowrap"><time dateTime={row.last_seen}>{formatLocalTime(row.last_seen)}</time></td>
                      <td className="is-num traffic-nowrap">
                        <div className="row-actions traffic-row-actions">
                          <button
                            type="button"
                            className="button secondary traffic-btn-sm"
                            onClick={() => onDrillDown({ ip: row.ip, ip_exact: true })}
                          >
                            明细
                          </button>
                          <button
                            type="button"
                            className="button secondary traffic-btn-sm"
                            onClick={() => onBanIP(row.ip)}
                          >
                            封禁
                          </button>
                          <button
                            type="button"
                            className="button secondary traffic-btn-sm traffic-danger-btn"
                            onClick={() => onRequestDelete({
                              label: `IP ${row.ip}（${scopeLabel}）`,
                              request: {
                                ...scopeRequest,
                                ip: row.ip,
                                ip_exact: true,
                              },
                            })}
                          >
                            清理
                          </button>
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            <PaginationBar
              summary={summaryText}
              hasPrev={data.has_prev}
              hasNext={data.has_next}
              onPrev={() => onPageChange(Math.max(1, data.page - 1))}
              onNext={() => onPageChange(data.page + 1)}
            />
          </div>
        )}
      </section>

      <section className="traffic-card" aria-labelledby="traffic-ua-head">
        <div className="traffic-card-head">
          <h2 id="traffic-ua-head">User-Agent 排行</h2>
          <span className="traffic-muted">{data.ua_total} 类客户端</span>
        </div>
        {data.uas.length === 0 ? (
          <p className="traffic-empty">当前筛选条件下暂无客户端记录。</p>
        ) : (
          <div className="traffic-table-wrap">
            <table className="traffic-table traffic-table-fixed">
              <colgroup>
                <col />
                <col style={{ width: '5.5rem' }} />
                <col style={{ width: '5rem' }} />
                <col style={{ width: '5rem' }} />
              </colgroup>
              <thead>
                <tr>
                  <th>User-Agent</th>
                  <th className="is-num">请求数</th>
                  <th className="is-num">占比</th>
                  <th className="is-num">操作</th>
                </tr>
              </thead>
              <tbody>
                {data.uas.map(row => (
                  <tr key={row.ua}>
                    <td className="traffic-ua-cell" title={row.ua}>{row.ua}</td>
                    <td className="is-num">{row.count}</td>
                    <td className="is-num">{row.share}%</td>
                    <td className="is-num traffic-nowrap">
                      {row.ua !== '(empty)' && (
                        <button
                          type="button"
                          className="button secondary traffic-btn-sm"
                          onClick={() => onDrillDown({ ua: row.ua })}
                        >
                          明细
                        </button>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>
    </div>
  )
}
