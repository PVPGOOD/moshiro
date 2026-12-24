import { Link } from 'react-router'
import { type TrafficEventLog, type TrafficStatusBucket } from '../api'
import { formatLocalTime } from '../time'

export function LogsSection({ items, statuses, statusFilter, ipFilter, pathFilter, sensitiveOnly, onFilterChange, onRefresh }: {
  items: TrafficEventLog[]
  statuses: TrafficStatusBucket[]
  statusFilter: string
  ipFilter: string
  pathFilter: string
  sensitiveOnly: boolean
  onFilterChange: (next: { status?: string; ip?: string; path?: string; sensitive?: boolean }) => void
  onRefresh: () => void
}) {
  return (
    <section className="traffic-card" aria-labelledby="traffic-logs-head">
      <div className="traffic-card-head">
        <h2 id="traffic-logs-head">请求明细</h2>
        <button type="button" className="button secondary" onClick={onRefresh}>刷新</button>
      </div>
      <div className="traffic-filter-bar">
        <select aria-label="状态码筛选" value={statusFilter} onChange={e => onFilterChange({ status: e.target.value })}>
          <option value="">全部状态</option>
          {statuses.map(s => (
            <option key={s.code} value={s.code}>{s.code} {s.label}</option>
          ))}
        </select>
        <input type="search" placeholder="按路径筛选…" value={pathFilter} onChange={e => onFilterChange({ path: e.target.value })} />
        <input type="search" placeholder="按 IP 筛选…" value={ipFilter} onChange={e => onFilterChange({ ip: e.target.value })} />
        <label className="remember-field" style={{ margin: 0 }}>
          <input type="checkbox" checked={sensitiveOnly} onChange={e => onFilterChange({ sensitive: e.target.checked })} />
          <span>仅看敏感</span>
        </label>
      </div>
      {items.length === 0 ? (
        <p className="traffic-empty">当前筛选条件下暂无请求明细。</p>
      ) : (
        <div className="traffic-table-wrap">
          <table className="traffic-table">
            <thead>
              <tr>
                <th>时间</th>
                <th>请求</th>
                <th>状态</th>
                <th className="is-num">耗时</th>
                <th>IP</th>
                <th>UA</th>
                <th>审计</th>
              </tr>
            </thead>
            <tbody>
              {items.map(row => (
                <tr key={row.id}>
                  <td className="traffic-nowrap"><time dateTime={row.time}>{formatLocalTime(row.time)}</time></td>
                  <td>
                    <span className="traffic-method">{row.method}</span>
                    <code>{row.path}</code>
                    {row.sensitive && row.sensitive_label && (
                      <> <span className="traffic-tone-pill is-text" data-tone={row.sensitive_tone}>{row.sensitive_label}</span></>
                    )}
                  </td>
                  <td><span className="traffic-tone-pill" data-tone={row.status_tone}>{row.status}</span></td>
                  <td className="is-num traffic-nowrap">{row.latency_ms} ms</td>
                  <td className="traffic-nowrap"><code>{row.ip}</code>{row.country ? ` ${row.country}` : ''}</td>
                  <td className="traffic-ua-cell">{row.ua || '—'}</td>
                  <td className="traffic-nowrap">
                    {row.sensitive ? <Link className="traffic-audit-link" to="/audit">查看审计</Link> : '—'}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  )
}
