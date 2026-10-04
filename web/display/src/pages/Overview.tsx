import { useMemo, useState } from 'react'
import { Link } from 'react-router-dom'
import { api } from '@shared/api/client'
import type { OverviewDto, OverviewLineDto } from '@shared/api/types'
import { fmtAgo, fmtMs, fmtPct } from '@shared/format'
import { useQuery } from '@shared/hooks'
import { Chip, Dot, Empty, Segmented, Spinner } from '@shared/ui'
import { fmtBytes, fmtSpeed, fmtUptime, pct, useHosts, type HostItem } from '../live'
import { PageError, ScoreChips } from '../lib'

const METRICS = ['rtt.p50', 'loss.total', 'jitter.up.p95', 'jitter.down.p95', 'score.base', 'score.reality', 'score.hy2', 'score.mc'].join(',')

type SortKey = 'name' | 'rtt' | 'score'

interface AgentCard {
  id: string
  name: string
  labels: string[]
  online: boolean
  lines: OverviewLineDto[]
}

function tone(value: number | null | undefined, good: number, poor: number): 'ok' | 'warn' | 'bad' | '' {
  if (value === null || value === undefined) return ''
  if (value <= good) return 'ok'
  if (value >= poor) return 'bad'
  return 'warn'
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

function Card({ agent, host }: { agent: AgentCard; host: HostItem | undefined }) {
  const h = host?.host ?? null
  const stale = !agent.online || !host || host.stale
  return (
    <div className={`card agent-card ${agent.online ? '' : 'offline'}`}>
      <div className="agent-head">
        <Dot tone={agent.online ? 'ok' : 'bad'} />
        <span className="agent-name">{agent.name}</span>
        <Chip tone={agent.online ? 'ok' : 'bad'}>{agent.online ? '在线' : '离线'}</Chip>
        {!agent.online && host?.last_seen_at ? <span className="faint">{fmtAgo(host.last_seen_at)}</span> : null}
      </div>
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
              <span className="muted">→ {l.probe_name}</span>
              <span className="grow" />
              {!l.probe_connected && l.online ? <Chip tone="warn">Probe 未连接</Chip> : null}
              <span className="num">{fmtMs(m['rtt.p50'])}</span>
              <Chip tone={tone(m['loss.total'], 0.5, 3)}>{fmtPct(m['loss.total'])}</Chip>
              <ScoreChips metrics={m} compact />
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
  const { data, error, loading } = useQuery(() => api.get<OverviewDto>('/api/public/overview', { range: '15m', metrics: METRICS }), [], 10_000)

  const probes = useMemo(() => [...new Set((data?.lines ?? []).map((l) => l.probe_name))].sort(), [data])
  const cards = useMemo(() => {
    const byAgent = new Map<string, AgentCard>()
    for (const l of data?.lines ?? []) {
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
      const key = sort === 'rtt' ? 'rtt.p50' : 'score.base'
      const x = best(a, key, sort === 'rtt' ? Math.min : Math.max)
      const y = best(b, key, sort === 'rtt' ? Math.min : Math.max)
      if (x === null && y === null) return a.name.localeCompare(b.name)
      if (x === null) return 1
      if (y === null) return -1
      return sort === 'rtt' ? x - y : y - x
    })
  }, [data, probe, sort])

  const online = cards.filter((c) => c.online).length

  return (
    <main className="page">
      <section className="hero">
        <h1>线路质量</h1>
        <p className="sub">
          {data ? `${online} / ${cards.length} 台在线` : '加载中…'}
          <span className={`live-dot ${live ? 'on' : ''}`} title={live ? '实时更新中' : '实时连接中断，正在重连'} />
        </p>
        <div className="toolbar">
          {probes.length > 1 ? <Segmented options={[{ value: '', label: '全部 Probe' }, ...probes.map((p) => ({ value: p, label: p }))]} value={probe} onChange={setProbe} /> : null}
          <span className="right row">
            <Segmented
              options={[
                { value: 'name' as const, label: '名称' },
                { value: 'rtt' as const, label: '延迟' },
                { value: 'score' as const, label: '评分' },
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
            <Empty>还没有线路</Empty>
          </div>
        ) : (
          <div className="cards">
            {cards.map((c) => (
              <Card key={c.id} agent={c} host={hosts.get(c.id)} />
            ))}
          </div>
        )
      ) : null}
    </main>
  )
}
