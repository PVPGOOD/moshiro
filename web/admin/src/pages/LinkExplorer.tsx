import { useEffect, useMemo, useState } from 'react'
import { Link } from 'react-router-dom'
import type { LinkDto, LinkMatrixDto } from '@shared/api/types'
import { Chip, Empty } from '@shared/ui'
import { lineIdOf, type LineQuality } from './lineQuality'

type Tone = 'good' | 'fair' | 'poor' | 'connected' | 'pending' | 'disabled'
type SortKey = 'rtt' | 'loss' | 'state' | 'name'

const STATE_LABELS: Record<string, string> = {
  waiting_report: '等待上报', control_connecting: '控制连接中', control_down: '失联',
  task_connecting: 'QUIC 握手中', task_retrying: 'QUIC 重试中', dialer_unavailable: '拨号方不可用', listener_unavailable: '监听方不可用',
}

/** 严重程度：左边的列表排序、徽标和「只看有问题的」用。已关闭是你自己的选择，不算问题。 */
const SEVERITY: Record<Tone, number> = { poor: 3, pending: 2, fair: 2, disabled: 0, connected: 0, good: 0 }

function toneOf(link: LinkDto, quality?: LineQuality): Tone {
  if (!link.linked) return 'disabled'
  if (!link.connected) return 'pending'
  const rtt = quality?.rtt
  if (rtt == null) return 'connected'
  const loss = quality?.loss ?? 0
  if (rtt >= 250 || loss >= 5) return 'poor'
  if (rtt >= 100 || loss >= 1) return 'fair'
  return 'good'
}

const fmtRtt = (ms: number) => `${ms < 10 ? ms.toFixed(1) : Math.round(ms)} ms`

/**
 * 线路管理：左边是 Agent 列表（只显示健康摘要，有问题的排在前面），右边是选中的 Agent 和所有对端的线路。
 * 一对节点只有一条线路，所以右边每一行就是一条线路：谁拨谁、状态、RTT、丢包，行内直接开关。节点再多也不会铺出 N×N 的格子。
 */
export function LinkExplorer({ data, quality, busy, onSet, onRetry }: {
  data: LinkMatrixDto
  quality: Record<string, LineQuality>
  busy: boolean
  onSet: (link: LinkDto, enabled: boolean | null) => Promise<void>
  onRetry: (link: LinkDto) => Promise<void>
}) {
  const [selectedId, setSelectedId] = useState<string | null>(null)
  const [query, setQuery] = useState('')
  const [problemsOnly, setProblemsOnly] = useState(false)
  const [sort, setSort] = useState<SortKey>('state')

  // 每个 Agent 的健康摘要
  const summaries = useMemo(() => {
    return data.nodes.map((node) => {
      const links = data.items.filter((link) => link.dialer_id === node.id || link.listener_id === node.id)
      const tones = links.map((link) => toneOf(link, quality[lineIdOf(link)]))
      const worst = tones.reduce((max, tone) => Math.max(max, SEVERITY[tone]), 0)
      const problems = tones.filter((tone) => SEVERITY[tone] > 0).length
      const worstRtt = links.reduce((max, link) => Math.max(max, quality[lineIdOf(link)]?.rtt ?? 0), 0)
      return { node, links, worst, problems, worstRtt, connected: links.filter((link) => link.connected).length }
    })
  }, [data.nodes, data.items, quality])

  const list = useMemo(() => {
    const needle = query.trim().toLowerCase()
    return summaries
      .filter((s) => (needle ? s.node.name.toLowerCase().includes(needle) : true))
      .filter((s) => !problemsOnly || s.problems > 0)
      .sort((a, b) => b.worst - a.worst || b.problems - a.problems || a.node.name.localeCompare(b.node.name, undefined, { numeric: true }))
  }, [summaries, query, problemsOnly])

  // 没选或选的不在列表里：选最需要关注的那个
  useEffect(() => {
    if ((selectedId === null || !data.nodes.some((n) => n.id === selectedId)) && summaries.length > 0) {
      const first = [...summaries].sort((a, b) => b.worst - a.worst || b.problems - a.problems || a.node.name.localeCompare(b.node.name, undefined, { numeric: true }))[0]
      setSelectedId(first.node.id)
    }
  }, [selectedId, data.nodes, summaries])

  const current = summaries.find((s) => s.node.id === selectedId)
  const rows = useMemo(() => {
    if (!current) return []
    const keyed = current.links.map((link) => {
      const outgoing = link.dialer_id === current.node.id
      const q = quality[lineIdOf(link)]
      return { link, outgoing, peerId: outgoing ? link.listener_id : link.dialer_id, peerName: outgoing ? link.listener_name : link.dialer_name, q, tone: toneOf(link, q) }
    })
    return keyed.sort((a, b) => {
      switch (sort) {
        case 'rtt': return (b.q?.rtt ?? -1) - (a.q?.rtt ?? -1)
        case 'loss': return (b.q?.loss ?? -1) - (a.q?.loss ?? -1)
        case 'name': return a.peerName.localeCompare(b.peerName, undefined, { numeric: true })
        default: return SEVERITY[b.tone] - SEVERITY[a.tone] || (b.q?.rtt ?? -1) - (a.q?.rtt ?? -1)
      }
    })
  }, [current, quality, sort])

  async function each(links: LinkDto[], enabled: boolean | null) {
    for (const link of links) await onSet(link, enabled)
  }

  if (data.nodes.length === 0) return <Empty>还没有已启用的 Agent，请先添加并启用节点。</Empty>

  return (
    <div className="link-explorer">
      <aside className="link-explorer-list" aria-label="Agent 列表">
        <div className="link-explorer-filter">
          <input className="input" type="search" placeholder={`搜索 ${data.nodes.length} 个 Agent`} value={query} onChange={(event) => setQuery(event.target.value)} />
          <label className="switch">
            <input type="checkbox" checked={problemsOnly} onChange={(event) => setProblemsOnly(event.target.checked)} /> 只看有问题的
            <span className="link-explorer-hint" tabIndex={0} title={'圆点：它最差的一条线路\n红：RTT > 250 ms 或丢包 ≥ 5%\n黄：RTT 100–250 ms、丢包 ≥ 1% 或连接中\n数字：需要关注的线路数；没有问题时是 已连接/总数'}>ⓘ</span>
          </label>
        </div>
        <ul>
          {list.map((s) => (
            <li key={s.node.id}>
              <button type="button" className={`link-explorer-agent${s.node.id === selectedId ? ' selected' : ''}${s.node.online ? '' : ' offline'}`} onClick={() => setSelectedId(s.node.id)}>
                <span className={`link-dot ${!s.node.online ? 'offline' : s.worst >= 3 ? 'poor' : s.worst >= 2 ? 'fair' : 'good'}`} aria-hidden="true" />
                <span className="name">{s.node.name}</span>
                {s.node.listens ? null : <small>只拨出</small>}
                {s.problems > 0 ? <span className={`badge ${s.worst >= 3 ? 'poor' : 'fair'}`} title={`${s.problems} 条线路需要关注`}>{s.problems}</span> : <span className="count">{s.connected}/{s.links.length}</span>}
              </button>
            </li>
          ))}
          {list.length === 0 ? <li className="faint empty">没有匹配的 Agent</li> : null}
        </ul>
      </aside>

      <section className="link-explorer-detail" aria-label="选中 Agent 的线路">
        {current ? (
          <>
            <div className="link-explorer-head">
              <div className="stack">
                <b><Link to={`/agents/${current.node.id}`}>{current.node.name}</Link></b>
                <span className="row wrap muted">
                  <Chip tone={current.node.online ? 'ok' : ''}>{current.node.online ? '在线' : '离线'}</Chip>
                  {current.node.listens ? '监听' : '只拨出'} · {current.links.length} 条线路，{current.connected} 条已连接{current.problems > 0 ? `，${current.problems} 条需要关注` : ''}
                </span>
              </div>
              <span className="right row wrap">
                <label className="row">排序
                  <select className="input" value={sort} onChange={(event) => setSort(event.target.value as SortKey)}>
                    <option value="state">问题优先</option>
                    <option value="rtt">RTT 高到低</option>
                    <option value="loss">丢包高到低</option>
                    <option value="name">名称</option>
                  </select>
                </label>
                <button type="button" className="btn small" disabled={busy || current.links.every((l) => !l.linked)} onClick={() => each(current.links.filter((l) => l.linked), false)}>全部关闭</button>
                <button type="button" className="btn small" disabled={busy || current.links.every((l) => l.linked)} onClick={() => each(current.links.filter((l) => !l.linked), true)}>全部打开</button>
                <button type="button" className="btn small" disabled={busy || current.links.every((l) => l.override == null)} onClick={() => each(current.links.filter((l) => l.override != null), null)}>恢复默认</button>
              </span>
            </div>
            {rows.length === 0 ? <Empty>这个 Agent 还没有线路：添加并启用其他 Agent 后会自动连线。</Empty> : (
              <table className="table link-explorer-lines">
                <thead>
                  <tr><th>对端</th><th>方向</th><th>状态</th><th className="r">RTT（近 3 小时）</th><th className="r">丢包</th><th /></tr>
                </thead>
                <tbody>
                  {rows.map(({ link, outgoing, peerId, peerName, q, tone }) => {
                    const peerNode = data.nodes.find((n) => n.id === peerId)
                    const canSwap = data.nodes.find((n) => n.id === link.dialer_id)?.listens === true
                    return (
                      <tr key={`${link.dialer_id}~${link.listener_id}`} className={tone}>
                        <td>
                          <span className={`link-dot ${peerNode?.online ? tone === 'poor' ? 'poor' : tone === 'fair' || tone === 'pending' ? 'fair' : 'good' : 'offline'}`} aria-hidden="true" />{' '}
                          <button type="button" className="link-explorer-peer" onClick={() => setSelectedId(peerId)} title={`看 ${peerName} 的全部线路`}>{peerName}</button>
                        </td>
                        <td className="muted">{outgoing ? '本机拨出 →' : '← 对端拨入'}</td>
                        <td>
                          <Chip tone={link.connected ? 'ok' : link.linked ? 'warn' : ''}>{!link.linked ? '已关闭' : link.connected ? '已连接' : STATE_LABELS[link.connection_state] ?? '连接中'}</Chip>
                          {link.override != null ? <span className="faint"> 手动</span> : null}
                          {link.linked && !link.connected && link.connection_reason ? <div className="faint" title={link.last_error ?? undefined}>{link.connection_reason}</div> : null}
                        </td>
                        <td className="r num">{q?.rtt != null ? fmtRtt(q.rtt) : '—'}</td>
                        <td className={`r num${(q?.loss ?? 0) >= 1 ? ' warn-text' : ''}`}>{q?.loss != null ? `${q.loss.toFixed(2)}%` : '—'}</td>
                        <td className="r">
                          <span className="row" style={{ justifyContent: 'flex-end' }}>
                            {link.linked && !link.connected ? <button type="button" className="btn small" disabled={busy} onClick={() => onRetry(link)}>重试</button> : null}
                            {link.override != null ? <button type="button" className="btn small text" disabled={busy} title="回到自动" onClick={() => onSet(link, null)}>↺</button> : null}
                            {canSwap && peerNode?.listens !== false ? (
                              <button type="button" className="btn small text" disabled={busy} title={`换成 ${link.listener_name} 拨 ${link.dialer_name}`} onClick={() => onSet({ ...link, dialer_id: link.listener_id, dialer_name: link.listener_name, listener_id: link.dialer_id, listener_name: link.dialer_name }, true)}>换方向</button>
                            ) : null}
                            <button type="button" className={`btn small${link.linked ? '' : ' primary'}`} disabled={busy} onClick={() => onSet(link, !link.linked)}>{link.linked ? '关闭' : '开启'}</button>
                          </span>
                        </td>
                      </tr>
                    )
                  })}
                </tbody>
              </table>
            )}
          </>
        ) : null}
      </section>
    </div>
  )
}
