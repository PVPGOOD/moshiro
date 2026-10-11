import { ChevronLeft } from 'lucide-react'
import { useMemo } from 'react'
import { Link, useParams, useSearchParams } from 'react-router-dom'
import { api } from '@shared/api/client'
import { TimeChart } from '@shared/charts/TimeChart'
import { fmtBytes, fmtSpeed, fmtUptime, pct, useHosts } from '../live'
import { useQuery } from '@shared/hooks'
import { Chip, Dot, Segmented, Spinner, Stat } from '@shared/ui'
import { fmtAgo } from '@shared/format'
import { OsIcon } from '@shared/osIcon'
import { Flag, IspIcon, useNodeInfos } from '@shared/nodes'
import { PageError } from '../lib'

interface HostHistory {
  t: number[]
  values: Record<string, (number | null)[]>
}

const RANGES = [
  { value: '1h', label: '近 1 小时' },
  { value: '6h', label: '近 6 小时' },
  { value: '24h', label: '近 24 小时' },
  { value: '7d', label: '近 7 天' },
] as const

export function Host() {
  const { id = '' } = useParams()
  const [params, setParams] = useSearchParams()
  const range = RANGES.find((item) => item.value === params.get('range'))?.value ?? '24h'
  const { hosts, live } = useHosts()
  const infos = useNodeInfos()
  const node = hosts.get(id)
  const info = infos.get(id)
  const history = useQuery(() => api.get<HostHistory>(`/api/public/hosts/${encodeURIComponent(id)}`, { range }), [id, range], 30_000)
  const data = history.data
  const usage = useMemo(() => data ? [
    { label: 'CPU', values: data.values.cpu ?? [], color: '--chart-1' },
    { label: '内存', values: data.values.mem ?? [], color: '--chart-2' },
    { label: '磁盘', values: data.values.disk ?? [], color: '--chart-4' },
  ] : [], [data])
  const network = useMemo(() => data ? [
    { label: '上行', values: data.values.tx_bps ?? [], color: '--chart-2' },
    { label: '下行', values: data.values.rx_bps ?? [], color: '--chart-1' },
  ] : [], [data])
  const host = node?.host

  return (
    <main className="page">
      <div className="crumbs"><Link to="/" className="row"><ChevronLeft size={16} />总览</Link></div>
      <section className="hero">
        <h1>{node?.name ?? id}</h1>
        <div className="row wrap" style={{ marginTop: 12 }}>
          {info?.country || info?.isp_key || info?.os_name ? (
            <span className="node-tag">
              {info.country ? <Flag code={info.country} /> : null}
              {info.isp_key ? <IspIcon ispKey={info.isp_key} name={info.isp_name} /> : null}
              {info.os_name ? <span className="plat"><OsIcon os={info.os} name={info.os_name} />{[info.os_name, info.arch].filter(Boolean).join(' / ')}</span> : null}
            </span>
          ) : null}
          {node ? <><Chip>{node.kind === 'agent' ? 'Agent' : 'Probe'}</Chip><Dot tone={node.online ? 'ok' : 'bad'} /><span className="muted">{node.online ? (node.stale ? '状态数据暂未更新' : '在线') : '离线'}</span></> : <span className="muted">节点信息加载中…</span>}
          {node?.last_seen_at && !node.online ? <span className="faint">最后在线 {fmtAgo(node.last_seen_at)}</span> : null}
          <span className={`live-dot ${live ? 'on' : ''}`} title={live ? '实时更新中' : '实时连接中断，正在重连'} />
        </div>
      </section>

      <PageError error={history.error} />
      {host ? <section className="stack" style={{ marginTop: 24 }}>
        <div className="tiles">
          <Stat label="CPU" value={host.cpu_percent === null ? '—' : host.cpu_percent.toFixed(1)} unit="%" />
          <Stat label="内存" value={pct(host.mem_used, host.mem_total)?.toFixed(1) ?? '—'} unit="%" />
          <Stat label="磁盘" value={pct(host.disk_used, host.disk_total)?.toFixed(1) ?? '—'} unit="%" />
          <Stat label="累计流量 ↑ / ↓" value={`${fmtBytes(host.net_tx_total)} / ${fmtBytes(host.net_rx_total)}`} />
          <Stat label="当前网速 ↑ / ↓" value={`${fmtSpeed(node?.online ? host.net_tx_bps : null)} / ${fmtSpeed(node?.online ? host.net_rx_bps : null)}`} />
          <Stat label="链路速率" value={host.net_link_mbps ? `${host.net_link_mbps} Mbit/s` : '—'} />
          <Stat label="运行时间" value={fmtUptime(host.uptime_seconds)} />
          <Stat label="状态更新时间" value={fmtAgo(host.at)} />
        </div>
      </section> : <p className="faint" style={{ marginTop: 24 }}>尚无主机资源快照；节点上线并上报状态后会显示实时数据。</p>}

      <section className="card host-history" style={{ marginTop: 20 }}>
        <div className="agent-head">
          <span className="agent-name">资源历史</span>
          <span className="right"><Segmented options={RANGES.map((item) => item)} value={range} onChange={(value) => setParams((prev) => { const next = new URLSearchParams(prev); next.set('range', value); return next }, { replace: true })} /></span>
          {history.loading ? <Spinner /> : null}
        </div>
        {data ? <div className="grid cols-2 host-history-charts">
          <div><h2>CPU、内存与磁盘</h2><TimeChart t={data.t} unit="%" series={usage} /></div>
          <div><h2>网络吞吐</h2><TimeChart t={data.t} unit=" B/s" series={network} /></div>
        </div> : !history.loading ? <p className="faint">所选时间段暂无历史数据。</p> : null}
      </section>
    </main>
  )
}
