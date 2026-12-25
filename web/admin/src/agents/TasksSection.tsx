import { useEffect, useState, type FormEvent } from 'react'
import { api, errorMessage, type AgentNode, type AgentProbeReport, type AgentTask, type AgentTaskListView, type ProbeCompareSummary } from '../api'
import { Badge, EmptyState, Icon, Modal, PaginationBar } from '../components'
import { formatLocalTime } from '../time'

function formatBulkCycle(enabled: boolean, sec: number): string {
  if (!enabled) return '已关闭'
  if (sec <= 0) return '仅手动'
  if (sec >= 3600 && sec % 3600 === 0) return `每 ${sec / 3600}h`
  if (sec >= 60 && sec % 60 === 0) return `每 ${sec / 60}m`
  return `每 ${sec}s`
}

export function TasksSection() {
  const [data, setData] = useState<AgentTaskListView | null>(null)
  const [nodes, setNodes] = useState<AgentNode[]>([])
  const [formOpen, setFormOpen] = useState(false)
  const [editingTask, setEditingTask] = useState<AgentTask | null>(null)
  const [inspectTask, setInspectTask] = useState<AgentTask | null>(null)
  const [compare, setCompare] = useState<ProbeCompareSummary | null>(null)
  const [recentResults, setRecentResults] = useState<AgentProbeReport[]>([])

  const [name, setName] = useState('')
  const [sourceID, setSourceID] = useState(0)
  const [targetID, setTargetID] = useState(0)
  const [protocol, setProtocol] = useState('tcp_quic')
  const [ipFamily, setIPFamily] = useState('auto')
  const [bidirectional, setBidirectional] = useState(true)
  const [lightEnabled, setLightEnabled] = useState(true)
  const [lightIntervalSec, setLightIntervalSec] = useState(1)
  const [lightPayloadBytes, setLightPayloadBytes] = useState(64)
  const [bulkEnabled, setBulkEnabled] = useState(true)
  const [intervalSec, setIntervalSec] = useState(1800)
  const [durationSec, setDurationSec] = useState(8)
  const [maxBytesMB, setMaxBytesMB] = useState(16)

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
    setEditingTask(null)
    setName('')
    setProtocol('tcp_quic')
    setIPFamily('auto')
    setBidirectional(true)
    setLightEnabled(true)
    setLightIntervalSec(1)
    setLightPayloadBytes(64)
    setBulkEnabled(true)
    setIntervalSec(1800)
    setDurationSec(8)
    setMaxBytesMB(16)
    if (nodes.length >= 2) {
      setSourceID(nodes[0].id)
      setTargetID(nodes[1].id)
    }
    setFormOpen(true)
  }

  function openEdit(task: AgentTask) {
    setError('')
    setNotice('')
    setEditingTask(task)
    setName(task.name)
    setSourceID(task.source_agent_id)
    setTargetID(task.target_agent_id)
    setProtocol(task.protocol || 'tcp_quic')
    setIPFamily(task.ip_family || 'auto')
    setBidirectional(task.bidirectional)
    setLightEnabled(task.light_enabled)
    setLightIntervalSec(task.light_interval_sec || 1)
    setLightPayloadBytes(task.light_payload_bytes || 64)
    setBulkEnabled(task.bulk_enabled)
    setIntervalSec(task.interval_sec)
    setDurationSec(task.duration_sec || 8)
    setMaxBytesMB(task.max_bytes_mb || 16)
    setFormOpen(true)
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

  async function submitForm(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setBusy(true)
    setError('')
    try {
      if (editingTask) {
        const updated = await api.updateAgentTask(editingTask.id, {
          name: name.trim(),
          protocol,
          ip_family: ipFamily,
          bidirectional,
          light_enabled: lightEnabled,
          light_interval_sec: lightIntervalSec,
          light_payload_bytes: lightPayloadBytes,
          bulk_enabled: bulkEnabled,
          interval_sec: intervalSec,
          duration_sec: durationSec,
          max_bytes_mb: maxBytesMB,
        })
        setData(prev => prev ? { ...prev, items: prev.items.map(t => t.id === updated.id ? updated : t) } : prev)
        setNotice(`已更新 ${updated.name} 并实时下发配置至两端节点。`)
      } else {
        const created = await api.createAgentTask({
          name: name.trim(),
          source_agent_id: sourceID,
          target_agent_id: targetID,
          protocol,
          ip_family: ipFamily,
          bidirectional,
          light_enabled: lightEnabled,
          light_interval_sec: lightIntervalSec,
          light_payload_bytes: lightPayloadBytes,
          bulk_enabled: bulkEnabled,
          interval_sec: intervalSec,
          duration_sec: durationSec,
          max_bytes_mb: maxBytesMB,
        })
        setData(prev => prev ? { ...prev, items: [created, ...prev.items] } : prev)
        setNotice(`已创建 ${created.name}，配置已下发至节点自动运行。`)
      }
      setFormOpen(false)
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
      setNotice(`已触发 ${task.name} 大包测速（${res.directions.join(' / ')} · ${res.protocols.map(p => p.toUpperCase()).join('/')}），结果将在数秒后上报。`)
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
          <p className="ui-section-desc">配置节点间 TCP / QUIC / TLS 双向测量：小包高频监测延迟、长尾与丢包，大包低频测吞吐与拥塞，通过配置同步由节点本地自主运行。</p>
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
                <th>小包监测</th>
                <th>大包测速</th>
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
                    <td className="traffic-nowrap">
                      {task.light_enabled ? `每 ${task.light_interval_sec}s · ${task.light_payload_bytes}B` : <span className="traffic-muted">已关闭</span>}
                    </td>
                    <td className="traffic-nowrap">
                      {formatBulkCycle(task.bulk_enabled, task.interval_sec)}
                      {task.bulk_enabled && <span className="traffic-muted"> · {task.max_bytes_mb}MB</span>}
                    </td>
                    <td><Badge tone={task.status_tone}>{task.status_label}</Badge></td>
                    <td className="is-num">
                      <div className="row-actions" style={{ justifyContent: 'flex-end' }}>
                        <button type="button" className="button secondary" disabled={busy} onClick={() => void runNow(task)}>测大包</button>
                        <button type="button" className="button secondary" onClick={() => openEdit(task)}>配置</button>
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

      <Modal open={formOpen} title={editingTask ? `配置互测任务：${editingTask.name}` : '新建互测任务'} size="wide" onClose={() => setFormOpen(false)}>
        <form className="notify-form" onSubmit={submitForm}>
          <label className="notify-field">
            <span>任务名称</span>
            <input required maxLength={80} placeholder="例如：HK ↔ JP" value={name} onChange={e => setName(e.target.value)} />
          </label>
          {!editingTask && (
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
          )}
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(3, minmax(0, 1fr))', gap: '0.85rem' }}>
            <label className="notify-field">
              <span>传输协议</span>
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

          <div className="toggle-list">
            <label className="toggle-row">
              <span className="toggle-row-text">
                <span className="toggle-row-title">小包高频监测（RTT / 长尾 / 丢包）</span>
                <span className="toggle-row-desc">TCP 长连接与 QUIC Datagram 持续发小包，极低流量，实时上报</span>
              </span>
              <input type="checkbox" checked={lightEnabled} onChange={e => setLightEnabled(e.target.checked)} />
            </label>
          </div>
          {lightEnabled && (
            <div style={{ display: 'grid', gridTemplateColumns: 'repeat(2, minmax(0, 1fr))', gap: '0.85rem' }}>
              <label className="notify-field">
                <span>小包发包间隔（秒，1–60）</span>
                <input type="number" min={1} max={60} value={lightIntervalSec} onChange={e => setLightIntervalSec(Number(e.target.value))} />
              </label>
              <label className="notify-field">
                <span>小包载荷大小（字节，32–1200）</span>
                <input type="number" min={32} max={1200} value={lightPayloadBytes} onChange={e => setLightPayloadBytes(Number(e.target.value))} />
              </label>
            </div>
          )}

          <div className="toggle-list">
            <label className="toggle-row">
              <span className="toggle-row-text">
                <span className="toggle-row-title">大包吞吐测速（Mbps / CWND）</span>
                <span className="toggle-row-desc">自适应早停测速，周期设 0 表示仅手动点击「测大包」触发</span>
              </span>
              <input type="checkbox" checked={bulkEnabled} onChange={e => setBulkEnabled(e.target.checked)} />
            </label>
          </div>
          {bulkEnabled && (
            <div style={{ display: 'grid', gridTemplateColumns: 'repeat(3, minmax(0, 1fr))', gap: '0.85rem' }}>
              <label className="notify-field">
                <span>大包周期（秒，0=手动）</span>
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
          )}

          {error && <p className="error" role="alert">{error}</p>}
          <div className="modal-actions">
            <button type="button" className="button secondary" onClick={() => setFormOpen(false)}>取消</button>
            <button type="submit" className="button primary" disabled={busy || !name.trim() || (!editingTask && sourceID === targetID)}>
              {busy ? '保存中…' : (editingTask ? '保存并下发' : '创建任务')}
            </button>
          </div>
        </form>
      </Modal>

      <Modal open={inspectTask !== null} title={inspectTask ? `大包测速对比与明细：${inspectTask.name}` : '探测结果'} size="wide" onClose={() => setInspectTask(null)}>
        {inspectTask && (
          <div className="ui-stack">
            <p className="about-hint">最近 24 小时大包测速统计（亦可通过 MCP <code>agents_probe_compare</code> 与 <code>agents_results_list</code> 获取）。</p>
            {compare && compare.groups.length > 0 ? (
              <div className="traffic-table-wrap">
                <table className="traffic-table">
                  <thead>
                    <tr>
                      <th>协议</th>
                      <th>方向 / 栈</th>
                      <th>成功率</th>
                      <th>建连</th>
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
                        <td className="traffic-nowrap">{g.avg_connect_ms} ms</td>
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
              <EmptyState title="暂无大包测速数据" description="点击「测大包」触发一次吞吐测量后即可查看对比。" />
            )}

            {recentResults.length > 0 && (
              <div className="traffic-table-wrap">
                <table className="traffic-table">
                  <thead>
                    <tr>
                      <th>时间</th>
                      <th>协议 / 栈</th>
                      <th>状态</th>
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
                            {r.success ? (r.final_state || 'ok') : (r.error_kind || '失败')}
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
