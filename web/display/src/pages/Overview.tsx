import { useMemo, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { api } from '@shared/api/client'
import type { AgentIpv6Dto, NodeInfoDto, OverviewDto, OverviewLineDto, Page } from '@shared/api/types'
import { fmtAgo } from '@shared/format'
import { useQuery } from '@shared/hooks'
import { Chip, Dot, Empty, Segmented, Spinner } from '@shared/ui'
import { fmtBytes, fmtSpeed, fmtUptime, pct, useHosts, type HostItem } from '../live'
import { Flag, IspIcon, useNodeInfos } from '@shared/nodes'
import { OsIcon } from '@shared/osIcon'
import { PageError } from '../lib'
import { IPV6_STATES, IpVersionPicker, ipVersionOf } from '@shared/ipVersions'
import { LineStrips, OVERVIEW_RANGES, type OverviewRange } from '../LineStrips'

const METRICS = ['rtt.p50', 'loss.total', 'loss.up', 'loss.down', 'tcp.rtt.p50', 'tcp.retrans'].join(',')

type SortKey = 'name' | 'rtt' | 'loss'

interface AgentCard {
  id: string
  name: string
  labels: string[]
  online: boolean
  lines: OverviewLineDto[]
}


function Meter({ label, value, detail }: { label: string; value: number | null; detail?: string }) {
  const level = value === null ? '' : value >= 90 ? 'bad' : value >= 75 ? 'warn' : 'ok'
  return (
    <div className="meter-row">
      <span className="meter-label">{label}</span>
      <span className="meter">
        <i className={level} style={{ width: `${Math.min(100, Math.max(0, value ?? 0))}%` }} />
      </span>
      <span className="meter-value num">{value === null ? '—' : `${value.toFixed(value >= 10 ? 0 : 1)}%`}</span>
      {detail ? <span className="meter-detail faint num">{detail}</span> : null}
    </div>
  )
}

function Card({ agent, host, range, infos }: { agent: AgentCard; host: HostItem | undefined; range: OverviewRange; infos: Map<string, NodeInfoDto> }) {
  const h = host?.host ?? null
  const stale = !agent.online || !host || host.stale
  const info = infos.get(agent.id)
  return (
    <div className={`card agent-card ${agent.online ? '' : 'offline'}`}>
      <div className="agent-head">
        {/* 有国旗就用国旗开头（在线、离线看右边的标签），没有再用状态点 */}
        {info?.country ? <Flag code={info.country} /> : <Dot tone={agent.online ? 'ok' : 'bad'} />}
        <span className="agent-name">{agent.name}</span>
        <Chip tone={agent.online ? 'ok' : 'bad'}>{agent.online ? '在线' : '离线'}</Chip>
        {!agent.online && host?.last_seen_at ? <span className="faint">{fmtAgo(host.last_seen_at)}</span> : null}
      </div>
      {info?.isp_name || info?.os_name || info?.tag || info?.version ? (
        <div className="facts">
          {info.isp_name ? (
            <div className="fact">
              <span className="k">运营商</span>
              <span className="v">
                {info.isp_key ? <IspIcon ispKey={info.isp_key} name={info.isp_name} /> : null}
                {info.isp_name}
              </span>
            </div>
          ) : null}
          {info.os_name ? (
            <div className="fact">
              <span className="k">系统</span>
              <span className="v">
                <OsIcon os={info.os} name={info.os_name} />
                {[info.os_name, info.arch].filter(Boolean).join(' / ')}
              </span>
            </div>
          ) : null}
          {info.tag || info.version ? (
            <div className="fact">
              <span className="k">版本</span>
              <span className="v mono-tag" title={info.version ? `版本 ${info.version}` : undefined}>
                {info.tag || info.version}
              </span>
            </div>
          ) : null}
        </div>
      ) : null}
      {agent.labels.length > 0 ? (
        <div className="line-meta">
          {agent.labels.map((x) => (
            <Chip key={x}>{x}</Chip>
          ))}
        </div>
      ) : null}

      <div className="lines">
        {agent.lines.map((l) => {
          const m = l.summary.metrics
          return (
            <Link key={l.id} to={`/line/${encodeURIComponent(l.id)}`} className="line-link">
              <div className="line-top">
                <span className="line-name" title={[l.probe_name, infos.get(l.probe_id)?.tag || infos.get(l.probe_id)?.version].filter(Boolean).join(' · ')}>
                  <span className="arrow">→</span>
                  {infos.get(l.probe_id)?.country ? <Flag code={infos.get(l.probe_id)!.country!} /> : null}
                  <span className="name">{l.probe_name}</span>
                  {infos.get(l.probe_id)?.isp_key ? <IspIcon ispKey={infos.get(l.probe_id)!.isp_key!} name={infos.get(l.probe_id)!.isp_name} /> : null}
                </span>
                {!l.probe_connected && l.online ? <span title="Agent 在线，但这个 Probe 没能和它建立测量会话（控制通道连不上或握手超时）。机器本身可能是通的、ping 也能通，这里说的是测量用的 TCP 和 UDP 通道，线路或运营商对它们的处理可能和 ping 不一样。"><Chip tone="warn">测量通道未建立</Chip></span> : <span className="faint line-range">{OVERVIEW_RANGES.find((r) => r.value === range)?.label ?? range}</span>}
              </div>
              <LineStrips lineId={l.id} range={range} m={m} />
            </Link>
          )
        })}
      </div>

      <div className={`host ${stale ? 'stale' : ''}`}>
        {h ? (
          <>
            <Meter label="CPU" value={h.cpu_percent} />
            <Meter label="内存" value={pct(h.mem_used, h.mem_total)} detail={h.mem_total ? `${fmtBytes(h.mem_used)} / ${fmtBytes(h.mem_total)}` : undefined} />
            <Meter label="磁盘" value={pct(h.disk_used, h.disk_total)} detail={h.disk_total ? `${fmtBytes(h.disk_used)} / ${fmtBytes(h.disk_total)}` : undefined} />
            <div className="host-grid">
              <div className="stat">
                <span className="k">流量</span>
                <span className="num">
                  ↑ {fmtBytes(h.net_tx_total)} ↓ {fmtBytes(h.net_rx_total)}
                </span>
              </div>
              <div className="stat">
                <span className="k">网速</span>
                <span className="num">
                  ↑ {fmtSpeed(agent.online ? h.net_tx_bps : null)} ↓ {fmtSpeed(agent.online ? h.net_rx_bps : null)}
                </span>
              </div>
              <div className="stat">
                <span className="k">链路速率</span>
                <span className="num">{h.net_link_mbps ? `${h.net_link_mbps} Mbit/s` : '—'}</span>
              </div>
              <div className="stat">
                <span className="k">运行时间</span>
                <span className="num">{fmtUptime(h.uptime_seconds)}</span>
              </div>
            </div>
          </>
        ) : (
          <div className="faint">这台 Agent 没有上报主机状态</div>
        )}
      </div>
    </div>
  )
}

export function Overview() {
  const [probe, setProbe] = useState<string>('')
  const [sort, setSort] = useState<SortKey>('name')
  const { hosts, live } = useHosts()
  const infos = useNodeInfos()
  // 近多久的汇总和走势：3 / 6 / 12 小时，记在链接里（?range=6h）
  const [params, setParams] = useSearchParams()
  const ipVersion = ipVersionOf(params.get('ip_version'))
  const ipv6 = useQuery(() => ipVersion === 'ipv6' ? api.get<Page<AgentIpv6Dto>>('/api/public/ipv6') : Promise.resolve(undefined), [ipVersion], 15_000)
  const range: OverviewRange = OVERVIEW_RANGES.find((r) => r.value === params.get('range'))?.value ?? '3h'
  const setRange = (v: OverviewRange) =>
    setParams(
      (prev) => {
        const next = new URLSearchParams(prev)
        if (v === '3h') next.delete('range')
        else next.set('range', v)
        return next
      },
      { replace: true },
    )
  const { data, error, loading } = useQuery(() => api.get<OverviewDto>('/api/public/overview', { range, metrics: METRICS, ip_version: ipVersion }), [range, ipVersion], 10_000)

  const probes = useMemo(() => [...new Set((data?.lines ?? []).map((l) => l.probe_name))].sort(), [data])
  const cards = useMemo(() => {
    const byAgent = new Map<string, AgentCard>()
    for (const l of data?.lines ?? []) {
      if (ipVersionOf(l.ip_version) !== ipVersion) continue
      if (probe && l.probe_name !== probe) continue
      const card = byAgent.get(l.agent_id) ?? { id: l.agent_id, name: l.name, labels: l.labels, online: l.online, lines: [] }
      card.lines.push(l)
      byAgent.set(l.agent_id, card)
    }
    const best = (c: AgentCard, key: string, pick: (a: number, b: number) => number) => {
      const values = c.lines.map((l) => l.summary.metrics[key]).filter((v): v is number => v !== null && v !== undefined)
      return values.length ? values.reduce(pick) : null
    }
    return [...byAgent.values()].sort((a, b) => {
      if (a.online !== b.online) return a.online ? -1 : 1
      if (sort === 'name') return a.name.localeCompare(b.name)
      const key = sort === 'rtt' ? 'rtt.p50' : 'loss.total'
      const x = best(a, key, Math.min)
      const y = best(b, key, Math.min)
      if (x === null && y === null) return a.name.localeCompare(b.name)
      if (x === null) return 1
      if (y === null) return -1
      return x - y
    })
  }, [data, probe, sort, ipVersion])

  const online = cards.filter((c) => c.online).length

  return (
    <main className="page">
      <section className="hero">
        <h1>总览</h1>
        <p className="sub">
          {data ? `${online} / ${cards.length} 台在线` : '加载中…'}
          <span className={`live-dot ${live ? 'on' : ''}`} title={live ? '实时更新中' : '实时连接中断，正在重连'} />
        </p>
        <div className="toolbar">
          <IpVersionPicker value={ipVersion} onChange={(v) => { const next = new URLSearchParams(params); next.set('ip_version', v); setProbe(''); setParams(next, { replace: true }) }} />
          {probes.length > 1 ? <Segmented options={[{ value: '', label: '全部 Probe' }, ...probes.map((p) => ({ value: p, label: p }))]} value={probe} onChange={setProbe} /> : null}
          <span className="right row">
            <Segmented<OverviewRange> options={OVERVIEW_RANGES.map((r) => ({ value: r.value, label: `近 ${r.label}` }))} value={range} onChange={setRange} />
            <Segmented
              options={[
                { value: 'name' as const, label: '名称' },
                { value: 'rtt' as const, label: '延迟' },
                { value: 'loss' as const, label: '丢包' },
              ]}
              value={sort}
              onChange={setSort}
            />
            {loading && !data ? <Spinner /> : null}
          </span>
        </div>
      </section>

      <PageError error={error} />

      {data ? (
        cards.length === 0 ? (
          <div className="card" style={{ marginTop: 24 }}>
            <Empty>{ipVersion === 'ipv6' ? '还没有 IPv6 线路' : '还没有线路'}</Empty>
            {ipVersion === 'ipv6' ? (ipv6.data?.items ?? []).map((a) => <p key={a.agent_id} className="muted">{a.name}：{IPV6_STATES[a.ipv6.state] ?? '状态未知'}{!a.ipv6.address_configured && a.ipv6.state !== 'address_not_configured' ? '；面板也尚未配置 IPv6 地址' : ''}{!a.online ? '（Agent 离线，显示上次诊断）' : ''}</p>) : null}
          </div>
        ) : (
          <div className="cards">
            {cards.map((c) => (
              <Card key={c.id} agent={c} host={hosts.get(c.id)} range={range} infos={infos} />
            ))}
          </div>
        )
      ) : null}
    </main>
  )
}
