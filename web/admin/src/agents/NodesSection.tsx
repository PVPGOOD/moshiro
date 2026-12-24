import { useEffect, useState, type FormEvent } from 'react'
import { api, errorMessage, type AgentInstallCommands, type AgentNode, type AgentNodeListView, type DisplayTelemetryFields } from '../api'
import { Badge, Card, CardHeader, EmptyState, Icon, MetricSummaryCard, Modal, PaginationBar } from '../components'
import { formatLocalTime } from '../time'

const DISPLAY_FIELD_ITEMS: readonly { key: keyof DisplayTelemetryFields; label: string; desc: string }[] = [
  { key: 'system', label: '操作系统', desc: '系统发行版、架构与运行方式' },
  { key: 'cpu', label: 'CPU', desc: '核心数与实时使用率' },
  { key: 'memory', label: '内存 (RAM)', desc: '已用内存与总容量' },
  { key: 'disk', label: '存储 (磁盘)', desc: '主分区占用与总空间' },
  { key: 'network', label: '网络流量', desc: '实时上下行速率与累计总流量' },
  { key: 'process', label: '进程与运行时', desc: '系统进程数与 Agent 占用' },
  { key: 'uptime', label: '运行与开机时间', desc: '主机运行时长与开机时间' },
]

function formatBytesGiB(bytes: number): string {
  if (!bytes || bytes <= 0) return '0 GiB'
  const gib = bytes / (1024 ** 3)
  if (gib >= 1) return `${gib.toFixed(1)} GiB`
  return `${Math.round(bytes / (1024 ** 2))} MiB`
}

export function NodesSection() {
  const [data, setData] = useState<AgentNodeListView | null>(null)
  const [query, setQuery] = useState('')
  const [createOpen, setCreateOpen] = useState(false)
  const [displayOpen, setDisplayOpen] = useState(false)
  const [editing, setEditing] = useState<AgentNode | null>(null)
  const [installInfo, setInstallInfo] = useState<{ name: string; cmds: AgentInstallCommands } | null>(null)
  const [copiedKind, setCopiedKind] = useState<'sh' | 'ps' | null>(null)
  const [busy, setBusy] = useState(false)
  const [notice, setNotice] = useState('')
  const [error, setError] = useState('')

  // Global visitor display telemetry visibility
  const [globalDisplay, setGlobalDisplay] = useState<DisplayTelemetryFields>({
    system: true, cpu: true, memory: true, disk: true, network: true, process: false, uptime: true,
  })

  // Create / Edit form state
  const [name, setName] = useState('')
  const [region, setRegion] = useState('')
  const [probeHost, setProbeHost] = useState('')
  const [probePort, setProbePort] = useState(19400)
  const [protocols, setProtocols] = useState<string[]>(['h1', 'h2', 'h3'])
  const [heartbeatSec, setHeartbeatSec] = useState(15)
  const [maxBandwidthMB, setMaxBandwidthMB] = useState(100)
  const [maxConcurrency, setMaxConcurrency] = useState(2)
  const [autoUpdate, setAutoUpdate] = useState(true)
  const [editPaused, setEditPaused] = useState(false)
  const [editDisabled, setEditDisabled] = useState(false)
  const [customDisplay, setCustomDisplay] = useState(false)
  const [nodeDisplay, setNodeDisplay] = useState<DisplayTelemetryFields>({
    system: true, cpu: true, memory: true, disk: true, network: true, process: false, uptime: true,
  })

  function load(signal?: AbortSignal) {
    api.agents(signal).then(res => {
      setData(res)
      if (res.display_defaults) setGlobalDisplay(res.display_defaults)
    }).catch(err => {
      if (!signal?.aborted) setError(errorMessage(err))
    })
  }

  useEffect(() => {
    const controller = new AbortController()
    load(controller.signal)
    const timer = window.setInterval(() => load(), 8000)
    return () => {
      controller.abort()
      window.clearInterval(timer)
    }
  }, [])

  function openCreate() {
    setError('')
    setNotice('')
    setName('')
    setRegion('')
    setProbeHost('')
    setProbePort(19400)
    setProtocols(['h1', 'h2', 'h3'])
    setHeartbeatSec(15)
    setMaxBandwidthMB(100)
    setMaxConcurrency(2)
    setAutoUpdate(true)
    setCreateOpen(true)
  }

  function openEdit(node: AgentNode) {
    setError('')
    setNotice('')
    setName(node.name)
    setRegion(node.region)
    setProbeHost(node.probe_host)
    setProbePort(node.probe_port)
    setProtocols(node.protocols)
    setHeartbeatSec(node.heartbeat_sec)
    setMaxBandwidthMB(node.max_bandwidth_mb)
    setMaxConcurrency(node.max_concurrency)
    setAutoUpdate(node.auto_update)
    setEditPaused(node.paused)
    setEditDisabled(node.disabled)
    if (node.display_fields) {
      setCustomDisplay(true)
      setNodeDisplay(node.display_fields)
    } else {
      setCustomDisplay(false)
      setNodeDisplay(globalDisplay)
    }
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
        auto_update: autoUpdate,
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
        auto_update: autoUpdate,
        paused: editPaused,
        disabled: editDisabled,
        ...(customDisplay ? { display_fields: nodeDisplay } : { reset_display_fields: true }),
      })
      setData(prev => prev ? { ...prev, items: prev.items.map(n => n.id === updated.id ? updated : n) } : prev)
      setEditing(null)
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  async function submitDisplayConfig(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setBusy(true)
    setError('')
    try {
      const saved = await api.saveAgentDisplayConfig(globalDisplay)
      setGlobalDisplay(saved)
      setData(prev => prev ? { ...prev, display_defaults: saved } : prev)
      setDisplayOpen(false)
      setNotice('已更新访客页展示字段。')
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  async function triggerUpdate(node: AgentNode) {
    setBusy(true)
    setError('')
    setNotice('')
    try {
      await api.triggerAgentUpdate(node.id)
      setNotice(`已向 ${node.name} 下发更新检查指令，Agent 将自行检测并更新。`)
      window.setTimeout(() => load(), 1500)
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

  const protoOptions = data.protocol_options.length > 0
    ? data.protocol_options
    : [{ code: 'h1', label: 'HTTP/1.1' }, { code: 'h2', label: 'HTTP/2' }, { code: 'h3', label: 'HTTP/3' }]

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
          <p className="ui-section-desc">预登记节点、监控主机遥测、配置监听端口与静默/手动更新，并按需控制访客页展示。</p>
        </div>
        <div className="row-actions">
          <button type="button" className="button secondary" onClick={() => setDisplayOpen(true)}>
            <span>访客展示</span>
          </button>
          <button type="button" className="button primary" onClick={openCreate}>
            <Icon name="plus" size={16} />
            <span>接入节点</span>
          </button>
        </div>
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
              <span>Linux / WSL / OpenWrt / macOS</span>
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

      {notice && <p className="notice" role="status">{notice}</p>}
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
                <th>主机遥测</th>
                <th>监听端点</th>
                <th>版本 / 更新</th>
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
                      <div className="traffic-muted" style={{ fontSize: '0.75rem' }}>
                        {node.protocols.map(p => p.toUpperCase()).join(' / ')}
                        {node.telemetry && (node.telemetry.has_ipv4 || node.telemetry.has_ipv6) && (
                          <span> · {[node.telemetry.has_ipv4 && 'IPv4', node.telemetry.has_ipv6 && 'IPv6'].filter(Boolean).join('/')}</span>
                        )}
                      </div>
                    </td>
                    <td>
                      <div style={{ display: 'flex', gap: '0.35rem', flexWrap: 'wrap' }}>
                        <Badge tone={node.state_tone}>{node.state_label}</Badge>
                        <Badge tone={node.work_state_tone}>{node.work_state_label}</Badge>
                      </div>
                    </td>
                    <td className="traffic-nowrap">
                      {node.telemetry ? (
                        <div style={{ fontSize: '0.78rem', lineHeight: 1.45 }}>
                          <div>CPU {node.telemetry.cpu_percent.toFixed(0)}% ({node.telemetry.cpu_cores}C) · RAM {node.telemetry.mem_percent.toFixed(0)}% ({formatBytesGiB(node.telemetry.mem_used_bytes)})</div>
                          <div className="traffic-muted">磁盘 {node.telemetry.disk_percent.toFixed(0)}% · 进程 {node.telemetry.process_count}</div>
                        </div>
                      ) : <span className="traffic-muted">—</span>}
                    </td>
                    <td className="traffic-nowrap"><code>{node.probe_host ? `${node.probe_host}:${node.probe_port}` : `:${node.probe_port}`}</code></td>
                    <td className="traffic-nowrap">
                      <div>
                        {node.version ? <code>{node.version}</code> : '—'}
                        {node.auto_update && <small className="traffic-muted" style={{ marginInlineStart: '0.35rem' }}>静默</small>}
                      </div>
                      {node.update_state && node.update_state !== 'idle' && (
                        <div style={{ marginTop: '0.2rem' }}>
                          <Badge tone={node.update_state_tone}>
                            {node.update_state_label}{node.update_progress > 0 && node.update_progress < 100 ? ` ${node.update_progress}%` : ''}
                          </Badge>
                        </div>
                      )}
                    </td>
                    <td className="is-num">
                      <div className="row-actions" style={{ justifyContent: 'flex-end' }}>
                        <button type="button" className="button secondary" onClick={() => openEdit(node)}>配置</button>
                        <button type="button" className="button secondary" disabled={busy || node.state === 'offline' || node.state === 'pending' || node.disabled} onClick={() => void triggerUpdate(node)}>更新</button>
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

      <Modal open={displayOpen} title="访客页遥测展示" onClose={() => setDisplayOpen(false)}>
        <form className="notify-form" onSubmit={submitDisplayConfig}>
          <p className="about-hint">控制未登录访客页默认展示的主机指标；未勾选字段由后端直接裁剪，不下发前端。单节点可在「配置」中单独覆盖。</p>
          <div className="toggle-list">
            {DISPLAY_FIELD_ITEMS.map(item => (
              <label key={item.key} className="toggle-row">
                <span className="toggle-row-text">
                  <span className="toggle-row-title">{item.label}</span>
                  <span className="toggle-row-desc">{item.desc}</span>
                </span>
                <input
                  type="checkbox"
                  checked={globalDisplay[item.key]}
                  onChange={e => setGlobalDisplay(prev => ({ ...prev, [item.key]: e.target.checked }))}
                />
              </label>
            ))}
          </div>
          <div className="modal-actions">
            <button type="button" className="button secondary" onClick={() => setDisplayOpen(false)}>取消</button>
            <button type="submit" className="button primary" disabled={busy}>{busy ? '保存中…' : '保存默认展示'}</button>
          </div>
        </form>
      </Modal>

      <Modal open={createOpen} title="接入新节点" size="wide" onClose={() => setCreateOpen(false)}>
        <form className="notify-form" onSubmit={submitCreate}>
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(12rem, 1fr))', gap: '0.85rem' }}>
            <label className="notify-field">
              <span>节点名称</span>
              <input required maxLength={64} placeholder="例如：win-local / wsl-local" value={name} onChange={e => setName(e.target.value)} />
            </label>
            <label className="notify-field">
              <span>区域 / 标签</span>
              <input maxLength={32} placeholder="例如：local / hk" value={region} onChange={e => setRegion(e.target.value)} />
            </label>
          </div>
          <div style={{ display: 'grid', gridTemplateColumns: 'minmax(0, 1fr) 8rem', gap: '0.85rem' }}>
            <label className="notify-field">
              <span>探测地址（IPv4 / IPv6 / 域名，留空自动识别）</span>
              <input placeholder="127.0.0.1 或 203.0.113.10" value={probeHost} onChange={e => setProbeHost(e.target.value)} />
            </label>
            <label className="notify-field">
              <span>监听端口</span>
              <input type="number" min={1} max={65535} value={probePort} onChange={e => setProbePort(Number(e.target.value))} />
            </label>
          </div>
          <div className="notify-field">
            <span>启用协议</span>
            <div className="perm-checks">
              {protoOptions.map(opt => {
                const checked = protocols.includes(opt.code)
                return (
                  <label key={opt.code} className={checked ? 'perm-check is-checked' : 'perm-check'}>
                    <input type="checkbox" checked={checked} onChange={() => toggleProtocol(opt.code)} />
                    <span>{opt.label}</span>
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
          <label className="notify-switch">
            <input type="checkbox" checked={autoUpdate} onChange={e => setAutoUpdate(e.target.checked)} />
            <span>默认开启静默自动更新（由 Agent 自行检测并下载更新）</span>
          </label>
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
                <span>监听端口（实时热重载）</span>
                <input type="number" min={1} max={65535} value={probePort} onChange={e => setProbePort(Number(e.target.value))} />
              </label>
            </div>
            <div className="notify-field">
              <span>启用协议</span>
              <div className="perm-checks">
                {protoOptions.map(opt => {
                  const checked = protocols.includes(opt.code)
                  return (
                    <label key={opt.code} className={checked ? 'perm-check is-checked' : 'perm-check'}>
                      <input type="checkbox" checked={checked} onChange={() => toggleProtocol(opt.code)} />
                      <span>{opt.label}</span>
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
                <input type="checkbox" checked={autoUpdate} onChange={e => setAutoUpdate(e.target.checked)} />
                <span>静默自动更新</span>
              </label>
              <label className="notify-switch">
                <input type="checkbox" checked={editPaused} onChange={e => setEditPaused(e.target.checked)} />
                <span>暂停采样</span>
              </label>
              <label className="notify-switch">
                <input type="checkbox" checked={editDisabled} onChange={e => setEditDisabled(e.target.checked)} />
                <span>禁用节点（断开连接）</span>
              </label>
            </div>
            <div className="notify-field">
              <label className="notify-switch">
                <input type="checkbox" checked={customDisplay} onChange={e => setCustomDisplay(e.target.checked)} />
                <span>自定义此节点的访客页展示字段（否则跟随全局）</span>
              </label>
              {customDisplay && (
                <div className="perm-checks" style={{ marginTop: '0.5rem' }}>
                  {DISPLAY_FIELD_ITEMS.map(item => {
                    const checked = nodeDisplay[item.key]
                    return (
                      <label key={item.key} className={checked ? 'perm-check is-checked' : 'perm-check'}>
                        <input
                          type="checkbox"
                          checked={checked}
                          onChange={e => setNodeDisplay(prev => ({ ...prev, [item.key]: e.target.checked }))}
                        />
                        <span>{item.label}</span>
                      </label>
                    )
                  })}
                </div>
              )}
            </div>
            {error && <p className="error" role="alert">{error}</p>}
            <div className="modal-actions">
              <button type="button" className="button secondary" onClick={() => setEditing(null)}>取消</button>
              <button type="submit" className="button primary" disabled={busy || !name.trim()}>
                {busy ? '保存中…' : '保存并同步'}
              </button>
            </div>
          </form>
        )}
      </Modal>
    </div>
  )
}
