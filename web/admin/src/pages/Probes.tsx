import { Pencil, Plus, ShieldOff, Trash2 } from 'lucide-react'
import { useState } from 'react'
import { Link } from 'react-router-dom'
import { api } from '@shared/api/client'
import type { CreatedJoinTokenDto, LinkDto, LinkMatrixDto, Page, ProbeDto } from '@shared/api/types'
import { fmtAgo, fmtTime } from '@shared/format'
import { useQuery } from '@shared/hooks'
import { NodeTag, RuntimeStatusChip, runtimeStatusLabel, useNodeInfos } from '@shared/nodes'
import { IPV6_STATES } from '@shared/ipVersions'
import { Chip, Confirm, Dialog, Empty, ErrorNotice, Field, Spinner, useAction } from '@shared/ui'
import { JoinTokenCreated } from './JoinTokenCreated'
import { OwnerPicker } from './OwnerPicker'

/**
 * 线路：哪个 Probe 连哪个 Agent。自动连接开着时所有 Probe 和 Agent 两两连，关着时只连手动选中的；
 * 每一对都可以手动强制开或关（点一下切换，「↺」回到自动）。Probe 始终是主动拨出的一方。
 */
function LinkMatrix() {
  const matrix = useQuery(() => api.get<LinkMatrixDto>('/api/admin/links'), [], 8000)
  const { busy, run } = useAction()
  const items = matrix.data?.items ?? []
  const probes = [...new Map(items.map((i) => [i.probe_id, i.probe_name])).entries()]
  const agents = [...new Map(items.map((i) => [i.agent_id, i.agent_name])).entries()]
  const cell = (probeId: string, agentId: string) => items.find((i) => i.probe_id === probeId && i.agent_id === agentId)
  const set = async (link: LinkDto, enabled: boolean | null) => {
    await run(() => api.put(`/api/admin/links/${link.probe_id}/${link.agent_id}`, { enabled }))
    matrix.reload()
  }
  const retry = async (link: LinkDto) => {
    await run(() => api.post(`/api/admin/links/${link.probe_id}/${link.agent_id}/retry`), '已要求 Probe 立即重试；若 Probe 离线，恢复后会自动重连')
    matrix.reload()
  }
  const setAuto = async (on: boolean) => {
    await run(() => api.patch('/api/admin/settings', { 'fleet.auto_link': on }), on ? '已开启自动连接' : '已关闭自动连接')
    matrix.reload()
  }
  if (items.length === 0 && !matrix.loading) return null
  return (
    <div className="card">
      <div className="row" style={{ marginBottom: 12 }}>
        <b>线路</b>
        <span className="muted">Probe 主动连接 Agent。点格子手动开关；「↺」回到自动。</span>
        <label className="switch right">
          <input type="checkbox" checked={matrix.data?.auto_link ?? true} disabled={busy} onChange={(e) => setAuto(e.target.checked)} />
          自动连接 {matrix.data?.auto_link === false ? '关' : '开'}
        </label>
      </div>
      <ErrorNotice error={matrix.error} />
      <table className="table">
        <thead>
          <tr>
            <th>Probe ＼ Agent</th>
            {agents.map(([id, name]) => (
              <th key={id}>{name}</th>
            ))}
          </tr>
        </thead>
        <tbody>
          {probes.map(([probeId, probeName]) => (
            <tr key={probeId}>
              <td style={{ fontWeight: 600 }}>{probeName}</td>
              {agents.map(([agentId]) => {
                const link = cell(probeId, agentId)
                if (!link) return <td key={agentId} />
                const tone = link.connected ? 'ok' : link.linked ? 'warn' : ''
                const text = link.connected ? '已连接' : !link.linked ? '未连接' : link.connection_state === 'retry_wait' ? '重试等待' : link.connection_state === 'waiting_report' ? '等待状态' : link.connection_state === 'control_disconnected' ? '控制连接失败' : link.connection_state === 'quic_connecting' ? 'QUIC 握手中' : link.probe_runtime_status !== 'running' ? runtimeStatusLabel(link.probe_runtime_status) : link.agent_runtime_status !== 'running' ? runtimeStatusLabel(link.agent_runtime_status) : '连接中'
                const statusHint = link.connected
                  ? 'Probe 已和 Agent 建立测量会话'
                  : !link.linked
                    ? '这条线路已关闭'
                    : [link.connection_reason, link.last_error, link.retry_in_ms ? `约 ${Math.ceil(link.retry_in_ms / 1000)} 秒后自动重试` : null].filter(Boolean).join('；') || `Probe：${runtimeStatusLabel(link.probe_runtime_status)}；Agent：${runtimeStatusLabel(link.agent_runtime_status)}`
                return (
                  <td key={agentId}>
                    <span className="row" style={{ gap: 6 }}>
                      <button type="button" className="btn small" disabled={busy} title={`${statusHint}。点一下${link.linked ? '手动关闭' : '手动开启'}线路`} onClick={() => set(link, !link.linked)}>
                        <Chip tone={tone}>{text}</Chip>
                      </button>
                      {link.override !== null && link.override !== undefined ? (
                        <>
                          <span className="faint" title="手动设置">
                            手动
                          </span>
                          <button type="button" className="btn small text" disabled={busy} title="回到自动" onClick={() => set(link, null)}>
                            ↺
                          </button>
                        </>
                      ) : null}
                      {link.linked && !link.connected ? (
                        <button type="button" className="btn small" disabled={busy} title={statusHint} onClick={() => retry(link)}>
                          立即重试
                        </button>
                      ) : null}
                    </span>
                    {!link.connected && link.linked && link.connection_reason ? <div className="faint" style={{ marginTop: 4, maxWidth: 320 }} title={link.last_error ?? undefined}>{link.connection_reason}</div> : null}
                  </td>
                )
              })}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

/**
 * 创建 Probe 和创建 Agent 一样：生成一个一次性的加入令牌，在家宽机器上运行命令。
 * 密钥由 Probe 自己生成，面板从头到尾不接触私钥；想换密钥就吊销之后重新注册。
 */
function AddProbeDialog({ onClose, onCreated }: { onClose: () => void; onCreated: () => void }) {
  const { busy, run } = useAction()
  const [note, setNote] = useState('')
  const [hours, setHours] = useState(24)
  const [created, setCreated] = useState<CreatedJoinTokenDto>()
  const [controllers, setControllers] = useState<string[] | null>(null)

  if (created) return <JoinTokenCreated created={created} kind="Probe" onClose={onClose} />

  return (
    <Dialog
      title="添加 Probe"
      onClose={onClose}
      actions={
        <>
          <button type="button" className="btn text" onClick={onClose}>
            取消
          </button>
          <button
            type="button"
            className="btn primary"
            disabled={busy || !controllers?.length}
            onClick={async () => {
              await run(async () => {
                const token = await api.post<CreatedJoinTokenDto>('/api/admin/join-tokens', {
                  role: 'probe',
                  note: note || null,
                  auto_approve: true,
                  max_uses: 1,
                  expires_in_hours: hours,
                  controllers: controllers ?? undefined,
                })
                setCreated(token)
                onCreated()
              })
            }}
          >
            创建加入令牌
          </button>
        </>
      }
    >
      <p className="muted" style={{ marginBottom: 16 }}>
        添加 Probe 就是创建一个一次性的加入令牌：在家宽机器上运行命令，Probe 会用它注册并出现在列表里。
      </p>
      <div className="form-grid">
        <div className="wide">
          <Field label="备注" hint="例如这台机器的位置或运营商">
            <input className="input" value={note} onChange={(e) => setNote(e.target.value)} placeholder="上海电信家宽" />
          </Field>
        </div>
        <Field label="有效期（小时）">
          <input className="input" type="number" min={1} max={720} value={hours} onChange={(e) => setHours(Number(e.target.value))} />
        </Field>
        <div className="wide">
          <Field label="属主（passkey）" hint="必选（至少一把）：这个节点绑定到哪几个账户的哪几把 Passkey 上，它的敏感操作（web ssh 等）和加密内容只认它们。只是选，不用触碰；装上后固定在节点本地，面板改不了。">
            <OwnerPicker value={controllers} onChange={setControllers} />
          </Field>
        </div>
      </div>
    </Dialog>
  )
}

function NameDialog({ title, initial, onClose, onSubmit }: { title: string; initial: string; onClose: () => void; onSubmit: (name: string) => Promise<boolean> }) {
  const [name, setName] = useState(initial)
  const [busy, setBusy] = useState(false)
  return (
    <Dialog
      title={title}
      onClose={onClose}
      actions={
        <>
          <button type="button" className="btn text" onClick={onClose}>
            取消
          </button>
          <button
            type="button"
            className="btn primary"
            disabled={busy || !name.trim()}
            onClick={async () => {
              setBusy(true)
              const ok = await onSubmit(name.trim())
              setBusy(false)
              if (ok) onClose()
            }}
          >
            确定
          </button>
        </>
      }
    >
      <Field label="名称" hint="字母、数字、点、下划线和连字符，例如 home 或 office">
        <input className="input" value={name} onChange={(e) => setName(e.target.value)} autoFocus />
      </Field>
    </Dialog>
  )
}

const ISP_CHOICES = [
  { value: 'auto', label: '运营商：自动识别' },
  { value: 'telecom', label: '中国电信' },
  { value: 'unicom', label: '中国联通' },
  { value: 'mobile', label: '中国移动' },
  { value: 'broadnet', label: '中国广电' },
  { value: 'other', label: '其他' },
]

type Pending = { kind: 'revoke' | 'delete'; probe: ProbeDto }

export function Probes() {
  const probes = useQuery(() => api.get<Page<ProbeDto>>('/api/admin/probes'), [], 8000)
  const infos = useNodeInfos()
  const { run } = useAction()
  const [creating, setCreating] = useState(false)
  const [renaming, setRenaming] = useState<ProbeDto>()
  const [pending, setPending] = useState<Pending>()
  // 刚改过的运营商（公开的节点信息每分钟才刷新一次，先按这里显示）
  const [isp, setIsp] = useState<Record<string, string>>({})

  const list = probes.data?.items ?? []

  const confirmText = {
    revoke: { title: '吊销 Probe', danger: true, text: '所有 Agent 会立刻断开并拒绝这个 Probe。记录和历史数据保留，但它不能再连接，也不能恢复；要换密钥就吊销之后重新添加一个 Probe。' },
    delete: { title: '删除 Probe', danger: true, text: '删除这个 Probe 和它的线路。已经入库的数据按保留策略自然过期。' },
  }

  return (
    <>
      <header>
        <h1>Probe</h1>
        <span className="right row">
          {probes.loading && !probes.data ? <Spinner /> : null}
          <button type="button" className="btn primary" onClick={() => setCreating(true)}>
            <Plus size={18} />
            添加 Probe
          </button>
        </span>
      </header>

      <ErrorNotice error={probes.error} />

      <div className="stack">
        <LinkMatrix />
        {probes.data && list.length === 0 ? (
          <div className="card">
            <Empty>还没有 Probe。点击右上角「添加 Probe」，在家宽机器上运行命令即可注册。</Empty>
          </div>
        ) : null}
        {list.map((p) => (
          <div key={p.id} className="card">
            <div className="row wrap">
              <Link to={`/probes/${encodeURIComponent(p.id)}`} style={{ fontSize: 18, fontWeight: 700, color: 'inherit', textDecoration: 'none' }}>
                {p.name}
              </Link>
              <NodeTag info={infos.get(p.id)} />
              <Chip tone={p.ipv6?.state === 'ready' ? 'ok' : 'warn'}>{p.ipv6 ? IPV6_STATES[p.ipv6.state] ?? 'IPv6 状态未知' : '等待 IPv6 诊断'}</Chip>
              {p.revoked ? (
                <Chip tone="bad">已吊销</Chip>
              ) : (
                <>
                  <RuntimeStatusChip status={p.runtime_status} />
                  <Chip tone={p.connections.length > 0 ? 'ok' : ''}>{p.connections.length > 0 ? `连着 ${new Set(p.connections.map((c) => c.agent_id)).size} 个 Agent` : '没有连接'}</Chip>
                </>
              )}
              <span className="mono faint">{p.id}</span>
              <span className="right row wrap">
                <select
                  className="input small"
                  title="展示页按电信 / 联通 / 移动给线路分组，自动识别不准时在这里手动指定"
                  value={isp[p.id] ?? (infos.get(p.id)?.isp_manual ? infos.get(p.id)?.isp_key ?? 'auto' : 'auto')}
                  onChange={async (e) => {
                    const value = e.target.value
                    if (await run(() => api.patch(`/api/admin/probes/${p.id}`, { isp: value }), '已保存')) setIsp((m) => ({ ...m, [p.id]: value }))
                  }}
                >
                  {ISP_CHOICES.map((c) => (
                    <option key={c.value} value={c.value}>
                      {c.label}
                    </option>
                  ))}
                </select>
                <button type="button" className="btn small" onClick={() => setRenaming(p)}>
                  <Pencil size={14} />
                  改名
                </button>
                {!p.revoked ? (
                  <button type="button" className="btn small danger" onClick={() => setPending({ kind: 'revoke', probe: p })}>
                    <ShieldOff size={14} />
                    吊销
                  </button>
                ) : null}
                <button type="button" className="btn small danger" onClick={() => setPending({ kind: 'delete', probe: p })}>
                  <Trash2 size={14} />
                  删除
                </button>
              </span>
            </div>
            <p className="faint" style={{ marginTop: 4 }}>
              创建于 {fmtTime(p.created_at)}
              {p.added_by ? `，由 ${p.added_by} 添加` : ''}
              {p.revoked_at ? `，吊销于 ${fmtTime(p.revoked_at)}` : ''}
            </p>
            {p.connections.length > 0 ? (
              <table className="table" style={{ marginTop: 8 }}>
                <thead>
                  <tr>
                    <th>Agent</th>
                    <th>版本</th>
                    <th>来源地址</th>
                    <th>连接时间</th>
                  </tr>
                </thead>
                <tbody>
                  {p.connections.map((c) => (
                    <tr key={`${c.agent_id}~${c.ip_version}`}>
                      <td>
                        <Link to={`/agents/${c.agent_id}`} style={{ fontWeight: 600 }}>
                          {c.agent_name}
                          <Chip>{c.ip_version === 'ipv6' ? 'IPv6' : 'IPv4'}</Chip>
                        </Link>
                      </td>
                      <td>{c.version ?? '—'}</td>
                      <td className="mono">{c.remote ?? '—'}</td>
                      <td className="muted">
                        {fmtTime(c.connected_since)}（{fmtAgo(c.connected_since)}）
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            ) : null}
          </div>
        ))}
      </div>

      {creating ? <AddProbeDialog onClose={() => setCreating(false)} onCreated={probes.reload} /> : null}
      {renaming ? (
        <NameDialog
          title="修改名称"
          initial={renaming.name}
          onClose={() => setRenaming(undefined)}
          onSubmit={async (name) => {
            const ok = await run(() => api.patch(`/api/admin/probes/${renaming.id}`, { name }), '已保存')
            probes.reload()
            return ok
          }}
        />
      ) : null}
      {pending ? (
        <Confirm
          title={confirmText[pending.kind].title}
          danger={confirmText[pending.kind].danger}
          confirmText={confirmText[pending.kind].title}
          onClose={() => setPending(undefined)}
          onConfirm={async () => {
            const { kind, probe } = pending
            if (kind === 'revoke') {
              await run(() => api.post(`/api/admin/probes/${probe.id}/revoke`), '已吊销')
            } else {
              await run(() => api.del(`/api/admin/probes/${probe.id}`), '已删除')
            }
            probes.reload()
          }}
        >
          {confirmText[pending.kind].text}
        </Confirm>
      ) : null}
    </>
  )
}
