import { useEffect, useState } from 'react'
import { createRoot } from 'react-dom/client'
import { BrowserRouter, Navigate, NavLink, Route, Routes, useLocation, useOutlet } from 'react-router'
import { AnimatePresence, motion, MotionConfig } from 'motion/react'
import { api, currentMember, errorMessage, type BuildInfo, type Member, type SystemState } from './api'
import { formatLocalTime } from './time'
import { AuditPage, AuthPage, OverviewPage, SetupPage, UsersPage, pageMotion } from './pages'
import { ProfilePage } from './ProfilePage'
import { AboutPage } from './about/AboutPage'
import { UpdateNoticeModal, consumeJustUpdated, isUpdateNoticeMutedToday, type UpdateSummary } from './about/UpdateNoticeModal'
import './style.css'

const navigation = [
  { path: '/overview', label: '概览' },
  { path: '/audit', label: '审计' },
  { path: '/users', label: '用户' },
  { path: '/profile', label: '个人' },
  { path: '/about', label: '关于' },
]

function AdminLayout({ member, onLogout }: { member: Member; onLogout: () => void }) {
  const { pathname } = useLocation()
  const outlet = useOutlet()
  const [problem, setProblem] = useState('')
  const [pending, setPending] = useState(false)
  const [build, setBuild] = useState<BuildInfo | null>(null)
  const [notice, setNotice] = useState<UpdateSummary | null>(null)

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
    <div className="admin-layout">
      <aside className="sidebar">
        <NavLink className="wordmark" to="/overview">Moshiro</NavLink>
        <nav aria-label="管理导航">
          {navigation.map(item => (
            <NavLink key={item.path} to={item.path} className="nav-link">
              {({ isActive }) => <>
                {isActive && <motion.span className="nav-indicator" layoutId="active-nav" aria-hidden="true" />}
                <span>{item.label}</span>
              </>}
            </NavLink>
          ))}
        </nav>
        <div className="account">
          <NavLink className="account-button" to="/profile">{member.username}</NavLink>
          <button className="button secondary" type="button" disabled={pending} onClick={() => void logout()}>
            {pending ? '退出中…' : '退出'}
          </button>
          {problem && <p className="error" role="alert">{problem}</p>}
        </div>
      </aside>
      <main className="admin-content">
        <AnimatePresence mode="wait">
          <motion.div key={pathname} {...pageMotion}>
            {outlet}
          </motion.div>
        </AnimatePresence>
      </main>
      {build && (
        <footer className="build-stamp" aria-label="版本信息">
          <span>{build.version}</span>
          <span>·</span>
          <span>{build.commit}</span>
          <span>·</span>
          <time dateTime={build.build_time}>{formatLocalTime(build.build_time)}</time>
        </footer>
      )}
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
        <Route path="audit" element={<AuditPage />} />
        <Route path="users" element={isAdmin && <UsersPage currentId={member.id} />} />
        <Route path="profile" element={isAdmin && <ProfilePage member={member} onMemberUpdate={setMember} />} />
        <Route path="about" element={isAdmin && <AboutPage />} />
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
