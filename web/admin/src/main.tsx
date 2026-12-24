import { useEffect, useState } from 'react'
import { createRoot } from 'react-dom/client'
import { BrowserRouter, Navigate, NavLink, Route, Routes, useLocation, useOutlet } from 'react-router'
import { AnimatePresence, motion, MotionConfig } from 'motion/react'
import { api, currentMember, errorMessage, type BuildInfo, type Member, type SystemState } from './api'
import { formatLocalTime } from './time'
import { AuditPage, AuthPage, OverviewPage, SetupPage, pageMotion } from './pages'
import { SettingsPage } from './settings/SettingsPage'
import { TrafficPage } from './traffic/TrafficPage'
import { UpdateNoticeModal, consumeJustUpdated, isUpdateNoticeMutedToday, type UpdateSummary } from './about/UpdateNoticeModal'
import './style.css'

const navigation = [
  { path: '/overview', label: '概览', icon: 'dashboard' },
  { path: '/traffic', label: '流量', icon: 'monitoring' },
  { path: '/audit', label: '审计', icon: 'shield' },
  { path: '/settings', label: '设置', icon: 'settings' },
] as const

type NavIcon = (typeof navigation)[number]['icon'] | 'chevron_left' | 'chevron_right'

function MaterialIcon({ name }: { name: NavIcon }) {
  return (
    <svg className="nav-icon" viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      {name === 'dashboard' && (
        <>
          <rect x="3" y="3" width="7" height="7" rx="1.5" />
          <rect x="14" y="3" width="7" height="7" rx="1.5" />
          <rect x="3" y="14" width="7" height="7" rx="1.5" />
          <rect x="14" y="14" width="7" height="7" rx="1.5" />
        </>
      )}
      {name === 'monitoring' && <path d="M3 16l4-5 4 3 4-6 6 5" />}
      {name === 'shield' && <path d="M12 3l7 3v5c0 4.5-3 8.2-7 10-4-1.8-7-5.5-7-10V6l7-3z" />}
      {name === 'settings' && (
        <>
          <circle cx="12" cy="12" r="3" />
          <path d="M19.4 15a1.65 1.65 0 00.33 1.82l.06.06a2 2 0 11-2.83 2.83l-.06-.06a1.65 1.65 0 00-1.82-.33 1.65 1.65 0 00-1 1.51V21a2 2 0 11-4 0v-.09a1.65 1.65 0 00-1-1.51 1.65 1.65 0 00-1.82.33l-.06.06a2 2 0 11-2.83-2.83l.06-.06a1.65 1.65 0 00.33-1.82 1.65 1.65 0 00-1.51-1H3a2 2 0 110-4h.09a1.65 1.65 0 001.51-1 1.65 1.65 0 00-.33-1.82l-.06-.06a2 2 0 112.83-2.83l.06.06a1.65 1.65 0 001.82.33H9a1.65 1.65 0 001-1.51V3a2 2 0 114 0v.09a1.65 1.65 0 001 1.51 1.65 1.65 0 001.82-.33l.06-.06a2 2 0 112.83 2.83l-.06.06a1.65 1.65 0 00-.33 1.82V9c.26.6.77 1 1.51 1H21a2 2 0 110 4h-.09a1.65 1.65 0 00-1.51 1z" />
        </>
      )}
      {name === 'chevron_left' && <path d="M15 6l-6 6 6 6" />}
      {name === 'chevron_right' && <path d="M9 6l6 6-6 6" />}
    </svg>
  )
}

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

  useEffect(() => {
    const controller = new AbortController()
    api.adminHealth(controller.signal).then(res => {
      if (res.build) {
        setBuild(res.build)
        console.info(`[moshiro] ${res.build.version} (${res.build.commit}, ${res.build.build_time})`)
      }
    }).catch(() => {})
    return () => controller.abort()
  }, [])

  useEffect(() => {
    const pending = consumeJustUpdated()
    if (pending && !isUpdateNoticeMutedToday()) {
      setNotice(pending)
    }
  }, [pathname])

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
            <MaterialIcon name={collapsed ? 'chevron_right' : 'chevron_left'} />
          </button>
        </div>
        <nav aria-label="管理导航">
          {navigation.map(item => (
            <NavLink key={item.path} to={item.path} className="nav-link" title={collapsed ? item.label : undefined}>
              {({ isActive }) => <>
                {isActive && <motion.span className="nav-indicator" layoutId="active-nav" aria-hidden="true" />}
                <MaterialIcon name={item.icon} />
                {!collapsed && <span>{item.label}</span>}
              </>}
            </NavLink>
          ))}
        </nav>
        <div className="sidebar-foot">
          <div className="account">
            {!collapsed && <NavLink className="account-button" to="/settings#profile">{member.username}</NavLink>}
            <button className="button secondary" type="button" disabled={pending} onClick={() => void logout()}>
              {collapsed ? '退' : (pending ? '退出中…' : '退出')}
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
        <Route path="traffic" element={isAdmin && <TrafficPage />} />
        <Route path="audit" element={<AuditPage />} />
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
    <MotionConfig reducedMotion="user" transition={{ duration: 0.17, ease: 'easeOut' }}>
      <App />
    </MotionConfig>
  </BrowserRouter>,
)
