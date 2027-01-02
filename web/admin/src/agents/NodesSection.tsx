import { ProcessView } from './ProcessView'
import type { ProcessPolicy } from '../api'
import { UpdateFailure } from './UpdateFailure'
import { useEffect, useState, type FormEvent } from 'react'
import { AnimatePresence, motion } from 'motion/react'
import { api, errorMessage, type AgentInstallCommands, type AgentNode, type AgentNodeListView, type DisplayTelemetryFields } from '../api'
import { Badge, Card, CardHeader, EmptyState, Icon, MetricSummaryCard, Modal, PaginationBar } from '../components'
import { formatLocalTime } from '../time'
import { stepMotion } from '@shared/motion'

const DISPLAY_FIELD_ITEMS: readonly { key: keyof DisplayTelemetryFields; label: string; desc: string }[] = [
  { key: 'system', label: '操作系统', desc: '系统发行版、架构与运行方式' },
  { key: 'cpu', label: 'CPU', desc: '核心数与实时使用率' },
  { key: 'memory', label: '内存 (RAM)', desc: '已用内存与总容量' },
  { key: 'disk', label: '存储 (磁盘)', desc: '主分区占用与总空间' },
  { key: 'network', label: '网络流量', desc: '实时上下行速率与累计总流量' },
  { key: 'process', label: '进程与运行时', desc: '系统进程数与 Agent 占用' },
  { key: 'uptime', label: '运行与开机时间', desc: '主机运行时长与开机时间' },
  { key: 'health', label: '主机健康与延迟', desc: '虚拟机争抢评估、CPU 调度抖动、内存延迟与磁盘读写/fsync' },
]

type NodeModalTab = 'basic' | 'probe' | 'update' | 'display' | 'processes'

const EDIT_TABS: readonly { id: NodeModalTab; title: string; desc: string }[] = [
  { id: 'basic', title: '基本与网络', desc: '名称、端口与双栈地址' },
  { id: 'probe', title: '探测与限速', desc: '协议、带宽与采样控制' },
  { id: 'update', title: '更新策略', desc: '静默更新、周期与通道' },
  { id: 'processes', title: '进程', desc: '实时查看与历史采集' },
  { id: 'display', title: '访客展示', desc: '单节点遥测可见性' },
]

const CREATE_TABS = EDIT_TABS.slice(0, 3)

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
  const [policy, setPolicy] = useState<ProcessPolicy>({ proc_live: false, proc_cmd: false, proc_history: false, proc_sample_sec: 60, proc_top_k: 10 })
  const [proxy, setProxy] = useState('')
  const port = /^http:\/\/[a-zA-Z0-9.-]+:([0-9]{1,5})$/.exec(proxy)?.[1]
  const invalidProxy = !!proxy && (!port || Number(port) < 1 || Number(port) > 65535)
  const [editing, setEditing] = useState<AgentNode | null>(null)
  const [modalTab, setModalTab] = useState<NodeModalTab>('basic')
  const [installInfo, setInstallInfo] = useState<{ name: string; cmds: AgentInstallCommands } | null>(null)
  const shell = installInfo?.cmds.shell_cmd ?? ''
  const ps = installInfo?.cmds.powershell_cmd ?? ''
  const shellCmd = invalidProxy ? '' : proxy ? shell.replace('curl ', `curl --proxy '${proxy}' --noproxy '' `).replace('| sh', `| MOSHIRO_BACKEND_PROXY='${proxy}' sh`) : shell
  const psCmd = invalidProxy ? '' : proxy ? `& { $MoshiroProxy = '${proxy}'; ${ps.replace('irm ', 'irm -Proxy $MoshiroProxy ')} }` : ps
  const [copiedKind, setCopiedKind] = useState<'sh' | 'ps' | null>(null)
  const [busy, setBusy] = useState(false)
  const [notice, setNotice] = useState('')
  const [error, setError] = useState('')

  // Global visitor display telemetry visibility
  const [globalDisplay, setGlobalDisplay] = useState<DisplayTelemetryFields>({
    system: true, cpu: true, memory: true, disk: true, network: true, process: false, uptime: true, health: true,
  })

  // Create / Edit form state
  const [name, setName] = useState('')
  const [region, setRegion] = useState('')
  const [probeHost, setProbeHost] = useState('')
  const [probeHostV4, setProbeHostV4] = useState('')
  const [probeHostV6, setProbeHostV6] = useState('')
  const [probePort, setProbePort] = useState(19400)
  const [protocols, setProtocols] = useState<string[]>(['tcp', 'tls', 'quic'])
  const [heartbeatSec, setHeartbeatSec] = useState(15)
  const [telemetrySampleSec, setTelemetrySampleSec] = useState(1)
  const [telemetryReportSec, setTelemetryReportSec] = useState(10)
  const [lightReportSec, setLightReportSec] = useState(3)
  const [maxBandwidthMB, setMaxBandwidthMB] = useState(100)
  const [maxConcurrency, setMaxConcurrency] = useState(2)
  const [autoUpdate, setAutoUpdate] = useState(true)
  const [updateCheckIntervalMin, setUpdateCheckIntervalMin] = useState(360)
  const [updateChannel, setUpdateChannel] = useState('stable')
  const [updatePinnedVersion, setUpdatePinnedVersion] = useState('')
  const [mirrorMode, setMirrorMode] = useState('inherit')
  const [mirrorURL, setMirrorURL] = useState('')
  const [updateDownloadBase, setUpdateDownloadBase] = useState('')
  const [editPaused, setEditPaused] = useState(false)
  const [editDisabled, setEditDisabled] = useState(false)
  const [customDisplay, setCustomDisplay] = useState(false)
  const [nodeDisplay, setNodeDisplay] = useState<DisplayTelemetryFields>({
    system: true, cpu: true, memory: true, disk: true, network: true, process: false, uptime: true, health: true,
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
    setModalTab('basic')
    setName('')
    setRegion('')
    setProbeHost('')
    setProbeHostV4('')
    setProbeHostV6('')
    setProbePort(19400)
    setProtocols(['tcp', 'tls', 'quic'])
    setHeartbeatSec(15)
    setTelemetrySampleSec(1)
    setTelemetryReportSec(10)
    setLightReportSec(3)
    setMaxBandwidthMB(100)
    setMaxConcurrency(2)
    setAutoUpdate(true)
    setUpdateCheckIntervalMin(360)
    setUpdateChannel('stable')
    setUpdatePinnedVersion('')
    setMirrorMode('inherit')
    setMirrorURL('')
    setUpdateDownloadBase('')
    setCreateOpen(true)
  }

  function openEdit(node: AgentNode) {
    setError('')
    setNotice('')
    setModalTab('basic')
    setPolicy({ proc_live: node.proc_live, proc_cmd: node.proc_cmd, proc_history: node.proc_history, proc_sample_sec: node.proc_sample_sec || 60, proc_top_k: node.proc_top_k })
    setName(node.name)
    setRegion(node.region)
    setProbeHost(node.probe_host)
    setProbeHostV4(node.probe_host_v4 || '')
    setProbeHostV6(node.probe_host_v6 || '')
    setProbePort(node.probe_port)
    setProtocols(node.protocols)
    setHeartbeatSec(node.heartbeat_sec)
    setTelemetrySampleSec(node.telemetry_sample_sec || 1)
    setTelemetryReportSec(node.telemetry_report_sec || 3)
    setLightReportSec(node.light_report_sec || 3)
    setMaxBandwidthMB(node.max_bandwidth_mb)
    setMaxConcurrency(node.max_concurrency)
    setAutoUpdate(node.auto_update)
    setUpdateCheckIntervalMin(node.update_check_interval_min || 360)
    setUpdateChannel(node.update_channel || 'stable')
    setUpdatePinnedVersion(node.update_pinned_version || '')
    setMirrorMode(!node.github_mirror ? 'inherit' : node.github_mirror === 'off' ? 'off' : 'custom')
    setMirrorURL(node.github_mirror && node.github_mirror !== 'off' ? node.github_mirror : '')
    setUpdateDownloadBase(node.update_download_base || '')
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

  const mirrorSetting = mirrorMode === 'inherit' ? '' : mirrorMode === 'off' ? 'off' : mirrorURL.trim()

  function validateMirror() {
    if (mirrorMode !== 'custom') return true
    try {
      const url = new URL(mirrorSetting)
      if (url.protocol === 'https:' && !url.username && !url.password && !url.search && !url.hash) return true
    } catch { /* 下方统一提示 */ }
    setModalTab('update')
    setError('请填写完整的 HTTPS 镜像前缀，不含凭据、查询参数或片段。')
    return false
  }

  async function submitCreate(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!validateMirror()) return
    if (!name.trim()) {
      setModalTab('basic')
      setError('请输入节点名称。')
      return
    }
    setBusy(true)
    setError('')
    try {
      const res = await api.createAgent({
        name: name.trim(),
        region: region.trim(),
        probe_host: probeHost.trim(),
        probe_host_v4: probeHostV4.trim() || undefined,
        probe_host_v6: probeHostV6.trim() || undefined,
        probe_port: probePort,
        protocols,
        heartbeat_sec: heartbeatSec,
        telemetry_sample_sec: telemetrySampleSec,
        telemetry_report_sec: telemetryReportSec,
        light_report_sec: lightReportSec,
        max_bandwidth_mb: maxBandwidthMB,
        max_concurrency: maxConcurrency,
        auto_update: autoUpdate,
        update_check_interval_min: updateCheckIntervalMin,
        update_channel: updateChannel,
        update_pinned_version: updatePinnedVersion.trim() || undefined,
        github_mirror: mirrorSetting,
        update_download_base: updateDownloadBase.trim() || undefined,
      })
      setData(prev => prev ? { ...prev, items: [res.node, ...prev.items] } : prev)
      setProxy('')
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
    if (!validateMirror()) return
    if (!name.trim()) {
      setModalTab('basic')
      setError('请输入节点名称。')
      return
    }
    setBusy(true)
    setError('')
    try {
      const updated = await api.updateAgent(editing.id, {
        name: name.trim(),
        region: region.trim(),
        probe_host: probeHost.trim(),
        probe_host_v4: probeHostV4.trim(),
        probe_host_v6: probeHostV6.trim(),
        probe_port: probePort,
        protocols,
        heartbeat_sec: heartbeatSec,
        telemetry_sample_sec: telemetrySampleSec,
        telemetry_report_sec: telemetryReportSec,
        light_report_sec: lightReportSec,
        max_bandwidth_mb: maxBandwidthMB,
        max_concurrency: maxConcurrency,
        auto_update: autoUpdate,
        update_check_interval_min: updateCheckIntervalMin,
        update_channel: updateChannel,
        update_pinned_version: updatePinnedVersion.trim(),
        github_mirror: mirrorSetting,
        update_download_base: updateDownloadBase.trim(),
        ...policy,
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
      const target = node.update_channel === 'pinned' ? (node.update_pinned_version || '') : ''
      await api.triggerAgentUpdate(node.id, target ? { force: true, target_version: target } : {})
      setNotice(`已向 ${node.name} 下发更新检查指令${target ? `（锁定目标 ${target}）` : ''}，Agent 将自行检测并更新。`)
      window.setTimeout(() => load(), 1500)
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  async function triggerAllUpdates() {
    setBusy(true)
    setError('')
    setNotice('')
    try {
      const res = await api.triggerAllAgentUpdates()
      setNotice(`已向 ${res.dispatched.length} 个在线节点下发更新检查${res.skipped?.length ? `，跳过 ${res.skipped.length} 个离线节点` : ''}。`)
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
      setProxy('')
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
    : [
      { code: 'tcp', label: 'TCP' },
      { code: 'tls', label: 'TLS' },
      { code: 'quic', label: 'QUIC' },
    ]

  const onlineCount = data.items.filter(n => n.state === 'online').length
  const pendingCount = data.items.filter(n => n.state === 'pending').length
  const offlineCount = data.items.filter(n => n.state === 'offline' || n.state === 'degraded').length
  const needle = query.trim().toLowerCase()
  const filtered = needle
    ? data.items.filter(n =>
      n.name.toLowerCase().includes(needle) ||
      n.region.toLowerCase().includes(needle) ||
      n.probe_host.toLowerCase().includes(needle) ||
      (n.public_ipv4 || '').toLowerCase().includes(needle) ||
      (n.public_ipv6 || '').toLowerCase().includes(needle))
    : data.items

  function renderSplitPane(mode: 'create' | 'edit') {
    const node = mode === 'edit' ? editing : null
    return (
      <AnimatePresence mode="wait">
        {modalTab === 'basic' && (
          <motion.div key="tab-basic" className="modal-split-pane" {...stepMotion}>
            <div className="modal-pane-head">
              <h3>基本与网络</h3>
              <p>配置节点名称、探测监听端口及可选的 IPv4 / IPv6 探测地址覆盖。</p>
            </div>
            {node && (node.public_ipv4 || node.public_ipv6) && (
              <div className="modal-split-meta">
                <span>自动上报公网地址</span>
                {node.public_ipv4 && <span>v4 <code>{node.public_ipv4}</code></span>}
                {node.public_ipv6 && <span>v6 <code>{node.public_ipv6}</code></span>}
              </div>
            )}
            <div className="modal-field-grid-2">
              <label className="notify-field">
                <span>节点名称</span>
                <input required maxLength={64} placeholder="例如：win-local / hk-edge" value={name} onChange={e => setName(e.target.value)} />
              </label>
              <label className="notify-field">
                <span>区域 / 标签</span>
                <input maxLength={32} placeholder="例如：windows / jp" value={region} onChange={e => setRegion(e.target.value)} />
              </label>
            </div>
            <div className="modal-field-grid-host">
              <label className="notify-field">
                <span>默认探测地址（域名或 IP，留空用上报地址）</span>
                <input placeholder="node.example.com 或留空自动识别" value={probeHost} onChange={e => setProbeHost(e.target.value)} />
              </label>
              <label className="notify-field">
                <span>{mode === 'edit' ? '监听端口 (热重载)' : '监听端口'}</span>
                <input type="number" min={1} max={65535} value={probePort} onChange={e => setProbePort(Number(e.target.value))} />
              </label>
            </div>
            <div className="modal-field-grid-2">
              <label className="notify-field">
                <span>IPv4 探测地址（可选覆盖）</span>
                <input placeholder={node?.public_ipv4 || '留空采用 4.qwq.lu 上报地址'} value={probeHostV4} onChange={e => setProbeHostV4(e.target.value)} />
              </label>
              <label className="notify-field">
                <span>IPv6 探测地址（可选覆盖）</span>
                <input placeholder={node?.public_ipv6 || '留空采用 6.qwq.lu 上报地址'} value={probeHostV6} onChange={e => setProbeHostV6(e.target.value)} />
              </label>
            </div>
          </motion.div>
        )}

        {modalTab === 'probe' && (
          <motion.div key="tab-probe" className="modal-split-pane" {...stepMotion}>
            <div className="modal-pane-head">
              <h3>探测与限速</h3>
              <p>选择允许的测量协议、自适应速率上限与并发保护，避免高峰期互相干扰。</p>
            </div>
            {node && (
              <div className="modal-split-meta">
                <Badge tone={node.tcp_ready ? 'success' : 'warning'}>TCP {node.tcp_ready ? '就绪' : '未就绪'}</Badge>
                <Badge tone={node.quic_status_tone}>{node.quic_status_label}{node.quic_alpn ? ` (${node.quic_alpn})` : ''}</Badge>
                {node.quic_summary && node.quic_summary.runs > 0 && (
                  <span>24h QUIC {node.quic_summary.success_rate.toFixed(0)}% · RTT {node.quic_summary.avg_rtt_ms ?? 0}ms</span>
                )}
              </div>
            )}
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
            <div className="modal-field-grid-3">
              <label className="notify-field">
                <span>遥测采样（秒）</span>
                <input type="number" min={1} max={30} value={telemetrySampleSec} onChange={e => setTelemetrySampleSec(Number(e.target.value))} />
              </label>
              <label className="notify-field">
                <span>遥测上报（秒）</span>
                <input type="number" min={1} max={60} value={telemetryReportSec} onChange={e => setTelemetryReportSec(Number(e.target.value))} />
              </label>
              <label className="notify-field">
                <span>小包批报（秒）</span>
                <input type="number" min={1} max={30} value={lightReportSec} onChange={e => setLightReportSec(Number(e.target.value))} />
              </label>
            </div>
            <div className="modal-field-grid-3">
              <label className="notify-field">
                <span>心跳超时基准（秒）</span>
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
            {mode === 'edit' && (
              <div className="toggle-list">
                <label className="toggle-row">
                  <span className="toggle-row-text">
                    <span className="toggle-row-title">暂停采样</span>
                    <span className="toggle-row-desc">保持 WSS 在线，临时跳过周期互测调度</span>
                  </span>
                  <input type="checkbox" checked={editPaused} onChange={e => setEditPaused(e.target.checked)} />
                </label>
                <label className="toggle-row">
                  <span className="toggle-row-text">
                    <span className="toggle-row-title">禁用节点</span>
                    <span className="toggle-row-desc">立即断开连接并拒绝重连，同时从访客页隐藏</span>
                  </span>
                  <input type="checkbox" checked={editDisabled} onChange={e => setEditDisabled(e.target.checked)} />
                </label>
              </div>
            )}
          </motion.div>
        )}

        {node && modalTab === 'processes' && (
          <motion.div key="tab-processes" className="modal-split-pane" {...stepMotion}>
            <div className="modal-pane-head"><h3>进程</h3><p>保存后生效。实时列表每 3 秒刷新，离开页面即停止，不写入历史。</p></div>
            <div className="toggle-list">
              {([
                ['proc_live', '允许实时查看', '管理员和具备遥测读取权限的 MCP 可按需查看'],
                ['proc_cmd', '显示启动参数摘要', '仅显示程序名和选项名，隐藏参数值'],
                ['proc_history', '采集历史进程', '定时记录资源占用靠前的进程，异常时附带快照，不含启动参数'],
              ] as const).map(([key,title,desc]) => (
                <label key={key} className="toggle-row">
                  <span className="toggle-row-text"><span className="toggle-row-title">{title}</span><span className="toggle-row-desc">{desc}</span></span>
                  <input type="checkbox" disabled={key === 'proc_cmd' && !policy.proc_live} checked={policy[key]}
                    onChange={e => setPolicy({ ...policy, [key]: e.target.checked, ...(key === 'proc_live' && !e.target.checked ? { proc_cmd: false } : {}) })} />
                </label>
              ))}
            </div>
            {policy.proc_history && <div className="modal-field-grid-3">
              <label className="notify-field"><span>采集间隔（秒）</span><input type="number" required min={1} max={3600} value={policy.proc_sample_sec} onChange={e => setPolicy({...policy, proc_sample_sec: Number(e.target.value)})} /></label>
              <label className="notify-field"><span>保留进程数</span><input type="number" required min={1} max={50} value={policy.proc_top_k} onChange={e => setPolicy({...policy, proc_top_k: Number(e.target.value)})} /></label>
            </div>}
            {node.proc_live && policy.proc_live && <ProcessView id={node.id} command={node.proc_cmd && policy.proc_cmd} />}
          </motion.div>
        )}

        {modalTab === 'update' && (
          <motion.div key="tab-update" className="modal-split-pane" {...stepMotion}>
            <div className="modal-pane-head">
              <h3>更新策略</h3>
              <p>镜像用于本节点安装和更新。在线节点保存后同步，本机 JSON 覆盖优先。</p>
            </div>
            {node && (
              <div className="modal-split-meta">
                <span>当前版本 <code>{node.version || '—'}</code></span>
                {node.commit && <span>Commit <code>{node.commit.slice(0, 7)}</code></span>}
                {node.update_state && node.update_state !== 'idle' && (
                  <Badge tone={node.update_state_tone}>{node.update_state_label}</Badge>
                )}
              </div>
            )}
            {node && <UpdateFailure node={node} />}
            <div className="toggle-list">
              <label className="toggle-row">
                <span className="toggle-row-text">
                  <span className="toggle-row-title">静默自动更新</span>
                  <span className="toggle-row-desc">按设定周期自行检测新版本、校验 SHA-256 并平滑重启</span>
                </span>
                <input type="checkbox" checked={autoUpdate} onChange={e => setAutoUpdate(e.target.checked)} />
              </label>
            </div>
            <div className="modal-field-grid-3">
              <label className="notify-field">
                <span>检查间隔（分钟）</span>
                <input type="number" min={15} max={10080} value={updateCheckIntervalMin} onChange={e => setUpdateCheckIntervalMin(Number(e.target.value))} />
              </label>
              <label className="notify-field">
                <span>更新通道</span>
                <select value={updateChannel} onChange={e => setUpdateChannel(e.target.value)}>
                  <option value="stable">最新正式版</option>
                  <option value="pinned">锁定指定版本</option>
                </select>
              </label>
              <label className="notify-field">
                <span>锁定版本 Tag</span>
                <input placeholder="例如：v0.6.1" disabled={updateChannel !== 'pinned'} value={updatePinnedVersion} onChange={e => setUpdatePinnedVersion(e.target.value)} />
              </label>
            </div>
            <label className="notify-field">
              <span>GitHub 更新镜像</span>
              <select value={mirrorMode} onChange={e => setMirrorMode(e.target.value)}>
                <option value="inherit">跟随 Agent 默认设置</option>
                <option value="off">仅直连 GitHub</option>
                <option value="custom">自定义镜像</option>
              </select>
            </label>
            {mirrorMode === 'custom' && (
              <label className="notify-field">
                <span>镜像前缀</span>
                <input type="url" required maxLength={512} placeholder="https://mirror.example.com/" value={mirrorURL} onChange={e => setMirrorURL(e.target.value)} />
              </label>
            )}
            <label className="notify-field">
              <span>自定义仓库 API 地址（可选）</span>
              <input placeholder="留空使用默认 API，请勿填写镜像前缀" value={updateDownloadBase} onChange={e => setUpdateDownloadBase(e.target.value)} />
            </label>
          </motion.div>
        )}

        {mode === 'edit' && modalTab === 'display' && (
          <motion.div key="tab-display" className="modal-split-pane" {...stepMotion}>
            <div className="modal-pane-head">
              <h3>访客展示</h3>
              <p>按需覆写此节点在公开访客页暴露的主机指标；未勾选字段由后端直接裁剪。</p>
            </div>
            <div className="toggle-list">
              <label className="toggle-row">
                <span className="toggle-row-text">
                  <span className="toggle-row-title">自定义此节点展示字段</span>
                  <span className="toggle-row-desc">关闭时跟随全局默认展示设置</span>
                </span>
                <input type="checkbox" checked={customDisplay} onChange={e => setCustomDisplay(e.target.checked)} />
              </label>
            </div>
            {customDisplay && (
              <div className="toggle-list">
                {DISPLAY_FIELD_ITEMS.map(item => (
                  <label key={item.key} className="toggle-row">
                    <span className="toggle-row-text">
                      <span className="toggle-row-title">{item.label}</span>
                      <span className="toggle-row-desc">{item.desc}</span>
                    </span>
                    <input
                      type="checkbox"
                      checked={nodeDisplay[item.key]}
                      onChange={e => setNodeDisplay(prev => ({ ...prev, [item.key]: e.target.checked }))}
                    />
                  </label>
                ))}
              </div>
            )}
          </motion.div>
        )}
      </AnimatePresence>
    )
  }

  return (
    <div className="ui-stack">
      <div className="ui-section-head">
        <div>
          <h2>节点管理</h2>
          <p className="ui-section-desc">管理节点监听、公网双栈与更新策略，按需控制访客展示。</p>
        </div>
        <div className="row-actions">
          <button type="button" className="button secondary" disabled={busy || onlineCount === 0} onClick={() => void triggerAllUpdates()}>
            <span>全部检查更新</span>
          </button>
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
            <label className="notify-field">
              <span>安装与管理连接代理（可选）</span>
              <input value={proxy} autoComplete="off" placeholder="http://127.0.0.1:7890" onChange={e => setProxy(e.target.value.trim())} />
              <small>填写目标机器可用的 HTTP 代理。节点探测与后续版本下载不使用此设置。</small>
              {invalidProxy && <small role="alert" className="error">请填写 http://主机:端口，不含账号、密码或路径。</small>}
            </label>
            <div className="notify-field">
              <span>Linux（systemd 或 OpenRC）/ OpenWrt / macOS</span>
              <div className="ui-secret-line">
                <code>{shellCmd}</code>
                <button type="button" className="button secondary" disabled={invalidProxy} onClick={() => void copyText('sh', shellCmd)}>
                  <Icon name={copiedKind === 'sh' ? 'check' : 'copy'} size={15} />
                  <span>{copiedKind === 'sh' ? '已复制' : '复制'}</span>
                </button>
              </div>
            </div>
            <div className="notify-field">
              <span>Windows PowerShell（默认当前用户，全局安装需管理员权限）</span>
              <div className="ui-secret-line">
                <code>{psCmd}</code>
                <button type="button" className="button secondary" disabled={invalidProxy} onClick={() => void copyText('ps', psCmd)}>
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
          placeholder="搜索节点名、区域或 IP 地址…"
          value={query}
          onChange={e => setQuery(e.target.value)}
        />
      </div>

      <div className="ui-table-card">
        <div className="traffic-table-wrap">
          <table className="traffic-table node-table">
            <thead>
              <tr>
                <th>节点</th>
                <th>状态 / QUIC</th>
                <th>公网双栈 / 遥测</th>
                <th>版本 / 同步</th>
                <th className="is-num">操作</th>
              </tr>
            </thead>
            {filtered.length > 0 && (
              <tbody>
                {filtered.map(node => (
                  <tr key={node.id}>
                    <td>
                      <div className="node-cell-title">
                        <strong>{node.name}</strong>
                        {node.region && <small className="traffic-muted">{node.region}</small>}
                      </div>
                      <div className="node-cell-sub" title={node.protocols.map(p => p.toUpperCase()).join(' / ')}>
                        {node.protocols.length} 协议 · :{node.probe_port}
                      </div>
                    </td>
                    <td>
                      <div className="node-badge-line">
                        <Badge tone={node.state_tone}>{node.state_label}</Badge>
                        <Badge tone={node.quic_status_tone}>{node.quic_status_label}</Badge>
                      </div>
                      <div className="node-cell-sub">
                        {node.work_state_label}
                        {node.quic_summary && node.quic_summary.runs > 0
                          ? ` · ${node.quic_summary.success_rate.toFixed(0)}% · ${node.quic_summary.avg_rtt_ms ?? 0}ms`
                          : ''}
                      </div>
                    </td>
                    <td>
                      <div className="node-ip-stack">
                        {node.public_ipv4 && (
                          <div className="node-ip-row">
                            <span className="node-ip-tag">v4</span>
                            <code className="node-ip-code" title={node.public_ipv4}>{node.public_ipv4}</code>
                          </div>
                        )}
                        {node.public_ipv6 && (
                          <div className="node-ip-row">
                            <span className="node-ip-tag">v6</span>
                            <code className="node-ip-code" title={node.public_ipv6}>{node.public_ipv6}</code>
                          </div>
                        )}
                      </div>
                      {node.telemetry ? (
                        <div
                          className="node-telemetry-line"
                          title={`CPU ${node.telemetry.cpu_percent.toFixed(1)}% (${node.telemetry.cpu_cores}C) · RAM ${formatBytesGiB(node.telemetry.mem_used_bytes)} / ${formatBytesGiB(node.telemetry.mem_total_bytes)} · 磁盘 ${node.telemetry.disk_percent.toFixed(1)}%`}
                        >
                          CPU {node.telemetry.cpu_percent.toFixed(0)}% · RAM {node.telemetry.mem_percent.toFixed(0)}% · 盘 {node.telemetry.disk_percent.toFixed(0)}%
                        </div>
                      ) : !node.public_ipv4 && !node.public_ipv6 ? <span className="traffic-muted">—</span> : null}
                    </td>
                    <td className="traffic-nowrap">
                      <div className="node-badge-line">
                        <code>{node.version || '—'}</code>
                        <Badge tone={node.config_sync_tone}>{node.config_sync_label} v{node.config_applied_version}/{node.config_version}</Badge>
                      </div>
                      <div className="node-cell-sub">
                        {node.update_state && node.update_state !== 'idle'
                          ? `${node.update_state_label}${node.update_progress > 0 && node.update_progress < 100 ? ` ${node.update_progress}%` : ''}`
                          : node.auto_update
                            ? (node.update_channel === 'pinned' ? `锁定 ${node.update_pinned_version || '—'}` : `自动 · 每 ${node.update_check_interval_min}m`)
                            : '手动更新'}
                      </div>
                    <UpdateFailure node={node} />
                    </td>
                    <td className="is-num">
                      <div className="row-actions is-compact" style={{ justifyContent: 'flex-end' }}>
                        <button type="button" className="button secondary" onClick={() => openEdit(node)}>配置</button>
                        <button
                          type="button"
                          className="button secondary is-icon"
                          aria-label={`检查并更新 ${node.name}`}
                          title="触发更新"
                          disabled={busy || node.state === 'offline' || node.state === 'pending' || node.disabled}
                          onClick={() => void triggerUpdate(node)}
                        >
                          <Icon name="refresh" size={15} />
                        </button>
                        <button
                          type="button"
                          className="button secondary is-icon"
                          aria-label={`重签 ${node.name} 安装令牌`}
                          title="重签安装令牌"
                          disabled={busy}
                          onClick={() => void rotateToken(node)}
                        >
                          <Icon name="key" size={15} />
                        </button>
                        <button
                          type="button"
                          className="button danger-ghost is-icon"
                          aria-label={`删除 ${node.name}`}
                          title="删除节点"
                          disabled={busy}
                          onClick={() => void removeNode(node)}
                        >
                          <Icon name="delete" size={15} />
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

      <Modal open={createOpen} title="接入新节点" size="split" onClose={() => setCreateOpen(false)}>
        <form className="modal-split-form" onSubmit={submitCreate}>
          <div className="modal-split-shell">
            <div className="modal-split-nav" role="tablist" aria-label="节点接入配置分区">
              {CREATE_TABS.map(t => (
                <button
                  key={t.id}
                  type="button"
                  role="tab"
                  aria-selected={modalTab === t.id}
                  className="modal-split-tab"
                  onClick={() => setModalTab(t.id)}
                >
                  <span className="modal-split-tab-title">{t.title}</span>
                  <span className="modal-split-tab-desc">{t.desc}</span>
                </button>
              ))}
            </div>
            <div>{renderSplitPane('create')}</div>
          </div>
          {error && <p className="error" role="alert" style={{ margin: 0 }}>{error}</p>}
          <div className="modal-split-footer">
            <span className="modal-split-foot-meta">创建后将生成 15 分钟有效的一键安装指令</span>
            <div className="modal-actions" style={{ marginBlockStart: 0 }}>
              <button type="button" className="button secondary" onClick={() => setCreateOpen(false)}>取消</button>
              <button type="submit" className="button primary" disabled={busy || !name.trim()}>
                {busy ? '生成中…' : '创建并生成指令'}
              </button>
            </div>
          </div>
        </form>
      </Modal>

      <Modal
        open={editing !== null}
        title={editing ? `配置节点：${editing.name}` : '配置节点'}
        headerExtra={editing ? (
          <div className="node-badge-line">
            <Badge tone={editing.config_sync_tone}>{editing.config_sync_label} v{editing.config_applied_version}/v{editing.config_version}</Badge>
            <Badge tone={editing.quic_status_tone}>{editing.quic_status_label}</Badge>
          </div>
        ) : undefined}
        size="split"
        onClose={() => setEditing(null)}
      >
        {editing && (
          <form className="modal-split-form" onSubmit={submitEdit}>
            <div className="modal-split-shell">
              <div className="modal-split-nav" role="tablist" aria-label="节点配置分区">
                {EDIT_TABS.map(t => (
                  <button
                    key={t.id}
                    type="button"
                    role="tab"
                    aria-selected={modalTab === t.id}
                    className="modal-split-tab"
                    onClick={() => setModalTab(t.id)}
                  >
                    <span className="modal-split-tab-title">{t.title}</span>
                    <span className="modal-split-tab-desc">{t.desc}</span>
                  </button>
                ))}
              </div>
              <div>{renderSplitPane('edit')}</div>
            </div>
            {error && <p className="error" role="alert" style={{ margin: 0 }}>{error}</p>}
            <div className="modal-split-footer">
              <span className="modal-split-foot-meta">
                {editing.config_synced_at ? `上次同步于 ${formatLocalTime(editing.config_synced_at)}` : '保存后将通过 WSS 即时下发并等待节点回执'}
              </span>
              <div className="modal-actions" style={{ marginBlockStart: 0 }}>
                <button type="button" className="button secondary" onClick={() => setEditing(null)}>取消</button>
                <button type="submit" className="button primary" disabled={busy || !name.trim()}>
                  {busy ? '保存中…' : '保存并同步'}
                </button>
              </div>
            </div>
          </form>
        )}
      </Modal>
    </div>
  )
}
