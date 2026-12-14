import { useEffect, useRef, useState } from 'react'
import { api, ApiError } from '@shared/api/client'
import type { TraceJobDto } from '@shared/api/types'
import { Spinner } from '@shared/ui'
import { useHosts } from '../live'
import { HopTable, LineChip } from '../RouteView'

const STATE_TEXT: Record<string, string> = { queued: '排队中…', running: '正在 trace…（最长约 30 秒）' }

const ERROR_TEXT: Record<string, string> = {
  agent_offline: '这个节点现在不在线',
  unsupported: '这个节点的版本还不支持 trace',
  busy: '这个节点正忙，请稍后再试',
  trace_failed: '探测失败',
}

const errorText = (error: string | null) => (error ? (ERROR_TEXT[error] ?? error) : '')

/** 手动 trace：选一个节点作起点，输入公网 IP 或域名，由这个节点发探测，结果逐跳显示。每个访问者每分钟一次。 */
export function Trace() {
  const { hosts } = useHosts()
  const agents = [...hosts.values()].filter((h) => h.online).sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true }))
  const [agent, setAgent] = useState('')
  const [target, setTarget] = useState('')
  const [job, setJob] = useState<TraceJobDto>()
  const [busy, setBusy] = useState(false)
  const [message, setMessage] = useState('')
  const timer = useRef<number>(undefined)

  useEffect(() => () => window.clearTimeout(timer.current), [])
  useEffect(() => {
    if (!agent && agents.length > 0) setAgent(agents[0].id)
  }, [agent, agents])

  const poll = (id: string) => {
    timer.current = window.setTimeout(async () => {
      try {
        const next = await api.get<TraceJobDto>(`/api/public/trace/${id}`)
        setJob(next)
        if (next.state === 'queued' || next.state === 'running') poll(id)
        else setBusy(false)
      } catch (e) {
        setMessage(e instanceof Error ? e.message : '取结果失败')
        setBusy(false)
      }
    }, 1500)
  }

  const start = async () => {
    setBusy(true)
    setMessage('')
    setJob(undefined)
    try {
      const created = await api.post<TraceJobDto>('/api/public/trace', { agent_id: agent, target: target.trim() })
      setJob(created)
      poll(created.id)
    } catch (e) {
      setBusy(false)
      setMessage(e instanceof ApiError && e.status === 429 ? '请求太频繁：每个访问者每分钟只能 trace 一次，请稍后再试' : e instanceof Error ? e.message : 'trace 失败')
    }
  }

  const route = job?.route
  return (
    <main className="page trace-page">
      <section className="hero">
        <h1>路由追踪</h1>
        <p className="sub">从选定节点探测公网目标，查看各跳的线路分类、时延和丢包。</p>
      </section>
      <section className="card trace-form">
        <label>
          <span className="faint">起点</span>
          <select className="select" value={agent} onChange={(e) => setAgent(e.target.value)}>
            {agents.map((a) => (
              <option key={a.id} value={a.id}>
                {a.name}
              </option>
            ))}
          </select>
        </label>
        <label className="grow">
          <span className="faint">目标</span>
          <input className="input" value={target} placeholder="公网 IP 或域名，例如 1.1.1.1、example.com" onChange={(e) => setTarget(e.target.value)} onKeyDown={(e) => e.key === 'Enter' && !busy && agent && target.trim() && start()} />
        </label>
        <button type="button" className="btn primary" disabled={busy || !agent || target.trim() === ''} onClick={start}>
          开始 trace
        </button>
      </section>
      <p className="faint trace-note">只能探测公网地址（内网、回环等会被拒绝）；每个访问者每分钟一次；结果不保存。</p>
      {message ? <p className="bad-text">{message}</p> : null}
      {job && (job.state === 'queued' || job.state === 'running') ? (
        <p className="muted">
          <Spinner /> {STATE_TEXT[job.state]}
        </p>
      ) : null}
      {job?.state === 'failed' ? <p className="bad-text">没有 trace 成功：{errorText(job.error)}</p> : null}
      {route ? (
        <section className="card trace-result">
          <div className="trace-summary">
            <LineChip line={route.line} name={route.line_name} />
            <span className="faint">
              {route.reached ? '已到达目标' : '没有到达目标'} · 用时 {(route.elapsed_ms / 1000).toFixed(1)} 秒
            </span>
          </div>
          {job?.error && job.error !== 'busy' ? <p className="muted">{errorText(job.error)}</p> : null}
          <HopTable hops={route.hops} />
        </section>
      ) : null}
    </main>
  )
}
