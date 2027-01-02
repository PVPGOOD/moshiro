import { UpdateFailure } from './agents/UpdateFailure'
import { useEffect, useState, type FormEvent, type ReactNode } from 'react'
import { Link, useLocation, useNavigate } from 'react-router'
import { AnimatePresence, motion } from 'motion/react'
import { formatLocalTime } from './time'
import { api, errorMessage, type Member, type Role } from './api'
import { Badge, EmptyState, Icon, MetricSummaryCard, Modal, PaginationBar, SegmentedControl, SubNavLayout, type SubNavGroup } from './components'
import { pageMotion, stepMotion } from '@shared/motion'

export function SetupPage({ onInitialized }: { onInitialized: (member: Member) => void }) {
  const navigate = useNavigate()
  const [step, setStep] = useState<1 | 2>(1)
  const [claimCode, setClaimCode] = useState('')
  const [adminOrigin, setAdminOrigin] = useState('')
  const [displayOrigin, setDisplayOrigin] = useState('')
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [confirmPassword, setConfirmPassword] = useState('')
  const [email, setEmail] = useState('')
  const [pending, setPending] = useState(false)
  const [problem, setProblem] = useState('')

  const length = [...password].length
  const hasLetter = /\p{L}/u.test(password)
  const hasDigit = /\p{Nd}/u.test(password)
  const passwordValid = length >= 8 && hasLetter && hasDigit
  const confirmMismatch = confirmPassword.length > 0 && confirmPassword !== password

  function nextStep(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!claimCode.trim()) {
      setProblem('请输入认领码。')
      return
    }
    setProblem('')
    setStep(2)
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!passwordValid) {
      setProblem('密码至少 8 位，需包含字母和数字。')
      return
    }
    if (password !== confirmPassword) {
      setProblem('两次输入的密码不一致。')
      return
    }
    setProblem('')
    setPending(true)
    try {
      const admin = await api.initialize({
        claim_code: claimCode,
        username,
        email,
        password,
        admin_origin: adminOrigin,
        display_origin: displayOrigin,
      })
      onInitialized(admin)
      navigate('/overview', { replace: true })
    } catch (error) {
      const message = errorMessage(error)
      setProblem(message)
      if (message.includes('认领码') || message.includes('域名')) setStep(1)
    } finally {
      setPending(false)
    }
  }

  return (
    <motion.main className="auth-page" {...pageMotion}>
      <div className="auth-card setup-card">
        <div className="setup-header">
          <div className="wordmark">Moshiro</div>
          <span className="step-counter" aria-live="polite">{step} / 2</span>
        </div>
        <div className="step-bar" aria-hidden="true">
          <span data-active={step >= 1} />
          <span data-active={step >= 2} />
        </div>
        <h1>{step === 1 ? '验证管理员身份' : '创建管理员'}</h1>
        <AnimatePresence mode="wait">
          {step === 1 ? (
            <motion.form key="step-1" onSubmit={nextStep} {...stepMotion}>
              <p className="field-hint setup-lead">首次创建管理员时，请输入后端启动日志中的认领码（claim_code）。重启后请使用新码。</p>
              <label htmlFor="claim_code">认领码</label>
              <input id="claim_code" name="claim_code" className="mono-input" required autoComplete="off"
                placeholder="XXXX-XXXX-XXXX" value={claimCode}
                onChange={event => setClaimCode(event.target.value.toUpperCase())} />
              <details className="optional-section">
                <summary>公网域名（可选）</summary>
                <div className="optional-fields">
                  <p className="field-hint">留空默认仅同源，本地开发允许 127.0.0.1 与 localhost。</p>
                  <label htmlFor="admin_origin">管理端 Origin</label>
                  <input id="admin_origin" name="admin_origin" type="url" placeholder="https://admin.example.com"
                    value={adminOrigin} onChange={event => setAdminOrigin(event.target.value)} />
                  <label htmlFor="display_origin">展示端 Origin</label>
                  <input id="display_origin" name="display_origin" type="url" placeholder="https://status.example.com"
                    value={displayOrigin} onChange={event => setDisplayOrigin(event.target.value)} />
                </div>
              </details>
              {problem && <p className="error" role="alert">{problem}</p>}
              <button className="button primary" type="submit">下一步</button>
            </motion.form>
          ) : (
            <motion.form key="step-2" onSubmit={submit} {...stepMotion}>
              <p className="field-hint setup-lead">设置管理员账号并绑定邮箱。</p>
              <label htmlFor="username">用户名</label>
              <input id="username" name="username" autoComplete="username" required maxLength={32}
                pattern="[A-Za-z0-9_]{3,32}" value={username} onChange={event => setUsername(event.target.value)} />
              <label htmlFor="password">密码</label>
              <input id="password" name="password" type="password" required minLength={8} maxLength={128}
                autoComplete="new-password" aria-describedby="setup-password-hint"
                value={password} onChange={event => setPassword(event.target.value)} />
              <p className="field-hint" id="setup-password-hint" data-ok={passwordValid}>
                {passwordValid ? '密码符合要求。' : '至少 8 位，需包含字母和数字。'}
              </p>
              <label htmlFor="confirm_password">重复密码</label>
              <input id="confirm_password" name="confirm_password" type="password" required minLength={8} maxLength={128}
                autoComplete="new-password" aria-invalid={confirmMismatch || undefined}
                aria-describedby={confirmMismatch ? 'setup-confirm-hint' : undefined}
                value={confirmPassword} onChange={event => setConfirmPassword(event.target.value)} />
              {confirmMismatch && (
                <p className="field-hint" id="setup-confirm-hint" data-error="true">两次输入的密码不一致。</p>
              )}
              <label htmlFor="email">邮箱</label>
              <input id="email" name="email" type="email" autoComplete="email" required maxLength={254}
                value={email} onChange={event => setEmail(event.target.value)} />
              {problem && <p className="error" role="alert">{problem}</p>}
              <div className="setup-actions">
                <button className="button secondary" type="button" disabled={pending} onClick={() => {
                  setProblem('')
                  setStep(1)
                }}>上一步</button>
                <button className="button primary" type="submit" disabled={pending}>
                  {pending ? '初始化中…' : '完成初始化'}
                </button>
              </div>
            </motion.form>
          )}
        </AnimatePresence>
      </div>
    </motion.main>
  )
}

export function AuthPage({ register, member, onSession }: {
  register: boolean
  member: Member | null
  onSession: (member: Member | null) => void
}) {
  const navigate = useNavigate()
  const location = useLocation()
  const [pending, setPending] = useState(false)
  const [problem, setProblem] = useState('')

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    const credentials = { username: String(form.get('username')), password: String(form.get('password')) }
    setProblem('')
    setPending(true)
    try {
      if (register) {
        await api.register(credentials)
        navigate('/login', { replace: true, state: { registered: true } })
      } else {
        const next = await api.login({ ...credentials, remember: form.get('remember') === 'on' })
        onSession(next)
        if (next.role === 'admin') navigate('/overview', { replace: true })
      }
    } catch (error) {
      setProblem(errorMessage(error))
    } finally {
      setPending(false)
    }
  }

  async function switchAccount() {
    setProblem('')
    try {
      await api.logout()
      onSession(null)
    } catch (error) {
      setProblem(errorMessage(error))
    }
  }

  return (
    <motion.main className="auth-page" {...pageMotion}>
      <div className="auth-card">
        <div className="wordmark">Moshiro</div>
        <h1>{register ? '注册账号' : '登录管理后台'}</h1>
        <p className="auth-subtitle">{register ? '注册后默认为只读用户。' : '使用管理员账号进入控制台。'}</p>
        {member?.role === 'viewer' && !register ? (
          <div className="auth-message">
            <p>此账号没有管理权限。</p>
            {problem && <p className="error" role="alert">{problem}</p>}
            <button type="button" className="button secondary" onClick={switchAccount}>切换账号</button>
          </div>
        ) : (
          <>
            {!register && location.state?.registered && <p className="notice" role="status">账号已创建。</p>}
            <form onSubmit={submit}>
              <label htmlFor="username">用户名</label>
              <input id="username" name="username" autoComplete="username" required maxLength={32}
                pattern={register ? '[A-Za-z0-9_]{3,32}' : undefined} />
              <label htmlFor="password">密码</label>
              <input id="password" name="password" type="password" required maxLength={128}
                autoComplete={register ? 'new-password' : 'current-password'}
                minLength={register ? 8 : undefined} aria-describedby={register ? 'signup-hint' : undefined} />
              {register && <p className="field-hint" id="signup-hint">至少 8 位，需包含字母和数字。</p>}
              {!register && (
                <label className="remember-field">
                  <input type="checkbox" name="remember" />
                  <span>记住登录状态（14 天）</span>
                </label>
              )}
              {problem && <p className="error" role="alert">{problem}</p>}
              <button className="button primary" type="submit" disabled={pending}>
                {pending ? (register ? '注册中…' : '登录中…') : (register ? '注册' : '登录')}
              </button>
            </form>
            <div className="auth-foot">
              <Link className="auth-link" to={register ? '/login' : '/register'}>
                {register ? '已有账号？返回登录' : '没有账号？注册账号'}
              </Link>
            </div>
          </>
        )}
      </div>
    </motion.main>
  )
}

function useData<T>(load: (signal: AbortSignal) => Promise<T>) {
  const [data, setData] = useState<T | null>(null)
  const [problem, setProblem] = useState('')
  const [attempt, setAttempt] = useState(0)

  useEffect(() => {
    const controller = new AbortController()
    load(controller.signal).then(setData).catch(error => {
      if (!controller.signal.aborted) setProblem(errorMessage(error))
    })
    return () => controller.abort()
  }, [load, attempt])

  function retry() {
    setProblem('')
    setAttempt(value => value + 1)
  }

  return { data, setData, problem, retry }
}

function DataState({ problem, retry }: { problem: string; retry: () => void }) {
  return problem ? (
    <div className="data-state" role="alert">
      <p>{problem}</p>
      <button className="button secondary" type="button" onClick={retry}>重试</button>
    </div>
  ) : <p className="data-state" role="status">加载中…</p>
}

function Page({ title, children }: { title: string; children: ReactNode }) {
  return <><h1 className="page-title">{title}</h1>{children}</>
}

export function OverviewPage() {
  const { data, problem, retry } = useData(api.overview)
  const [busy, setBusy] = useState(false)
  const [notice, setNotice] = useState('')
  const [actionErr, setActionErr] = useState('')
  const origins = data ? [data.system.admin_origin, data.system.display_origin].filter(Boolean).join(' · ') : ''
  const stateTone = data?.system.state === 'healthy' ? 'success' : data?.system.state === 'degraded' ? 'danger' : 'warning'

  async function triggerAllUpdates() {
    setBusy(true)
    setNotice('')
    setActionErr('')
    try {
      const res = await api.triggerAllAgentUpdates()
      setNotice(`已向 ${res.dispatched.length} 个在线节点下发更新检查指令${res.skipped?.length ? `，跳过 ${res.skipped.length} 个离线/未就绪节点` : ''}。`)
      window.setTimeout(() => retry(), 1500)
    } catch (err) {
      setActionErr(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Page title="概览">
      {data ? (
        <div className="ui-stack">
          <MetricSummaryCard
            label="系统状态"
            value={data.system.state_label ?? data.system.state}
            badge={<Badge tone={stateTone}>{data.system.state}</Badge>}
            metrics={[
              { label: '在线节点', value: `${data.agents.online} / ${data.agents.total}` },
              { label: 'QUIC 就绪', value: data.agents.quic_ready_count },
              { label: '双栈公网', value: data.agents.dual_stack_count },
              { label: '用户 / 管理员', value: `${data.members} / ${data.admins}` },
              { label: '审计事件', value: data.events },
            ]}
            footnote={origins || '可通过左侧菜单管理节点、流量、审计、API Key 与系统设置。'}
          />

          <div className="ui-section-head">
            <div>
              <h2>节点运行概览</h2>
              <p className="ui-section-desc">
                实时汇总各节点上报的公网 IPv4 / IPv6、当前运行 Tag、QUIC 状态与配置同步回执
                {data.agents.latest_release_tag ? `（当前基准版本 ${data.agents.latest_release_tag}）` : ''}。
              </p>
            </div>
            <div className="row-actions">
              <button type="button" className="button secondary" disabled={busy || data.agents.online === 0} onClick={() => void triggerAllUpdates()}>
                {busy ? '下发中…' : '全部检查更新'}
              </button>
              <Link className="button secondary" to="/agents#diag">路由追踪 / Ping</Link>
              <Link className="button primary" to="/agents">管理节点</Link>
            </div>
          </div>

          {notice && <p className="notice" role="status">{notice}</p>}
          {actionErr && <p className="error" role="alert">{actionErr}</p>}

          <div className="ui-table-card">
            <div className="traffic-table-wrap">
              <table className="traffic-table node-table" aria-label="节点运行概览">
                <thead>
                  <tr>
                    <th>节点</th>
                    <th>状态</th>
                    <th>上报 IPv4 / IPv6</th>
                    <th>运行 Tag</th>
                    <th>QUIC 状态</th>
                    <th>配置同步</th>
                  </tr>
                </thead>
                {data.agents.nodes.length > 0 && (
                  <tbody>
                    {data.agents.nodes.map(node => (
                      <tr key={node.id}>
                        <td>
                          <div className="node-cell-title">
                            <strong>{node.name}</strong>
                            {node.region && <small className="traffic-muted">{node.region}</small>}
                          </div>
                          {(node.os || node.arch) && (
                            <div className="node-cell-sub">
                              {[node.os, node.arch, `:${node.probe_port}`].filter(Boolean).join(' · ')}
                            </div>
                          )}
                        </td>
                        <td>
                          <div className="node-badge-line">
                            <Badge tone={node.state_tone}>{node.state_label}</Badge>
                            <Badge tone={node.work_state_tone}>{node.work_state_label}</Badge>
                          </div>
                          {node.last_error && <div className="node-cell-sub">{node.last_error}</div>}
                        </td>
                        <td>
                          <div className="node-ip-stack">
                            <div className="node-ip-row">
                              <span className="node-ip-tag">v4</span>
                              {node.public_ipv4 ? <code className="node-ip-code" title={node.public_ipv4}>{node.public_ipv4}</code> : <span className="traffic-muted">—</span>}
                            </div>
                            <div className="node-ip-row">
                              <span className="node-ip-tag">v6</span>
                              {node.public_ipv6 ? <code className="node-ip-code" title={node.public_ipv6}>{node.public_ipv6}</code> : <span className="traffic-muted">—</span>}
                            </div>
                          </div>
                        </td>
                        <td className="traffic-nowrap">
                          <div className="node-badge-line">
                            <code>{node.version || '—'}</code>
                            {node.update_available && <Badge tone="warning">可更新</Badge>}
                            {node.update_state && node.update_state !== 'idle' && (
                              <Badge tone={node.update_state_tone}>{node.update_state_label}</Badge>
                            )}
                          </div>
                          <div className="node-cell-sub">
                            {node.commit ? node.commit.slice(0, 7) : '—'} · {node.auto_update ? (node.update_channel === 'pinned' ? '锁定版本' : '静默更新') : '手动更新'}
                          </div>
                        <UpdateFailure node={node} />
                        </td>
                        <td className="traffic-nowrap">
                          <div className="node-badge-line">
                            <Badge tone={node.quic_status_tone}>{node.quic_status_label}</Badge>
                            {node.quic_alpn && <code style={{ fontSize: '0.73rem' }}>{node.quic_alpn}</code>}
                          </div>
                          {node.quic_summary && node.quic_summary.runs > 0 ? (
                            <div className="node-cell-sub">
                              24h {node.quic_summary.success_rate.toFixed(0)}% · RTT {node.quic_summary.avg_rtt_ms ?? 0}ms
                              {node.quic_summary.pmtu_1200_ok !== undefined && (node.quic_summary.pmtu_1200_ok ? ' · 1200B✓' : ' · 1200B✗')}
                            </div>
                          ) : node.quic_error ? (
                            <div className="node-cell-sub">{node.quic_error}</div>
                          ) : null}
                        </td>
                        <td className="traffic-nowrap">
                          <div className="node-badge-line">
                            <Badge tone={node.config_sync_tone}>{node.config_sync_label}</Badge>
                            <code style={{ fontSize: '0.73rem' }}>v{node.config_applied_version}/v{node.config_version}</code>
                          </div>
                          {node.config_sync_error && <div className="node-cell-sub">{node.config_sync_error}</div>}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                )}
              </table>
            </div>
            {data.agents.nodes.length === 0 && (
              <EmptyState title="尚未接入节点" description="前往「节点」页面创建节点并使用一键脚本接入后，可在此查看公网 IP、运行 Tag 与 QUIC 状态。" />
            )}
          </div>
        </div>
      ) : <DataState problem={problem} retry={retry} />}
    </Page>
  )
}

const dateTime = new Intl.DateTimeFormat('zh-CN', { dateStyle: 'medium', timeStyle: 'short', hourCycle: 'h23' })

type AuditSection = 'all' | 'sensitive' | 'members' | 'system'

const auditSections: { id: AuditSection; label: string }[] = [
  { id: 'all', label: '全部记录' },
  { id: 'sensitive', label: '敏感拦截' },
  { id: 'members', label: '成员与权限' },
  { id: 'system', label: '系统与更新' },
]

function initialAuditSection(): AuditSection {
  const hash = window.location.hash.replace('#', '')
  if (hash === 'sensitive' || hash === 'members' || hash === 'system') return hash
  return 'all'
}

function shortTime(iso: string) {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const mm = String(d.getMonth() + 1).padStart(2, '0')
  const dd = String(d.getDate()).padStart(2, '0')
  const hh = String(d.getHours()).padStart(2, '0')
  const mi = String(d.getMinutes()).padStart(2, '0')
  const ss = String(d.getSeconds()).padStart(2, '0')
  return `${mm}-${dd} ${hh}:${mi}:${ss}`
}

function matchAuditSection(action: string, section: AuditSection) {
  if (section === 'all') return true
  if (section === 'sensitive') return action === 'sensitive_request_blocked' || action === 'login_failed' || action === 'register_failed'
  if (section === 'members') return action.includes('member') || action.includes('role') || action.includes('password') || action.includes('profile') || action === 'login' || action === 'login_failed' || action === 'registered' || action === 'register_failed'
  if (section === 'system') return action.includes('update') || action.includes('agent') || action.includes('init') || action.includes('notify')
  return true
}

const auditRanges: { code: string; label: string; ms: number }[] = [
  { code: '', label: '全部', ms: 0 },
  { code: '1h', label: '1 小时', ms: 3600 * 1000 },
  { code: '24h', label: '24 小时', ms: 86400 * 1000 },
  { code: '7d', label: '7 天', ms: 7 * 86400 * 1000 },
  { code: '30d', label: '30 天', ms: 30 * 86400 * 1000 },
]

const auditNavGroups: readonly SubNavGroup<AuditSection>[] = [
  { items: auditSections.map(s => ({ id: s.id, label: s.label })) },
]

export function AuditPage() {
  const { data, setData, problem, retry } = useData(api.audit)
  const [section, setSection] = useState<AuditSection>(initialAuditSection)
  const [range, setRange] = useState('')
  const [cursorStack, setCursorStack] = useState<Array<number | undefined>>([undefined])
  const [pageIndex, setPageIndex] = useState(0)
  const [pending, setPending] = useState(false)
  const [nextError, setNextError] = useState('')
  const [selectedEvent, setSelectedEvent] = useState<(NonNullable<typeof data>['events'])[number] | null>(null)

  function selectSection(next: AuditSection) {
    setSection(next)
    const target = next === 'all' ? window.location.pathname : `${window.location.pathname}#${next}`
    window.history.replaceState(null, '', target)
  }

  async function goToPage(index: number, cursor: number | undefined) {
    setPending(true)
    setNextError('')
    try {
      const next = await api.audit(undefined, cursor)
      setData(next)
      setPageIndex(index)
      setCursorStack(prev => {
        const copy = prev.slice(0, index + 1)
        copy[index] = cursor
        return copy
      })
    } catch (error) {
      setNextError(errorMessage(error))
    } finally {
      setPending(false)
    }
  }

  function refresh() {
    setCursorStack([undefined])
    setPageIndex(0)
    setNextError('')
    retry()
  }

  const activeRange = auditRanges.find(item => item.code === range)
  const cutoff = activeRange && activeRange.ms > 0 ? Date.now() - activeRange.ms : 0
  const events = data ? data.events.filter(event => {
    if (!matchAuditSection(event.action, section)) return false
    if (cutoff > 0 && new Date(event.created_at).getTime() < cutoff) return false
    return true
  }) : []
  const nextCursor = data?.next_before
  const hasPrev = pageIndex > 0
  const hasNext = nextCursor !== undefined

  return (
    <>
      <div className="traffic-head">
        <h1 className="page-title">审计</h1>
        <div className="traffic-controls">
          <SegmentedControl
            ariaLabel="时间范围"
            options={auditRanges.map(item => ({ value: item.code, label: item.label }))}
            value={range}
            onChange={setRange}
          />
          {data && <span className="traffic-muted">第 {pageIndex + 1} 页 · {events.length} 条</span>}
          <button type="button" className="button secondary is-icon" aria-label="刷新审计" title="刷新" disabled={pending} onClick={refresh}>
            <Icon name="refresh" size={16} />
          </button>
        </div>
      </div>
      <SubNavLayout
        ariaLabel="审计导航"
        groups={auditNavGroups}
        activeId={section}
        onSelect={selectSection}
      >
        {!data ? <DataState problem={problem} retry={refresh} /> : (
          <div className="ui-table-card">
            <div className="traffic-table-wrap">
              <table className="traffic-table" aria-label="审计记录">
                <thead>
                  <tr>
                    <th>时间</th>
                    <th>操作</th>
                    <th>操作者</th>
                    <th>目标 / 详情</th>
                    <th className="is-num">来源 IP</th>
                  </tr>
                </thead>
                {events.length > 0 && (
                  <tbody>{events.map(event => {
                    const summaryText = [event.target, event.detail].filter(Boolean).join(' · ')
                    return (
                      <tr
                        key={event.id}
                        className="audit-row-click"
                        tabIndex={0}
                        onClick={() => setSelectedEvent(event)}
                        onKeyDown={e => {
                          if (e.key === 'Enter' || e.key === ' ') {
                            e.preventDefault()
                            setSelectedEvent(event)
                          }
                        }}
                      >
                        <td className="traffic-nowrap"><time dateTime={event.created_at} title={formatLocalTime(event.created_at)}>{shortTime(event.created_at)}</time></td>
                        <td className="traffic-nowrap">
                          <Badge tone={event.action_tone ?? 'info'}>{event.action_label ?? event.action}</Badge>
                        </td>
                        <td className="traffic-nowrap">{event.actor || '系统'}</td>
                        <td className="audit-summary-cell" title={summaryText || undefined}>
                          {event.target ? <code>{event.target}</code> : null}
                          {event.target && event.detail ? <span className="traffic-muted"> · </span> : null}
                          {event.detail ? <span className="traffic-muted">{event.detail}</span> : null}
                          {!event.target && !event.detail ? '—' : null}
                        </td>
                        <td className="is-num traffic-nowrap">{event.ip ? <code>{event.ip}</code> : '—'}</td>
                      </tr>
                    )
                  })}</tbody>
                )}
              </table>
            </div>
            {events.length === 0 && (
              <EmptyState title="暂无审计记录" description="当前筛选条件与时间范围内没有匹配记录。" />
            )}
          </div>
        )}
        {data && (
          <>
            {nextError && <p className="error" role="alert" style={{ marginBlockEnd: 0 }}>{nextError}</p>}
            <PaginationBar
              summary={`第 ${pageIndex + 1} 页 · 当前显示 ${events.length} 条`}
              hasPrev={hasPrev}
              hasNext={hasNext}
              disabled={pending}
              onPrev={() => void goToPage(pageIndex - 1, cursorStack[pageIndex - 1])}
              onNext={() => void goToPage(pageIndex + 1, nextCursor)}
            />
          </>
        )}
      </SubNavLayout>
      <Modal
        open={selectedEvent !== null}
        title="审计详情"
        onClose={() => setSelectedEvent(null)}
      >
        {selectedEvent && (
          <dl className="modal-meta">
            <div><dt>时间</dt><dd><time dateTime={selectedEvent.created_at}>{formatLocalTime(selectedEvent.created_at)}</time></dd></div>
            <div><dt>操作</dt><dd><Badge tone={selectedEvent.action_tone ?? 'info'}>{selectedEvent.action_label ?? selectedEvent.action}</Badge></dd></div>
            <div><dt>操作者</dt><dd>{selectedEvent.actor || '系统'}</dd></div>
            <div><dt>目标</dt><dd>{selectedEvent.target ? <code>{selectedEvent.target}</code> : '—'}</dd></div>
            <div><dt>详情</dt><dd>{selectedEvent.detail || '—'}</dd></div>
            <div><dt>来源 IP</dt><dd>{selectedEvent.ip ? <code>{selectedEvent.ip}</code> : '—'}</dd></div>
            <div><dt>User-Agent</dt><dd className="traffic-detail-uas">{selectedEvent.ua || '—'}</dd></div>
            <div><dt>请求 ID</dt><dd>{selectedEvent.request_id ? <code>{selectedEvent.request_id}</code> : '—'}</dd></div>
          </dl>
        )}
      </Modal>
    </>
  )
}

export function UsersPage({ currentId }: { currentId: number }) {
  const { data, setData, problem, retry } = useData(api.members)
  const [busy, setBusy] = useState(false)
  const [createOpen, setCreateOpen] = useState(false)
  const [managing, setManaging] = useState<Member | null>(null)
  const [roleDraft, setRoleDraft] = useState<Role>('viewer')
  const [deleting, setDeleting] = useState<Member | null>(null)
  const [message, setMessage] = useState('')
  const [modalError, setModalError] = useState('')

  function openManage(member: Member) {
    setModalError('')
    setRoleDraft(member.role)
    setManaging(member)
  }

  function openDelete(member: Member) {
    setModalError('')
    setManaging(null)
    setDeleting(member)
  }

  async function create(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    setBusy(true)
    setMessage('')
    setModalError('')
    try {
      const created = await api.createMember({
        username: String(form.get('username')),
        email: String(form.get('email') ?? ''),
        password: String(form.get('password')),
        role: String(form.get('role')) === 'admin' ? 'admin' : 'viewer',
      })
      setData(previous => previous ? [...previous, created] : [created])
      setMessage(`已新增用户 ${created.username}（${created.role_label ?? created.role}）。`)
      setCreateOpen(false)
    } catch (error) {
      setModalError(errorMessage(error))
    } finally {
      setBusy(false)
    }
  }

  async function saveRole(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!managing) return
    setBusy(true)
    setMessage('')
    setModalError('')
    try {
      const changed = await api.changeRole(managing.id, roleDraft)
      setData(previous => previous?.map(row => row.id === changed.id ? changed : row) ?? null)
      setMessage(`${changed.username}已设为${changed.role_label ?? changed.role}。`)
      setManaging(null)
    } catch (error) {
      setModalError(errorMessage(error))
    } finally {
      setBusy(false)
    }
  }

  async function remove() {
    if (!deleting) return
    setBusy(true)
    setMessage('')
    setModalError('')
    try {
      await api.deleteMember(deleting.id)
      setData(previous => previous?.filter(row => row.id !== deleting.id) ?? null)
      setMessage(`已删除用户 ${deleting.username}。`)
      setDeleting(null)
    } catch (error) {
      setModalError(errorMessage(error))
    } finally {
      setBusy(false)
    }
  }

  return (
    <>
      <div className="ui-section-head">
        <div>
          <h2>用户管理</h2>
          <p className="ui-section-desc">管理系统成员账号与访问权限。</p>
        </div>
        <button type="button" className="button primary" onClick={() => {
          setModalError('')
          setCreateOpen(true)
        }}>
          <Icon name="plus" size={16} />
          <span>新增用户</span>
        </button>
      </div>
      {message && <p className="notice" role="status">{message}</p>}
      {!data ? <DataState problem={problem} retry={retry} /> : (
        <>
          <div className="ui-table-card">
            <div className="traffic-table-wrap">
              <table className="traffic-table" aria-label="用户列表">
                <thead><tr><th>用户名</th><th>邮箱</th><th>角色</th><th>注册时间</th><th className="is-num">操作</th></tr></thead>
                <tbody>{data.map(member => (
                  <tr key={member.id}>
                    <td>{member.username}{member.id === currentId && <small className="traffic-muted" style={{ marginInlineStart: '0.45rem' }}>当前</small>}</td>
                    <td>{member.email ? <>{member.email}{!member.email_verified && <small className="traffic-muted" style={{ marginInlineStart: '0.45rem' }}>待验证</small>}</> : '—'}</td>
                    <td><Badge tone={member.role === 'admin' ? 'neutral' : 'info'}>{member.role_label ?? member.role}</Badge></td>
                    <td className="traffic-nowrap"><time dateTime={member.created_at}>{dateTime.format(new Date(member.created_at))}</time></td>
                    <td className="is-num">{member.id !== currentId && (
                      <div className="row-actions" style={{ justifyContent: 'flex-end' }}>
                        <button type="button" className="button secondary"
                          aria-label={`管理 ${member.username}`}
                          onClick={() => openManage(member)}>管理</button>
                        <button type="button" className="button danger-ghost is-icon"
                          aria-label={`删除 ${member.username}`}
                          title={`删除 ${member.username}`}
                          onClick={() => openDelete(member)}>
                          <Icon name="delete" size={16} />
                        </button>
                      </div>
                    )}</td>
                  </tr>
                ))}</tbody>
              </table>
            </div>
          </div>
          <div className="ui-table-foot">
            <span>共 {data.length} 位用户</span>
          </div>
        </>
      )}

      <Modal open={createOpen} title="新增用户" onClose={() => { if (!busy) setCreateOpen(false) }}>
        <form className="modal-form" onSubmit={create}>
          <label>
            <span>用户名</span>
            <input name="username" required maxLength={32} pattern="[A-Za-z0-9_]{3,32}" autoComplete="off" />
          </label>
          <label>
            <span>邮箱（可选）</span>
            <input name="email" type="email" maxLength={254} autoComplete="off" />
          </label>
          <label>
            <span>初始密码</span>
            <input name="password" type="password" required minLength={8} maxLength={128}
              placeholder="至少 8 位字母+数字" autoComplete="new-password" />
          </label>
          <label>
            <span>角色</span>
            <select name="role" defaultValue="viewer">
              <option value="viewer">只读</option>
              <option value="admin">管理员</option>
            </select>
          </label>
          {modalError && <p className="error" role="alert">{modalError}</p>}
          <div className="modal-actions">
            <button type="button" className="button secondary" disabled={busy} onClick={() => setCreateOpen(false)}>取消</button>
            <button type="submit" className="button primary" disabled={busy}>{busy ? '创建中…' : '创建用户'}</button>
          </div>
        </form>
      </Modal>

      <Modal open={managing !== null} title="管理用户" onClose={() => { if (!busy) setManaging(null) }}>
        {managing && (
          <>
            <dl className="modal-meta">
              <div><dt>用户名</dt><dd>{managing.username}</dd></div>
              <div><dt>邮箱</dt><dd>{managing.email || '—'}</dd></div>
              <div><dt>注册时间</dt><dd>{dateTime.format(new Date(managing.created_at))}</dd></div>
            </dl>
            <form className="modal-form" onSubmit={saveRole}>
              <label>
                <span>角色权限</span>
                <select value={roleDraft} onChange={event => setRoleDraft(event.target.value === 'admin' ? 'admin' : 'viewer')}>
                  <option value="viewer">只读</option>
                  <option value="admin">管理员</option>
                </select>
              </label>
              {modalError && <p className="error" role="alert">{modalError}</p>}
              <div className="modal-actions">
                <button type="button" className="button secondary" disabled={busy} onClick={() => setManaging(null)}>取消</button>
                <button type="submit" className="button primary" disabled={busy || roleDraft === managing.role}>
                  {busy ? '保存中…' : '保存变更'}
                </button>
              </div>
            </form>
            <div className="modal-danger-zone">
              <span>删除此账号并立即使其下线</span>
              <button type="button" className="button danger-ghost" disabled={busy} onClick={() => openDelete(managing)}>删除用户</button>
            </div>
          </>
        )}
      </Modal>

      <Modal open={deleting !== null} title="删除用户" onClose={() => { if (!busy) setDeleting(null) }}>
        {deleting && (
          <>
            <p className="modal-copy">
              确认删除用户 <strong>{deleting.username}</strong>？此操作会立即撤销其登录会话且不可恢复。
            </p>
            {modalError && <p className="error" role="alert">{modalError}</p>}
            <div className="modal-actions">
              <button type="button" className="button secondary" disabled={busy} onClick={() => setDeleting(null)}>取消</button>
              <button type="button" className="button danger" disabled={busy} onClick={() => void remove()}>
                {busy ? '删除中…' : '确认删除'}
              </button>
            </div>
          </>
        )}
      </Modal>
    </>
  )
}
