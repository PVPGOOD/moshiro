import { useEffect, useState } from 'react'
import { api, errorMessage, type TrafficDeleteRequest, type TrafficDeleteResponse } from '../api'
import { Modal } from '../components'

export type TrafficDeleteTarget = {
  label: string
  request: Omit<TrafficDeleteRequest, 'dry_run' | 'include_rollup'>
}

export function DeleteConfirmModal({
  target,
  onClose,
  onDeleted,
}: {
  target: TrafficDeleteTarget | null
  onClose: () => void
  onDeleted: (res: TrafficDeleteResponse) => void
}) {
  const [preview, setPreview] = useState<TrafficDeleteResponse | null>(null)
  const [previewing, setPreviewing] = useState(false)
  const [deleting, setDeleting] = useState(false)
  const [includeRollup, setIncludeRollup] = useState(true)
  const [error, setError] = useState('')

  useEffect(() => {
    if (!target) {
      setPreview(null)
      setError('')
      setIncludeRollup(true)
      return
    }
    let cancelled = false
    setPreviewing(true)
    setError('')
    setPreview(null)
    setIncludeRollup(true)
    api.trafficDelete({ ...target.request, dry_run: true, include_rollup: true })
      .then(res => {
        if (!cancelled) setPreview(res)
      })
      .catch(err => {
        if (!cancelled) setError(errorMessage(err))
      })
      .finally(() => {
        if (!cancelled) setPreviewing(false)
      })
    return () => { cancelled = true }
  }, [target])

  const eventsCount = preview?.events_deleted ?? 0
  const rollupCount = preview?.rollup_applicable && includeRollup ? (preview.rollup_deleted ?? 0) : 0
  const canConfirm = !previewing && !deleting && preview !== null && (eventsCount > 0 || rollupCount > 0)

  const handleConfirm = async () => {
    if (!target || !canConfirm) return
    setDeleting(true)
    setError('')
    try {
      const res = await api.trafficDelete({
        ...target.request,
        dry_run: false,
        include_rollup: preview?.rollup_applicable ? includeRollup : false,
      })
      onDeleted(res)
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setDeleting(false)
    }
  }

  return (
    <Modal
      open={target !== null}
      title="确认清理流量记录"
      onClose={() => { if (!deleting) onClose() }}
    >
      {target && (
        <div className="traffic-stack">
          <p className="traffic-empty">
            目标范围：<strong>{target.label}</strong>
          </p>

          {previewing && <p className="traffic-muted">正在统计匹配条数…</p>}

          {preview && (
            <div className="traffic-delete-preview">
              <div className="traffic-delete-stat">
                <span>请求明细</span>
                <strong>{preview.events_deleted} 条</strong>
              </div>
              {preview.rollup_applicable && (
                <div className="traffic-delete-stat">
                  <span>分钟聚合桶</span>
                  <strong>{preview.rollup_deleted} 条</strong>
                </div>
              )}
            </div>
          )}

          {preview?.rollup_applicable && (
            <label className="notify-switch is-inline">
              <input
                type="checkbox"
                checked={includeRollup}
                disabled={deleting}
                onChange={e => setIncludeRollup(e.target.checked)}
              />
              <span>同时清理分钟聚合桶（同步影响趋势与历史分析）</span>
            </label>
          )}

          {preview && !preview.rollup_applicable && (
            <p className="traffic-muted">
              当前条件仅删除请求明细，不会改动分钟聚合桶。
            </p>
          )}

          {preview && eventsCount === 0 && rollupCount === 0 && (
            <p className="traffic-muted">当前范围内没有匹配的记录可清理。</p>
          )}

          {error && <p className="error" role="alert">{error}</p>}

          <p className="traffic-muted">此操作会写入管理审计且不可撤销。</p>

          <div className="row-actions" style={{ justifyContent: 'flex-end' }}>
            <button
              type="button"
              className="button secondary"
              disabled={deleting}
              onClick={onClose}
            >
              取消
            </button>
            <button
              type="button"
              className="button primary"
              disabled={!canConfirm}
              onClick={handleConfirm}
            >
              {deleting ? '清理中…' : '确认清理'}
            </button>
          </div>
        </div>
      )}
    </Modal>
  )
}
