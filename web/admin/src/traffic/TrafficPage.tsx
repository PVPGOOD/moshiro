import { useCallback, useEffect, useState } from 'react'
import { AnimatePresence, motion } from 'motion/react'
import { sectionMotion } from '@shared/motion'
import {
  api,
  errorMessage,
  type TrafficClients,
  type TrafficDayStat,
  type TrafficLogsResponse,
  type TrafficPathStat,
  type TrafficSummary,
} from '../api'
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

const emptyLogs: TrafficLogsResponse = {
  items: [],
  total: 0,
  page: 1,
  per_page: 50,
  has_prev: false,
  has_next: false,
}

export function TrafficPage() {
  const [section, setSection] = useState<Section>(initialSection)
  const [range, setRange] = useState('24h')
  const [kind, setKind] = useState('')
  const [dayFilter, setDayFilter] = useState('')
  const [statusFilter, setStatusFilter] = useState('')
  const [ipFilter, setIpFilter] = useState('')
  const [pathFilter, setPathFilter] = useState('')
  const [sensitiveOnly, setSensitiveOnly] = useState(false)
  const [page, setPage] = useState(1)
  const [perPage, setPerPage] = useState(50)
  const [summary, setSummary] = useState<TrafficSummary | null>(null)
  const [paths, setPaths] = useState<TrafficPathStat[]>([])
  const [clients, setClients] = useState<TrafficClients>({ ips: [], uas: [] })
  const [days, setDays] = useState<TrafficDayStat[]>([])
  const [logs, setLogs] = useState<TrafficLogsResponse>(emptyLogs)
  const [deletingDay, setDeletingDay] = useState(false)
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
      api.trafficDays(kind, controller.signal)
        .then(res => setDays(res.items))
        .catch(err => {
          if (!controller.signal.aborted) setError(errorMessage(err))
        })
      api.trafficLogs({
        range,
        kind,
        day: dayFilter || undefined,
        status: statusFilter,
        ip: ipFilter,
        path: pathFilter,
        sensitive: sensitiveOnly,
        page,
        per_page: perPage,
      }, controller.signal)
        .then(setLogs)
        .catch(err => {
          if (!controller.signal.aborted) setError(errorMessage(err))
        })
    }
    return () => controller.abort()
  }, [section, range, kind, dayFilter, statusFilter, ipFilter, pathFilter, sensitiveOnly, page, perPage, reloadTick])

  const handleFilterChange = useCallback((next: { day?: string; status?: string; ip?: string; path?: string; sensitive?: boolean; perPage?: number }) => {
    if (next.day !== undefined) setDayFilter(next.day)
    if (next.status !== undefined) setStatusFilter(next.status)
    if (next.ip !== undefined) setIpFilter(next.ip)
    if (next.path !== undefined) setPathFilter(next.path)
    if (next.sensitive !== undefined) setSensitiveOnly(next.sensitive)
    if (next.perPage !== undefined) setPerPage(next.perPage)
    setPage(1)
  }, [])

  const handleDeleteDay = useCallback(async (day: string) => {
    setDeletingDay(true)
    setError('')
    try {
      await api.trafficDeleteDay(day)
      if (dayFilter === day) {
        setDayFilter('')
      }
      setPage(1)
      setReloadTick(v => v + 1)
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setDeletingDay(false)
    }
  }, [dayFilter])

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
              onChange={next => {
                setRange(next)
                setPage(1)
              }}
            />
            <SegmentedControl
              ariaLabel="请求类型"
              options={summary.kinds.map(item => ({ value: item.code, label: item.label }))}
              value={kind}
              onChange={next => {
                setKind(next)
                setPage(1)
              }}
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
            {...sectionMotion}
          >
            {section === 'overview' && summary && <OverviewSection summary={summary} />}
            {section === 'paths' && <PathsSection items={paths} />}
            {section === 'clients' && <ClientsSection data={clients} />}
            {section === 'logs' && (
              <LogsSection
                days={days}
                logs={logs}
                statuses={summary?.statuses ?? []}
                dayFilter={dayFilter}
                statusFilter={statusFilter}
                ipFilter={ipFilter}
                pathFilter={pathFilter}
                sensitiveOnly={sensitiveOnly}
                perPage={perPage}
                deletingDay={deletingDay}
                onFilterChange={handleFilterChange}
                onPageChange={setPage}
                onDeleteDay={handleDeleteDay}
                onRefresh={() => setReloadTick(v => v + 1)}
              />
            )}
          </motion.div>
        </AnimatePresence>
      </SubNavLayout>
    </>
  )
}
