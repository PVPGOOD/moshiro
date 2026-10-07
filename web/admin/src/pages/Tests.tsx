import { FlaskConical, Square } from 'lucide-react'
import { useEffect, useState } from 'react'
import { IpVersionPicker, ipVersionOf } from '@shared/ipVersions'
import { useSearchParams } from 'react-router-dom'
import { api } from '@shared/api/client'
import type { AgentDto, Page, PlanDto, ProbeDto, TestDto } from '@shared/api/types'
import { fmtMbps, fmtMs, fmtPct, fmtTime, scoreTone } from '@shared/format'
import { translatePlan } from '@shared/i18n'
import { useQuery } from '@shared/hooks'
import { Chip, Empty, ErrorNotice, Field, Spinner, useAction } from '@shared/ui'

const STATUS: Record<string, { label: string; tone: 'ok' | 'warn' | 'bad' | 'accent' | '' }> = {
  queued: { label: '排队中', tone: '' },
  running: { label: '运行中', tone: 'accent' },
  succeeded: { label: '成功', tone: 'ok' },
  failed: { label: '失败', tone: 'bad' },
  aborted: { label: '已取消', tone: 'warn' },
}

const ACTIVE = new Set(['queued', 'running'])

function Result({ test }: { test: TestDto }) {
  const r = test.result
  if (!r) return <Empty>{ACTIVE.has(test.status) ? '测试进行中…' : test.error_code ? `失败：${test.error_code}` : '没有结果'}</Empty>
  const m = r.metrics
  const pick = (id: string, fmt: (v: number) => string, label: string) => (m[id] === undefined ? null : (
    <div className="stat" key={id}>
      <span className="k">{label}</span>
      <span className="v" style={{ fontSize: 20 }}>{fmt(m[id])}</span>
    </div>
  ))
  return (
    <div className="stack">
      <div className="grid stats">
        {pick('tcp.bulk.peak.max', fmtMbps, '吞吐峰值')}
        {pick('tcp.bulk.mbps.p50', fmtMbps, '吞吐中位数')}
        {pick('connect.success', (v) => fmtPct(v, 1), '建连成功率')}
        {pick('connect.tcp_ms.p95', fmtMs, 'TCP 建连 p95')}
        {pick('connect.tls_ms.p95', fmtMs, 'TLS 握手 p95')}
        {pick('hold.lifetime_max', (v) => `${(v / 1000).toFixed(0)} s`, '最长保持')}
        {pick('hy2.sustainable_mbps', fmtMbps, 'Hy2 可持续码率')}
        {pick('hy2.qos_onset_mbps', fmtMbps, '限速起点')}
        {pick('tcp.retrans', fmtPct, 'TCP 重传')}
      </div>
      <div className="row wrap">
        {Object.entries(r.scores).map(([model, score]) => (
          <Chip key={model} tone={scoreTone(score.score) || ''}>
            {model} {score.score === null ? '—' : Math.round(score.score)}
            {score.estimated ? '（估算）' : ''}
          </Chip>
        ))}
        {r.caveats.map((c) => (
          <Chip key={c} tone="warn">
            {c}
          </Chip>
        ))}
      </div>
      {r.steps.length > 0 ? (
        <table className="table">
          <thead>
            <tr>
              <th>阶梯</th>
              <th className="r">目标码率</th>
              <th className="r">丢包</th>
              <th className="r">抖动 p95</th>
              <th className="r">实际吞吐</th>
            </tr>
          </thead>
          <tbody>
            {r.steps.map((s) => (
              <tr key={s.index}>
                <td>#{s.index + 1}</td>
                <td className="r num">{fmtMbps(s.target_mbps)}</td>
                <td className="r num">{fmtPct(s.loss_pct)}</td>
                <td className="r num">{fmtMs(s.jitter_p95_ms)}</td>
                <td className="r num">{fmtMbps(s.delivered_mbps)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      ) : null}
    </div>
  )
}

export function Tests() {
  const [params, setParams] = useSearchParams()
  const ipVersion = ipVersionOf(params.get('ip_version'))
  const agents = useQuery(() => api.get<Page<AgentDto>>('/api/admin/agents'), [], 10_000)
  const probes = useQuery(() => api.get<Page<ProbeDto>>('/api/admin/probes'), [])
  const plans = useQuery(() => api.get<Page<PlanDto>>('/api/public/catalog/plans'), [])
  const { busy, run } = useAction()

  const active = (agents.data?.items ?? []).filter((a) => a.status === 'active')
  const agentId = params.get('agent') ?? active[0]?.id ?? ''
  const agent = active.find((a) => a.id === agentId)
  const connected = (agent?.probes ?? []).filter((p) => ipVersionOf(p.ip_version) === ipVersion)
  const probeId = params.get('probe') ?? connected[0]?.probe_id ?? ''
  const [planId, setPlanId] = useState('')
  const [selected, setSelected] = useState<string>()
  const line = agentId && probeId ? `${agentId}~${probeId}${ipVersion === 'ipv6' ? '~ipv6' : ''}` : ''

  useEffect(() => {
    if (!planId && plans.data?.items[0]) setPlanId(plans.data.items[0].id)
  }, [plans.data, planId])

  useEffect(() => { setSelected(undefined) }, [line])

  const tests = useQuery(() => (line ? api.get<Page<TestDto>>(`/api/admin/lines/${encodeURIComponent(line)}/tests`, { limit: 20 }) : Promise.resolve(undefined)), [line], 3000)
  const detail = useQuery(() => (selected ? api.get<TestDto>(`/api/public/tests/${selected}`) : Promise.resolve(undefined)), [selected, tests.data?.items[0]?.status], 3000)
  const probeName = (id: string) => probes.data?.items.find((p) => p.id === id)?.name ?? id
  const rawPlan = plans.data?.items.find((p) => p.id === planId)
  const plan = rawPlan ? translatePlan(rawPlan.id, rawPlan.title, rawPlan.description) : undefined

  const set = (patch: Record<string, string>) => {
    const next = new URLSearchParams(params)
    for (const [k, v] of Object.entries(patch)) next.set(k, v)
    setParams(next, { replace: true })
  }

  return (
    <>
      <header>
        <h1>按需测试</h1>
        <IpVersionPicker value={ipVersion} onChange={(v) => set({ ip_version: v })} />
        <span className="right">{agents.loading && !agents.data ? <Spinner /> : null}</span>
      </header>
      <ErrorNotice error={agents.error ?? plans.error ?? tests.error} />

      <div className="stack">
        <div className="card">
          <div className="card-title">发起测试</div>
          <p className="muted" style={{ marginBottom: 16 }}>
            测试会在选中的线路（一个 Agent 和一个连着它的 Probe）上跑，会占用链路带宽，请不要太频繁。
          </p>
          <div className="form-grid">
            <Field label="Agent">
              <select className="select" value={agentId} onChange={(e) => set({ agent: e.target.value, probe: '' })}>
                {active.map((a) => (
                  <option key={a.id} value={a.id}>
                    {a.name}
                    {a.online ? '' : '（离线）'}
                  </option>
                ))}
              </select>
            </Field>
            <Field label="Probe" hint={connected.length === 0 ? '这个 Agent 现在没有 Probe 连着，不能发起测试' : undefined}>
              <select className="select" value={probeId} onChange={(e) => set({ probe: e.target.value })} disabled={connected.length === 0}>
                {connected.map((p) => (
                  <option key={p.probe_id} value={p.probe_id}>
                    {probeName(p.probe_id)}
                  </option>
                ))}
              </select>
            </Field>
            <div className="wide">
              <Field label="方案" hint={plan?.description}>
                <select className="select" value={planId} onChange={(e) => setPlanId(e.target.value)}>
                  {(plans.data?.items ?? []).map((p) => (
                    <option key={p.id} value={p.id}>
                      {translatePlan(p.id, p.title, p.description).title}（{p.id}）
                    </option>
                  ))}
                </select>
              </Field>
            </div>
          </div>
          <div style={{ marginTop: 16 }}>
            <button
              type="button"
              className="btn primary"
              disabled={busy || !line || !planId || connected.length === 0}
              onClick={async () => {
                let started: TestDto | undefined
                const ok = await run(async () => {
                  started = await api.post<TestDto>(`/api/admin/lines/${encodeURIComponent(line)}/tests`, { plan: planId })
                }, '测试已开始')
                if (ok && started) setSelected(started.id)
                tests.reload()
              }}
            >
              <FlaskConical size={18} />
              开始测试
            </button>
          </div>
        </div>

        <div className="grid cols-2" style={{ alignItems: 'start' }}>
          <div className="card" style={{ padding: '16px 12px' }}>
            <div className="card-title" style={{ padding: '0 12px' }}>
              这条线路的测试
            </div>
            {(tests.data?.items ?? []).length === 0 ? (
              <Empty>{line ? '还没有测试' : '选择一条线路'}</Empty>
            ) : (
              <table className="table hover">
                <tbody>
                  {tests.data?.items.filter((t) => t.agent_id === agentId && t.probe_id === probeId && ipVersionOf(t.ip_version) === ipVersion).map((t) => (
                    <tr key={t.id} onClick={() => setSelected(t.id)} style={selected === t.id ? { background: 'var(--app-card-hover)' } : undefined}>
                      <td>
                        <Chip tone={STATUS[t.status]?.tone ?? ''}>{STATUS[t.status]?.label ?? t.status}</Chip>
                      </td>
                      <td style={{ fontWeight: 600 }}>{t.plan}</td>
                      <td className="muted">{fmtTime(t.requested_at)}</td>
                      <td className="r">
                        {ACTIVE.has(t.status) ? (
                          <button
                            type="button"
                            className="btn small danger"
                            onClick={async (e) => {
                              e.stopPropagation()
                              await run(() => api.post(`/api/admin/tests/${t.id}/cancel`), '已取消')
                              tests.reload()
                            }}
                          >
                            <Square size={14} />
                            取消
                          </button>
                        ) : null}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
          </div>
          <div className="card">
            <div className="card-title">结果</div>
            {detail.data && detail.data.id === selected && ipVersionOf(detail.data.ip_version) === ipVersion ? (
              <>
                <p className="faint" style={{ marginBottom: 12 }}>
                  {detail.data.plan} · {STATUS[detail.data.status]?.label ?? detail.data.status}
                  {detail.data.phase !== null ? ` · 阶段 ${detail.data.phase + 1} / ${detail.data.phases.length}` : ''}
                </p>
                <Result test={detail.data} />
              </>
            ) : (
              <Empty>选择左边的一条测试查看结果</Empty>
            )}
          </div>
        </div>
      </div>
    </>
  )
}
