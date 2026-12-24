import { useEffect, useState, type FormEvent } from 'react'
import { api, errorMessage, type AgentInstallCommands, type AgentNode, type AgentNodeListView } from '../api'
import { Badge, Card, CardHeader, EmptyState, Icon, MetricSummaryCard, Modal, PaginationBar } from '../components'
import { formatLocalTime } from '../time'

export function NodesSection() {
  const [data, setData] = useState<AgentNodeListView | null>(null)
  const [query, setQuery] = useState('')
  const [createOpen, setCreateOpen] = useState(false)
  const [editing, setEditing] = useState<AgentNode | null>(null)
  const [installInfo, setInstallInfo] = useState<{ name: string; cmds: AgentInstallCommands } | null>(null)
  const [copiedKind, setCopiedKind] = useState<'sh' | 'ps' | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  // Create form state
  const [name, setName] = useState('')
  const [region, setRegion] = useState('')
  const [probeHost, setProbeHost] = useState('')
  const [probePort, setProbePort] = useState(19400)
  const [protocols, setProtocols] = useState<string[]>(['tcp', 'quic'])
  const [heartbeatSec, setHeartbeatSec] = useState(15)
  const [maxBandwidthMB, setMaxBandwidthMB] = useState(100)
  const [maxConcurrency, setMaxConcurrency] = useState(2)

  // Edit form state
  const [editPaused, setEditPaused] = useState(false)
  const [editDisabled, setEditDisabled] = useState(false)

  function load(signal?: AbortSignal) {
    api.agents(signal).then(setData).catch(err => {
      if (!signal?.aborted) setError(errorMessage(err))
    })
  }

  useEffect(() => {
    const controller = new AbortController()
    load(controller.signal)
    return () => controller.abort()
  }, [])

  function openCreate() {
    setError('')
    setName('')
    setRegion('')
    setProbeHost('')
    setProbePort(19400)
    setProtocols(['tcp', 'quic'])
    setHeartbeatSec(15)
    setMaxBandwidthMB(100)
    setMaxConcurrency(2)
    setCreateOpen(true)
  }

  function openEdit(node: AgentNode) {
    setError('')
    setName(node.name)
    setRegion(node.region)
    setProbeHost(node.probe_host)
    setProbePort(node.probe_port)
    setProtocols(node.protocols)
    setHeartbeatSec(node.heartbeat_sec)
    setMaxBandwidthMB(node.max_bandwidth_mb)
    setMaxConcurrency(node.max_concurrency)
    setEditPaused(node.paused)
    setEditDisabled(node.disabled)
    setEditing(node)
  }

  function toggleProtocol(proto: string) {
    setProtocols(prev => {
      const next = prev.includes(proto) ? prev.filter(p => p !== proto) : [...prev, proto]
      return next.length > 0 ? next : prev
    })
  }

  async function submitCreate(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setBusy(true)
    setError('')
    try {
      const res = await api.createAgent({
        name: name.trim(),
        region: region.trim(),
        probe_host: probeHost.trim(),
        probe_port: probePort,
        protocols,
        heartbeat_sec: heartbeatSec,
        max_bandwidth_mb: maxBandwidthMB,
        max_concurrency: maxConcurrency,
      })
      setData(prev => prev ? { ...prev, items: [res.node, ...prev.items] } : prev)
      setInstallInfo({ name: res.node.name, cmds: res.install })
      setCopiedKind(null)
      setCreateOpen(false)
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  async function submitEdit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!editing) return
    setBusy(true)
    setError('')
    try {
      const updated = await api.updateAgent(editing.id, {
        name: name.trim(),
        region: region.trim(),
        probe_host: probeHost.trim(),
        probe_port: probePort,
        protocols,
        heartbeat_sec: heartbeatSec,
        max_bandwidth_mb: maxBandwidthMB,
        max_concurrency: maxConcurrency,
        paused: editPaused,
        disabled: editDisabled,
      })
      setData(prev => prev ? { ...prev, items: prev.items.map(n => n.id === updated.id ? updated : n) } : prev)
      setEditing(null)
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  async function rotateToken(node: AgentNode) {
    setBusy(true)
    setError('')
    try {
      const res = await api.rotateAgentToken(node.id)
      setData(prev => prev ? { ...prev, items: prev.items.map(n => n.id === res.node.id ? res.node : n) } : prev)
      setInstallInfo({ name: res.node.name, cmds: res.install })
      setCopiedKind(null)
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  async function removeNode(node: AgentNode) {
    setBusy(true)
    setError('')
    try {
      await api.deleteAgent(node.id)
      setData(prev => prev ? { ...prev, items: prev.items.filter(n => n.id !== node.id) } : prev)
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  async function copyText(kind: 'sh' | 'ps', text: string) {
    try {
      await navigator.clipboard.writeText(text)
      setCopiedKind(kind)
    } catch {
      setCopiedKind(null)
    }
  }

  if (!data) {
    return error ? <p className="error" role="alert">{error}</p> : <p className="data-state" role="status">加载中…</p>
  }

  const onlineCount = data.items.filter(n => n.state === 'online').length
  const pendingCount = data.items.filter(n => n.state === 'pending').length
  const offlineCount = data.items.filter(n => n.state === 'offline' || n.state === 'degraded').length
  const needle = query.trim().toLowerCase()
  const filtered = needle
    ? data.items.filter(n => n.name.toLowerCase().includes(needle) || n.region.toLowerCase().includes(needle) || n.probe_host.toLowerCase().includes(needle))
    : data.items

  return (
    <div className="ui-stack">
      <div className="ui-section-head">
        <div>
          <h2>节点管理</h2>
          <p className="ui-section-desc">预登记探测节点、生成一键接入指令并管理单节点配置。</p>
        </div>
        <button type="button" className="button primary" onClick={openCreate}>
          <Icon name="plus" size={16} />
          <span>接入节点</span>
        </button>
      </div>

      <MetricSummaryCard
        label="节点总数"
        value={data.items.length}
        metrics={[
          { label: '在线', value: onlineCount },
          { label: '待接入', value: pendingCount },
          { label: '离线 / 异常', value: offlineCount },
        ]}
      />

      {installInfo && (
        <Card>
          <CardHeader
            title={`一键安装指令：${installInfo.name}`}
            extra={<button type="button" className="button secondary is-icon" aria-label="关闭" onClick={() => setInstallInfo(null)}><Icon name="close" size={16} /></button>}
          />
          <p className="about-hint">令牌 15 分钟内有效且仅可使用一次（到期：{formatLocalTime(installInfo.cmds.expires_at)}）。</p>
          <div className="notify-form">
            <div className="notify-field">
              <span>Linux / OpenWrt / macOS</span>
              <div className="ui-secret-line">
                <code>{installInfo.cmds.shell_cmd}</code>
                <button type="button" className="button secondary" onClick={() => void copyText('sh', installInfo.cmds.shell_cmd)}>
                  <Icon name={copiedKind === 'sh' ? 'check' : 'copy'} size={15} />
                  <span>{copiedKind === 'sh' ? '已复制' : '复制'}</span>
                </button>
              </div>
            </div>
            <div className="notify-field">
              <span>Windows PowerShell</span>
              <div className="ui-secret-line">
                <code>{installInfo.cmds.powershell_cmd}</code>
                <button type="button" className="button secondary" onClick={() => void copyText('ps', installInfo.cmds.powershell_cmd)}>
                  <Icon name={copiedKind === 'ps' ? 'check' : 'copy'} size={15} />
                  <span>{copiedKind === 'ps' ? '已复制' : '复制'}</span>
                </button>
              </div>
            </div>
          </div>
        </Card>
      )}

      {error && <p className="error" role="alert">{error}</p>}

      <div className="ui-search-wrap">
        <Icon name="search" size={16} />
        <input
          type="search"
          className="ui-search-input"
          placeholder="搜索节点名、区域或探测地址…"
          value={query}
          onChange={e => setQuery(e.target.value)}
        />
      </div>

      <div className="ui-table-card">
        <div className="traffic-table-wrap">
          <table className="traffic-table">
            <thead>
              <tr>
                <th>节点</th>
                <th>状态</th>
                <th>工作态</th>
                <th>探测端点</th>
                <th>协议</th>
                <th>版本</th>
                <th className="is-num">操作</th>
              </tr>
            </thead>
            {filtered.length > 0 && (
              <tbody>
                {filtered.map(node => (
                  <tr key={node.id}>
                    <td>
                      <strong>{node.name}</strong>
                      {node.region && <small className="traffic-muted" style={{ marginInlineStart: '0.45rem' }}>{node.region}</small>}
                    </td>
                    <td><Badge tone={node.state_tone}>{node.state_label}</Badge></td>
                    <td><Badge tone={node.work_state_tone}>{node.work_state_label}</Badge></td>
                    <td className="traffic-nowrap"><code>{node.probe_host ? `${node.probe_host}:${node.probe_port}` : `:${node.probe_port}`}</code></td>
                    <td className="traffic-nowrap">{node.protocols.map(p => p.toUpperCase()).join(' / ')}</td>
                    <td className="traffic-nowrap">{node.version ? <code>{node.version}</code> : '—'}</td>
                    <td className="is-num">
                      <div className="row-actions" style={{ justifyContent: 'flex-end' }}>
                        <button type="button" className="button secondary" onClick={() => openEdit(node)}>配置</button>
                        <button type="button" className="button secondary" disabled={busy} onClick={() => void rotateToken(node)}>令牌</button>
                        <button type="button" className="button danger-ghost is-icon" aria-label={`删除 ${node.name}`} disabled={busy} onClick={() => void removeNode(node)}>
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
        {filtered.length === 0 && (
          <EmptyState
            title={needle ? '未找到匹配节点' : '暂无节点'}
            description={needle ? '请更换搜索关键词重试。' : '点击右上角“接入节点”填写信息并生成一键安装指令。'}
          />
        )}
      </div>

      <PaginationBar summary={`共 ${filtered.length} 个节点`} />

      <Modal open={createOpen} title="接入新节点" size="wide" onClose={() => setCreateOpen(false)}>
        <form className="notify-form" onSubmit={submitCreate}>
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(12rem, 1fr))', gap: '0.85rem' }}>
            <label className="notify-field">
              <span>节点名称</span>
              <input required maxLength={64} placeholder="例如：hk-edge-1" value={name} onChange={e => setName(e.target.value)} />
            </label>
            <label className="notify-field">
              <span>区域 / 标签</span>
              <input maxLength={32} placeholder="例如：hk / tokyo" value={region} onChange={e => setRegion(e.target.value)} />
            </label>
          </div>
          <div style={{ display: 'grid', gridTemplateColumns: 'minmax(0, 1fr) 8rem', gap: '0.85rem' }}>
            <label className="notify-field">
              <span>探测地址（IP 或域名）</span>
              <input placeholder="203.0.113.10" value={probeHost} onChange={e => setProbeHost(e.target.value)} />
            </label>
            <label className="notify-field">
              <span>探测端口</span>
              <input type="number" min={1} max={65535} value={probePort} onChange={e => setProbePort(Number(e.target.value))} />
            </label>
          </div>
          <div className="notify-field">
            <span>启用协议</span>
            <div className="perm-checks">
              {['tcp', 'quic'].map(p => {
                const checked = protocols.includes(p)
                return (
                  <label key={p} className={checked ? 'perm-check is-checked' : 'perm-check'}>
                    <input type="checkbox" checked={checked} onChange={() => toggleProtocol(p)} />
                    <span>{p.toUpperCase()}</span>
                  </label>
                )
              })}
            </div>
          </div>
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(3, minmax(0, 1fr))', gap: '0.85rem' }}>
            <label className="notify-field">
              <span>心跳间隔（秒）</span>
              <input type="number" min={5} max={300} value={heartbeatSec} onChange={e => setHeartbeatSec(Number(e.target.value))} />
            </label>
            <label className="notify-field">
              <span>带宽上限（MB/s）</span>
              <input type="number" min={1} max={10000} value={maxBandwidthMB} onChange={e => setMaxBandwidthMB(Number(e.target.value))} />
            </label>
            <label className="notify-field">
              <span>并发上限</span>
              <input type="number" min={1} max={32} value={maxConcurrency} onChange={e => setMaxConcurrency(Number(e.target.value))} />
            </label>
          </div>
          {error && <p className="error" role="alert">{error}</p>}
          <div className="modal-actions">
            <button type="button" className="button secondary" onClick={() => setCreateOpen(false)}>取消</button>
            <button type="submit" className="button primary" disabled={busy || !name.trim()}>
              {busy ? '生成中…' : '创建并生成指令'}
            </button>
          </div>
        </form>
      </Modal>

      <Modal open={editing !== null} title={editing ? `配置节点：${editing.name}` : '配置节点'} size="wide" onClose={() => setEditing(null)}>
        {editing && (
          <form className="notify-form" onSubmit={submitEdit}>
            <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(12rem, 1fr))', gap: '0.85rem' }}>
              <label className="notify-field">
                <span>节点名称</span>
                <input required maxLength={64} value={name} onChange={e => setName(e.target.value)} />
              </label>
              <label className="notify-field">
                <span>区域 / 标签</span>
                <input maxLength={32} value={region} onChange={e => setRegion(e.target.value)} />
              </label>
            </div>
            <div style={{ display: 'grid', gridTemplateColumns: 'minmax(0, 1fr) 8rem', gap: '0.85rem' }}>
              <label className="notify-field">
                <span>探测地址</span>
                <input value={probeHost} onChange={e => setProbeHost(e.target.value)} />
              </label>
              <label className="notify-field">
                <span>探测端口</span>
                <input type="number" min={1} max={65535} value={probePort} onChange={e => setProbePort(Number(e.target.value))} />
              </label>
            </div>
            <div className="notify-field">
              <span>启用协议</span>
              <div className="perm-checks">
                {['tcp', 'quic'].map(p => {
                  const checked = protocols.includes(p)
                  return (
                    <label key={p} className={checked ? 'perm-check is-checked' : 'perm-check'}>
                      <input type="checkbox" checked={checked} onChange={() => toggleProtocol(p)} />
                      <span>{p.toUpperCase()}</span>
                    </label>
                  )
                })}
              </div>
            </div>
            <div style={{ display: 'grid', gridTemplateColumns: 'repeat(3, minmax(0, 1fr))', gap: '0.85rem' }}>
              <label className="notify-field">
                <span>心跳间隔（秒）</span>
                <input type="number" min={5} max={300} value={heartbeatSec} onChange={e => setHeartbeatSec(Number(e.target.value))} />
              </label>
              <label className="notify-field">
                <span>带宽上限（MB/s）</span>
                <input type="number" min={1} max={10000} value={maxBandwidthMB} onChange={e => setMaxBandwidthMB(Number(e.target.value))} />
              </label>
              <label className="notify-field">
                <span>并发上限</span>
                <input type="number" min={1} max={32} value={maxConcurrency} onChange={e => setMaxConcurrency(Number(e.target.value))} />
              </label>
            </div>
            <div style={{ display: 'flex', gap: '1.25rem', flexWrap: 'wrap' }}>
              <label className="notify-switch">
                <input type="checkbox" checked={editPaused} onChange={e => setEditPaused(e.target.checked)} />
                <span>暂停采样</span>
              </label>
              <label className="notify-switch">
                <input type="checkbox" checked={editDisabled} onChange={e => setEditDisabled(e.target.checked)} />
                <span>禁用节点（断开连接）</span>
              </label>
            </div>
            {error && <p className="error" role="alert">{error}</p>}
            <div className="modal-actions">
              <button type="button" className="button secondary" onClick={() => setEditing(null)}>取消</button>
              <button type="submit" className="button primary" disabled={busy || !name.trim()}>
                {busy ? '保存中…' : '保存配置'}
              </button>
            </div>
          </form>
        )}
      </Modal>
    </div>
  )
}
