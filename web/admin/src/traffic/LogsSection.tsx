import { useState } from 'react'
import { Link } from 'react-router'
import { type TrafficDayStat, type TrafficLogsResponse, type TrafficStatusBucket } from '../api'
import { Modal, PaginationBar } from '../components'
import { formatLocalTime } from '../time'

function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`
}

export function LogsSection({
  days,
  logs,
  statuses,
  dayFilter,
  statusFilter,
  ipFilter,
  pathFilter,
  sensitiveOnly,
  perPage,
  deletingDay,
  onFilterChange,
  onPageChange,
  onDeleteDay,
  onRefresh,
}: {
  days: TrafficDayStat[]
  logs: TrafficLogsResponse
  statuses: TrafficStatusBucket[]
  dayFilter: string
  statusFilter: string
  ipFilter: string
  pathFilter: string
  sensitiveOnly: boolean
  perPage: number
  deletingDay: boolean
  onFilterChange: (next: { day?: string; status?: string; ip?: string; path?: string; sensitive?: boolean; perPage?: number }) => void
  onPageChange: (page: number) => void
  onDeleteDay: (day: string) => Promise<void>
  onRefresh: () => void
}) {
  const [confirmDay, setConfirmDay] = useState<TrafficDayStat | null>(null)
  const totalPages = Math.max(1, Math.ceil(logs.total / Math.max(1, logs.per_page || perPage)))
  const summaryText = logs.total > 0
    ? `第 ${logs.page} / ${totalPages} 页 · 共 ${logs.total} 条`
    : '共 0 条'

  const handleConfirmDelete = async () => {
    if (!confirmDay) return
    const target = confirmDay.day
    await onDeleteDay(target)
    setConfirmDay(null)
  }

  return (
    <div className="traffic-stack">
      <section className="traffic-card" aria-labelledby="traffic-days-head">
        <div className="traffic-card-head">
          <h2 id="traffic-days-head">按天分类（UTC）</h2>
          <div className="row-actions">
            {dayFilter && (
              <button
                type="button"
                className="button secondary"
                onClick={() => onFilterChange({ day: '' })}
              >
                查看全部日期
              </button>
            )}
            <span className="traffic-muted">{days.length} 天</span>
          </div>
        </div>
        {days.length === 0 ? (
          <p className="traffic-empty">暂无按天汇总记录。</p>
        ) : (
          <div className="traffic-table-wrap">
            <table className="traffic-table">
              <thead>
                <tr>
                  <th>日期（UTC）</th>
                  <th className="is-num">请求数</th>
                  <th className="is-num">异常数</th>
                  <th className="is-num">独立 IP</th>
                  <th className="is-num">流量</th>
                  <th className="is-num">操作</th>
                </tr>
              </thead>
              <tbody>
                {days.map(row => {
                  const active = dayFilter === row.day
                  return (
                    <tr key={row.day} className={active ? 'traffic-day-active' : undefined}>
                      <td className="traffic-nowrap">
                        <code>{row.day}</code>
                        {active && <> <span className="traffic-tone-pill is-text" data-tone="info">已筛选</span></>}
                      </td>
                      <td className="is-num">{row.total}</td>
                      <td className="is-num">{row.errors}</td>
                      <td className="is-num">{row.unique_ips}</td>
                      <td className="is-num traffic-nowrap">{formatBytes(row.total_bytes)}</td>
                      <td className="is-num traffic-nowrap">
                        <div className="row-actions traffic-day-actions">
                          <button
                            type="button"
                            className="button secondary"
                            onClick={() => onFilterChange({ day: active ? '' : row.day })}
                          >
                            {active ? '取消筛选' : '查看'}
                          </button>
                          <button
                            type="button"
                            className="button secondary traffic-danger-btn"
                            disabled={deletingDay}
                            onClick={() => setConfirmDay(row)}
                          >
                            清空
                          </button>
                        </div>
                      </td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        )}
      </section>

      <section className="traffic-card" aria-labelledby="traffic-logs-head">
        <div className="traffic-card-head">
          <h2 id="traffic-logs-head">{dayFilter ? `请求明细 · ${dayFilter}` : '请求明细'}</h2>
          <button type="button" className="button secondary" onClick={onRefresh}>刷新</button>
        </div>
        <div className="traffic-filter-bar">
          <select aria-label="状态码筛选" value={statusFilter} onChange={e => onFilterChange({ status: e.target.value })}>
            <option value="">全部状态</option>
            {statuses.map(s => (
              <option key={s.code} value={s.code}>{s.code} {s.label}</option>
            ))}
          </select>
          <select aria-label="每页条数" value={perPage} onChange={e => onFilterChange({ perPage: Number(e.target.value) })}>
            <option value={20}>20 条 / 页</option>
            <option value={50}>50 条 / 页</option>
            <option value={100}>100 条 / 页</option>
          </select>
          <input type="search" placeholder="按路径筛选…" value={pathFilter} onChange={e => onFilterChange({ path: e.target.value })} />
          <input type="search" placeholder="按 IP 筛选…" value={ipFilter} onChange={e => onFilterChange({ ip: e.target.value })} />
          <label className="remember-field" style={{ margin: 0 }}>
            <input type="checkbox" checked={sensitiveOnly} onChange={e => onFilterChange({ sensitive: e.target.checked })} />
            <span>仅看敏感</span>
          </label>
        </div>
        {logs.items.length === 0 ? (
          <p className="traffic-empty">当前筛选条件下暂无请求明细。</p>
        ) : (
          <div className="ui-table-card">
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
                  {logs.items.map(row => (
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
            <PaginationBar
              summary={summaryText}
              hasPrev={logs.has_prev}
              hasNext={logs.has_next}
              onPrev={() => onPageChange(Math.max(1, logs.page - 1))}
              onNext={() => onPageChange(logs.page + 1)}
            />
          </div>
        )}
      </section>

      <Modal
        open={confirmDay !== null}
        title="清空当日统计"
        onClose={() => { if (!deletingDay) setConfirmDay(null) }}
      >
        {confirmDay && (
          <div className="traffic-stack">
            <p className="traffic-empty">
              确定清空 <code>{confirmDay.day}</code>（UTC）的全部 <strong>{confirmDay.total}</strong> 条流量统计与请求明细吗？此操作不可撤销。
            </p>
            <div className="row-actions" style={{ justifyContent: 'flex-end' }}>
              <button
                type="button"
                className="button secondary"
                disabled={deletingDay}
                onClick={() => setConfirmDay(null)}
              >
                取消
              </button>
              <button
                type="button"
                className="button primary"
                disabled={deletingDay}
                onClick={handleConfirmDelete}
              >
                {deletingDay ? '清空中…' : '确认清空'}
              </button>
            </div>
          </div>
        )}
      </Modal>
    </div>
  )
}
