import { useEffect, useRef, useState } from 'react'
import { createRoot } from 'react-dom/client'
import { BrowserRouter, Navigate, NavLink, Route, Routes, useLocation, useOutlet } from 'react-router'
import { AnimatePresence, motion, MotionConfig } from 'motion/react'
import { api, currentMember, errorMessage, type BuildInfo, type Member, type SystemState } from './api'
import { formatLocalTime } from './time'
import { AuditPage, AuthPage, OverviewPage, SetupPage } from './pages'
import { SettingsPage } from './settings/SettingsPage'
import { TrafficPage } from './traffic/TrafficPage'
import { DevPage } from './dev/DevPage'
import { AgentsPage } from './agents/AgentsPage'
import { UpdateNoticeModal, checkAndUpdateSeenVersion, consumeJustUpdated, isUpdateNoticeMutedToday, saveJustUpdated, type UpdateSummary } from './about/UpdateNoticeModal'
import { Icon, type IconName } from './components'
import { initTheme } from '@shared/theme'
import { MOTION_CONFIG, pageMotion, tabIndicatorTransition } from '@shared/motion'
import './style.css'

initTheme()

const navGroups: readonly { label: string; items: readonly { path: string; label: string; icon: IconName }[] }[] = [
  {
    label: '核心',
    items: [
      { path: '/overview', label: '概览', icon: 'dashboard' },
      { path: '/agents', label: '节点', icon: 'nodes' },
      { path: '/traffic', label: '流量', icon: 'monitoring' },
    ],
  },
  {
    label: '安全与运维',
    items: [
      { path: '/audit', label: '审计', icon: 'shield' },
      { path: '/dev', label: '开发', icon: 'terminal' },
    ],
  },
  {
    label: '系统',
    items: [
      { path: '/settings', label: '设置', icon: 'settings' },
    ],
  },
]

const COLLAPSE_KEY = 'moshiro_sidebar_collapsed'

function AdminLayout({ member, onLogout }: { member: Member; onLogout: () => void }) {
  const { pathname } = useLocation()
  const outlet = useOutlet()
  const [problem, setProblem] = useState('')
  const [pending, setPending] = useState(false)
  const [build, setBuild] = useState<BuildInfo | null>(null)
  const [notice, setNotice] = useState<UpdateSummary | null>(null)
  const [collapsed, setCollapsed] = useState(() => {
    try { return localStorage.getItem(COLLAPSE_KEY) === '1' } catch { return false }
  })

  function toggleCollapsed() {
    setCollapsed(prev => {
      const next = !prev
      try { localStorage.setItem(COLLAPSE_KEY, next ? '1' : '0') } catch {}
      return next
    })
  }

  const loadedVersionRef = useRef<string | null>(null)
  const reloadingRef = useRef(false)

  useEffect(() => {
    let active = true
    const controller = new AbortController()

    async function fetchNotesForVersion(fromVersion: string, toVersion: string): Promise<UpdateSummary> {
      try {
        const snap = await api.updateStatus()
        if (snap.release_notes && snap.release_notes.trim()) {
          return {
            fromVersion,
            toVersion,
            notes: snap.release_notes,
            categories: snap.changelog_categories,
          }
        }
        const checked = await api.checkUpdate()
        return {
          fromVersion,
          toVersion,
          notes: (checked.release_notes && checked.release_notes.trim()) ? checked.release_notes : '',
          categories: checked.changelog_categories,
        }
      } catch {
        return { fromVersion, toVersion, notes: '' }
      }
    }

    async function verifyLiveVersion(initial: boolean) {
      if (reloadingRef.current) return
      try {
        const res = await api.adminHealth(initial ? controller.signal : undefined)
        if (!active || !res.build) return
        setBuild(res.build)
        const liveVersion = res.web_version || res.build.version
        if (initial) {
          console.info(`[moshiro] ${res.build.version} (${res.build.commit}, ${res.build.build_time})`)
          loadedVersionRef.current = liveVersion
          const prevSeen = checkAndUpdateSeenVersion(liveVersion)
          if (prevSeen && !isUpdateNoticeMutedToday()) {
            const summary = await fetchNotesForVersion(prevSeen, liveVersion)
            if (active) setNotice(cur => cur ?? summary)
          }
          return
        }
        // Detect when the browser tab holds a cached older frontend while backend/web updated.
        const loaded = loadedVersionRef.current
        if (loaded && liveVersion && liveVersion !== 'dev' && loaded !== liveVersion) {
          reloadingRef.current = true
          const summary = await fetchNotesForVersion(loaded, liveVersion)
          checkAndUpdateSeenVersion(liveVersion)
          saveJustUpdated(summary)
          window.location.reload()
        }
      } catch {}
    }

    void verifyLiveVersion(true)
    const onFocus = () => void verifyLiveVersion(false)
    const onVisibility = () => {
      if (document.visibilityState === 'visible') {
        void verifyLiveVersion(false)
      }
    }
    const timer = window.setInterval(() => void verifyLiveVersion(false), 60_000)
    window.addEventListener('focus', onFocus)
    document.addEventListener('visibilitychange', onVisibility)
    return () => {
      active = false
      controller.abort()
      window.clearInterval(timer)
      window.removeEventListener('focus', onFocus)
      document.removeEventListener('visibilitychange', onVisibility)
    }
  }, [])

  useEffect(() => {
    const pending = consumeJustUpdated()
    if (pending && !isUpdateNoticeMutedToday()) {
      setNotice(pending)
    }
  }, [pathname])

  // If the modal opened with empty/placeholder notes (e.g. saved right before restart),
  // automatically backfill the real release notes once the upgraded backend responds.
  useEffect(() => {
    if (!notice) return
    const text = (notice.notes || '').trim()
    if (text && text !== '版本已更新完成。' && text !== '暂无更新说明。') return
    let active = true
    const load = async () => {
      try {
        let snap = await api.updateStatus()
        if (!snap.release_notes || !snap.release_notes.trim()) {
          snap = await api.checkUpdate()
        }
        if (!active || !snap.release_notes || !snap.release_notes.trim()) return
        setNotice(cur => cur ? {
          ...cur,
          notes: snap.release_notes || cur.notes,
          categories: snap.changelog_categories ?? cur.categories,
        } : cur)
      } catch {}
    }
    void load()
    return () => { active = false }
  }, [notice?.toVersion, notice?.notes])

  async function logout() {
    setProblem('')
    setPending(true)
    try {
      await api.logout()
      onLogout()
    } catch (error) {
      setProblem(errorMessage(error))
    } finally {
      setPending(false)
    }
  }

  return (
    <div className="admin-layout" data-collapsed={collapsed || undefined}>
      <aside className="sidebar">
        <div className="sidebar-head">
          {!collapsed && <NavLink className="wordmark" to="/overview">Moshiro</NavLink>}
          <button
            type="button"
            className="sidebar-toggle"
            aria-label={collapsed ? '展开侧边栏' : '收起侧边栏'}
            title={collapsed ? '展开侧边栏' : '收起侧边栏'}
            onClick={toggleCollapsed}
          >
            <Icon name={collapsed ? 'chevron_right' : 'chevron_left'} />
          </button>
        </div>
        <nav aria-label="管理导航">
          {navGroups.map(group => (
            <div key={group.label} className="sidebar-group">
              {!collapsed && <span className="sidebar-group-label">{group.label}</span>}
              {group.items.map(item => (
                <NavLink key={item.path} to={item.path} className="nav-link" title={collapsed ? item.label : undefined}>
                  {({ isActive }) => <>
                    {isActive && <motion.span className="nav-indicator" layoutId="active-nav" transition={tabIndicatorTransition} aria-hidden="true" />}
                    <Icon name={item.icon} size={17} className="nav-icon" />
                    {!collapsed && <span>{item.label}</span>}
                  </>}
                </NavLink>
              ))}
            </div>
          ))}
        </nav>
        <div className="sidebar-foot">
          <div className="account">
            {!collapsed && (
              <NavLink className="account-button" to="/settings#profile">
                <span className="account-avatar" aria-hidden="true">{member.username.slice(0, 1).toUpperCase()}</span>
                <span className="account-name">{member.username}</span>
              </NavLink>
            )}
            <button
              className="sidebar-logout"
              type="button"
              disabled={pending}
              aria-label="退出登录"
              title="退出登录"
              onClick={() => void logout()}
            >
              <Icon name="logout" size={16} />
            </button>
            {problem && <p className="error" role="alert">{problem}</p>}
          </div>
          {build && (
            <NavLink
              className="sidebar-version"
              to="/settings#version"
              title={`${build.version} · ${build.commit} · ${formatLocalTime(build.build_time)}`}
            >
              {collapsed ? build.version.replace(/^v/, '') : build.version}
            </NavLink>
          )}
        </div>
      </aside>
      <main className="admin-content">
        <AnimatePresence mode="wait">
          <motion.div key={pathname} {...pageMotion}>
            {outlet}
          </motion.div>
        </AnimatePresence>
      </main>
      <UpdateNoticeModal
        open={notice !== null}
        summary={notice}
        celebrate
        onClose={() => setNotice(null)}
      />
    </div>
  )
}

function App() {
  const [systemState, setSystemState] = useState<SystemState | undefined>(undefined)
  const [member, setMember] = useState<Member | null | undefined>(undefined)
  const [problem, setProblem] = useState('')
  const [attempt, setAttempt] = useState(0)

  useEffect(() => {
    const controller = new AbortController()
    Promise.all([api.systemStatus(controller.signal), currentMember(controller.signal)])
      .then(([sys, current]) => {
        setSystemState(sys.state)
        setMember(current)
      })
      .catch(error => {
        if (!controller.signal.aborted) setProblem(errorMessage(error))
      })
    return () => controller.abort()
  }, [attempt])

  if (systemState === undefined || member === undefined) {
    return <main className="auth-page"><div className="auth-card pending-session">
      {problem ? <>
        <p role="alert">{problem}</p>
        <button type="button" className="button secondary" onClick={() => {
          setProblem('')
          setAttempt(value => value + 1)
        }}>重试</button>
      </> : <p role="status">检查系统状态…</p>}
    </div></main>
  }

  if (systemState === 'initializing') {
    return (
      <Routes>
        <Route path="/setup" element={<SetupPage onInitialized={next => {
          setSystemState('healthy')
          setMember(next)
        }} />} />
        <Route path="*" element={<Navigate to="/setup" replace />} />
      </Routes>
    )
  }

  const isAdmin = member?.role === 'admin'
  return (
    <Routes>
      <Route path="/setup" element={<Navigate to={isAdmin ? '/overview' : '/login'} replace />} />
      <Route path="/login" element={isAdmin ? <Navigate to="/overview" replace /> :
        <AuthPage key="login" register={false} member={member} onSession={setMember} />} />
      <Route path="/register" element={isAdmin ? <Navigate to="/overview" replace /> :
        <AuthPage key="register" register member={member} onSession={setMember} />} />
      <Route element={isAdmin ? <AdminLayout member={member} onLogout={() => setMember(null)} /> : <Navigate to="/login" replace />}>
        <Route index element={<Navigate to="/overview" replace />} />
        <Route path="overview" element={<OverviewPage />} />
        <Route path="agents" element={isAdmin && <AgentsPage />} />
        <Route path="traffic" element={isAdmin && <TrafficPage />} />
        <Route path="audit" element={<AuditPage />} />
        <Route path="dev" element={isAdmin && <DevPage />} />
        <Route path="settings" element={isAdmin && <SettingsPage member={member} onMemberUpdate={setMember} />} />
        <Route path="users" element={<Navigate to="/settings#users" replace />} />
        <Route path="profile" element={<Navigate to="/settings#profile" replace />} />
        <Route path="about" element={<Navigate to="/settings#version" replace />} />
        <Route path="*" element={<Navigate to="/overview" replace />} />
      </Route>
    </Routes>
  )
}

createRoot(document.getElementById('root')!).render(
  <BrowserRouter>
    <MotionConfig {...MOTION_CONFIG}>
      <App />
    </MotionConfig>
  </BrowserRouter>,
)
