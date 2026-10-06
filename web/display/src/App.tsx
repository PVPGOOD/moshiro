import { BuildFooter } from './BuildFooter'
import { NavLink, Navigate, Route, Routes } from 'react-router-dom'
import { SourceButton, ThemeToggle } from '@shared/ui'
import { Compare } from './pages/Compare'
import { Line } from './pages/Line'
import { Overview } from './pages/Overview'

export function App() {
  return (
    <>
      <header className="topbar">
        <div className="inner">
          <nav className="topnav">
            <NavLink to="/" end className={({ isActive }) => (isActive ? 'active' : '')}>
              总览
            </NavLink>
            <NavLink to="/compare" className={({ isActive }) => (isActive ? 'active' : '')}>
              对比
            </NavLink>
            <a href="/admin/">管理</a>
          </nav>
          <SourceButton variant="status" />
          <ThemeToggle />
        </div>
      </header>
      <Routes>
        <Route path="/" element={<Overview />} />
        <Route path="/line/:id" element={<Line />} />
        <Route path="/compare" element={<Compare />} />
        <Route path="*" element={<Navigate to="/" replace />} />
      </Routes>
      <footer className="site-foot">
        国家和运营商由 <a href="https://ip.007995.xyz/" target="_blank" rel="noreferrer">ip.007995.xyz</a> 查询
        <BuildFooter />
      </footer>
    </>
  )
}
