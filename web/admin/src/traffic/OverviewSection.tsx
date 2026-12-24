import { useEffect, useState } from 'react'
import { Link } from 'react-router'
import { api, type TrafficAlert, type TrafficEventLog, type TrafficPathStat, type TrafficSummary } from '../api'
import { Modal } from '../components/Modal'
import { formatLocalTime } from '../time'
import { TrendChart } from './TrendChart'

export function OverviewSection({ summary }: { summary: TrafficSummary }) {
  const [selected, setSelected] = useState<TrafficAlert | null>(null)
  const [detailLogs, setDetailLogs] = useState<TrafficEventLog[]>([])
  const [topPaths, setTopPaths] = useState<TrafficPathStat[]>([])
  const [loading, setLoading] = useState(false)

  useEffect(() => {
    const controller = new AbortController()
    api.trafficPaths(summary.range, 'api', controller.signal)
      .then(res => setTopPaths(res.items.slice(0, 10)))
      .catch(() => {})
    return () => controller.abort()
  }, [summary.range, summary.total_requests])

  useEffect(() => {
    if (!selected) {
      setDetailLogs([])
      return
    }
    const controller = new AbortController()
    setLoading(true)
    api.trafficLogs({ range: summary.range, kind: 'api', ip: selected.ip, path: selected.path }, controller.signal)
      .then(res => setDetailLogs(res.items))
      .catch(() => {})
      .finally(() => setLoading(false))
    return () => controller.abort()
  }, [selected, summary.range])

  const uniqueUAs = Array.from(new Set(detailLogs.map(item => item.ua || '—')))
  const maxStatus = Math.max(1, ...summary.statuses.map(s => s.count))

  return (
    <div className="traffic-stack">
      <div className="traffic-kpi-grid traffic-kpi-compact">
        <div className="traffic-kpi"><span>全站请求</span><strong>{summary.total_requests}</strong><small>{summary.rpm} RPM</small></div>
        <div className="traffic-kpi"><span>敏感请求</span><strong>{summary.sensitive_count}</strong></div>
        <div className="traffic-kpi"><span>异常请求</span><strong>{summary.error_count}</strong><small>错误率 {summary.error_rate}%</small></div>
        <div className="traffic-kpi"><span>独立 IP</span><strong>{summary.unique_ips}</strong><small>平均 {summary.avg_latency_ms} ms</small></div>
      </div>

      <section className="traffic-card" aria-labelledby="traffic-alert-head">
        <div className="traffic-card-head">
          <h2 id="traffic-alert-head">敏感接口异常</h2>
          <span className="traffic-muted">{summary.alerts.length > 0 ? `${summary.alerts.length} 个待关注来源` : '未发现爆破或高频刷接口'}</span>
        </div>
        {summary.alerts.length === 0 ? (
          <p className="traffic-empty">当前时间窗口内，敏感接口没有高频调用或连续失败记录。</p>
        ) : (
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
        )}
      </section>

      <section className="traffic-card" aria-labelledby="traffic-top-paths-head">
        <div className="traffic-card-head">
          <h2 id="traffic-top-paths-head">Top 10 API 路径</h2>
          <span className="traffic-muted">随上方时间窗口同步更新</span>
        </div>
        {topPaths.length === 0 ? (
          <p className="traffic-empty">当前时间窗口暂无 API 请求记录。</p>
        ) : (
          <div className="traffic-table-wrap">
            <table className="traffic-table">
              <thead>
                <tr>
                  <th>#</th>
                  <th>路径</th>
                  <th className="is-num">请求数</th>
                  <th className="is-num">占比</th>
                  <th className="is-num">错误率</th>
                  <th className="is-num">平均耗时</th>
                </tr>
              </thead>
              <tbody>
                {topPaths.map((item, idx) => (
                  <tr key={`${item.method}-${item.path}`}>
                    <td className="traffic-muted">{idx + 1}</td>
                    <td>
                      <span className="traffic-method">{item.method}</span>
                      <code>{item.path}</code>
                      {item.sensitive && item.sensitive_label && (
                        <> <span className="traffic-tone-pill is-text" data-tone={item.sensitive_tone}>{item.sensitive_label}</span></>
                      )}
                    </td>
                    <td className="is-num">{item.count}</td>
                    <td className="is-num">{item.share}%</td>
                    <td className="is-num">{item.error_rate}%</td>
                    <td className="is-num">{item.avg_ms} ms</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>

      <section className="traffic-card" aria-labelledby="traffic-trend-head">
        <div className="traffic-card-head">
          <h2 id="traffic-trend-head">全站请求趋势</h2>
          <div className="traffic-legend">
            <span><i className="legend-dot is-req" />请求</span>
            <span><i className="legend-dot is-err" />异常</span>
          </div>
        </div>
        <TrendChart points={summary.trend} range={summary.range} />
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
              <Link className="traffic-audit-link" to="/audit" onClick={() => setSelected(null)}>前往审计查看</Link>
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
