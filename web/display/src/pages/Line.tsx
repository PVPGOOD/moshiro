import { ChevronLeft } from 'lucide-react'
import { useMemo } from 'react'
import { Link, useParams, useSearchParams } from 'react-router-dom'
import { api } from '@shared/api/client'
import type { LineDto, SeriesDto, TestDto } from '@shared/api/types'
import { TimeChart, type ChartSeries } from '@shared/charts/TimeChart'
import { fmtAgo, fmtMbps, fmtMs, fmtNum, fmtPct, fmtTime } from '@shared/format'
import { fmtBytes, useHosts } from '../live'
import { useQuery } from '@shared/hooks'
import { Chip, Dot, Spinner, Stat } from '@shared/ui'
import { PageError, ScoreChips } from '../lib'
import { availablePresets, defaultPreset, monthsWithData, PRESETS, RangePicker, resolveRange, SLICES, type PresetValue, type RangeState, type SliceValue } from '../ranges'

function tone(value: number | null | undefined, good: number, poor: number): 'ok' | 'warn' | 'bad' | '' {
  if (value === null || value === undefined) return ''
  if (value <= good) return 'ok'
  if (value >= poor) return 'bad'
  return 'warn'
}

interface HostSeries {
  t: number[]
  values: Record<string, (number | null)[]>
}

export function Line() {
  const { id = '' } = useParams()
  const [params, setParams] = useSearchParams()

  const line = useQuery(() => api.get<LineDto>(`/api/public/lines/${encodeURIComponent(id)}`), [id], 15_000)
  const sinceMs = line.data?.data_since ? Date.parse(line.data.data_since) : null
  const nowMs = useMemo(() => Date.now(), [line.data])
  const spanMs = sinceMs === null ? null : nowMs - sinceMs

  // 时间范围：只提供有数据的档位；URL 里的值如果超出了现有的数据就退回到默认
  const wanted = params.get('range')
  const available = availablePresets(spanMs)
  const preset: PresetValue = PRESETS.some((x) => x.value === wanted) && available.some((x) => x.value === wanted) ? (wanted as PresetValue) : defaultPreset(spanMs)
  const sliceParam = params.get('slice')
  const state: RangeState = {
    preset,
    month: params.get('month'),
    slice: SLICES.some((x) => x.value === sliceParam) ? (sliceParam as SliceValue) : 'all',
    page: Math.max(0, Number(params.get('page') ?? 0) || 0),
  }
  const months = useMemo(() => monthsWithData(sinceMs, nowMs), [sinceMs, nowMs])
  const resolved = resolveRange(state, months, nowMs)
  const rangeKey = JSON.stringify(resolved.query)
  const setRange = (next: RangeState) => {
    const q = new URLSearchParams()
    if (next.month) {
      q.set('month', next.month)
      if (next.slice !== 'all') q.set('slice', next.slice)
      if (next.page > 0) q.set('page', String(next.page))
    } else {
      q.set('range', next.preset)
    }
    setParams(q, { replace: true })
  }

  const series = useQuery(
    () => (line.data ? api.get<SeriesDto>(`/api/public/lines/${encodeURIComponent(id)}/series`, { ...resolved.query, preset: 'udp,tcp,scores' }) : Promise.resolve(undefined)),
    [id, rangeKey, Boolean(line.data)],
    state.month ? undefined : 10_000,
  )
  const agentId = line.data?.agent_id
  const hostHistory = useQuery(
    () => (agentId && !state.month ? api.get<HostSeries>(`/api/public/agents/${agentId}/host`, { range: resolved.hostRange }) : Promise.resolve(undefined)),
    [agentId, resolved.hostRange, Boolean(state.month)],
    30_000,
  )
  const { hosts } = useHosts()
  const host = agentId ? hosts.get(agentId)?.host : undefined
  const lastTestId = line.data?.last_test?.id
  const test = useQuery(() => (lastTestId ? api.get<TestDto>(`/api/public/tests/${lastTestId}`) : Promise.resolve(undefined)), [lastTestId])

  const s = series.data
  const col = (key: string): (number | null)[] => s?.values[key] ?? []
  const m = s?.summary.metrics ?? {}
  const gaps = useMemo(() => (s?.gaps ?? []).map((g) => ({ from: Date.parse(g.from), to: Date.parse(g.to) })), [s])
  const t = s?.t ?? []

  const chart = (title: string, unit: string, list: ChartSeries[], zero = true) =>
    s && list.some((x) => x.values.some((v) => v !== null)) ? (
      <div className="card chart-card">
        <h3>{title}</h3>
        <TimeChart t={t} series={list} unit={unit} gaps={gaps} zero={zero} />
      </div>
    ) : null

  const result = test.data?.result
  const peak = result?.metrics?.['tcp.bulk.peak.max']

  return (
    <main className="page">
      <div className="crumbs">
        <Link to="/" className="row">
          <ChevronLeft size={16} />
          总览
        </Link>
      </div>

      <section className="hero">
        <h1>
          {line.data?.name ?? '线路'}
          {line.data ? <span className="muted" style={{ fontWeight: 400 }}> → {line.data.probe_name}</span> : null}
        </h1>
        {line.data ? (
          <div className="row wrap" style={{ marginTop: 12 }}>
            <Dot tone={line.data.online && line.data.probe_connected ? 'ok' : line.data.online ? 'warn' : 'bad'} />
            <span className="muted">{line.data.online ? (line.data.probe_connected ? '在线' : 'Agent 在线，Probe 未连接') : 'Agent 离线'}</span>
            {line.data.labels.map((x) => (
              <Chip key={x}>{x}</Chip>
            ))}
          </div>
        ) : null}
        <div className="toolbar">
          <RangePicker state={state} onChange={setRange} sinceMs={sinceMs} nowMs={nowMs} />
          <span className="right row">
            <span className="muted">{resolved.label}</span>
            {series.loading && !s ? <Spinner /> : null}
          </span>
        </div>
      </section>

      <PageError error={line.error ?? series.error} />

      {s ? (
        <div className="stack" style={{ marginTop: 24 }}>
          <div className="card">
            <div className="row wrap" style={{ justifyContent: 'space-between', gap: 24 }}>
              <div className="grid stats grow">
                <Stat label="延迟 p50" value={fmtMs(m['rtt.p50'])} />
                <Stat label="延迟 p95" value={fmtMs(m['rtt.p95'])} />
                <Stat label="丢包" value={fmtPct(m['loss.total'])} tone={tone(m['loss.total'], 0.5, 3)} />
                <Stat label="上行丢包" value={fmtPct(m['loss.up'])} tone={tone(m['loss.up'], 0.5, 3)} />
                <Stat label="下行丢包" value={fmtPct(m['loss.down'])} tone={tone(m['loss.down'], 0.5, 3)} />
                <Stat label="抖动（上 / 下）" value={`${fmtMs(m['jitter.up.p95'])} / ${fmtMs(m['jitter.down.p95'])}`} />
              </div>
              <ScoreChips metrics={m} />
            </div>
            <hr className="divider" />
            <div className="grid stats">
              <Stat label="TCP RTT p50" value={fmtMs(m['tcp.rtt.p50'])} />
              <Stat label="TCP RTT p99" value={fmtMs(m['tcp.rtt.p99'])} />
              <Stat label="TCP RTT 最大" value={fmtMs(m['tcp.rtt.max'])} />
              <Stat label="TCP 重传" value={fmtPct(m['tcp.retrans'])} tone={tone(m['tcp.retrans'], 0.5, 3)} />
              <Stat label="最长连续丢包" value={fmtNum(m['loss.run_max'])} unit="包" />
              <Stat label="样本数（UDP / TCP）" value={`${fmtNum(s.summary.samples['udp_echo'])} / ${fmtNum(s.summary.samples['tcp_echo'])}`} />
            </div>
            {s.summary.coverage < 0.95 ? <p className="faint" style={{ marginTop: 12 }}>这个时间段的数据覆盖率是 {(s.summary.coverage * 100).toFixed(0)}%，阴影部分是没有数据的时段。</p> : null}
          </div>

          <div className="grid cols-2">
            {chart('延迟（UDP 往返）', 'ms', [
              { label: 'p50', values: col('rtt.p50'), color: '--chart-1' },
              { label: 'p95', values: col('rtt.p95'), color: '--chart-2' },
              { label: 'p99', values: col('rtt.p99'), color: '--chart-3' },
            ])}
            {chart('丢包', '%', [
              { label: '上行', values: col('loss.up'), color: '--chart-2' },
              { label: '下行', values: col('loss.down'), color: '--chart-3' },
              { label: '合计', values: col('loss.total'), color: '--chart-1', dash: [4, 3] },
            ])}
            {chart('抖动（p95）', 'ms', [
              { label: '上行', values: col('jitter.up.p95'), color: '--chart-2' },
              { label: '下行', values: col('jitter.down.p95'), color: '--chart-1' },
            ])}
            {chart('TCP 往返', 'ms', [
              { label: 'p50', values: col('tcp.rtt.p50'), color: '--chart-1' },
              { label: 'p95', values: col('tcp.rtt.p95'), color: '--chart-2' },
              { label: '最大', values: col('tcp.rtt.max'), color: '--chart-3' },
            ])}
            {chart('TCP 重传', '%', [{ label: '重传率', values: col('tcp.retrans'), color: '--chart-3', fill: true }])}
            {chart('综合评分', '', [
              { label: 'REALITY', values: col('score.reality'), color: '--chart-1' },
              { label: 'Hy2', values: col('score.hy2'), color: '--chart-2' },
              { label: 'MC', values: col('score.mc'), color: '--chart-4' },
              { label: '综合', values: col('score.base'), color: '--chart-5', dash: [4, 3] },
            ])}
          </div>

          {host || hostHistory.data ? (
            <div className="card">
              <div className="card-title">主机状态</div>
              {host ? (
                <div className="grid stats">
                  <Stat label="CPU" value={host.cpu_percent === null ? '—' : host.cpu_percent.toFixed(0)} unit="%" />
                  <Stat label="内存" value={host.mem_total ? ((100 * (host.mem_used ?? 0)) / host.mem_total).toFixed(0) : '—'} unit="%" />
                  <Stat label="磁盘" value={host.disk_total ? ((100 * (host.disk_used ?? 0)) / host.disk_total).toFixed(0) : '—'} unit="%" />
                  <Stat label="累计流量 ↑ / ↓" value={`${fmtBytes(host.net_tx_total)} / ${fmtBytes(host.net_rx_total)}`} />
                </div>
              ) : null}
              {hostHistory.data ? (
                <div className="grid cols-2" style={{ marginTop: 16 }}>
                  <TimeChart
                    t={hostHistory.data.t}
                    unit="%"
                    series={[
                      { label: 'CPU', values: hostHistory.data.values['cpu'] ?? [], color: '--chart-1' },
                      { label: '内存', values: hostHistory.data.values['mem'] ?? [], color: '--chart-2' },
                      { label: '磁盘', values: hostHistory.data.values['disk'] ?? [], color: '--chart-4' },
                    ]}
                  />
                  <TimeChart
                    t={hostHistory.data.t}
                    unit=" B/s"
                    series={[
                      { label: '上行', values: hostHistory.data.values['tx_bps'] ?? [], color: '--chart-2' },
                      { label: '下行', values: hostHistory.data.values['rx_bps'] ?? [], color: '--chart-1' },
                    ]}
                  />
                </div>
              ) : null}
            </div>
          ) : null}

          {test.data && result ? (
            <div className="card">
              <div className="card-title">最近一次测试 · {test.data.plan}</div>
              <div className="grid stats">
                {peak !== undefined ? <Stat label="吞吐峰值" value={fmtMbps(peak)} /> : null}
                {result.metrics['connect.success'] !== undefined ? <Stat label="建连成功率" value={fmtPct(result.metrics['connect.success'], 1)} /> : null}
                {result.metrics['connect.tls_ms.p95'] !== undefined ? <Stat label="TLS 握手 p95" value={fmtMs(result.metrics['connect.tls_ms.p95'])} /> : null}
                {result.metrics['hy2.sustainable_mbps'] !== undefined ? <Stat label="Hy2 可持续码率" value={fmtMbps(result.metrics['hy2.sustainable_mbps'])} /> : null}
                {result.metrics['hy2.qos_onset_mbps'] !== undefined ? <Stat label="限速起点" value={fmtMbps(result.metrics['hy2.qos_onset_mbps'])} /> : null}
              </div>
              <p className="faint" style={{ marginTop: 12 }}>
                {fmtTime(test.data.finished_at)}（{fmtAgo(test.data.finished_at)}）
              </p>
            </div>
          ) : null}

          {s.events.length > 0 ? (
            <div className="card">
              <div className="card-title">事件</div>
              <div className="event-list">
                {s.events.slice(0, 20).map((e) => (
                  <div key={e.id}>
                    <span className="faint num" style={{ minWidth: 120 }}>
                      {fmtTime(e.at)}
                    </span>
                    <span>{e.kind}</span>
                    {e.detail ? <span className="muted mono">{e.detail}</span> : null}
                  </div>
                ))}
              </div>
            </div>
          ) : null}
        </div>
      ) : null}
    </main>
  )
}
