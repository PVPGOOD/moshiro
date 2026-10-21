import { LinkBoard, type LineQuality } from './LinkBoard'
import { api } from '@shared/api/client'
import type { LinkDto, LinkMatrixDto, OverviewDto } from '@shared/api/types'
import { useQuery } from '@shared/hooks'
import { runtimeStatusLabel } from '@shared/nodes'
import { Chip, Empty, ErrorNotice, Spinner, useAction } from '@shared/ui'

/**
 * 线路：Agent 之间的线路，一对 Agent 一条。自动连接开着时所有可达的 Agent 两两相连，关着时只连手动选中的；
 * 每一对都可以手动强制开或关（点一下切换，「↺」回到自动）。拨号的一方由面板决定（不监听的拨监听的；国内的节点默认只拨出；其余 id 较小的拨），「恢复默认连接模式」清掉所有手动设置。
 */
/** 线路连接状态：control_* 是与 Agent 的控制连接（断开即失联），task_* 是测量用的 QUIC 数据通道。 */
const CONNECTION_LABELS: Record<string, string> = {
  waiting_report: '等待状态',
  control_connecting: '控制连接中',
  control_down: '失联',
  task_connecting: 'QUIC 握手中',
  task_retrying: 'QUIC 重试中',
}

export function Links({ dialerId }: { dialerId?: string }) {
  const matrix = useQuery(() => api.get<LinkMatrixDto>('/api/admin/links'), [], 8000)
  // 线路质量：画板上每条线写近 3 小时的 RTT 中位数和丢包，没有数据就只显示连接状态
  const overview = useQuery(() => (dialerId ? Promise.resolve(null) : api.get<OverviewDto>('/api/public/overview', { range: '3h', metrics: 'rtt.p50,loss.total', ip_version: 'ipv4' })), [dialerId], 30_000)
  const quality: Record<string, LineQuality> = Object.fromEntries((overview.data?.lines ?? []).map((line) => [line.id, { rtt: line.summary.metrics['rtt.p50'] ?? null, loss: line.summary.metrics['loss.total'] ?? null }]))
  const { busy, run } = useAction()
  const items = matrix.data?.items ?? []
  const dialers = (matrix.data?.nodes ?? []).filter((n) => !dialerId || n.id === dialerId).map((n) => [n.id, n.name] as const)
  const agents = (matrix.data?.nodes ?? []).map((n) => [n.id, n.name] as const)
  const cell = (dialerId: string, agentId: string) => items.find((i) => i.dialer_id === dialerId && i.listener_id === agentId)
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
      <div className={`row${dialerId ? '' : ' link-board-header'}`} style={{ marginBottom: 12 }}>
        <b>{dialerId ? '拨出连接' : 'Agent 节点画板'}</b>
        {matrix.loading && !matrix.data ? <Spinner /> : null}
        <span className="muted">{dialerId ? '点格子调整单方向的连接策略。' : '每对 Agent 一条线路，只测一次 RTT；点击连线查看质量或开关。'}</span>
        {!dialerId ? <button type="button" className="btn small right" disabled={busy} title="默认规则：不监听的节点拨监听的；国内（CN）的节点默认只拨出、不当被连接方；其余按 id 小的拨。手动设置会被清掉。" onClick={resetLinks}>恢复默认连接模式</button> : null}
        {!dialerId ? <label className="switch">
          <input type="checkbox" checked={matrix.data?.auto_link ?? true} disabled={busy} onChange={(e) => setAuto(e.target.checked)} />
          自动连接 {matrix.data?.auto_link === false ? '关' : '开'}
        </label> : null}
      </div>
      <ErrorNotice error={matrix.error} />
      {!dialerId && matrix.data ? <LinkBoard data={matrix.data} quality={quality} busy={busy} onSet={set} onRetry={retry} /> : null}
      {dialerId && matrix.data && items.length === 0 ? <Empty>尚无可连接的线路，请添加并启用其他 Agent。</Empty> : null}
      {dialerId ? <table className="table">
        <thead>
          <tr>
            <th>来源 ＼ 目标</th>
            {agents.map(([id, name]) => (
              <th key={id}>{name}</th>
            ))}
          </tr>
        </thead>
        <tbody>
          {dialers.map(([dialerId, dialerName]) => (
            <tr key={dialerId}>
              <td style={{ fontWeight: 600 }}>{dialerName}</td>
              {agents.map(([agentId]) => {
                const link = cell(dialerId, agentId)
                if (!link) return <td key={agentId} className="faint">{dialerId === agentId ? '—' : '未监听'}</td>
                const tone = link.connected ? 'ok' : link.linked ? 'warn' : ''
                const text = link.connected ? '已连接' : !link.linked ? '未连接' : CONNECTION_LABELS[link.connection_state] ?? (link.dialer_runtime_status !== 'running' ? runtimeStatusLabel(link.dialer_runtime_status) : link.listener_runtime_status !== 'running' ? runtimeStatusLabel(link.listener_runtime_status) : '连接中')
                const statusHint = link.connected
                  ? '两个 Agent 已 建立测量会话'
                  : !link.linked
                    ? '这条线路已关闭'
                    : [link.connection_reason, link.last_error, link.retry_in_ms ? `约 ${Math.ceil(link.retry_in_ms / 1000)} 秒后自动重试` : null].filter(Boolean).join('；') || `来源 Agent：${runtimeStatusLabel(link.dialer_runtime_status)}；目标 Agent：${runtimeStatusLabel(link.listener_runtime_status)}`
                return (
                  <td key={agentId}>
                    <span className="row" style={{ gap: 6 }}>
                      <button type="button" className="btn small" disabled={busy} title={`${statusHint}。点一下${link.linked ? '手动关闭' : '手动开启'}线路`} onClick={() => set(link, !link.linked)}>
                        <Chip tone={tone}>{text}</Chip>
                      </button>
                      {link.override !== null && link.override !== undefined ? (
                        <>
                          <span className="faint" title="手动设置">
                            手动
                          </span>
                          <button type="button" className="btn small text" disabled={busy} title="回到自动" onClick={() => set(link, null)}>
                            ↺
                          </button>
                        </>
                      ) : null}
                      {link.linked && !link.connected ? (
                        <button type="button" className="btn small" disabled={busy} title={statusHint} onClick={() => retry(link)}>
                          立即重试
                        </button>
                      ) : null}
                    </span>
                    {!link.connected && link.linked && link.connection_reason ? <div className="faint" style={{ marginTop: 4, maxWidth: 320 }} title={link.last_error ?? undefined}>{link.connection_reason}</div> : null}
                  </td>
                )
              })}
            </tr>
          ))}
        </tbody>
      </table> : null}
    </div>
  )
}
