import { type TrafficClients } from '../api'
import { formatLocalTime } from '../time'

export function ClientsSection({ data }: { data: TrafficClients }) {
  return (
    <div className="traffic-stack">
      <section className="traffic-card" aria-labelledby="traffic-ip-head">
        <div className="traffic-card-head">
          <h2 id="traffic-ip-head">来源 IP 排行</h2>
          <span className="traffic-muted">{data.ips.length} 个来源</span>
        </div>
        {data.ips.length === 0 ? (
          <p className="traffic-empty">当前筛选条件下暂无来源记录。</p>
        ) : (
          <div className="traffic-table-wrap">
            <table className="traffic-table">
              <thead>
                <tr>
                  <th>IP</th>
                  <th>地区</th>
                  <th className="is-num">请求数</th>
                  <th className="is-num">异常数</th>
                  <th className="is-num">最近访问</th>
                </tr>
              </thead>
              <tbody>
                {data.ips.map(row => (
                  <tr key={row.ip}>
                    <td><code>{row.ip}</code></td>
                    <td>{row.country || '—'}</td>
                    <td className="is-num">{row.count}</td>
                    <td className="is-num">{row.errors}</td>
                    <td className="is-num"><time dateTime={row.last_seen}>{formatLocalTime(row.last_seen)}</time></td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>

      <section className="traffic-card" aria-labelledby="traffic-ua-head">
        <div className="traffic-card-head">
          <h2 id="traffic-ua-head">User-Agent 排行</h2>
          <span className="traffic-muted">{data.uas.length} 类客户端</span>
        </div>
        {data.uas.length === 0 ? (
          <p className="traffic-empty">当前筛选条件下暂无客户端记录。</p>
        ) : (
          <div className="traffic-table-wrap">
            <table className="traffic-table">
              <thead>
                <tr>
                  <th>User-Agent</th>
                  <th className="is-num">请求数</th>
                  <th className="is-num">占比</th>
                </tr>
              </thead>
              <tbody>
                {data.uas.map(row => (
                  <tr key={row.ua}>
                    <td className="traffic-ua-cell">{row.ua}</td>
                    <td className="is-num">{row.count}</td>
                    <td className="is-num">{row.share}%</td>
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
