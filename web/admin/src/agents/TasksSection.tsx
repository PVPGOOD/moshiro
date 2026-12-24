import { useEffect, useState, type FormEvent } from 'react'
import { api, errorMessage, type AgentNode, type AgentProbeReport, type AgentTask, type AgentTaskListView, type ProbeCompareSummary } from '../api'
import { Badge, EmptyState, Icon, Modal, PaginationBar } from '../components'
import { formatLocalTime } from '../time'

export function TasksSection() {
  const [data, setData] = useState<AgentTaskListView | null>(null)
  const [nodes, setNodes] = useState<AgentNode[]>([])
  const [createOpen, setCreateOpen] = useState(false)
  const [inspectTask, setInspectTask] = useState<AgentTask | null>(null)
  const [compare, setCompare] = useState<ProbeCompareSummary | null>(null)
  const [recentResults, setRecentResults] = useState<AgentProbeReport[]>([])
  const [name, setName] = useState('')
  const [sourceID, setSourceID] = useState(0)
  const [targetID, setTargetID] = useState(0)
  const [protocol, setProtocol] = useState('all')
  const [ipFamily, setIPFamily] = useState('auto')
  const [bidirectional, setBidirectional] = useState(true)
  const [intervalSec, setIntervalSec] = useState(300)
  const [durationSec, setDurationSec] = useState(10)
  const [maxBytesMB, setMaxBytesMB] = useState(64)
  const [busy, setBusy] = useState(false)
  const [notice, setNotice] = useState('')
  const [error, setError] = useState('')

  useEffect(() => {
    const controller = new AbortController()
    Promise.all([api.agentTasks(controller.signal), api.agents(controller.signal)])
      .then(([taskRes, nodeRes]) => {
        setData(taskRes)
        setNodes(nodeRes.items)
        if (nodeRes.items.length >= 2) {
          setSourceID(nodeRes.items[0].id)
          setTargetID(nodeRes.items[1].id)
        }
      })
      .catch(err => {
        if (!controller.signal.aborted) setError(errorMessage(err))
      })
    return () => controller.abort()
  }, [])

  function openCreate() {
    setError('')
    setNotice('')
    setName('')
    setProtocol('all')
    setIPFamily('auto')
    setBidirectional(true)
    setIntervalSec(300)
    setDurationSec(10)
    setMaxBytesMB(64)
    if (nodes.length >= 2) {
      setSourceID(nodes[0].id)
      setTargetID(nodes[1].id)
    }
    setCreateOpen(true)
  }

  async function openInspect(task: AgentTask) {
    setInspectTask(task)
    setCompare(null)
    setRecentResults([])
    try {
      const [cmp, raw] = await Promise.all([
        api.agentResultsCompare(task.id, 24),
        api.agentResults(task.id, 20),
      ])
      setCompare(cmp)
      setRecentResults(raw.items)
    } catch (err) {
      setError(errorMessage(err))
    }
  }

  async function submitCreate(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setBusy(true)
    setError('')
    try {
      const created = await api.createAgentTask({
        name: name.trim(),
        source_agent_id: sourceID,
        target_agent_id: targetID,
        protocol,
        ip_family: ipFamily,
        bidirectional,
        interval_sec: intervalSec,
        duration_sec: durationSec,
        max_bytes_mb: maxBytesMB,
      })
      setData(prev => prev ? { ...prev, items: [created, ...prev.items] } : prev)
      setCreateOpen(false)
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  async function runNow(task: AgentTask) {
    setBusy(true)
    setError('')
    setNotice('')
    try {
      const res = await api.runAgentTask(task.id)
      setNotice(`已调度 ${task.name}（${res.directions.join(' / ')} · ${res.protocols.map(p => p.toUpperCase()).join('/')}），结果将在数秒后上报。`)
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  async function toggleTask(task: AgentTask) {
    setBusy(true)
    setError('')
    try {
      const updated = await api.updateAgentTask(task.id, { enabled: !task.enabled })
      setData(prev => prev ? { ...prev, items: prev.items.map(t => t.id === updated.id ? updated : t) } : prev)
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  async function removeTask(task: AgentTask) {
    setBusy(true)
    setError('')
    try {
      await api.deleteAgentTask(task.id)
      setData(prev => prev ? { ...prev, items: prev.items.filter(t => t.id !== task.id) } : prev)
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  if (!data) {
    return error ? <p className="error" role="alert">{error}</p> : <p className="data-state" role="status">加载中…</p>
  }

  return (
    <div className="ui-stack">
      <div className="ui-section-head">
        <div>
          <h2>互测任务</h2>
          <p className="ui-section-desc">配置节点之间的 H1 / H2 / H3 与 Raw TCP / Raw QUIC 双向周期测量，支持 IPv4/IPv6 双栈对比与连接状态机采集。</p>
        </div>
        <button type="button" className="button primary" disabled={nodes.length < 2} onClick={openCreate}>
          <Icon name="plus" size={16} />
          <span>新建任务</span>
        </button>
      </div>

      {nodes.length < 2 && (
        <div className="ui-callout" role="note">
          <Icon name="info" size={16} />
          <p>至少需要登记 2 个节点才能创建节点互测任务。</p>
        </div>
      )}

      {notice && <p className="notice" role="status">{notice}</p>}
      {error && <p className="error" role="alert">{error}</p>}

      <div className="ui-table-card">
        <div className="traffic-table-wrap">
          <table className="traffic-table">
            <thead>
              <tr>
                <th>名称</th>
                <th>节点对</th>
                <th>协议</th>
                <th>周期</th>
                <th>上限</th>
                <th>状态</th>
                <th className="is-num">操作</th>
              </tr>
            </thead>
            {data.items.length > 0 && (
              <tbody>
                {data.items.map(task => (
                  <tr key={task.id}>
                    <td>{task.name}</td>
                    <td className="traffic-nowrap">
                      <code>{task.source_agent_name}</code>
                      <span className="traffic-muted"> {task.bidirectional ? '↔' : '→'} </span>
                      <code>{task.target_agent_name}</code>
                    </td>
                    <td className="traffic-nowrap">
                      {task.protocol_label}
                      {task.ip_family && task.ip_family !== 'auto' && (
                        <span className="traffic-muted"> · {task.ip_family.toUpperCase()}</span>
                      )}
                    </td>
                    <td className="traffic-nowrap">{task.interval_sec > 0 ? `${task.interval_sec}s / ${task.duration_sec}s` : `手动 / ${task.duration_sec}s`}</td>
                    <td className="traffic-nowrap">{task.max_bytes_mb} MB</td>
                    <td><Badge tone={task.status_tone}>{task.status_label}</Badge></td>
                    <td className="is-num">
                      <div className="row-actions" style={{ justifyContent: 'flex-end' }}>
                        <button type="button" className="button secondary" disabled={busy} onClick={() => void runNow(task)}>立即测</button>
                        <button type="button" className="button secondary" onClick={() => void openInspect(task)}>结果</button>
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
        {data.items.length === 0 && (
          <EmptyState
            title="暂无互测任务"
            description={nodes.length < 2 ? '请先在「节点管理」接入至少 2 个节点。' : '点击右上角“新建任务”开始配置节点互测。'}
          />
        )}
      </div>

      <PaginationBar summary={`共 ${data.items.length} 个任务`} />

      <Modal open={createOpen} title="新建互测任务" size="wide" onClose={() => setCreateOpen(false)}>
        <form className="notify-form" onSubmit={submitCreate}>
          <label className="notify-field">
            <span>任务名称</span>
            <input required maxLength={80} placeholder="例如：Win ↔ WSL" value={name} onChange={e => setName(e.target.value)} />
          </label>
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(2, minmax(0, 1fr))', gap: '0.85rem' }}>
            <label className="notify-field">
              <span>源节点</span>
              <select value={sourceID} onChange={e => setSourceID(Number(e.target.value))}>
                {nodes.map(n => <option key={n.id} value={n.id}>{n.name}</option>)}
              </select>
            </label>
            <label className="notify-field">
              <span>目标节点</span>
              <select value={targetID} onChange={e => setTargetID(Number(e.target.value))}>
                {nodes.map(n => <option key={n.id} value={n.id}>{n.name}</option>)}
              </select>
            </label>
          </div>
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(3, minmax(0, 1fr))', gap: '0.85rem' }}>
            <label className="notify-field">
              <span>测量协议</span>
              <select value={protocol} onChange={e => setProtocol(e.target.value)}>
                {data.protocol_options.map(opt => <option key={opt.code} value={opt.code}>{opt.label}</option>)}
              </select>
            </label>
            <label className="notify-field">
              <span>IP 协议族</span>
              <select value={ipFamily} onChange={e => setIPFamily(e.target.value)}>
                {(data.ip_family_options ?? [
                  { code: 'auto', label: '自动' },
                  { code: 'ipv4', label: 'IPv4' },
                  { code: 'ipv6', label: 'IPv6' },
                  { code: 'dual', label: 'IPv4 + IPv6 双栈' },
                ]).map(opt => <option key={opt.code} value={opt.code}>{opt.label}</option>)}
              </select>
            </label>
            <label className="notify-switch" style={{ alignSelf: 'end', minBlockSize: '44px' }}>
              <input type="checkbox" checked={bidirectional} onChange={e => setBidirectional(e.target.checked)} />
              <span>双向测量</span>
            </label>
          </div>
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(3, minmax(0, 1fr))', gap: '0.85rem' }}>
            <label className="notify-field">
              <span>周期（秒，0=手动）</span>
              <input type="number" min={0} max={86400} value={intervalSec} onChange={e => setIntervalSec(Number(e.target.value))} />
            </label>
            <label className="notify-field">
              <span>单次时长（秒）</span>
              <input type="number" min={1} max={120} value={durationSec} onChange={e => setDurationSec(Number(e.target.value))} />
            </label>
            <label className="notify-field">
              <span>流量上限（MB）</span>
              <input type="number" min={1} max={2048} value={maxBytesMB} onChange={e => setMaxBytesMB(Number(e.target.value))} />
            </label>
          </div>
          {error && <p className="error" role="alert">{error}</p>}
          <div className="modal-actions">
            <button type="button" className="button secondary" onClick={() => setCreateOpen(false)}>取消</button>
            <button type="submit" className="button primary" disabled={busy || !name.trim() || sourceID === targetID}>
              {busy ? '创建中…' : '创建任务'}
            </button>
          </div>
        </form>
      </Modal>

      <Modal open={inspectTask !== null} title={inspectTask ? `H1/H2/H3 对比与原始结果：${inspectTask.name}` : '探测结果'} size="wide" onClose={() => setInspectTask(null)}>
        {inspectTask && (
          <div className="ui-stack">
            <p className="about-hint">最近 24 小时统计（亦可通过 MCP <code>agents_probe_compare</code> 与 <code>agents_results_list</code> 获取完整样本）。</p>
            {compare && compare.groups.length > 0 ? (
              <div className="traffic-table-wrap">
                <table className="traffic-table">
                  <thead>
                    <tr>
                      <th>协议</th>
                      <th>方向 / 栈</th>
                      <th>成功率</th>
                      <th>建连 / TTFB</th>
                      <th>RTT P50 / P95 / P99</th>
                      <th>长尾比</th>
                      <th>吞吐</th>
                      <th>重传 / 丢包</th>
                    </tr>
                  </thead>
                  <tbody>
                    {compare.groups.map(g => (
                      <tr key={`${g.protocol}-${g.ip_family}-${g.direction}`}>
                        <td><strong>{g.protocol_label}</strong></td>
                        <td className="traffic-nowrap">{g.direction} · {(g.ip_family || 'ipv4').toUpperCase()}</td>
                        <td>{g.success_rate}% ({g.success_runs}/{g.runs})</td>
                        <td className="traffic-nowrap">{g.avg_connect_ms} / {g.avg_ttfb_ms} ms</td>
                        <td className="traffic-nowrap">{g.rtt_p50_ms} / {g.rtt_p95_ms} / {g.rtt_p99_ms} ms</td>
                        <td>{g.tail_ratio}x</td>
                        <td className="traffic-nowrap">{g.avg_throughput_mbps} Mbps</td>
                        <td className="traffic-nowrap">{g.total_retransmits} / {(g.avg_loss_rate * 100).toFixed(2)}%</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            ) : (
              <EmptyState title="暂无对比数据" description="点击「立即测」触发一次双向探测后即可查看 H1/H2/H3 对比。" />
            )}

            {recentResults.length > 0 && (
              <div className="traffic-table-wrap">
                <table className="traffic-table">
                  <thead>
                    <tr>
                      <th>时间</th>
                      <th>协议 / 栈</th>
                      <th>状态机</th>
                      <th>RTT P50 / P99</th>
                      <th>下载 / 上传</th>
                      <th>传输指标</th>
                    </tr>
                  </thead>
                  <tbody>
                    {recentResults.slice(0, 12).map(r => (
                      <tr key={r.id}>
                        <td className="traffic-nowrap">{r.created_at ? formatLocalTime(r.created_at) : '—'}</td>
                        <td className="traffic-nowrap"><code>{r.protocol.toUpperCase()}</code> · {(r.ip_family || 'ipv4').toUpperCase()}</td>
                        <td className="traffic-nowrap">
                          <Badge tone={r.success ? 'success' : 'danger'}>
                            {r.success ? (r.final_state || `${r.http_status || 'ok'}`) : (r.error_kind || '失败')}
                          </Badge>
                        </td>
                        <td className="traffic-nowrap">{r.rtt_p50_ms ?? r.rtt_ms ?? 0} / {r.rtt_p99_ms ?? 0} ms</td>
                        <td className="traffic-nowrap">{r.throughput_mbps} / {r.upload_mbps ?? 0} Mbps</td>
                        <td className="traffic-nowrap">
                          {r.congestion_algo ? `${r.congestion_algo} ` : ''}
                          {r.pmtu_bytes ? `PMTU ${r.pmtu_bytes}B ` : ''}
                          {r.cwnd_bytes ? `CWND ${Math.round(r.cwnd_bytes / 1024)}KB` : '—'}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </div>
        )}
      </Modal>
    </div>
  )
}
