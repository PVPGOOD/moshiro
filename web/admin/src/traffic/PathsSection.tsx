import { type TrafficFilterParams, type TrafficPathsResponse } from '../api'
import { PaginationBar } from '../components'
import { type TrafficDeleteTarget } from './DeleteConfirmModal'

export function PathsSection({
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
}: {
  data: TrafficPathsResponse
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
}) {
  const totalPages = Math.max(1, Math.ceil(data.group_total / Math.max(1, data.per_page || perPage)))
  const summaryText = data.group_total > 0
    ? `第 ${data.page} / ${totalPages} 页 · 共 ${data.group_total} 条路径（${data.total} 次请求）`
    : '共 0 条路径'

  return (
    <section className="traffic-card" aria-labelledby="traffic-paths-head">
      <div className="traffic-card-head">
        <h2 id="traffic-paths-head">接口与路径</h2>
        <span className="traffic-muted">{data.group_total} 条聚合路径</span>
      </div>

      <div className="traffic-filter-bar">
        <input
          type="search"
          placeholder="搜索路径或方法…"
          value={query}
          onChange={e => onQueryChange(e.target.value)}
        />
        <select aria-label="排序方式" value={sort} onChange={e => onSortChange(e.target.value)}>
          <option value="count">按请求数排序</option>
          <option value="errors">按异常数排序</option>
          <option value="error_rate">按错误率排序</option>
          <option value="avg_ms">按平均耗时排序</option>
          <option value="max_ms">按峰值耗时排序</option>
        </select>
        <select aria-label="每页条数" value={perPage} onChange={e => onPerPageChange(Number(e.target.value))}>
          <option value={20}>20 条 / 页</option>
          <option value={50}>50 条 / 页</option>
          <option value={100}>100 条 / 页</option>
        </select>
      </div>

      {data.items.length === 0 ? (
        <p className="traffic-empty">当前筛选条件下暂无记录。</p>
      ) : (
        <div className="ui-table-card">
          <div className="traffic-table-wrap">
            <table className="traffic-table">
              <thead>
                <tr>
                  <th>路径</th>
                  <th>类型</th>
                  <th className="is-num">请求数</th>
                  <th className="is-num">异常数</th>
                  <th className="is-num">占比</th>
                  <th className="is-num">错误率</th>
                  <th className="is-num">平均 / 峰值</th>
                  <th className="is-num">操作</th>
                </tr>
              </thead>
              <tbody>
                {data.items.map(item => (
                  <tr key={`${item.method}-${item.path}`}>
                    <td>
                      <div className="traffic-req-cell" title={`${item.method} ${item.path}`}>
                        <span className="traffic-method">{item.method}</span>
                        <code>{item.path}</code>
                        {item.sensitive && item.sensitive_label && (
                          <span className="traffic-tone-pill is-text traffic-audit-pill" data-tone={item.sensitive_tone}>{item.sensitive_label}</span>
                        )}
                      </div>
                    </td>
                    <td><span className="role">{item.kind_label}</span></td>
                    <td className="is-num">{item.count}</td>
                    <td className="is-num">{item.errors}</td>
                    <td className="is-num">{item.share}%</td>
                    <td className="is-num">{item.error_rate}%</td>
                    <td className="is-num traffic-nowrap">{item.avg_ms} / {item.p95_ms} ms</td>
                    <td className="is-num traffic-nowrap">
                      <div className="row-actions traffic-row-actions">
                        <button
                          type="button"
                          className="button secondary traffic-btn-sm"
                          onClick={() => onDrillDown({ method: item.method, path: item.path, path_exact: true })}
                        >
                          明细
                        </button>
                        <button
                          type="button"
                          className="button secondary traffic-btn-sm traffic-danger-btn"
                          onClick={() => onRequestDelete({
                            label: `${item.method} ${item.path}（${scopeLabel}）`,
                            request: {
                              ...scopeRequest,
                              method: item.method,
                              path: item.path,
                              path_exact: true,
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
  )
}
