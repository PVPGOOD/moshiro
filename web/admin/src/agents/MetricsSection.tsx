import { useCallback, useEffect, useState } from 'react'
import { api, errorMessage, type MetricDaySummary } from '../api'
import { Card, CardHeader, EmptyState, Modal } from '../components'

export function MetricsSection() {
  const [days, setDays] = useState<MetricDaySummary[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [confirmDay, setConfirmDay] = useState<MetricDaySummary | null>(null)
  const [deleting, setDeleting] = useState(false)

  const load = useCallback(async (signal?: AbortSignal) => {
    setLoading(true)
    setError('')
    try {
      const res = await api.metricDays(signal)
      setDays(res.items)
    } catch (err) {
      if (!signal?.aborted) setError(errorMessage(err))
    } finally {
      if (!signal?.aborted) setLoading(false)
    }
  }, [])

  useEffect(() => {
    const controller = new AbortController()
    void load(controller.signal)
    return () => controller.abort()
  }, [load])

  async function handleConfirmDelete() {
    if (!confirmDay) return
    setDeleting(true)
    setError('')
    try {
      await api.metricDeleteDay(confirmDay.day)
      setConfirmDay(null)
      await load()
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setDeleting(false)
    }
  }

  return (
    <div className="ui-stack">
      {error && <p className="error" role="alert">{error}</p>}
      <Card>
        <CardHeader
          title="指标数据（按天 UTC）"
          extra={(
            <button type="button" className="button secondary" disabled={loading} onClick={() => void load()}>
              刷新
            </button>
          )}
        />
        <div className="ui-table-card">
          <div className="traffic-table-wrap">
            <table className="traffic-table">
              <thead>
                <tr>
                  <th>日期（UTC）</th>
                  <th className="is-num">遥测（CPU / 内存 / 磁盘 / 网络）</th>
                  <th className="is-num">互测</th>
                  <th className="is-num">单测</th>
                  <th className="is-num">总计</th>
                  <th className="is-num">操作</th>
                </tr>
              </thead>
              {days.length > 0 && (
                <tbody>
                  {days.map(row => (
                    <tr key={row.day}>
                      <td className="traffic-nowrap"><code>{row.day}</code></td>
                      <td className="is-num">{row.telemetry_count}</td>
                      <td className="is-num">{row.probe_count}</td>
                      <td className="is-num">{row.diag_count}</td>
                      <td className="is-num"><strong>{row.total}</strong></td>
                      <td className="is-num traffic-nowrap">
                        <button
                          type="button"
                          className="button secondary traffic-danger-btn"
                          disabled={deleting}
                          onClick={() => setConfirmDay(row)}
                        >
                          清空
                        </button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              )}
            </table>
          </div>
          {!loading && days.length === 0 && (
            <EmptyState title="暂无指标数据" description="节点上报遥测或完成探测后，会按 UTC 日期汇总在这里。" />
          )}
        </div>
      </Card>

      <Modal
        open={confirmDay !== null}
        title="清空当日指标数据"
        onClose={() => { if (!deleting) setConfirmDay(null) }}
      >
        {confirmDay && (
          <div className="traffic-stack">
            <p className="traffic-empty">
              确定清空 <code>{confirmDay.day}</code>（UTC）的全部指标数据吗？（遥测 {confirmDay.telemetry_count} / 互测 {confirmDay.probe_count} / 单测 {confirmDay.diag_count}，共 <strong>{confirmDay.total}</strong> 条）。此操作不可撤销。
            </p>
            <div className="row-actions" style={{ justifyContent: 'flex-end' }}>
              <button type="button" className="button secondary" disabled={deleting} onClick={() => setConfirmDay(null)}>
                取消
              </button>
              <button type="button" className="button primary" disabled={deleting} onClick={() => void handleConfirmDelete()}>
                {deleting ? '清空中…' : '确认清空'}
              </button>
            </div>
          </div>
        )}
      </Modal>
    </div>
  )
}
