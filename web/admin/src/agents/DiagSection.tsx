import { useEffect, useRef, useState, type FormEvent } from 'react'
import { api, errorMessage, type AgentNode, type BidirectionalDiagResult, type DiagResult, type DiagStreamPingSample, type DiagTask, type DiagTaskListView } from '../api'
import { Badge, EmptyState, Icon, Modal, PaginationBar } from '../components'
import { formatLocalTime } from '../time'

type TraceHopPeer = {
  ip: string
  rdns?: string
  asn?: string
  org?: string
  carrier?: string
  country?: string
  prefix?: string
  avg_ms?: number
}

type TraceHop = {
  hop: number
  ip?: string
  rdns?: string
  asn?: string
  org?: string
  carrier?: string
  country?: string
  prefix?: string
  avg_ms?: number
  min_ms?: number
  max_ms?: number
  loss_rate?: number
  timeout?: boolean
  peers?: TraceHopPeer[]
}

type PMTUStep = {
  size_bytes: number
  status: string
  rtt_ms?: number
  error?: string
}

type DNSAnswer = {
  name: string
  type: string
  ttl: number
  value: string
}

function DiagDetailView({ result }: { result: DiagResult }) {
  const traceHops = Array.isArray(result.trace?.hops) ? (result.trace?.hops as TraceHop[]) : []
  const pmtuSteps = Array.isArray(result.pmtu?.steps) ? (result.pmtu?.steps as PMTUStep[]) : []
  const dnsAnswers = Array.isArray(result.dns?.answers) ? (result.dns?.answers as DNSAnswer[]) : []

  return (
    <div className="ui-stack">
      <div style={{ display: 'flex', flexWrap: 'wrap', gap: '0.6rem', alignItems: 'center' }}>
        <Badge tone={result.success ? 'success' : 'danger'}>{result.success ? '通过' : (result.error_kind || '失败')}</Badge>
        <code>{result.kind.toUpperCase()}</code>
        <span>{result.target}</span>
        {result.target_ip && <span className="traffic-muted">({result.target_ip} · {(result.ip_family || 'ipv4').toUpperCase()})</span>}
        {result.latency_ms !== undefined && <span className="traffic-muted">延迟 {result.latency_ms} ms</span>}
        {result.total_ms !== undefined && <span className="traffic-muted">总耗时 {result.total_ms} ms</span>}
      </div>
      {result.error && <p className="error" role="alert">{result.error}</p>}

      {result.http && (
        <div className="traffic-table-wrap">
          <table className="traffic-table">
            <thead>
              <tr>
                <th>状态码</th>
                <th>协议 / ALPN</th>
                <th>DNS / 建连 / TLS / TTFB</th>
                <th>TLS / 证书剩余</th>
                <th>H3 Alt-Svc</th>
              </tr>
            </thead>
            <tbody>
              <tr>
                <td>{String(result.http.http_status ?? '—')}</td>
                <td>{String(result.http.alpn || result.http.protocol || '—')}</td>
                <td className="traffic-nowrap">
                  {String(result.http.dns_ms ?? 0)} / {String(result.http.connect_ms ?? 0)} / {String(result.http.tls_ms ?? 0)} / {String(result.http.ttfb_ms ?? 0)} ms
                </td>
                <td className="traffic-nowrap">
                  {String(result.http.tls_version || '—')}
                  {result.http.cert_days_left ? ` · 剩余 ${String(result.http.cert_days_left)} 天` : ''}
                </td>
                <td><Badge tone={result.http.h3_advertised ? 'success' : 'neutral'}>{result.http.h3_advertised ? '支持 H3' : '未宣告'}</Badge></td>
              </tr>
            </tbody>
          </table>
        </div>
      )}

      {result.dns && (
        <div className="ui-stack">
          <div style={{ display: 'flex', flexWrap: 'wrap', gap: '0.6rem', fontSize: '0.85rem' }}>
            <span>解析器：<code>{String(result.dns.server || '—')}</code></span>
            <span>RCODE：<Badge tone={Number(result.dns.rcode ?? 0) === 0 ? 'success' : 'danger'}>{String(result.dns.rcode_label || '—')}</Badge></span>
            {result.dns.tls_version ? <span>TLS：{String(result.dns.tls_version)}</span> : null}
            {result.dns.alpn ? <span>ALPN：<code>{String(result.dns.alpn)}</code></span> : null}
            <span>查询：{String(result.dns.query_ms ?? 0)} ms</span>
          </div>
          {dnsAnswers.length > 0 && (
            <div className="traffic-table-wrap">
              <table className="traffic-table">
                <thead>
                  <tr><th>记录名</th><th>类型</th><th>TTL</th><th>值</th></tr>
                </thead>
                <tbody>
                  {dnsAnswers.map((a, idx) => (
                    <tr key={`${a.name}-${a.value}-${idx}`}>
                      <td><code>{a.name}</code></td>
                      <td>{a.type}</td>
                      <td>{a.ttl}s</td>
                      <td><code>{a.value}</code></td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>
      )}

      {result.pmtu && (
        <div className="ui-stack">
          <div style={{ display: 'flex', flexWrap: 'wrap', gap: '0.6rem', alignItems: 'center' }}>
            <span>发现 PMTU：<strong>{String(result.pmtu.pmtu_bytes ?? 0)} B</strong></span>
            <Badge tone={result.pmtu.quic_1200_ok ? 'success' : 'danger'}>QUIC 1200B {result.pmtu.quic_1200_ok ? '通过' : '阻断'}</Badge>
            <Badge tone={result.pmtu.quic_1280_ok ? 'success' : 'neutral'}>1280B {result.pmtu.quic_1280_ok ? '通过' : '未达'}</Badge>
            <Badge tone={result.pmtu.quic_1452_ok ? 'success' : 'neutral'}>1452B {result.pmtu.quic_1452_ok ? '通过' : '未达'}</Badge>
            {result.pmtu.blackhole_detected ? <Badge tone="warning">疑似 PMTU 黑洞</Badge> : null}
          </div>
          {pmtuSteps.length > 0 && (
            <div className="traffic-table-wrap">
              <table className="traffic-table">
                <thead><tr><th>包长 (IP)</th><th>结果</th><th>RTT</th><th>说明</th></tr></thead>
                <tbody>
                  {pmtuSteps.map((s, idx) => (
                    <tr key={`${s.size_bytes}-${idx}`}>
                      <td>{s.size_bytes} B</td>
                      <td><Badge tone={s.status === 'ok' ? 'success' : s.status === 'too_big' ? 'warning' : 'danger'}>{s.status}</Badge></td>
                      <td>{s.rtt_ms ? `${s.rtt_ms} ms` : '—'}</td>
                      <td className="traffic-muted">{s.error || '—'}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>
      )}

      {result.ping && (
        <div className="traffic-table-wrap">
          <table className="traffic-table">
            <thead>
              <tr><th>模式</th><th>发包 / 收包</th><th>丢包率</th><th>Min / Avg / P95 / Max</th><th>抖动</th><th>TTL</th></tr>
            </thead>
            <tbody>
              <tr>
                <td><code>{String(result.ping.mode_used || 'icmp').toUpperCase()}</code></td>
                <td>{String(result.ping.sent ?? 0)} / {String(result.ping.received ?? 0)}</td>
                <td>{(Number(result.ping.loss_rate ?? 0) * 100).toFixed(1)}%</td>
                <td className="traffic-nowrap">
                  {String(result.ping.min_ms ?? 0)} / {String(result.ping.avg_ms ?? 0)} / {String(result.ping.p95_ms ?? 0)} / {String(result.ping.max_ms ?? 0)} ms
                </td>
                <td>{String(result.ping.jitter_ms ?? 0)} ms</td>
                <td>{String(result.ping.ttl || '—')}</td>
              </tr>
            </tbody>
          </table>
        </div>
      )}

      {result.trace && (
        <div className="ui-stack">
          <div style={{ display: 'flex', gap: '0.6rem', alignItems: 'center', flexWrap: 'wrap', fontSize: '0.85rem' }}>
            <Badge tone={result.trace.reached ? 'success' : 'warning'}>{result.trace.reached ? '已抵达目标' : '未完全抵达'}</Badge>
            <span>共 {String(result.trace.total_hops ?? traceHops.length)} 跳 · 协议 {String(result.trace.protocol_used || 'icmp').toUpperCase()}</span>
            {result.trace.route_summary ? <span className="traffic-muted">{String(result.trace.route_summary)}</span> : null}
          </div>
          {traceHops.length > 0 && (
            <div className="traffic-table-wrap">
              <table className="traffic-table">
                <thead>
                  <tr><th>#</th><th>IP / rDNS</th><th>ASN / 线路与归属</th><th>Min / Avg / Max</th><th>丢包</th></tr>
                </thead>
                <tbody>
                  {traceHops.map(h => (
                    <tr key={h.hop}>
                      <td>{h.hop}</td>
                      <td>
                        {h.timeout ? <span className="traffic-muted">*</span> : (
                          <>
                            <code>{h.ip}</code>
                            {h.rdns && <div className="traffic-muted" style={{ fontSize: '0.78rem' }}>{h.rdns}</div>}
                            {h.peers && h.peers.length > 1 && (
                              <div className="traffic-muted" style={{ fontSize: '0.74rem', marginTop: '0.2rem' }}>
                                ECMP: {h.peers.filter(p => p.ip !== h.ip).map(p => `${p.ip}${p.avg_ms ? ` (${p.avg_ms}ms)` : ''}`).join(', ')}
                              </div>
                            )}
                          </>
                        )}
                      </td>
                      <td>
                        {h.carrier || h.asn || h.country || h.org ? (
                          <div>
                            {h.carrier && <Badge tone="info">{h.carrier}</Badge>}
                            {' '}
                            {h.asn && <code>{h.asn}</code>}
                            {h.country ? ` [${h.country}]` : ''}
                            {h.org ? <span className="traffic-muted"> {h.org}</span> : null}
                          </div>
                        ) : <span className="traffic-muted">—</span>}
                      </td>
                      <td className="traffic-nowrap">{h.timeout ? '—' : `${h.min_ms ?? 0} / ${h.avg_ms ?? 0} / ${h.max_ms ?? 0} ms`}</td>
                      <td>{((h.loss_rate ?? 0) * 100).toFixed(0)}%</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>
      )}
    </div>
  )
}

export function DiagSection() {
  const [tasks, setTasks] = useState<DiagTaskListView | null>(null)
  const [nodes, setNodes] = useState<AgentNode[]>([])
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [busy, setBusy] = useState(false)

  // On-demand runner state
  const [runNodeID, setRunNodeID] = useState(0)
  const [runKind, setRunKind] = useState('trace')
  const [runTargetMode, setRunTargetMode] = useState<'external' | 'peer'>('external')
  const [runPeerID, setRunPeerID] = useState(0)
  const [runTarget, setRunTarget] = useState('1.1.1.1')
  const [runIPFamily, setRunIPFamily] = useState('auto')
  const [runProtocol, setRunProtocol] = useState('auto')
  const [runBidirectional, setRunBidirectional] = useState(false)
  const [runServer, setRunServer] = useState('')
  const [runRecordType, setRunRecordType] = useState('A')
  const [liveResult, setLiveResult] = useState<DiagResult | null>(null)
  const [liveBiResult, setLiveBiResult] = useState<BidirectionalDiagResult | null>(null)
  const [streamStatus, setStreamStatus] = useState('')
  const [streamTargetIP, setStreamTargetIP] = useState('')
  const [streamHops, setStreamHops] = useState<TraceHop[]>([])
  const [streamPings, setStreamPings] = useState<DiagStreamPingSample[]>([])
  const streamAbortRef = useRef<AbortController | null>(null)

  useEffect(() => () => {
    streamAbortRef.current?.abort()
  }, [])

  // Scheduled task creation modal state
  const [createOpen, setCreateOpen] = useState(false)
  const [inspectResult, setInspectResult] = useState<{ title: string; res: DiagResult } | null>(null)
  const [tName, setTName] = useState('')
  const [tAgentID, setTAgentID] = useState(0)
  const [tPeerID, setTPeerID] = useState(0)
  const [tKind, setTKind] = useState('http')
  const [tTarget, setTTarget] = useState('https://www.cloudflare.com')
  const [tServer, setTServer] = useState('')
  const [tIPFamily, setTIPFamily] = useState('auto')
  const [tProtocol, setTProtocol] = useState('auto')
  const [tInterval, setTInterval] = useState(300)

  useEffect(() => {
    const controller = new AbortController()
    Promise.all([api.agentDiagTasks(controller.signal), api.agents(controller.signal)])
      .then(([dt, ns]) => {
        setTasks(dt)
        setNodes(ns.items)
        if (ns.items.length > 0) {
          setRunNodeID(ns.items[0].id)
          setTAgentID(ns.items[0].id)
        }
        if (ns.items.length > 1) {
          setRunPeerID(ns.items[1].id)
        }
      })
      .catch(err => {
        if (!controller.signal.aborted) setError(errorMessage(err))
      })
    return () => controller.abort()
  }, [])

  function defaultTargetForKind(k: string) {
    switch (k) {
      case 'http': return 'https://www.cloudflare.com'
      case 'dns': return 'example.com'
      case 'dot': return 'example.com'
      case 'doh': return 'example.com'
      case 'pmtu': return 'cloudflare.com'
      case 'ping': return '1.1.1.1'
      case 'trace': return '1.1.1.1'
      default: return ''
    }
  }

  async function executeInstant(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    setBusy(true)
    setError('')
    setNotice('')
    setLiveResult(null)
    setLiveBiResult(null)
    setStreamStatus('')
    setStreamTargetIP('')
    setStreamHops([])
    setStreamPings([])
    streamAbortRef.current?.abort()
    try {
      const payload = {
        agent_id: runNodeID,
        target_agent_id: runTargetMode === 'peer' && runPeerID > 0 ? runPeerID : undefined,
        kind: runKind,
        target: runTargetMode === 'peer' ? '' : runTarget.trim(),
        ip_family: runIPFamily,
        protocol: (runKind === 'trace' && !runTraceSupported(runProtocol)) || runProtocol === 'auto' ? undefined : runProtocol,
        server: runServer.trim() || undefined,
        record_type: ['dns', 'dot', 'doh'].includes(runKind) ? runRecordType : undefined,
      }
      if (runBidirectional && runTargetMode === 'peer' && runPeerID > 0 && ['trace', 'ping'].includes(runKind)) {
        const bi = await api.runAgentDiagBidirectional(payload)
        setLiveBiResult(bi)
      } else {
        const controller = new AbortController()
        streamAbortRef.current = controller
        setStreamStatus('正在连接诊断流…')
        const finalRes = await api.streamAgentDiag(payload, {
          signal: controller.signal,
          onEvent: ev => {
            if (ev.event === 'start') {
              if (ev.data.target_ip) setStreamTargetIP(`${ev.data.target_ip}${ev.data.ip_family ? ` · ${ev.data.ip_family.toUpperCase()}` : ''}`)
              setStreamStatus(ev.data.message || '执行中…')
            } else if (ev.event === 'hop') {
              if (ev.data.target_ip) setStreamTargetIP(`${ev.data.target_ip}${ev.data.ip_family ? ` · ${ev.data.ip_family.toUpperCase()}` : ''}`)
              const hop = ev.data.hop as unknown as TraceHop
              setStreamHops(prev => {
                const next = prev.filter(h => h.hop !== hop.hop)
                next.push(hop)
                next.sort((a, b) => a.hop - b.hop)
                return next
              })
              setStreamStatus(`已追踪第 ${hop.hop} 跳…`)
            } else if (ev.event === 'ping') {
              if (ev.data.target_ip) setStreamTargetIP(`${ev.data.target_ip}${ev.data.ip_family ? ` · ${ev.data.ip_family.toUpperCase()}` : ''}`)
              const s = ev.data.ping
              setStreamPings(prev => [...prev, s].sort((a, b) => a.seq - b.seq))
              setStreamStatus(`已探测第 ${s.seq} 包…`)
            } else if (ev.event === 'result') {
              setLiveResult(ev.data)
              setStreamStatus('')
            } else if (ev.event === 'error') {
              setError(ev.data.message || '诊断执行失败。')
              setStreamStatus('')
            }
          },
        })
        if (finalRes) {
          setLiveResult(finalRes)
        }
      }
    } catch (err) {
      if (!(err instanceof DOMException && err.name === 'AbortError' && streamAbortRef.current?.signal.aborted)) {
        setError(errorMessage(err))
      }
      setStreamStatus('')
    } finally {
      streamAbortRef.current = null
      setBusy(false)
    }
  }

  async function submitCreateTask(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      const created = await api.createAgentDiagTask({
        name: tName.trim(),
        agent_id: tAgentID,
        target_agent_id: tPeerID > 0 ? tPeerID : undefined,
        kind: tKind,
        target: tPeerID > 0 ? '' : tTarget.trim(),
        interval_sec: tInterval,
        params: {
          ip_family: tIPFamily,
          protocol: (tKind === 'trace' && !traceSupported(tAgentID, tProtocol)) || tProtocol === 'auto' ? undefined : tProtocol,
          server: tServer.trim() || undefined,
        },
      })
      setTasks(prev => prev ? { ...prev, items: [created, ...prev.items] } : prev)
      setCreateOpen(false)
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  async function runTaskNow(task: DiagTask) {
    setBusy(true)
    setError('')
    setNotice('')
    try {
      const res = await api.runAgentDiagTask(task.id)
      setNotice(`已完成 ${task.name}：${res.success ? '通过' : (res.error_kind || '失败')}（${res.latency_ms ?? res.total_ms ?? 0} ms）`)
      setTasks(prev => prev ? { ...prev, items: prev.items.map(t => t.id === task.id ? { ...t, latest: res, last_run_at: res.created_at } : t) } : prev)
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  async function toggleTask(task: DiagTask) {
    setBusy(true)
    try {
      const updated = await api.updateAgentDiagTask(task.id, { enabled: !task.enabled })
      setTasks(prev => prev ? { ...prev, items: prev.items.map(t => t.id === updated.id ? { ...updated, latest: t.latest } : t) } : prev)
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  async function removeTask(task: DiagTask) {
    setBusy(true)
    try {
      await api.deleteAgentDiagTask(task.id)
      setTasks(prev => prev ? { ...prev, items: prev.items.filter(t => t.id !== task.id) } : prev)
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  if (!tasks) {
    return error ? <p className="error" role="alert">{error}</p> : <p className="data-state" role="status">加载中…</p>
  }

  const traceSupported = (id: number, proto: string) =>
    nodes.find(n => n.id === id)?.telemetry?.health?.capabilities?.includes('trace_' + proto) ?? true
  const runTraceSupported = (proto: string) => traceSupported(runNodeID, proto) &&
    (!runBidirectional || runTargetMode !== 'peer' || traceSupported(runPeerID, proto))
  const peerSupported = ['pmtu', 'ping', 'trace'].includes(runKind)

  return (
    <div className="ui-stack">
      <div className="ui-section-head">
        <div>
          <h2>单测与即时诊断</h2>
          <p className="ui-section-desc">按节点即时执行 HTTP / DNS / DoT / DoH / PMTU (QUIC 1200B) / Ping / Trace 诊断，或配置周期单测监控任务（已启用任务将同步展示至访客页）。</p>
        </div>
        <button type="button" className="button primary" disabled={nodes.length === 0} onClick={() => setCreateOpen(true)}>
          <Icon name="plus" size={16} />
          <span>新建单测任务</span>
        </button>
      </div>

      {notice && <p className="notice" role="status">{notice}</p>}
      {error && <p className="error" role="alert">{error}</p>}

      <div className="ui-card">
        <h3 style={{ margin: '0 0 0.75rem', fontSize: '0.95rem' }}>即时诊断工具（支持 MCP 同步调用）</h3>
        <form className="notify-form" onSubmit={executeInstant}>
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(4, minmax(0, 1fr))', gap: '0.75rem' }}>
            <label className="notify-field">
              <span>执行节点</span>
              <select value={runNodeID} onChange={e => setRunNodeID(Number(e.target.value))}>
                {nodes.map(n => <option key={n.id} value={n.id}>{n.name} ({n.state_label})</option>)}
              </select>
            </label>
            <label className="notify-field">
              <span>诊断工具</span>
              <select
                value={runKind}
                onChange={e => {
                  const k = e.target.value
                  setRunKind(k)
                  setRunProtocol('auto')
                  setRunTarget(defaultTargetForKind(k))
                  if (!['pmtu', 'ping', 'trace'].includes(k)) setRunTargetMode('external')
                }}
              >
                {tasks.kind_options.map(opt => <option key={opt.code} value={opt.code}>{opt.label}</option>)}
              </select>
            </label>
            <label className="notify-field">
              <span>IP 协议族</span>
              <select value={runIPFamily} onChange={e => setRunIPFamily(e.target.value)}>
                <option value="auto">自动</option>
                <option value="ipv4">IPv4</option>
                <option value="ipv6">IPv6</option>
              </select>
            </label>
            {peerSupported ? (
              <label className="notify-field">
                <span>目标类型</span>
                <select value={runTargetMode} onChange={e => setRunTargetMode(e.target.value as 'external' | 'peer')}>
                  <option value="external">外部 IP / 域名</option>
                  <option value="peer" disabled={nodes.length < 2}>对端节点</option>
                </select>
              </label>
            ) : (
              <label className="notify-field">
                <span>协议 / 记录</span>
                {['dns', 'dot', 'doh'].includes(runKind) ? (
                  <select value={runRecordType} onChange={e => setRunRecordType(e.target.value)}>
                    {['A', 'AAAA', 'CNAME', 'MX', 'TXT', 'NS', 'HTTPS'].map(rt => <option key={rt} value={rt}>{rt}</option>)}
                  </select>
                ) : (
                  <select value={runProtocol} onChange={e => setRunProtocol(e.target.value)}>
                    <option value="auto">自动</option>
                    <option value="h1">HTTP/1.1</option>
                    <option value="h2">HTTP/2</option>
                    <option value="h3">HTTP/3</option>
                  </select>
                )}
              </label>
            )}
          </div>

          <div style={{ display: 'grid', gridTemplateColumns: ['dns', 'dot', 'doh', 'trace', 'ping'].includes(runKind) ? '2fr 1.2fr auto' : '3fr auto', gap: '0.75rem', alignItems: 'end' }}>
            {runTargetMode === 'peer' && peerSupported ? (
              <label className="notify-field">
                <span>对端目标节点</span>
                <select value={runPeerID} onChange={e => setRunPeerID(Number(e.target.value))}>
                  {nodes.filter(n => n.id !== runNodeID).map(n => <option key={n.id} value={n.id}>{n.name}</option>)}
                </select>
              </label>
            ) : (
              <label className="notify-field">
                <span>目标地址</span>
                <input
                  required
                  placeholder={defaultTargetForKind(runKind)}
                  value={runTarget}
                  onChange={e => setRunTarget(e.target.value)}
                />
              </label>
            )}
            {['dns', 'dot', 'doh'].includes(runKind) && (
              <label className="notify-field">
                <span>解析器（留空用默认）</span>
                <input
                  placeholder={runKind === 'dot' ? '1.1.1.1:853' : runKind === 'doh' ? 'https://1.1.1.1/dns-query' : '1.1.1.1:53'}
                  value={runServer}
                  onChange={e => setRunServer(e.target.value)}
                />
              </label>
            )}
            {runKind === 'trace' && (
              <label className="notify-field">
                <span>追踪协议</span>
                <select value={runProtocol} onChange={e => setRunProtocol(e.target.value)}>
                  <option value="auto">自动</option>
                  <option value="icmp">ICMP</option>
                  {runTraceSupported('udp') && <option value="udp">UDP</option>}
                  {runTraceSupported('tcp') && <option value="tcp">TCP SYN</option>}
                </select>
              </label>
            )}
            {runKind === 'ping' && (
              <label className="notify-field">
                <span>Ping 协议</span>
                <select value={runProtocol} onChange={e => setRunProtocol(e.target.value)}>
                  <option value="auto">自动 (ICMP/TCP)</option>
                  <option value="icmp">ICMP</option>
                  <option value="tcp">TCP</option>
                </select>
              </label>
            )}
            <div style={{ display: 'flex', gap: '0.5rem', alignItems: 'center' }}>
              <button type="submit" className="button primary" disabled={busy || runNodeID <= 0} style={{ minBlockSize: '42px' }}>
                {busy ? '探测中…' : '立即诊断'}
              </button>
              {busy && streamAbortRef.current && (
                <button
                  type="button"
                  className="button secondary"
                  style={{ minBlockSize: '42px' }}
                  onClick={() => {
                    streamAbortRef.current?.abort()
                    setStreamStatus('已停止诊断')
                  }}
                >
                  停止
                </button>
              )}
            </div>
          </div>
          {runTargetMode === 'peer' && ['trace', 'ping'].includes(runKind) && (
            <label className="notify-switch">
              <input type="checkbox" checked={runBidirectional} onChange={e => setRunBidirectional(e.target.checked)} />
              <span>同时发起双向对比（去程 A → B 与回程 B → A）</span>
            </label>
          )}
        </form>

        {!liveResult && (streamStatus || streamHops.length > 0 || streamPings.length > 0) && (
          <div className="ui-stack" style={{ marginTop: '1rem', paddingTop: '1rem', borderTop: '1px solid var(--md-sys-color-outline-variant)' }}>
            <div style={{ display: 'flex', flexWrap: 'wrap', gap: '0.6rem', alignItems: 'center', fontSize: '0.85rem' }}>
              <Badge tone="info">实时流</Badge>
              <span>{streamStatus || '执行中…'}</span>
              {streamTargetIP && <span className="traffic-muted">({streamTargetIP})</span>}
            </div>
            {streamHops.length > 0 && (
              <div className="traffic-table-wrap">
                <table className="traffic-table">
                  <thead>
                    <tr><th>跳</th><th>地址</th><th>Min / Avg / Max</th><th>丢包</th></tr>
                  </thead>
                  <tbody>
                    {streamHops.map(h => (
                      <tr key={`live-hop-${h.hop}`}>
                        <td>{h.hop}</td>
                        <td>{h.timeout ? <span className="traffic-muted">*</span> : <code>{h.ip}</code>}</td>
                        <td className="traffic-nowrap">{h.timeout ? '—' : `${h.min_ms ?? 0} / ${h.avg_ms ?? 0} / ${h.max_ms ?? 0} ms`}</td>
                        <td>{((h.loss_rate ?? 0) * 100).toFixed(0)}%</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
            {streamPings.length > 0 && (
              <div className="traffic-table-wrap">
                <table className="traffic-table">
                  <thead>
                    <tr><th>序号</th><th>模式</th><th>状态</th><th>RTT</th><th>TTL</th></tr>
                  </thead>
                  <tbody>
                    {streamPings.map(s => (
                      <tr key={`live-ping-${s.seq}`}>
                        <td>#{s.seq}</td>
                        <td><code>{(s.mode || 'icmp').toUpperCase()}</code></td>
                        <td><Badge tone={s.ok ? 'success' : 'danger'}>{s.ok ? '响应' : '超时'}</Badge></td>
                        <td>{s.ok ? `${s.rtt_ms ?? 0} ms` : '—'}</td>
                        <td>{s.ttl ? s.ttl : '—'}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </div>
        )}

        {liveResult && (
          <div style={{ marginTop: '1rem', paddingTop: '1rem', borderTop: '1px solid var(--border)' }}>
            <DiagDetailView result={liveResult} />
          </div>
        )}
        {liveBiResult && (
          <div className="ui-stack" style={{ marginTop: '1rem', paddingTop: '1rem', borderTop: '1px solid var(--border)' }}>
            <div>
              <h4 style={{ margin: '0 0 0.5rem', fontSize: '0.88rem' }}>去程（A → B）</h4>
              {liveBiResult.forward ? <DiagDetailView result={liveBiResult.forward} /> : <p className="error">{liveBiResult.forward_error || '去程探测失败'}</p>}
            </div>
            <div style={{ paddingTop: '0.75rem', borderTop: '1px dashed var(--border)' }}>
              <h4 style={{ margin: '0 0 0.5rem', fontSize: '0.88rem' }}>回程（B → A）</h4>
              {liveBiResult.reverse ? <DiagDetailView result={liveBiResult.reverse} /> : <p className="error">{liveBiResult.reverse_error || '回程探测失败'}</p>}
            </div>
          </div>
        )}
      </div>

      <div className="ui-table-card">
        <div className="traffic-table-wrap">
          <table className="traffic-table">
            <thead>
              <tr>
                <th>任务名</th>
                <th>节点</th>
                <th>工具</th>
                <th>目标</th>
                <th>周期</th>
                <th>最近结果</th>
                <th>状态</th>
                <th className="is-num">操作</th>
              </tr>
            </thead>
            {tasks.items.length > 0 && (
              <tbody>
                {tasks.items.map(task => (
                  <tr key={task.id}>
                    <td>{task.name}</td>
                    <td><code>{task.agent_name}</code></td>
                    <td><code>{task.kind.toUpperCase()}</code></td>
                    <td><code>{task.target_agent_name ? `→ ${task.target_agent_name}` : task.target}</code></td>
                    <td className="traffic-nowrap">{task.interval_sec}s</td>
                    <td className="traffic-nowrap">
                      {task.latest ? (
                        <Badge tone={task.latest.success ? 'success' : 'danger'}>
                          {task.latest.success ? `${task.latest.latency_ms ?? task.latest.total_ms ?? 0} ms` : (task.latest.error_kind || '失败')}
                        </Badge>
                      ) : <span className="traffic-muted">待运行</span>}
                      {task.last_run_at && <div className="traffic-muted" style={{ fontSize: '0.75rem' }}>{formatLocalTime(task.last_run_at)}</div>}
                    </td>
                    <td><Badge tone={task.status_tone}>{task.status_label}</Badge></td>
                    <td className="is-num">
                      <div className="row-actions" style={{ justifyContent: 'flex-end' }}>
                        <button type="button" className="button secondary" disabled={busy} onClick={() => void runTaskNow(task)}>立即测</button>
                        {task.latest && (
                          <button type="button" className="button secondary" onClick={() => setInspectResult({ title: task.name, res: task.latest! })}>详情</button>
                        )}
                        <button type="button" className="button secondary" disabled={busy} onClick={() => void toggleTask(task)}>
                          {task.enabled ? '暂停' : '启用'}
                        </button>
                        <button type="button" className="button danger-ghost is-icon" aria-label={`删除 ${task.name}`} disabled={busy} onClick={() => void removeTask(task)}>
                          <Icon name="delete" size={16} />
                        </button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            )}
          </table>
        </div>
        {tasks.items.length === 0 && (
          <EmptyState title="暂无定时单测任务" description="点击右上角「新建单测任务」即可配置周期 HTTP / DNS / DoT / DoH / PMTU / Ping / Trace 监控。" />
        )}
      </div>
      <PaginationBar summary={`共 ${tasks.items.length} 个单测任务`} />

      <Modal open={createOpen} title="新建定时单测任务" size="wide" onClose={() => setCreateOpen(false)}>
        <form className="notify-form" onSubmit={submitCreateTask}>
          <label className="notify-field">
            <span>任务名称</span>
            <input required maxLength={80} placeholder="例如：Cloudflare DoH / QUIC 1200B PMTU" value={tName} onChange={e => setTName(e.target.value)} />
          </label>
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(3, minmax(0, 1fr))', gap: '0.85rem' }}>
            <label className="notify-field">
              <span>执行节点</span>
              <select value={tAgentID} onChange={e => setTAgentID(Number(e.target.value))}>
                {nodes.map(n => <option key={n.id} value={n.id}>{n.name}</option>)}
              </select>
            </label>
            <label className="notify-field">
              <span>诊断类型</span>
              <select value={tKind} onChange={e => { const k = e.target.value; setTKind(k); setTProtocol('auto'); setTTarget(defaultTargetForKind(k)); setTPeerID(0) }}>
                {tasks.kind_options.map(opt => <option key={opt.code} value={opt.code}>{opt.label}</option>)}
              </select>
            </label>
            <label className="notify-field">
              <span>对端节点（可选）</span>
              <select value={tPeerID} disabled={!['pmtu', 'ping', 'trace'].includes(tKind)} onChange={e => setTPeerID(Number(e.target.value))}>
                <option value={0}>外部目标</option>
                {nodes.filter(n => n.id !== tAgentID).map(n => <option key={n.id} value={n.id}>{n.name}</option>)}
              </select>
            </label>
          </div>
          {tPeerID === 0 && (
            <label className="notify-field">
              <span>目标地址</span>
              <input required placeholder={defaultTargetForKind(tKind)} value={tTarget} onChange={e => setTTarget(e.target.value)} />
            </label>
          )}
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(3, minmax(0, 1fr))', gap: '0.85rem' }}>
            <label className="notify-field">
              <span>IP 协议族</span>
              <select value={tIPFamily} onChange={e => setTIPFamily(e.target.value)}>
                <option value="auto">自动</option>
                <option value="ipv4">IPv4</option>
                <option value="ipv6">IPv6</option>
              </select>
            </label>
            <label className="notify-field">
              <span>解析器 / 协议（可选）</span>
              {['dns', 'dot', 'doh'].includes(tKind) ? (
                <input placeholder={tKind === 'dot' ? '1.1.1.1:853' : tKind === 'doh' ? 'https://1.1.1.1/dns-query' : '1.1.1.1:53'} value={tServer} onChange={e => setTServer(e.target.value)} />
              ) : (
                <select value={tProtocol} onChange={e => setTProtocol(e.target.value)}>
                  <option value="auto">自动</option>
                  {tKind === 'trace' || tKind === 'ping' ? (
                    <>
                      <option value="icmp">ICMP</option>
                      {tKind === 'trace' && traceSupported(tAgentID, 'udp') && <option value="udp">UDP</option>}
                      {(tKind === 'ping' || traceSupported(tAgentID, 'tcp')) && <option value="tcp">TCP</option>}
                    </>
                  ) : (
                    <>
                      <option value="h1">HTTP/1.1</option>
                      <option value="h2">HTTP/2</option>
                      <option value="h3">HTTP/3</option>
                    </>
                  )}
                </select>
              )}
            </label>
            <label className="notify-field">
              <span>调度周期（秒）</span>
              <input type="number" min={30} max={86400} value={tInterval} onChange={e => setTInterval(Number(e.target.value))} />
            </label>
          </div>
          <div className="modal-actions">
            <button type="button" className="button secondary" onClick={() => setCreateOpen(false)}>取消</button>
            <button type="submit" className="button primary" disabled={busy || !tName.trim()}>创建任务</button>
          </div>
        </form>
      </Modal>

      <Modal open={inspectResult !== null} title={inspectResult ? `诊断详情：${inspectResult.title}` : '诊断详情'} size="wide" onClose={() => setInspectResult(null)}>
        {inspectResult && <DiagDetailView result={inspectResult.res} />}
      </Modal>
    </div>
  )
}
