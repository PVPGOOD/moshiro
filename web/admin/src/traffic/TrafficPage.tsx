import { useCallback, useEffect, useState } from 'react'
import { AnimatePresence, motion } from 'motion/react'
import { api, errorMessage, type TrafficClients, type TrafficEventLog, type TrafficPathStat, type TrafficSummary } from '../api'
import { OverviewSection } from './OverviewSection'
import { PathsSection } from './PathsSection'
import { ClientsSection } from './ClientsSection'
import { LogsSection } from './LogsSection'

type Section = 'overview' | 'paths' | 'clients' | 'logs'

const sections: { id: Section; label: string }[] = [
  { id: 'overview', label: '总览' },
  { id: 'paths', label: '接口与路径' },
  { id: 'clients', label: '来源与客户端' },
  { id: 'logs', label: '请求明细' },
]

function initialSection(): Section {
  const hash = window.location.hash.replace('#', '')
  if (hash === 'paths' || hash === 'clients' || hash === 'logs') return hash
  return 'overview'
}

export function TrafficPage() {
  const [section, setSection] = useState<Section>(initialSection)
  const [range, setRange] = useState('24h')
  const [kind, setKind] = useState('')
  const [statusFilter, setStatusFilter] = useState('')
  const [ipFilter, setIpFilter] = useState('')
  const [pathFilter, setPathFilter] = useState('')
  const [sensitiveOnly, setSensitiveOnly] = useState(false)
  const [summary, setSummary] = useState<TrafficSummary | null>(null)
  const [paths, setPaths] = useState<TrafficPathStat[]>([])
  const [clients, setClients] = useState<TrafficClients>({ ips: [], uas: [] })
  const [logs, setLogs] = useState<TrafficEventLog[]>([])
  const [error, setError] = useState('')
  const [reloadTick, setReloadTick] = useState(0)

  const selectSection = (next: Section) => {
    setSection(next)
    const target = next === 'overview' ? window.location.pathname : `${window.location.pathname}#${next}`
    window.history.replaceState(null, '', target)
  }

  useEffect(() => {
    const controller = new AbortController()
    setError('')
    api.trafficSummary(range, kind, controller.signal)
      .then(setSummary)
      .catch(err => {
        if (!controller.signal.aborted) setError(errorMessage(err))
      })
    return () => controller.abort()
  }, [range, kind, reloadTick])

  useEffect(() => {
    const controller = new AbortController()
    if (section === 'paths') {
      api.trafficPaths(range, kind, controller.signal)
        .then(res => setPaths(res.items))
        .catch(err => {
          if (!controller.signal.aborted) setError(errorMessage(err))
        })
    } else if (section === 'clients') {
      api.trafficClients(range, kind, controller.signal)
        .then(setClients)
        .catch(err => {
          if (!controller.signal.aborted) setError(errorMessage(err))
        })
    } else if (section === 'logs') {
      api.trafficLogs({ range, kind, status: statusFilter, ip: ipFilter, path: pathFilter, sensitive: sensitiveOnly }, controller.signal)
        .then(res => setLogs(res.items))
        .catch(err => {
          if (!controller.signal.aborted) setError(errorMessage(err))
        })
    }
    return () => controller.abort()
  }, [section, range, kind, statusFilter, ipFilter, pathFilter, sensitiveOnly, reloadTick])

  const handleFilterChange = useCallback((next: { status?: string; ip?: string; path?: string; sensitive?: boolean }) => {
    if (next.status !== undefined) setStatusFilter(next.status)
    if (next.ip !== undefined) setIpFilter(next.ip)
    if (next.path !== undefined) setPathFilter(next.path)
    if (next.sensitive !== undefined) setSensitiveOnly(next.sensitive)
  }, [])

  return (
    <>
      <div className="traffic-head">
        <h1 className="page-title">流量统计</h1>
        {summary && (
          <div className="traffic-controls">
            <div className="traffic-pills" role="group" aria-label="时间范围">
              {summary.ranges.map(item => (
                <button
                  key={item.code}
                  type="button"
                  className={range === item.code ? 'traffic-pill is-active' : 'traffic-pill'}
                  onClick={() => setRange(item.code)}
                >
                  {item.label}
                </button>
              ))}
            </div>
            <div className="traffic-pills" role="group" aria-label="请求类型">
              {summary.kinds.map(item => (
                <button
                  key={item.code || 'all'}
                  type="button"
                  className={kind === item.code ? 'traffic-pill is-active' : 'traffic-pill'}
                  onClick={() => setKind(item.code)}
                >
                  {item.label}
                </button>
              ))}
            </div>
          </div>
        )}
      </div>

      {error && <p className="error" role="alert">{error}</p>}

      <div className="traffic-layout">
        <nav className="traffic-nav" aria-label="流量统计导航">
          {sections.map(item => (
            <button
              key={item.id}
              type="button"
              className="traffic-nav-item"
              aria-current={section === item.id ? 'page' : undefined}
              onClick={() => selectSection(item.id)}
            >
              {item.label}
            </button>
          ))}
        </nav>

        <div className="traffic-content">
          <AnimatePresence mode="wait">
            <motion.div
              key={section}
              initial={{ opacity: 0, y: 4 }}
              animate={{ opacity: 1, y: 0 }}
              exit={{ opacity: 0, y: -4 }}
            >
              {section === 'overview' && summary && <OverviewSection summary={summary} />}
              {section === 'paths' && <PathsSection items={paths} />}
              {section === 'clients' && <ClientsSection data={clients} />}
              {section === 'logs' && (
                <LogsSection
                  items={logs}
                  statuses={summary?.statuses ?? []}
                  statusFilter={statusFilter}
                  ipFilter={ipFilter}
                  pathFilter={pathFilter}
                  sensitiveOnly={sensitiveOnly}
                  onFilterChange={handleFilterChange}
                  onRefresh={() => setReloadTick(v => v + 1)}
                />
              )}
            </motion.div>
          </AnimatePresence>
        </div>
      </div>
    </>
  )
}
