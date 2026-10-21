import { useRef, useState, type MouseEvent } from 'react'
import { Link } from 'react-router-dom'
import { api } from '@shared/api/client'
import type { Page, TargetDto } from '@shared/api/types'
import { fmtAgo, fmtMs, fmtPct } from '@shared/format'
import { useQuery } from '@shared/hooks'
import { TARGET_STATUS, rejectText } from '@shared/targets'
import { Chip } from '@shared/ui'
import { OVERVIEW_RANGES, axisTicks, clock, type OverviewRange } from './LineStrips'

type Level = 'ok' | 'warn' | 'bad' | 'none'

/** 每种方法在卡片上怎么看：用哪个指标画格子、怎么判断好坏，以及要显示的几个数。 */
export interface KindView {
  name: string
  bar: string
  /** 值越大越好（成功率）还是越小越好（丢包） */
  higherIsBetter: boolean
  figures: { key: string; label: string; fmt: (v: number | null | undefined) => string }[]
}

const ms = (v: number | null | undefined) => fmtMs(v)
const pct = (v: number | null | undefined) => fmtPct(v)

export const KIND_VIEWS: Record<string, KindView> = {
  http_request: {
    name: 'HTTP 请求',
    bar: 'http.success',
    higherIsBetter: true,
    figures: [
      { key: 'http.success', label: '成功率', fmt: pct },
      { key: 'http.ttfb_ms.p50', label: '首字节 p50', fmt: ms },
      { key: 'http.ttfb_ms.p95', label: 'p95', fmt: ms },
      { key: 'http.total_ms.p95', label: '总耗时 p95', fmt: ms },
    ],
  },
  tcp_connect: {
    name: 'TCP 建连',
    bar: 'connect.success',
    higherIsBetter: true,
    figures: [
      { key: 'connect.success', label: '成功率', fmt: pct },
      { key: 'connect.tcp_ms.p95', label: 'TCP p95', fmt: ms },
      { key: 'connect.tls_ms.p95', label: 'TLS p95', fmt: ms },
    ],
  },
  icmp_ping: {
    name: 'ICMP 往返',
    bar: 'loss.total',
    higherIsBetter: false,
    figures: [
      { key: 'rtt.p50', label: 'RTT p50', fmt: ms },
      { key: 'rtt.p95', label: 'p95', fmt: ms },
      { key: 'loss.total', label: '丢包', fmt: pct },
    ],
  },
}

export const levelOf = (view: KindView, v: number | null | undefined): Level => {
  if (v === null || v === undefined) return 'none'
  if (view.higherIsBetter) return v >= 99 ? 'ok' : v >= 90 ? 'warn' : 'bad'
  return v <= 0.5 ? 'ok' : v < 3 ? 'warn' : 'bad'
}

/** 失败的原因分布：只列出出现过的。 */
export const FAILURES: Record<string, string> = {
  'http.fail.timeout': '超时',
  'http.fail.dns': 'DNS 失败',
  'http.fail.rst': '连接被重置或拒绝',
  'http.fail.tls': 'TLS 失败',
  'http.fail.status': '状态码不合格',
  'http.fail.unsupported': '不支持所选 HTTP 版本（HTTP/3 需要系统装有 MsQuic，且服务器支持）',
  'http.fail.other': '其他错误',
}

/** 悬浮面板里宽度有限，用短名字；完整说明在详情页。 */
const SHORT_FAILURES: Record<string, string> = {
  'http.fail.timeout': '超时',
  'http.fail.dns': 'DNS 失败',
  'http.fail.rst': '被重置或拒绝',
  'http.fail.tls': 'TLS 失败',
  'http.fail.status': '状态码不合格',
  'http.fail.unsupported': '版本不支持',
  'http.fail.other': '其他错误',
}

function TargetCard({ target: t, range }: { target: TargetDto; range: (typeof OVERVIEW_RANGES)[number] }) {
  const view = KIND_VIEWS[t.kind] ?? { name: t.kind, bar: '', higherIsBetter: true, figures: [] }
  const status = TARGET_STATUS[t.status]
  const bar = t.values[view.bar] ?? []
  const cells = bar.length || 36
  const ticks = axisTicks(t.t, range.stepMin, range.hours)
  // 悬停的那一格：和线路卡片一样，按鼠标横向位置对应到采样格，弹出这一格的数值
  const [hover, setHover] = useState<number | null>(null)
  const last = useRef<number | null>(null) // 提示收回去的动画期间，内容还要留着
  if (hover !== null) last.current = hover
  const shown = hover ?? last.current
  const box = useRef<HTMLAnchorElement>(null)
  const onMove = (e: MouseEvent<HTMLAnchorElement>) => {
    const bars = box.current?.querySelector('.bars')
    if (!bars || t.t.length === 0) return
    const r = bars.getBoundingClientRect()
    setHover(Math.min(t.t.length - 1, Math.max(0, Math.floor(((e.clientX - r.left) / r.width) * t.t.length))))
  }
  const at = shown !== null && t.t[shown] !== undefined ? shown : null
  const cellValue = (key: string, i: number) => t.values[key]?.[i]
  return (
    <Link to={`/target/${encodeURIComponent(t.agent_id)}/${encodeURIComponent(t.task_id)}?range=${range.value}`} className="card target-card" ref={box} onMouseMove={onMove} onMouseLeave={() => setHover(null)} aria-label={`查看 ${t.agent_name} 对 ${t.target} 的详情`}>
      <div className="target-head">
        <b>{view.name}</b>
        <span className="muted target-agent">{t.agent_name}</span>
        <span className="right">
          <Chip tone={status.tone}>{status.label}</Chip>
        </span>
      </div>
      <div className="mono target-url" title={t.target}>
        {t.target}
      </div>
      {t.status === 'rejected' ? <p className="muted target-note">{rejectText(t.reason)}</p> : null}
      {t.status === 'waiting' || t.status === 'stale' ? <p className="muted target-note">{status.hint}</p> : null}
      {t.last_sample && t.status !== 'rejected' ? <p className="faint target-note">最后一次数据：{fmtAgo(t.last_sample)}</p> : null}
      {view.figures.length > 0 && t.status !== 'rejected' ? (
        <div className="target-figures">
          {view.figures.map((f) => (
            <span key={f.key}>
              <span className="faint">{f.label}</span> <b className="num">{f.fmt(t.summary.metrics[f.key])}</b>
            </span>
          ))}
        </div>
      ) : null}
      {view.bar && t.status !== 'rejected' ? (
        <div className="target-bars">
          <div className="bars" style={{ ['--cells' as string]: cells }} role="img" aria-label={`${view.name}，${range.label}`}>
            {(bar.length ? bar : Array.from({ length: cells }, () => null)).map((v, i) => (
              <span key={t.t[i] ?? i} className={`bar ${levelOf(view, v)}${hover === i ? ' on' : ''}`} />
            ))}
          </div>
          {ticks.length > 0 ? (
            <div className="line-mini-axis" aria-hidden="true">
              {ticks.map((tick) => (
                <span key={tick.pos} style={{ left: `${tick.pos}%` }}>
                  {tick.label}
                </span>
              ))}
            </div>
          ) : null}
        </div>
      ) : null}
      <div className={`pop num${hover !== null && at !== null ? ' open' : ''}`} role="tooltip" aria-hidden={hover === null}>
        {at !== null ? (
          <>
            <b className="pop-time">
              {clock(t.t[at], range.hours >= 24)}–{clock(t.t[at] + range.stepMin * 60_000, range.hours >= 24)}
            </b>
            <div className="pop-group">
              <span className="pop-name">{view.name}</span>
              {view.figures.map((f) => (
                <span key={f.key}>
                  {f.label} <em className={f.key === view.bar ? levelOf(view, cellValue(f.key, at)) : ''}>{f.fmt(cellValue(f.key, at))}</em>
                </span>
              ))}
              {Object.entries(FAILURES)
                .filter(([key]) => (cellValue(key, at) ?? 0) > 0)
                .map(([key, label]) => (
                  <span key={key} className="pop-fail">
                    <span>{SHORT_FAILURES[key] ?? label}</span>
                    <em className="bad">{cellValue(key, at)}</em>
                  </span>
                ))}
            </div>
          </>
        ) : null}
      </div>
    </Link>
  )
}

/** 单个 Agent 任务（Agent 自己测外部地址）的卡片：目标、状态、关键数字和一排质量格子。没有这类任务时不显示。 */
export function TargetCards({ range }: { range: OverviewRange }) {
  const info = OVERVIEW_RANGES.find((r) => r.value === range) ?? OVERVIEW_RANGES[0]
  const targets = useQuery(() => api.get<Page<TargetDto>>('/api/public/targets', { range: info.value, step: info.step }), [info.value], 15_000)
  const items = targets.data?.items ?? []
  if (items.length === 0) return null
  return (
    <section className="card agent-card targets-panel">
      <div className="agent-head">
        <span className="agent-name">外部目标</span>
        <span className="faint">
          {items.length} 个 · {info.label}
        </span>
      </div>
      <div className="target-grid">
        {items.map((t) => (
          <TargetCard key={`${t.agent_id}/${t.task_id}`} target={t} range={info} />
        ))}
      </div>
    </section>
  )
}
