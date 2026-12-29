import { useEffect, useState } from 'react'
import { Link } from 'react-router'
import {
  api,
  type TrafficAlert,
  type TrafficEventLog,
  type TrafficFilterParams,
  type TrafficPathStat,
  type TrafficSummary,
} from '../api'
import { Badge, Card, CardHeader, EmptyState, MetricSummaryCard, Modal, SegmentedControl } from '../components'
import { formatLocalTime } from '../time'
import { type TrafficDeleteTarget } from './DeleteConfirmModal'
import { TrendChart } from './TrendChart'

type TopPathCategory = 'all' | 'sensitive' | 'errors'

const TOP_PATH_TABS: readonly { value: TopPathCategory; label: string }[] = [
  { value: 'all', label: '全部' },
  { value: 'sensitive', label: '敏感接口' },
  { value: 'errors', label: '异常最多' },
]

export function OverviewSection({
  summary,
  filter,
  onDrillDown,
  onRequestDelete,
}: {
  summary: TrafficSummary
  filter: TrafficFilterParams
  onDrillDown: (patch: Partial<TrafficFilterParams>) => void
  onRequestDelete: (target: TrafficDeleteTarget) => void
}) {
  const [selected, setSelected] = useState<TrafficAlert | null>(null)
  const [detailLogs, setDetailLogs] = useState<TrafficEventLog[]>([])
  const [allPaths, setAllPaths] = useState<TrafficPathStat[]>([])
  const [pathCategory, setPathCategory] = useState<TopPathCategory>('all')
  const [loading, setLoading] = useState(false)
  const [dismissedKey, setDismissedKey] = useState('')

  const alertKey = summary.alerts.length > 0
    ? `${summary.day || summary.range}:${summary.alerts.map(a => `${a.ip}|${a.method}|${a.path}|${a.count}|${a.errors}`).join(';')}`
    : ''
  const showAlerts = summary.alerts.length > 0 && dismissedKey !== alertKey

  const scopeKey = JSON.stringify(filter)

  useEffect(() => {
    const controller = new AbortController()
    api.trafficPaths({ ...filter, kind: 'api', per_page: 100 }, controller.signal)
      .then(res => setAllPaths(res.items))
      .catch(() => {})
    return () => controller.abort()
  }, [scopeKey, summary.total_requests])

  const topPaths = allPaths
    .filter(item => {
      if (pathCategory === 'sensitive') return item.sensitive
      if (pathCategory === 'errors') return item.errors > 0
      return true
    })
    .sort((a, b) => (pathCategory === 'errors' ? b.errors - a.errors : b.count - a.count))
    .slice(0, 10)

  useEffect(() => {
    if (!selected) {
      setDetailLogs([])
      return
    }
    const controller = new AbortController()
    setLoading(true)
    api.trafficLogs({
      ...filter,
      kind: 'api',
      method: selected.method,
      ip: selected.ip,
      ip_exact: true,
      path: selected.path,
      path_exact: true,
      per_page: 30,
    }, controller.signal)
      .then(res => setDetailLogs(res.items))
      .catch(() => {})
      .finally(() => setLoading(false))
    return () => controller.abort()
  }, [selected, scopeKey])

  const uniqueUAs = Array.from(new Set(detailLogs.map(item => item.ua || '—')))
  const maxStatus = Math.max(1, ...summary.statuses.map(s => s.count))

  return (
    <div className="traffic-stack">
      <MetricSummaryCard
        label={summary.day ? `全站请求 · ${summary.day} (UTC)` : '全站请求'}
        value={summary.total_requests}
        badge={<Badge tone="neutral">{summary.rpm} RPM</Badge>}
        metrics={[
          { label: '敏感请求', value: summary.sensitive_count },
          { label: '异常请求', value: summary.error_count, hint: `错误率 ${summary.error_rate}%` },
          { label: '独立 IP', value: summary.unique_ips },
          { label: '平均耗时', value: `${summary.avg_latency_ms} ms` },
        ]}
      />

      {showAlerts && (
        <section className="traffic-card" aria-labelledby="traffic-alert-head">
          <div className="traffic-card-head">
            <h2 id="traffic-alert-head">敏感接口异常</h2>
            <div className="row-actions">
              <span className="traffic-muted">{summary.alerts.length} 个待关注来源</span>
              <button
                type="button"
                className="button secondary"
                onClick={() => setDismissedKey(alertKey)}
              >
                关闭
              </button>
            </div>
          </div>
          <div className="traffic-alert-list">
            {summary.alerts.map(alert => (
              <button
                key={`${alert.ip}-${alert.method}-${alert.path}`}
                type="button"
                className="traffic-alert-row"
                onClick={() => setSelected(alert)}
              >
                <div className="traffic-alert-main">
                  <span className="traffic-tone-pill is-text" data-tone={alert.tone}>{alert.sensitive_label}</span>
                  <code>{alert.ip}</code>
                  {alert.country && <span className="traffic-muted">{alert.country}</span>}
                  <code className="traffic-alert-path">{alert.method} {alert.path}</code>
                </div>
                <div className="traffic-alert-meta">
                  <span>{alert.count} 次（失败 {alert.errors}）</span>
                  <time dateTime={alert.last_seen}>{formatLocalTime(alert.last_seen)}</time>
                </div>
              </button>
            ))}
          </div>
        </section>
      )}

      <Card>
        <CardHeader
          title="Top 10 API 路径"
          extra={(
            <SegmentedControl
              ariaLabel="Top 10 路径分类"
              options={TOP_PATH_TABS}
              value={pathCategory}
              onChange={setPathCategory}
            />
          )}
        />
        <div className="ui-table-card">
          <div className="traffic-table-wrap">
            <table className="traffic-table">
              <thead>
                <tr>
                  <th>#</th>
                  <th>路径</th>
                  <th className="is-num">请求数</th>
                  <th className="is-num">{pathCategory === 'errors' ? '异常数' : '占比'}</th>
                  <th className="is-num">错误率</th>
                  <th className="is-num">平均耗时</th>
                  <th className="is-num">操作</th>
                </tr>
              </thead>
              {topPaths.length > 0 && (
                <tbody>
                  {topPaths.map((item, idx) => (
                    <tr key={`${item.method}-${item.path}`}>
                      <td className="traffic-muted">{idx + 1}</td>
                      <td>
                        <div className="traffic-req-cell" title={`${item.method} ${item.path}`}>
                          <span className="traffic-method">{item.method}</span>
                          <code>{item.path}</code>
                          {item.sensitive && item.sensitive_label && (
                            <Badge tone={item.sensitive_tone}>{item.sensitive_label}</Badge>
                          )}
                        </div>
                      </td>
                      <td className="is-num">{item.count}</td>
                      <td className="is-num">{pathCategory === 'errors' ? item.errors : `${item.share}%`}</td>
                      <td className="is-num">{item.error_rate}%</td>
                      <td className="is-num">{item.avg_ms} ms</td>
                      <td className="is-num traffic-nowrap">
                        <button
                          type="button"
                          className="button secondary traffic-btn-sm"
                          onClick={() => onDrillDown({ method: item.method, path: item.path, path_exact: true })}
                        >
                          明细
                        </button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              )}
            </table>
          </div>
          {topPaths.length === 0 && (
            <EmptyState title="暂无匹配路径" description="当前筛选条件与时间窗口内没有 API 请求记录。" />
          )}
        </div>
      </Card>

      <section className="traffic-card" aria-labelledby="traffic-trend-head">
        <div className="traffic-card-head">
          <h2 id="traffic-trend-head">全站请求趋势</h2>
          <div className="traffic-legend">
            <span><i className="legend-dot is-req" />请求</span>
            <span><i className="legend-dot is-err" />异常</span>
          </div>
        </div>
        <TrendChart points={summary.trend} range={summary.day ? '24h' : summary.range} />
        <div className="traffic-status-list">
          {summary.statuses.map(bucket => (
            <div key={bucket.code} className="traffic-status-row">
              <div className="traffic-status-meta">
                <span className="traffic-tone-pill" data-tone={bucket.tone}>{bucket.code}</span>
                <span>{bucket.label}</span>
              </div>
              <div className="traffic-bar-track">
                <div
                  className="traffic-bar-fill"
                  data-tone={bucket.tone}
                  style={{ width: `${bucket.count > 0 ? Math.max(2, (bucket.count / maxStatus) * 100) : 0}%` }}
                />
              </div>
              <code>{bucket.count}</code>
            </div>
          ))}
        </div>
      </section>

      <Modal
        open={selected !== null}
        title="来源详情"
        size="wide"
        onClose={() => setSelected(null)}
      >
        {selected && (
          <div className="traffic-stack">
            <dl className="modal-meta">
              <div><dt>来源 IP</dt><dd><code>{selected.ip}</code>{selected.country ? ` (${selected.country})` : ''}</dd></div>
              <div><dt>目标接口</dt><dd><span className="traffic-method">{selected.method}</span><code>{selected.path}</code></dd></div>
              <div><dt>次数 / 失败</dt><dd>{selected.count} / {selected.errors}</dd></div>
              <div><dt>User-Agent</dt><dd className="traffic-detail-uas">{uniqueUAs.join(' · ') || '—'}</dd></div>
            </dl>
            <div className="traffic-card-head">
              <h3 style={{ margin: 0, fontSize: '0.9rem' }}>最近请求记录</h3>
              <div className="row-actions">
                <button
                  type="button"
                  className="button secondary traffic-btn-sm"
                  onClick={() => {
                    onDrillDown({ ip: selected.ip, ip_exact: true, method: selected.method, path: selected.path, path_exact: true })
                    setSelected(null)
                  }}
                >
                  在明细中查看
                </button>
                <button
                  type="button"
                  className="button secondary traffic-btn-sm traffic-danger-btn"
                  onClick={() => {
                    onRequestDelete({
                      label: `${selected.ip} · ${selected.method} ${selected.path}${summary.day ? `（${summary.day} UTC）` : `（${summary.range}）`}`,
                      request: {
                        day: summary.day || undefined,
                        range: summary.day ? undefined : summary.range,
                        ip: selected.ip,
                        ip_exact: true,
                        method: selected.method,
                        path: selected.path,
                        path_exact: true,
                      },
                    })
                    setSelected(null)
                  }}
                >
                  清理该来源
                </button>
                <Link className="traffic-audit-link" to="/audit" onClick={() => setSelected(null)}>前往审计查看</Link>
              </div>
            </div>
            {loading ? (
              <p className="traffic-empty">加载中…</p>
            ) : (
              <div className="traffic-table-wrap">
                <table className="traffic-table">
                  <thead>
                    <tr>
                      <th>时间</th>
                      <th>状态</th>
                      <th className="is-num">耗时</th>
                      <th>UA</th>
                    </tr>
                  </thead>
                  <tbody>
                    {detailLogs.map(row => (
                      <tr key={row.id}>
                        <td className="traffic-nowrap"><time dateTime={row.time}>{formatLocalTime(row.time)}</time></td>
                        <td><span className="traffic-tone-pill" data-tone={row.status_tone}>{row.status}</span></td>
                        <td className="is-num traffic-nowrap">{row.latency_ms} ms</td>
                        <td className="traffic-ua-cell">{row.ua || '—'}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </div>
        )}
      </Modal>
    </div>
  )
}
