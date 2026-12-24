import { type TrafficPathStat } from '../api'

export function PathsSection({ items }: { items: TrafficPathStat[] }) {
  return (
    <section className="traffic-card" aria-labelledby="traffic-paths-head">
      <div className="traffic-card-head">
        <h2 id="traffic-paths-head">接口与路径</h2>
        <span className="traffic-muted">{items.length} 条聚合路径</span>
      </div>
      {items.length === 0 ? (
        <p className="traffic-empty">当前筛选条件下暂无记录。</p>
      ) : (
        <div className="traffic-table-wrap">
          <table className="traffic-table">
            <thead>
              <tr>
                <th>路径</th>
                <th>类型</th>
                <th className="is-num">请求数</th>
                <th className="is-num">占比</th>
                <th className="is-num">错误率</th>
                <th className="is-num">平均 / 峰值</th>
              </tr>
            </thead>
            <tbody>
              {items.map(item => (
                <tr key={`${item.method}-${item.path}`}>
                  <td>
                    <span className="traffic-method">{item.method}</span>
                    <code>{item.path}</code>
                    {item.sensitive && item.sensitive_label && (
                      <> <span className="traffic-tone-pill is-text" data-tone={item.sensitive_tone}>{item.sensitive_label}</span></>
                    )}
                  </td>
                  <td><span className="role">{item.kind_label}</span></td>
                  <td className="is-num">{item.count}</td>
                  <td className="is-num">{item.share}%</td>
                  <td className="is-num">{item.error_rate}%</td>
                  <td className="is-num">{item.avg_ms} / {item.p95_ms} ms</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  )
}
