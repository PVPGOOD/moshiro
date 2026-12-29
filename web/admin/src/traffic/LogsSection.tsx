import { useEffect, useState } from 'react'
import { Link } from 'react-router'
import {
  type TrafficDayStat,
  type TrafficEventLog,
  type TrafficFilterParams,
  type TrafficLogsResponse,
} from '../api'
import { Modal, PaginationBar } from '../components'
import { formatCompactTime, formatLocalTime } from '../time'
import { type TrafficDeleteTarget } from './DeleteConfirmModal'

function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`
}

export function LogsSection({
  days,
  logs,
  dayFilter,
  uaFilter,
  requestIdFilter,
  perPage,
  selectionResetKey,
  onSelectDay,
  onUaChange,
  onRequestIdChange,
  onPerPageChange,
  onPageChange,
  onDrillDown,
  onRequestDelete,
  onBanIP,
  onRefresh,
}: {
  days: TrafficDayStat[]
  logs: TrafficLogsResponse
  dayFilter: string
  uaFilter: string
  requestIdFilter: string
  perPage: number
  selectionResetKey: string
  onSelectDay: (day: string) => void
  onUaChange: (ua: string) => void
  onRequestIdChange: (requestId: string) => void
  onPerPageChange: (n: number) => void
  onPageChange: (page: number) => void
  onDrillDown: (patch: Partial<TrafficFilterParams>) => void
  onRequestDelete: (target: TrafficDeleteTarget) => void
  onBanIP: (ip: string) => void
  onRefresh: () => void
}) {
  const [selectedIds, setSelectedIds] = useState<number[]>([])
  const [detailRow, setDetailRow] = useState<TrafficEventLog | null>(null)

  useEffect(() => {
    setSelectedIds([])
  }, [selectionResetKey, logs.page])

  const totalPages = Math.max(1, Math.ceil(logs.total / Math.max(1, logs.per_page || perPage)))
  const summaryText = logs.total > 0
    ? `第 ${logs.page} / ${totalPages} 页 · 共 ${logs.total} 条`
    : '共 0 条'

  const pageIds = logs.items.map(r => r.id)
  const allChecked = pageIds.length > 0 && pageIds.every(id => selectedIds.includes(id))

  const toggleAll = () => {
    if (allChecked) {
      setSelectedIds(prev => prev.filter(id => !pageIds.includes(id)))
    } else {
      setSelectedIds(prev => Array.from(new Set([...prev, ...pageIds])))
    }
  }

  const toggleRow = (id: number) => {
    setSelectedIds(prev => (prev.includes(id) ? prev.filter(item => item !== id) : [...prev, id]))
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
                className="button secondary traffic-btn-sm"
                onClick={() => onSelectDay('')}
              >
                查看全部日期
              </button>
            )}
            <span className="traffic-muted">{days.length} 天</span>
          </div>
        </div>
        {days.length === 0 ? (
          <p className="traffic-empty">当前筛选条件下暂无按天汇总记录。</p>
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
                        <div className="row-actions traffic-row-actions">
                          <button
                            type="button"
                            className="button secondary traffic-btn-sm"
                            onClick={() => onSelectDay(active ? '' : row.day)}
                          >
                            {active ? '取消筛选' : '查看'}
                          </button>
                          <button
                            type="button"
                            className="button secondary traffic-btn-sm traffic-danger-btn"
                            onClick={() => onRequestDelete({
                              label: `${row.day}（UTC）全天记录`,
                              request: { day: row.day },
                            })}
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
          <h2 id="traffic-logs-head">{dayFilter ? `请求明细 · ${dayFilter} (UTC)` : '请求明细'}</h2>
          <button type="button" className="button secondary traffic-btn-sm" onClick={onRefresh}>刷新</button>
        </div>

        <div className="traffic-filter-bar">
          <input
            type="search"
            placeholder="按 User-Agent 筛选…"
            value={uaFilter}
            onChange={e => onUaChange(e.target.value)}
          />
          <input
            type="search"
            placeholder="按 Request ID 精确筛选…"
            value={requestIdFilter}
            onChange={e => onRequestIdChange(e.target.value)}
          />
          <select aria-label="每页条数" value={perPage} onChange={e => onPerPageChange(Number(e.target.value))}>
            <option value={20}>20 条 / 页</option>
            <option value={50}>50 条 / 页</option>
            <option value={100}>100 条 / 页</option>
          </select>
        </div>

        {selectedIds.length > 0 && (
          <div className="traffic-batch-bar">
            <span>已选 <strong>{selectedIds.length}</strong> 条明细</span>
            <div className="row-actions">
              <button
                type="button"
                className="button secondary traffic-btn-sm"
                onClick={() => setSelectedIds([])}
              >
                取消选择
              </button>
              <button
                type="button"
                className="button secondary traffic-btn-sm traffic-danger-btn"
                onClick={() => onRequestDelete({
                  label: `已勾选的 ${selectedIds.length} 条请求明细`,
                  request: { ids: selectedIds },
                })}
              >
                删除所选
              </button>
            </div>
          </div>
        )}

        {logs.items.length === 0 ? (
          <p className="traffic-empty">当前筛选条件下暂无请求明细。</p>
        ) : (
          <div className="ui-table-card">
            <div className="traffic-table-wrap">
              <table className="traffic-table traffic-table-fixed">
                <colgroup>
                  <col style={{ width: '2.5rem' }} />
                  <col style={{ width: '8.25rem' }} />
                  <col style={{ width: '40%' }} />
                  <col style={{ width: '4.25rem' }} />
                  <col style={{ width: '4.75rem' }} />
                  <col style={{ width: '8.75rem' }} />
                  <col />
                </colgroup>
                <thead>
                  <tr>
                    <th className="traffic-check-col">
                      <input
                        type="checkbox"
                        aria-label="全选当前页"
                        checked={allChecked}
                        onChange={toggleAll}
                      />
                    </th>
                    <th>时间</th>
                    <th>请求</th>
                    <th>状态</th>
                    <th className="is-num">耗时</th>
                    <th>IP</th>
                    <th>User-Agent</th>
                  </tr>
                </thead>
                <tbody>
                  {logs.items.map(row => {
                    const checked = selectedIds.includes(row.id)
                    return (
                      <tr
                        key={row.id}
                        className={`audit-row-click${checked ? ' traffic-day-active' : ''}`}
                        onClick={e => {
                          const el = e.target as HTMLElement
                          if (el.closest('input, button, a')) return
                          setDetailRow(row)
                        }}
                      >
                        <td className="traffic-check-col">
                          <input
                            type="checkbox"
                            aria-label={`选择请求 ${row.id}`}
                            checked={checked}
                            onChange={() => toggleRow(row.id)}
                          />
                        </td>
                        <td className="traffic-nowrap" title={formatLocalTime(row.time)}>
                          <time dateTime={row.time}>{formatCompactTime(row.time)}</time>
                        </td>
                        <td>
                          <div className="traffic-req-cell" title={`${row.method} ${row.path}`}>
                            <span className="traffic-method">{row.method}</span>
                            <code>{row.path}</code>
                            {row.sensitive && row.sensitive_label && (
                              <Link
                                className="traffic-tone-pill is-text traffic-audit-pill"
                                data-tone={row.sensitive_tone}
                                to="/audit"
                                title="前往审计查看"
                              >
                                {row.sensitive_label}
                              </Link>
                            )}
                          </div>
                        </td>
                        <td className="traffic-nowrap"><span className="traffic-tone-pill" data-tone={row.status_tone}>{row.status}</span></td>
                        <td className="is-num traffic-nowrap">{row.latency_ms} ms</td>
                        <td className="traffic-nowrap" title={row.country ? `${row.ip} (${row.country})` : row.ip}>
                          <code>{row.ip}</code>{row.country ? ` ${row.country}` : ''}
                        </td>
                        <td className="traffic-ua-cell" title={row.ua || ''}>{row.ua || '—'}</td>
                      </tr>
                    )
                  })}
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
        open={detailRow !== null}
        title="请求详情"
        size="wide"
        onClose={() => setDetailRow(null)}
      >
        {detailRow && (
          <div className="traffic-stack">
            <dl className="modal-meta">
              <div><dt>记录 ID</dt><dd><code>#{detailRow.id}</code></dd></div>
              <div><dt>时间</dt><dd><time dateTime={detailRow.time}>{formatLocalTime(detailRow.time)}</time></dd></div>
              <div>
                <dt>请求路径</dt>
                <dd>
                  <span className="traffic-method">{detailRow.method}</span>
                  <code>{detailRow.path}</code>
                  {detailRow.sensitive && detailRow.sensitive_label && (
                    <> <span className="traffic-tone-pill is-text" data-tone={detailRow.sensitive_tone}>{detailRow.sensitive_label}</span></>
                  )}
                </dd>
              </div>
              <div><dt>状态码</dt><dd><span className="traffic-tone-pill" data-tone={detailRow.status_tone}>{detailRow.status}</span></dd></div>
              <div><dt>耗时 / 响应</dt><dd>{detailRow.latency_ms} ms · {formatBytes(detailRow.bytes)}</dd></div>
              <div><dt>来源 IP</dt><dd><code>{detailRow.ip}</code>{detailRow.country ? ` (${detailRow.country})` : ''}</dd></div>
              <div><dt>Request ID</dt><dd><code>{detailRow.request_id || '—'}</code></dd></div>
              <div><dt>User-Agent</dt><dd className="traffic-detail-uas">{detailRow.ua || '—'}</dd></div>
            </dl>

            <div className="row-actions" style={{ justifyContent: 'space-between', flexWrap: 'wrap' }}>
              <div className="row-actions" style={{ flexWrap: 'wrap' }}>
                <button
                  type="button"
                  className="button secondary traffic-btn-sm"
                  onClick={() => {
                    onDrillDown({ ip: detailRow.ip, ip_exact: true })
                    setDetailRow(null)
                  }}
                >
                  只看此 IP
                </button>
                <button
                  type="button"
                  className="button secondary traffic-btn-sm"
                  onClick={() => {
                    onDrillDown({ method: detailRow.method, path: detailRow.path, path_exact: true })
                    setDetailRow(null)
                  }}
                >
                  只看此路径
                </button>
                {detailRow.request_id && (
                  <button
                    type="button"
                    className="button secondary traffic-btn-sm"
                    onClick={() => {
                      onDrillDown({ request_id: detailRow.request_id })
                      setDetailRow(null)
                    }}
                  >
                    追踪此 Request ID
                  </button>
                )}
                {detailRow.sensitive && (
                  <Link className="button secondary traffic-btn-sm" to="/audit" onClick={() => setDetailRow(null)}>
                    查看审计
                  </Link>
                )}
              </div>
              <div className="row-actions" style={{ gap: '0.45rem' }}>
                <button
                  type="button"
                  className="button secondary traffic-btn-sm"
                  onClick={() => {
                    onBanIP(detailRow.ip)
                    setDetailRow(null)
                  }}
                >
                  封禁此 IP
                </button>
                <button
                  type="button"
                  className="button secondary traffic-btn-sm traffic-danger-btn"
                  onClick={() => {
                    onRequestDelete({
                      label: `记录 #${detailRow.id} · ${detailRow.method} ${detailRow.path}`,
                      request: { ids: [detailRow.id] },
                    })
                    setDetailRow(null)
                  }}
                >
                  删除此条
                </button>
              </div>
            </div>
          </div>
        )}
      </Modal>
    </div>
  )
}
