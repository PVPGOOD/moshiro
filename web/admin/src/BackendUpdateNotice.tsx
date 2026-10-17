import { useEffect, useRef, useState } from 'react'
import { api } from '@shared/api/client'
import { openLive } from '@shared/api/source'
import type { BackendUpdateDto } from '@shared/api/types'
import { Confirm, ErrorNotice, useAction } from '@shared/ui'
import { useAuth } from './auth'

/** webhook 发布后显示当前通道的更新；用户确认同一个 seq 后，Backend 先备份数据库再退出，由 Quadlet 拉最新镜像重启（和 Agent、Probe 一样）。 */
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
  }, [update, requested])

  if (!update || (!update.available && !requested && update.state !== 'applying')) return null
  const waiting = requested || update.state === 'applying'
  const canUpdate = update.enabled && update.state === 'available' && update.available
  const message = waiting ? '已确认 Backend 更新，正在备份数据并重启，连接恢复后会自动刷新。'
    : !update.enabled ? '新版本已发布，但这个 Backend 没有启用重启式更新（需要环境变量 MOSHIRO_UPDATE=restart，Quadlet 模板里已写好）。'
    : 'Backend 有新版本。'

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
          将从 {update.current_tag || '当前版本'} 升级到 {confirming.available.tag}（{confirming.channel}）。Backend 会先备份数据库（数据目录下的 backups/），再退出，由 systemd 拉取最新镜像重新启动，期间面板会断开一两分钟，所有节点也会短暂断连；恢复后自动刷新。如果发布清单已变化，需要重新确认。
        </Confirm>
      ) : null}
    </div>
  )
}
