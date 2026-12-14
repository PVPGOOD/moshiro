import { useRef } from 'react'
import avatar from './assets/avatar.png'
import { BuildFooter } from './BuildFooter'
import { NavLink, Navigate, Route, Routes, useLocation, useParams } from 'react-router-dom'
import { SourceButton, ThemeToggle } from '@shared/ui'
import { Compare } from './pages/Compare'
import { Line } from './pages/Line'
import { Target } from './pages/Target'
import { Trace } from './pages/Trace'
import { Host } from './pages/Host'
import { Overview } from './pages/Overview'
import { useBackgroundTint } from './backgroundTint'
import { useBackgroundParallax } from './parallax'
import { Weather } from './weather/Weather'
import { AppearancePanel } from './AppearancePanel'
import { useAppearanceVars } from './appearance'
import { snow } from './weather/presets'

function LineRoute() {
  const { id } = useParams()
  return <Line key={id} />
}

export function App() {
  const background = useRef<HTMLDivElement>(null)
  useBackgroundParallax(background)
  useBackgroundTint()
  useAppearanceVars()
  const location = useLocation()
  const ipv6 = location.pathname.endsWith('~ipv6') || new URLSearchParams(location.search).get('ip_version') === 'ipv6'
  const familyQuery = ipv6 ? '?ip_version=ipv6' : ''
  return (
    <>
      <div ref={background} className="bg-layer" aria-hidden="true" />
      <Weather preset={snow} />
      <header className="topbar">
        <div className="inner">
          <NavLink to={`/${familyQuery}`} className="brand">
            <img className="brand-logo" src={avatar} alt="" width={36} height={36} />
            <span>MoShiro</span>
          </NavLink>
          <nav className="topnav">
            <NavLink to={`/${familyQuery}`} end className={({ isActive }) => (isActive ? 'active' : '')}>
              总览
            </NavLink>
            <NavLink to={`/compare${familyQuery}`} className={({ isActive }) => (isActive ? 'active' : '')}>
              对比
            </NavLink>
            <NavLink to="/trace" className={({ isActive }) => (isActive ? 'active' : '')}>
              路由追踪
            </NavLink>
          </nav>
          <SourceButton variant="status" />
          <ThemeToggle />
        </div>
      </header>
      <Routes>
        <Route path="/" element={<Overview />} />
        <Route path="/line/:id" element={<LineRoute />} />
        <Route path="/host/:id" element={<Host />} />
        <Route path="/target/:agent/:task" element={<Target />} />
        <Route path="/compare" element={<Compare />} />
        <Route path="/trace" element={<Trace />} />
        <Route path="*" element={<Navigate to="/" replace />} />
      </Routes>
      <AppearancePanel />
      <footer className="site-foot">
        国家和运营商由 <a href="https://ip.007995.xyz/" target="_blank" rel="noreferrer">ip.007995.xyz</a> 查询
        <BuildFooter />
      </footer>
    </>
  )
}
