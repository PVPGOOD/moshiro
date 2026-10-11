import { ChevronLeft } from 'lucide-react'
import { Link, useParams } from 'react-router-dom'
import { api } from '@shared/api/client'
import type { ProbeDto } from '@shared/api/types'
import { fmtAgo, fmtTime } from '@shared/format'
import { useQuery } from '@shared/hooks'
import { NodeTag, RuntimeStatusChip, useNodeInfos } from '@shared/nodes'
import { IPV6_STATES } from '@shared/ipVersions'
import { Chip, Dot, Empty, ErrorNotice, Spinner } from '@shared/ui'
import { RuntimeLogs } from '../RuntimeLogs'

export function ProbeDetail() {
  const { id = '' } = useParams()
  const probe = useQuery(() => api.get<ProbeDto>(`/api/admin/probes/${encodeURIComponent(id)}`), [id], 5000)
  const infos = useNodeInfos()
  const p = probe.data

  return (
    <>
      <Link to="/probes" className="row muted" style={{ marginBottom: 8 }}>
        <ChevronLeft size={16} />
        Probe
      </Link>
      <header>
        <h1>{p?.name ?? id}</h1>
        {p ? (
          <span className="row">
            <Dot tone={p.online ? 'ok' : 'bad'} />
            <RuntimeStatusChip status={p.runtime_status} />
          </span>
        ) : null}
        <span className="right row">
          {probe.loading && !p ? <Spinner /> : null}
          {p ? <NodeTag info={infos.get(p.id)} /> : null}
        </span>
      </header>

      <ErrorNotice error={probe.error} />

      {p ? (
        <div className="stack">
          <div className="grid cols-2">
            <section className="card">
              <div className="card-title">Probe 状态</div>
              <dl className="kv">
                <dt>运行状态</dt>
                <dd><RuntimeStatusChip status={p.runtime_status} /></dd>
                <dt>面板连接</dt>
                <dd><Chip tone={p.online ? 'ok' : 'bad'}>{p.online ? '已连接' : '未连接'}</Chip></dd>
                <dt>测量连接</dt>
                <dd>{p.connections.length ? `连接 ${new Set(p.connections.map((c) => c.agent_id)).size} 个 Agent` : '当前无活动 Agent 会话'}</dd>
                <dt>IPv6 诊断</dt>
                <dd>{p.ipv6 ? IPV6_STATES[p.ipv6.state] ?? '状态未知' : '等待 Probe 上报'}</dd>
                {p.ipv6 ? <>
                  <dt>检测网络</dt>
                  <dd>{p.ipv6.network_scope === 'host' ? '宿主机' : p.ipv6.network_scope === 'container' ? '容器网络' : '未知'}</dd>
                  <dt>IPv6 默认路由</dt>
                  <dd>{p.ipv6.has_default_route == null ? '未知' : p.ipv6.has_default_route ? '存在' : '缺失'}</dd>
                </> : null}
                <dt>Probe ID</dt>
                <dd className="mono">{p.id}</dd>
                <dt>创建时间</dt>
                <dd>{fmtTime(p.created_at)}</dd>
                {p.added_by ? <><dt>添加者</dt><dd>{p.added_by}</dd></> : null}
                {p.revoked_at ? <><dt>吊销时间</dt><dd>{fmtTime(p.revoked_at)}</dd></> : null}
              </dl>
              <p className="faint" style={{ marginTop: 12 }}>
                {p.runtime_status === 'probe_paused'
                  ? '没有已启用的 Agent 目标；在「Probe → 线路」里开启线路后会开始探测。'
                  : p.online && p.connections.length === 0
                    ? 'Probe 已连接面板，但当前没有建立 Agent 测量会话。'
                    : !p.online
                      ? `Probe 当前未连接面板${p.revoked ? '，且已吊销' : ''}。`
                      : 'Probe 正在连接已启用的 Agent，并通过 QUIC Datagram 进行逐包探测。'}
              </p>
              <a className="btn small" href={`/host/${encodeURIComponent(p.id)}`}>
                查看主机状态
              </a>
            </section>

            <section className="card">
              <div className="card-title">Agent 会话（{p.connections.length}）</div>
              {p.connections.length === 0 ? (
                <Empty>{p.online ? 'Probe 在线，但暂时没有活动的 Agent 会话。' : 'Probe 离线时没有活动会话。'}</Empty>
              ) : (
                <table className="table">
                  <thead>
                    <tr>
                      <th>Agent</th>
                      <th>状态</th>
                      <th>IP 版本</th>
                      <th>版本</th>
                      <th>来源地址</th>
                      <th>连接时间</th>
                      <th />
                    </tr>
                  </thead>
                  <tbody>
                    {p.connections.map((c) => (
                      <tr key={`${c.agent_id}~${c.ip_version}`}>
                        <td><Link to={`/agents/${c.agent_id}`} style={{ fontWeight: 600 }}>{c.agent_name}</Link></td>
                        <td><Chip tone={c.agent_online ? 'ok' : 'bad'}>{c.agent_online ? '运行中' : 'Agent 离线'}</Chip></td>
                        <td><Chip>{c.ip_version === 'ipv6' ? 'IPv6' : 'IPv4'}</Chip></td>
                        <td>{c.version ?? '—'}</td>
                        <td className="mono">{c.remote ?? '—'}</td>
                        <td className="muted">{fmtTime(c.connected_since)}（{fmtAgo(c.connected_since)}）</td>
                        <td className="r"><a className="btn small" href={`/line/${encodeURIComponent(`${c.agent_id}~${p.id}${c.ip_version === 'ipv6' ? '~ipv6' : ''}`)}`}>查看线路</a></td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              )}
            </section>
          </div>
          <RuntimeLogs nodeId={p.id} />
        </div>
      ) : null}
    </>
  )
}
