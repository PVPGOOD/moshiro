import { useCallback, useEffect, useState } from 'react'
import { AnimatePresence, motion } from 'motion/react'
import { api, errorMessage, type TrafficClients, type TrafficEventLog, type TrafficPathStat, type TrafficSummary } from '../api'
import { SegmentedControl, SubNavLayout, type SubNavGroup } from '../components'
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

const trafficNavGroups: readonly SubNavGroup<Section>[] = [
  { items: sections.map(s => ({ id: s.id, label: s.label })) },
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
            <SegmentedControl
              ariaLabel="时间范围"
              options={summary.ranges.map(item => ({ value: item.code, label: item.label }))}
              value={range}
              onChange={setRange}
            />
            <SegmentedControl
              ariaLabel="请求类型"
              options={summary.kinds.map(item => ({ value: item.code, label: item.label }))}
              value={kind}
              onChange={setKind}
            />
          </div>
        )}
      </div>

      {error && <p className="error" role="alert">{error}</p>}

      <SubNavLayout
        ariaLabel="流量统计导航"
        groups={trafficNavGroups}
        activeId={section}
        onSelect={selectSection}
      >
        <AnimatePresence mode="wait">
          <motion.div
            key={section}
            style={{ minInlineSize: 0 }}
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
      </SubNavLayout>
    </>
  )
}
