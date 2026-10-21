import { LinkExplorer } from './LinkExplorer'
import { api } from '@shared/api/client'
import type { LinkDto, LinkMatrixDto } from '@shared/api/types'
import { useQuery } from '@shared/hooks'
import { ErrorNotice, Spinner, useAction } from '@shared/ui'
import { useLineQuality } from './lineQuality'

/**
 * 线路：Agent 之间的线路，一对 Agent 一条。自动连接开着时所有可达的 Agent 两两相连，关着时只连手动选中的；
 * 每一对都可以手动强制开或关。拨号的一方由面板决定（不监听的拨监听的；国内的节点默认只拨出；其余 id 较小的拨），「恢复默认连接模式」清掉所有手动设置。
 */
export function Links() {
  const matrix = useQuery(() => api.get<LinkMatrixDto>('/api/admin/links'), [], 8000)
  const quality = useLineQuality()
  const { busy, run } = useAction()
  const set = async (link: LinkDto, enabled: boolean | null) => {
    await run(() => api.put(`/api/admin/links/${link.dialer_id}/${link.listener_id}`, { enabled }))
    matrix.reload()
  }
  const retry = async (link: LinkDto) => {
    await run(() => api.post(`/api/admin/links/${link.dialer_id}/${link.listener_id}/retry`), '已要求 Agent 立即重试；若 Agent 离线，恢复后会自动重连')
    matrix.reload()
  }
  const resetLinks = async () => {
    if (!window.confirm('清掉所有手动设置并打开自动连接，每对 Agent 按默认规则重新连线？')) return
    await run(() => api.post('/api/admin/links/reset'), '已恢复默认连接模式')
    matrix.reload()
  }
  const setAuto = async (on: boolean) => {
    await run(() => api.patch('/api/admin/settings', { 'fleet.auto_link': on }), on ? '已开启自动连接' : '已关闭自动连接')
    matrix.reload()
  }

  return (
    <div className="card">
      <div className="row link-board-header" style={{ marginBottom: 12 }}>
        <b title="每对 Agent 一条线路，只测一次 RTT">Agent 线路</b>
        {matrix.loading && !matrix.data ? <Spinner /> : null}
        <button type="button" className="btn small right" disabled={busy} title="默认规则：不监听的节点拨监听的；国内（CN）的节点默认只拨出、不当被连接方；其余按 id 小的拨。手动设置会被清掉。" onClick={resetLinks}>恢复默认连接模式</button>
        <label className="switch">
          <input type="checkbox" checked={matrix.data?.auto_link ?? true} disabled={busy} onChange={(e) => setAuto(e.target.checked)} />
          自动连接 {matrix.data?.auto_link === false ? '关' : '开'}
        </label>
      </div>
      <ErrorNotice error={matrix.error} />
      {matrix.data ? <LinkExplorer data={matrix.data} quality={quality} busy={busy} onSet={set} onRetry={retry} /> : null}
    </div>
  )
}
