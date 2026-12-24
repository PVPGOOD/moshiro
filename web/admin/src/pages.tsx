import { useEffect, useState, type FormEvent, type ReactNode } from 'react'
import { Link, useLocation, useNavigate } from 'react-router'
import { motion } from 'motion/react'
import { api, errorMessage, type AuditEvent, type Member, type Role } from './api'

export const pageMotion = {
  initial: { opacity: 0, y: 7 },
  animate: { opacity: 1, y: 0 },
  exit: { opacity: 0, y: -5 },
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
        const next = await api.login(credentials)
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
                minLength={register ? 15 : undefined} aria-describedby={register ? 'signup-hint' : undefined} />
              {register && <p className="field-hint" id="signup-hint">至少 15 个字符。注册后默认为只读用户。</p>}
              {problem && <p className="error" role="alert">{problem}</p>}
              <button className="button primary" type="submit" disabled={pending}>
                {pending ? (register ? '注册中…' : '登录中…') : (register ? '注册' : '登录')}
              </button>
            </form>
            <Link className="auth-link" to={register ? '/login' : '/register'}>
              {register ? '返回登录' : '注册账号'}
            </Link>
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
  return (
    <Page title="概览">
      {data ? (
        <dl className="metrics">
          <div><dt>用户</dt><dd>{data.members}</dd></div>
          <div><dt>管理员</dt><dd>{data.admins}</dd></div>
          <div><dt>审计事件</dt><dd>{data.events}</dd></div>
        </dl>
      ) : <DataState problem={problem} retry={retry} />}
    </Page>
  )
}

const dateTime = new Intl.DateTimeFormat('zh-CN', { dateStyle: 'medium', timeStyle: 'short', hourCycle: 'h23' })
const auditTime = new Intl.DateTimeFormat('zh-CN', { dateStyle: 'short', timeStyle: 'medium', hourCycle: 'h23' })
const roles: Record<Role, string> = { admin: '管理员', viewer: '只读' }
const actions: Record<string, string> = { registered: '注册账号', login: '登录', role_changed: '变更角色' }

export function AuditPage() {
  const { data, setData, problem, retry } = useData(api.audit)
  const [pending, setPending] = useState(false)
  const [nextError, setNextError] = useState('')

  async function loadMore(before: number) {
    setPending(true)
    setNextError('')
    try {
      const next = await api.audit(undefined, before)
      setData(previous => previous && { ...next, events: [...previous.events, ...next.events] })
    } catch (error) {
      setNextError(errorMessage(error))
    } finally {
      setPending(false)
    }
  }

  const before = data?.next_before
  return (
    <Page title="审计">
      {!data ? <DataState problem={problem} retry={retry} /> : data.events.length ? (
        <div className="table-box">
          <table aria-label="审计记录">
            <thead><tr><th>操作</th><th>操作者</th><th>目标</th><th>时间</th><th>请求 ID</th></tr></thead>
            <tbody>{data.events.map(event => (
              <tr key={event.id}>
                <td>{auditSummary(event)}</td>
                <td>{event.actor || '系统'}</td>
                <td>{event.target || '—'}</td>
                <td><time dateTime={event.created_at}>{auditTime.format(new Date(event.created_at))}</time></td>
                <td>{event.request_id ? <code>{event.request_id}</code> : '—'}</td>
              </tr>
            ))}</tbody>
          </table>
        </div>
      ) : <p className="data-state">暂无审计记录。</p>}
      {before !== undefined && <div className="audit-pagination">
        {nextError && <p className="error" role="alert">{nextError}</p>}
        <button className="button secondary" type="button" disabled={pending}
          onClick={() => void loadMore(before)}>{pending ? '加载中…' : '加载更早记录'}</button>
      </div>}
    </Page>
  )
}

function auditSummary(event: AuditEvent) {
  if (event.action === 'role_changed') return `设为${roles[event.detail as Role] ?? event.detail}`
  return actions[event.action] ?? event.action
}

export function UsersPage({ currentId }: { currentId: number }) {
  const { data, setData, problem, retry } = useData(api.members)
  const [saving, setSaving] = useState<number | null>(null)
  const [message, setMessage] = useState('')
  const [changeError, setChangeError] = useState('')

  async function update(member: Member) {
    setSaving(member.id)
    setMessage('')
    setChangeError('')
    try {
      const changed = await api.changeRole(member.id, member.role === 'admin' ? 'viewer' : 'admin')
      setData(previous => previous?.map(row => row.id === changed.id ? changed : row) ?? null)
      setMessage(`${changed.username}已设为${roles[changed.role]}。`)
    } catch (error) {
      setChangeError(errorMessage(error))
    } finally {
      setSaving(null)
    }
  }

  return (
    <Page title="用户">
      {message && <p className="notice" role="status">{message}</p>}
      {changeError && <p className="error" role="alert">{changeError}</p>}
      {!data ? <DataState problem={problem} retry={retry} /> : (
        <div className="table-box">
          <table aria-label="用户列表">
            <thead><tr><th>用户名</th><th>角色</th><th>注册时间</th><th>操作</th></tr></thead>
            <tbody>{data.map(member => (
              <tr key={member.id}>
                <td>{member.username}{member.id === currentId && <small>当前账号</small>}</td>
                <td><span className="role">{roles[member.role]}</span></td>
                <td><time dateTime={member.created_at}>{dateTime.format(new Date(member.created_at))}</time></td>
                <td>{member.id !== currentId && (
                  <button type="button" className="button secondary" disabled={saving !== null}
                    aria-label={`${member.username}：${member.role === 'admin' ? '设为只读' : '设为管理员'}`}
                    onClick={() => void update(member)}>
                    {saving === member.id ? '保存中…' : (member.role === 'admin' ? '设为只读' : '设为管理员')}
                  </button>
                )}</td>
              </tr>
            ))}</tbody>
          </table>
        </div>
      )}
    </Page>
  )
}
