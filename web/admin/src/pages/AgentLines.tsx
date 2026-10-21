import { FlaskConical, Unplug } from 'lucide-react'
import { Link } from 'react-router-dom'
import { api } from '@shared/api/client'
import type { AgentDto, LinkDto, LinkMatrixDto } from '@shared/api/types'
import { fmtAgo } from '@shared/format'
import { useQuery } from '@shared/hooks'
import { Chip, Empty, ErrorNotice, Spinner, useAction } from '@shared/ui'
import { lineIdOf, useLineQuality } from './lineQuality'

const STATE_LABELS: Record<string, string> = {
  waiting_report: '等待上报', control_connecting: '控制连接中', control_down: '失联',
  task_connecting: 'QUIC 握手中', task_retrying: 'QUIC 重试中', dialer_unavailable: '拨号方不可用', listener_unavailable: '监听方不可用',
}

/** 这个 Agent 的所有线路：一对节点一条，写明谁拨谁、状态、RTT、丢包，以及这个节点上的连接和操作。 */
export function AgentLines({ agent, onChanged }: { agent: AgentDto; onChanged: () => void }) {
  const matrix = useQuery(() => api.get<LinkMatrixDto>('/api/admin/links'), [agent.id], 8000)
  const quality = useLineQuality()
  const { busy, run } = useAction()
  const items = (matrix.data?.items ?? []).filter((link) => link.dialer_id === agent.id || link.listener_id === agent.id)
  const nodes = new Map((matrix.data?.nodes ?? []).map((node) => [node.id, node]))

  const reload = () => {
    matrix.reload()
    onChanged()
  }
  const toggle = async (link: LinkDto) => {
    await run(() => api.put(`/api/admin/links/${link.dialer_id}/${link.listener_id}`, { enabled: !link.linked }))
    reload()
  }

  return (
    <div className="card">
      <div className="card-title row">
        线路
        <span className="muted">{items.length} 条 · {items.filter((link) => link.connected).length} 条已连接</span>
        {matrix.loading && !matrix.data ? <Spinner /> : null}
        <Link className="right muted" to="/links">在矩阵里看全部线路</Link>
      </div>
      <ErrorNotice error={matrix.error} />
      {matrix.data && items.length === 0 ? <Empty>还没有线路：添加并启用其他 Agent 后会自动连线。</Empty> : null}
      {items.length > 0 ? (
        <table className="table agent-lines">
          <thead>
            <tr>
              <th>对端</th>
              <th>方向</th>
              <th>状态</th>
              <th className="r">RTT</th>
              <th className="r">丢包</th>
              <th>连接</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {items.map((link) => {
              const outgoing = link.dialer_id === agent.id
              const peerId = outgoing ? link.listener_id : link.dialer_id
              const peerName = outgoing ? link.listener_name : link.dialer_name
              const q = quality[lineIdOf(link)]
              const session = outgoing ? agent.outgoing.find((o) => o.listener_id === peerId) : agent.dialers.find((d) => d.dialer_id === peerId)
              const since = session ? ('connected_since' in session ? session.connected_since : undefined) : undefined
              const tone = link.connected ? 'ok' : link.linked ? 'warn' : ''
              const lossy = (q?.loss ?? 0) >= 1
              return (
                <tr key={`${link.dialer_id}~${link.listener_id}`}>
                  <td>
                    <span className={`link-dot ${nodes.get(peerId)?.online ? 'good' : 'offline'}`} /> <Link to={`/agents/${peerId}`} style={{ fontWeight: 600 }}>{peerName}</Link>
                  </td>
                  <td className="muted">{outgoing ? '本机拨出 →' : '← 对端拨入'}</td>
                  <td>
                    <Chip tone={tone}>{!link.linked ? '已关闭' : link.connected ? '已连接' : STATE_LABELS[link.connection_state] ?? '连接中'}</Chip>
                    {link.override != null ? <span className="faint"> 手动</span> : null}
                  </td>
                  <td className="r num">{q?.rtt != null ? `${q.rtt < 10 ? q.rtt.toFixed(1) : Math.round(q.rtt)} ms` : '—'}</td>
                  <td className={`r num${lossy ? ' warn-text' : ''}`}>{q?.loss != null ? `${q.loss.toFixed(2)}%` : '—'}</td>
                  <td className="muted">
                    {session && 'remote' in session && session.remote ? <span className="mono">{session.remote}</span> : null}
                    {since ? <div className="faint">{fmtAgo(since)}</div> : null}
                    {!link.connected && link.linked && link.connection_reason ? <div className="faint" title={link.last_error ?? undefined}>{link.connection_reason}</div> : null}
                  </td>
                  <td className="r">
                    <span className="row" style={{ justifyContent: 'flex-end' }}>
                      <Link className="btn small" to={outgoing ? `/tests?agent=${peerId}&dialer=${agent.id}` : `/tests?agent=${agent.id}&dialer=${peerId}`}>
                        <FlaskConical size={14} />
                        测试
                      </Link>
                      {!outgoing && link.connected ? (
                        <button
                          type="button"
                          className="btn small danger"
                          disabled={busy}
                          onClick={async () => {
                            await run(() => api.post(`/api/admin/agents/${agent.id}/dialers/${peerId}/disconnect`), '已断开；线路开启时对端会自动重连')
                            reload()
                          }}
                        >
                          <Unplug size={14} />
                          断开
                        </button>
                      ) : null}
                      <button type="button" className="btn small" disabled={busy} onClick={() => toggle(link)}>
                        {link.linked ? '关闭' : '开启'}
                      </button>
                    </span>
                  </td>
                </tr>
              )
            })}
          </tbody>
        </table>
      ) : null}
    </div>
  )
}
