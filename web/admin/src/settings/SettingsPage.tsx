import { useEffect, useState, type FormEvent } from 'react'
import { api, errorMessage, type Member, type NotifyConfigView } from '../api'
import { ProfilePage } from '../ProfilePage'
import { UsersPage } from '../pages'
import { VersionSection } from '../about/VersionSection'
import { UpdateSection } from '../about/UpdateSection'
import { UpdateOverlay } from '../about/UpdateOverlay'
import { useUpdateController } from '../about/useUpdateController'
import { AppearanceSection } from './AppearanceSection'
import { SubNavLayout, type SubNavGroup } from '../components'

type Tab = 'profile' | 'users' | 'notify-config' | 'notify-events' | 'appearance' | 'version' | 'update'

const VALID_TABS = new Set<Tab>(['profile', 'users', 'notify-config', 'notify-events', 'appearance', 'version', 'update'])

const SETTINGS_NAV: readonly SubNavGroup<Tab>[] = [
  {
    label: '账号与权限',
    items: [
      { id: 'profile', label: '个人资料' },
      { id: 'users', label: '用户管理' },
    ],
  },
  {
    label: '通知',
    items: [
      { id: 'notify-config', label: '通知配置' },
      { id: 'notify-events', label: '通知订阅' },
    ],
  },
  {
    label: '系统',
    items: [
      { id: 'appearance', label: '外观' },
      { id: 'version', label: '版本与环境' },
      { id: 'update', label: '更新与回滚' },
    ],
  },
]

function initialTab(): Tab {
  const hash = window.location.hash.replace('#', '') as Tab
  return VALID_TABS.has(hash) ? hash : 'profile'
}

export function SettingsPage({ member, onMemberUpdate }: {
  member: Member
  onMemberUpdate: (next: Member) => void
}) {
  const [tab, setTab] = useState<Tab>(initialTab)

  function selectTab(next: Tab) {
    setTab(next)
    window.history.replaceState(null, '', `${window.location.pathname}#${next}`)
  }

  useEffect(() => {
    function onHashChange() {
      const next = window.location.hash.replace('#', '') as Tab
      if (VALID_TABS.has(next)) setTab(next)
    }
    window.addEventListener('hashchange', onHashChange)
    return () => window.removeEventListener('hashchange', onHashChange)
  }, [])

  return (
    <>
      <h1 className="page-title">设置</h1>
      <SubNavLayout
        ariaLabel="设置导航"
        groups={SETTINGS_NAV}
        activeId={tab}
        onSelect={selectTab}
        contentClassName="settings-content-embed"
      >
        {tab === 'profile' && <ProfilePage member={member} onMemberUpdate={onMemberUpdate} />}
        {tab === 'users' && <UsersPage currentId={member.id} />}
        {(tab === 'notify-config' || tab === 'notify-events') && <NotifyTab mode={tab === 'notify-config' ? 'config' : 'events'} />}
        {tab === 'appearance' && <AppearanceSection />}
        {(tab === 'version' || tab === 'update') && <SystemTab section={tab} />}
      </SubNavLayout>
    </>
  )
}

function NotifyTab({ mode }: { mode: 'config' | 'events' }) {
  const [data, setData] = useState<NotifyConfigView | null>(null)
  const [enabled, setEnabled] = useState(false)
  const [provider, setProvider] = useState('generic')
  const [url, setUrl] = useState('')
  const [secret, setSecret] = useState('')
  const [clearSecret, setClearSecret] = useState(false)
  const [events, setEvents] = useState<string[]>([])
  const [busy, setBusy] = useState<'save' | 'test' | 'clear' | null>(null)
  const [message, setMessage] = useState('')
  const [error, setError] = useState('')

  useEffect(() => {
    setMessage('')
    setError('')
  }, [mode])

  useEffect(() => {
    const controller = new AbortController()
    api.notifyGet(controller.signal).then(res => {
      setData(res)
      setEnabled(res.enabled)
      setProvider(res.provider)
      setUrl(res.url)
      setEvents(res.events)
    }).catch(err => {
      if (!controller.signal.aborted) setError(errorMessage(err))
    })
    return () => controller.abort()
  }, [])

  function toggleEvent(code: string) {
    setEvents(prev => prev.includes(code) ? prev.filter(item => item !== code) : [...prev, code])
  }

  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setBusy('save')
    setMessage('')
    setError('')
    try {
      const next = await api.notifySave({
        enabled,
        provider,
        url,
        secret: secret.trim() ? secret.trim() : undefined,
        clear_secret: clearSecret || undefined,
        events,
      })
      setData(next)
      setSecret('')
      setClearSecret(false)
      setMessage(mode === 'config' ? '通知配置已保存。' : '通知订阅已保存。')
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(null)
    }
  }

  async function sendTest() {
    setBusy('test')
    setMessage('')
    setError('')
    try {
      const res = await api.notifyTest()
      if (res.ok) {
        setMessage(`${res.message}（HTTP ${res.status}）`)
      } else {
        setError(res.message || '测试发送失败。')
      }
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(null)
    }
  }

  async function clearPending() {
    setBusy('clear')
    setMessage('')
    setError('')
    try {
      const next = await api.notifyClearPending()
      setData(next)
      setMessage('已清空防刷合并与 5 分钟累计队列。')
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(null)
    }
  }

  if (!data) {
    return error ? <p className="error" role="alert">{error}</p> : <p className="data-state" role="status">加载中…</p>
  }

  return (
    <form className="ui-stack" onSubmit={save}>
      {mode === 'config' ? (
        <>
          <div className="ui-section-head">
            <div>
              <h2>通知配置</h2>
              <p className="ui-section-desc">配置通用 HMAC Webhook 或 ShiroBot.Plugin.Webhook 推送渠道。</p>
            </div>
            <label className="notify-switch">
              <input type="checkbox" checked={enabled} onChange={e => setEnabled(e.target.checked)} />
              <span>启用 Webhook</span>
            </label>
          </div>
          <div className="ui-card">
            <div className="notify-form">
              <label className="notify-field">
                <span>通知渠道</span>
                <select value={provider} onChange={e => setProvider(e.target.value)}>
                  {data.providers.map(opt => (
                    <option key={opt.code} value={opt.code}>{opt.label}</option>
                  ))}
                </select>
              </label>
              <label className="notify-field">
                <span>Webhook 地址</span>
                <input
                  type="url"
                  placeholder={provider === 'shirobot' ? 'http://127.0.0.1:7001/plugin/Webhook/push' : 'https://example.com/webhook'}
                  value={url}
                  onChange={e => setUrl(e.target.value)}
                />
              </label>
              <label className="notify-field">
                <span>{provider === 'shirobot' ? '访问令牌（Bearer / X-Webhook-Token）' : '签名密钥（X-Moshiro-Signature）'}</span>
                <input
                  type="password"
                  autoComplete="new-password"
                  placeholder={data.has_secret ? '已配置，留空保持不变' : '可选'}
                  value={secret}
                  onChange={e => {
                    setSecret(e.target.value)
                    if (e.target.value) setClearSecret(false)
                  }}
                />
              </label>
              {data.has_secret && (
                <label className="notify-switch is-inline">
                  <input type="checkbox" checked={clearSecret} onChange={e => setClearSecret(e.target.checked)} />
                  <span>清空已保存的密钥 / 令牌</span>
                </label>
              )}
              <div className="about-policy-row">
                <div>
                  <strong>防刷合并队列</strong>
                  <p className="about-hint">
                    {data.pending_count > 0
                      ? `当前 ${data.pending_count} 组事件正在 15s 冷却 / 5 分钟累计中（待合并 ${data.pending.reduce((sum, item) => sum + item.suppressed, 0)} 条）。`
                      : '当前无累计待发送事件。'}
                  </p>
                </div>
                <button type="button" className="button secondary" disabled={busy !== null || data.pending_count === 0} onClick={() => void clearPending()}>
                  {busy === 'clear' ? '清空中…' : '清空累计'}
                </button>
              </div>
            </div>
            {message && <p className="notice" role="status" style={{ marginBlockEnd: 0 }}>{message}</p>}
            {error && <p className="error" role="alert" style={{ marginBlockEnd: 0 }}>{error}</p>}
            <div className="about-actions">
              <button type="submit" className="button primary" disabled={busy !== null}>
                {busy === 'save' ? '保存中…' : '保存'}
              </button>
              <button type="button" className="button secondary" disabled={busy !== null || !data.url} onClick={() => void sendTest()}>
                {busy === 'test' ? '发送中…' : '发送测试'}
              </button>
            </div>
          </div>
        </>
      ) : (
        <>
          <div className="ui-section-head">
            <div>
              <h2>通知订阅</h2>
              <p className="ui-section-desc">按分类勾选需要推送到通知渠道的审计与系统事件。</p>
            </div>
            <span className="traffic-muted">已选 {events.length} / {data.event_options.length}</span>
          </div>
          <div className="ui-card">
            <div className="notify-groups">
              {Array.from(
                data.event_options.reduce((map, opt) => {
                  const key = opt.group || 'other'
                  const current = map.get(key) ?? { label: opt.group_label || key, items: [] as typeof data.event_options }
                  current.items.push(opt)
                  map.set(key, current)
                  return map
                }, new Map<string, { label: string; items: typeof data.event_options }>())
              ).map(([key, group]) => (
                <div key={key} className="notify-group">
                  <h3 className="notify-group-title">{group.label}</h3>
                  <div className="notify-event-grid">
                    {group.items.map(opt => {
                      const checked = events.includes(opt.code)
                      return (
                        <label key={opt.code} className={checked ? 'notify-event-item is-checked' : 'notify-event-item'}>
                          <input type="checkbox" checked={checked} onChange={() => toggleEvent(opt.code)} />
                          <span>{opt.label}</span>
                        </label>
                      )
                    })}
                  </div>
                </div>
              ))}
            </div>
            {message && <p className="notice" role="status" style={{ marginBlockEnd: 0 }}>{message}</p>}
            {error && <p className="error" role="alert" style={{ marginBlockEnd: 0 }}>{error}</p>}
            <div className="about-actions">
              <button type="submit" className="button primary" disabled={busy !== null}>
                {busy === 'save' ? '保存中…' : '保存'}
              </button>
            </div>
          </div>
        </>
      )}
    </form>
  )
}

function SystemTab({ section }: { section: 'version' | 'update' }) {
  const {
    build,
    runtime,
    state,
    stateLabel,
    update,
    logs,
    logsLoading,
    policySaving,
    busy,
    error,
    runAction,
    refreshLogs,
    saveMirrorPolicy,
  } = useUpdateController(section === 'update')
  const isContainer = runtime?.mode === 'container'

  return (
    <>
      <UpdateOverlay
        update={update}
        isContainer={isContainer}
        onPause={() => void runAction('pause')}
        onCancel={() => void runAction('cancel')}
      />
      {error && <p className="error" role="alert">{error}</p>}
      {section === 'version' ? (
        <VersionSection
          build={build}
          webVersion={update?.web_version || build?.version}
          runtime={runtime}
          state={state}
          stateLabel={stateLabel}
        />
      ) : (
        <UpdateSection
          currentVersion={build?.version}
          update={update}
          isContainer={isContainer}
          busy={busy}
          logs={logs}
          logsLoading={logsLoading}
          policySaving={policySaving}
          onAction={kind => void runAction(kind)}
          onRefreshLogs={() => void refreshLogs()}
          onSaveMirrorPolicy={saveMirrorPolicy}
        />
      )}
    </>
  )
}
