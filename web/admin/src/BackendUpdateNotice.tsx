import { useEffect, useRef, useState } from 'react'
import { api } from '@shared/api/client'
import { openLive } from '@shared/api/source'
import type { BackendUpdateDto } from '@shared/api/types'
import { Confirm, ErrorNotice, useAction } from '@shared/ui'
import { useAuth } from './auth'

/** webhook 发布后显示当前通道的更新；宿主机验签完成且用户确认同一个 seq 后才升级。 */
export function BackendUpdateNotice() {
  const { me } = useAuth()
  const [update, setUpdate] = useState<BackendUpdateDto>()
  const [confirming, setConfirming] = useState<BackendUpdateDto>()
  const [requested, setRequested] = useState(false)
  const [actionError, setActionError] = useState<unknown>()
  const originalTag = useRef<string | null | undefined>(undefined)
  const { busy, run } = useAction()

  useEffect(() => {
    if (!me?.capabilities.includes('update.read')) return
    let alive = true
    const receive = (value: BackendUpdateDto) => {
      if (!alive) return
      setUpdate(value)
    }
    // 兼容尚未升级的 Backend：没有这个端点时隐藏提示；SSE 自动重连后再取得快照。
    api.get<BackendUpdateDto>('/api/admin/backend/update').then(receive).catch(() => undefined)
    const source = openLive('/api/admin/backend/update/live')
    source.addEventListener('backend_update', (event) => receive(JSON.parse(event.data) as BackendUpdateDto))
    return () => { alive = false; source.close() }
  }, [me?.capabilities])

  useEffect(() => {
    if (!requested || !update) return
    if (update.state === 'up_to_date' || (update.current_tag && update.current_tag !== originalTag.current)) location.reload()
    else if (['failed', 'rolled_back', 'invalid'].includes(update.state) || (update.state === 'available' && update.error)) setRequested(false)
  }, [update, requested])

  if (!update || (!update.available && !requested && update.state !== 'applying')) return null
  const waiting = requested || update.state === 'requested' || update.state === 'applying'
  const canUpdate = update.enabled && update.state === 'available' && update.available
  const message = update.state === 'applying' ? 'Backend 正在升级重启，连接恢复后会自动刷新。'
    : waiting ? '已确认 Backend 更新，正在等待宿主机更新器执行。'
    : update.state === 'checking' ? '新版本已发布，正在等待宿主机验签。'
    : !update.enabled ? '新版本已发布，需要在宿主机安装 Backend 更新器。'
    : update.state === 'invalid' ? '发布清单未通过更新器校验。'
    : update.state === 'rolled_back' ? '更新失败，已回滚。'
    : update.state === 'failed' ? '更新失败。' : 'Backend 有新版本。'

  return (
    <div className="notice" style={{ marginBottom: 16 }}>
      <div className="row wrap">
        <span>{message} <span className="mono">{update.available?.tag}</span> <span className="muted">（{update.channel}）</span></span>
        {canUpdate && !waiting ? <button type="button" className="btn small primary right" disabled={busy} onClick={() => setConfirming(update)}>更新并重启</button> : null}
      </div>
      {update.error ? <p className="muted">{update.error}</p> : null}
      <ErrorNotice error={actionError} />
      {confirming?.available ? (
        <Confirm title="更新并重启 Backend" confirmText="确认更新并重启" onClose={() => setConfirming(undefined)} onConfirm={async () => {
          setActionError(undefined)
          const ok = await run(async () => {
            try { await api.post('/api/admin/backend/update', { seq: confirming.available!.seq }) }
            catch (error) { setActionError(error); throw error }
          }, '已确认更新')
          if (ok) {
            originalTag.current = update.current_tag
            setRequested(true)
          }
        }}>
          将从 {update.current_tag || '当前版本'} 升级到 {confirming.available.tag}（{confirming.channel}）。宿主机会先备份数据，再升级并重启，期间面板会短暂断开；恢复后自动刷新。如果发布清单已变化，需要重新确认。
        </Confirm>
      ) : null}
    </div>
  )
}
