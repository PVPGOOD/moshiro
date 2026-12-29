import { useCallback, useEffect, useMemo, useState } from 'react'
import { AnimatePresence, motion } from 'motion/react'
import { sectionMotion } from '@shared/motion'
import {
  api,
  errorMessage,
  type TrafficClients,
  type TrafficDayStat,
  type TrafficFilterParams,
  type TrafficLogsResponse,
  type TrafficPathsResponse,
  type TrafficSummary,
} from '../api'
import { SegmentedControl, SubNavLayout, type SubNavGroup } from '../components'
import { BanIPModal, BansSection } from './BansSection'
import { ClientsSection } from './ClientsSection'
import { DeleteConfirmModal, type TrafficDeleteTarget } from './DeleteConfirmModal'
import { LogsSection } from './LogsSection'
import { OverviewSection } from './OverviewSection'
import { PathsSection } from './PathsSection'

type Section = 'overview' | 'paths' | 'clients' | 'logs' | 'bans'

const sections: { id: Section; label: string }[] = [
  { id: 'overview', label: '总览' },
  { id: 'paths', label: '接口与路径' },
  { id: 'clients', label: '来源与客户端' },
  { id: 'logs', label: '请求明细' },
  { id: 'bans', label: 'IP 封禁' },
]

const trafficNavGroups: readonly SubNavGroup<Section>[] = [
  { items: sections.map(s => ({ id: s.id, label: s.label })) },
]

function initialSection(): Section {
  const hash = window.location.hash.replace('#', '')
  if (hash === 'paths' || hash === 'clients' || hash === 'logs' || hash === 'bans') return hash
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

const emptyPaths: TrafficPathsResponse = {
  total: 0,
  group_total: 0,
  page: 1,
  per_page: 50,
  has_prev: false,
  has_next: false,
  items: [],
}

const emptyClients: TrafficClients = {
  ips: [],
  ip_total: 0,
  uas: [],
  ua_total: 0,
  page: 1,
  per_page: 30,
  has_prev: false,
  has_next: false,
}

function useDebounced<T>(value: T, delayMs: number): [T, (next: T) => void] {
  const [debounced, setDebounced] = useState(value)
  useEffect(() => {
    const timer = window.setTimeout(() => setDebounced(value), delayMs)
    return () => window.clearTimeout(timer)
  }, [value, delayMs])
  return [debounced, setDebounced]
}

export function TrafficPage() {
  const [section, setSection] = useState<Section>(initialSection)
  const [range, setRange] = useState('24h')
  const [kind, setKind] = useState('')
  const [dayFilter, setDayFilter] = useState('')
  const [methodFilter, setMethodFilter] = useState('')
  const [statusFilter, setStatusFilter] = useState('')
  const [ipFilter, setIpFilter] = useState('')
  const [ipExact, setIpExact] = useState(false)
  const [pathFilter, setPathFilter] = useState('')
  const [pathExact, setPathExact] = useState(false)
  const [uaFilter, setUaFilter] = useState('')
  const [requestIdFilter, setRequestIdFilter] = useState('')
  const [sensitiveOnly, setSensitiveOnly] = useState(false)

  const [debouncedIp, setDebouncedIp] = useDebounced(ipFilter, 220)
  const [debouncedPath, setDebouncedPath] = useDebounced(pathFilter, 220)
  const [debouncedUa, setDebouncedUa] = useDebounced(uaFilter, 220)
  const [debouncedRequestId, setDebouncedRequestId] = useDebounced(requestIdFilter, 220)

  const [logsPage, setLogsPage] = useState(1)
  const [logsPerPage, setLogsPerPage] = useState(50)

  const [pathsQuery, setPathsQuery] = useState('')
  const [debouncedPathsQuery] = useDebounced(pathsQuery, 220)
  const [pathsSort, setPathsSort] = useState('count')
  const [pathsPage, setPathsPage] = useState(1)
  const [pathsPerPage, setPathsPerPage] = useState(50)

  const [clientsQuery, setClientsQuery] = useState('')
  const [debouncedClientsQuery] = useDebounced(clientsQuery, 220)
  const [clientsSort, setClientsSort] = useState('count')
  const [clientsPage, setClientsPage] = useState(1)
  const [clientsPerPage, setClientsPerPage] = useState(30)

  const [summary, setSummary] = useState<TrafficSummary | null>(null)
  const [paths, setPaths] = useState<TrafficPathsResponse>(emptyPaths)
  const [clients, setClients] = useState<TrafficClients>(emptyClients)
  const [days, setDays] = useState<TrafficDayStat[]>([])
  const [logs, setLogs] = useState<TrafficLogsResponse>(emptyLogs)
  const [deleteTarget, setDeleteTarget] = useState<TrafficDeleteTarget | null>(null)
  const [banModalState, setBanModalState] = useState<{ open: boolean; ip?: string }>({ open: false })
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [reloadTick, setReloadTick] = useState(0)

  const selectSection = useCallback((next: Section) => {
    setSection(next)
    const target = next === 'overview' ? window.location.pathname : `${window.location.pathname}#${next}`
    window.history.replaceState(null, '', target)
  }, [])

  const resetPages = useCallback(() => {
    setLogsPage(1)
    setPathsPage(1)
    setClientsPage(1)
  }, [])

  const filterParams = useMemo<TrafficFilterParams>(() => ({
    range: dayFilter ? undefined : range,
    day: dayFilter || undefined,
    kind: kind || undefined,
    method: methodFilter || undefined,
    status: statusFilter || undefined,
    ip: debouncedIp.trim() || undefined,
    ip_exact: debouncedIp.trim() ? ipExact : undefined,
    path: debouncedPath.trim() || undefined,
    path_exact: debouncedPath.trim() ? pathExact : undefined,
    ua: debouncedUa.trim() || undefined,
    request_id: debouncedRequestId.trim() || undefined,
    sensitive: sensitiveOnly || undefined,
  }), [range, dayFilter, kind, methodFilter, statusFilter, debouncedIp, ipExact, debouncedPath, pathExact, debouncedUa, debouncedRequestId, sensitiveOnly])

  const filterSignature = JSON.stringify(filterParams)

  const hasSubFilter = Boolean(
    dayFilter || methodFilter || statusFilter || debouncedIp.trim() || debouncedPath.trim()
    || debouncedUa.trim() || debouncedRequestId.trim() || sensitiveOnly,
  )

  const activeChips = useMemo(() => {
    const list: { key: string; label: string; clear: () => void }[] = []
    if (dayFilter) {
      list.push({ key: 'day', label: `日期：${dayFilter} (UTC)`, clear: () => { setDayFilter(''); resetPages() } })
    }
    if (methodFilter) {
      list.push({ key: 'method', label: `方法：${methodFilter}`, clear: () => { setMethodFilter(''); resetPages() } })
    }
    if (statusFilter) {
      list.push({ key: 'status', label: `状态：${statusFilter}`, clear: () => { setStatusFilter(''); resetPages() } })
    }
    if (debouncedIp.trim()) {
      list.push({
        key: 'ip',
        label: `IP ${ipExact ? '=' : '含'} ${debouncedIp.trim()}`,
        clear: () => { setIpFilter(''); setDebouncedIp(''); setIpExact(false); resetPages() },
      })
    }
    if (debouncedPath.trim()) {
      list.push({
        key: 'path',
        label: `路径 ${pathExact ? '=' : '含'} ${debouncedPath.trim()}`,
        clear: () => { setPathFilter(''); setDebouncedPath(''); setPathExact(false); resetPages() },
      })
    }
    if (debouncedUa.trim()) {
      list.push({
        key: 'ua',
        label: `UA 含 ${debouncedUa.trim()}`,
        clear: () => { setUaFilter(''); setDebouncedUa(''); resetPages() },
      })
    }
    if (debouncedRequestId.trim()) {
      list.push({
        key: 'rid',
        label: `Request ID：${debouncedRequestId.trim()}`,
        clear: () => { setRequestIdFilter(''); setDebouncedRequestId(''); resetPages() },
      })
    }
    if (sensitiveOnly) {
      list.push({ key: 'sensitive', label: '仅看敏感', clear: () => { setSensitiveOnly(false); resetPages() } })
    }
    return list
  }, [dayFilter, methodFilter, statusFilter, debouncedIp, ipExact, debouncedPath, pathExact, debouncedUa, debouncedRequestId, sensitiveOnly, resetPages, setDebouncedIp, setDebouncedPath, setDebouncedUa, setDebouncedRequestId])

  const scopeLabel = useMemo(() => {
    const parts: string[] = []
    if (dayFilter) {
      parts.push(`${dayFilter} UTC`)
    } else {
      const label = summary?.ranges.find(r => r.code === range)?.label ?? range
      parts.push(`近 ${label}`)
    }
    if (kind) {
      const kLabel = summary?.kinds.find(k => k.code === kind)?.label ?? kind
      parts.push(kLabel)
    }
    if (methodFilter) parts.push(methodFilter)
    if (statusFilter) parts.push(statusFilter)
    if (debouncedIp.trim()) parts.push(`IP ${debouncedIp.trim()}`)
    if (debouncedPath.trim()) parts.push(`路径 ${debouncedPath.trim()}`)
    if (debouncedUa.trim()) parts.push(`UA ${debouncedUa.trim()}`)
    if (debouncedRequestId.trim()) parts.push(`ID ${debouncedRequestId.trim()}`)
    if (sensitiveOnly) parts.push('仅敏感')
    return parts.join(' · ')
  }, [dayFilter, summary, range, kind, methodFilter, statusFilter, debouncedIp, debouncedPath, debouncedUa, debouncedRequestId, sensitiveOnly])

  const clearAllFilters = useCallback(() => {
    setDayFilter('')
    setMethodFilter('')
    setStatusFilter('')
    setIpFilter('')
    setDebouncedIp('')
    setIpExact(false)
    setPathFilter('')
    setDebouncedPath('')
    setPathExact(false)
    setUaFilter('')
    setDebouncedUa('')
    setRequestIdFilter('')
    setDebouncedRequestId('')
    setSensitiveOnly(false)
    resetPages()
  }, [resetPages, setDebouncedIp, setDebouncedPath, setDebouncedUa, setDebouncedRequestId])

  const handleDrillDown = useCallback((patch: Partial<TrafficFilterParams>) => {
    if (patch.day !== undefined) setDayFilter(patch.day)
    if (patch.method !== undefined) setMethodFilter(patch.method)
    if (patch.status !== undefined) setStatusFilter(patch.status)
    if (patch.ip !== undefined) {
      setIpFilter(patch.ip)
      setDebouncedIp(patch.ip)
      setIpExact(Boolean(patch.ip_exact))
    }
    if (patch.path !== undefined) {
      setPathFilter(patch.path)
      setDebouncedPath(patch.path)
      setPathExact(Boolean(patch.path_exact))
    }
    if (patch.ua !== undefined) {
      setUaFilter(patch.ua)
      setDebouncedUa(patch.ua)
    }
    if (patch.request_id !== undefined) {
      setRequestIdFilter(patch.request_id)
      setDebouncedRequestId(patch.request_id)
    }
    if (patch.sensitive !== undefined) setSensitiveOnly(Boolean(patch.sensitive))
    resetPages()
    selectSection('logs')
  }, [resetPages, selectSection, setDebouncedIp, setDebouncedPath, setDebouncedUa, setDebouncedRequestId])

  useEffect(() => {
    const controller = new AbortController()
    setError('')
    api.trafficSummary(filterParams, controller.signal)
      .then(setSummary)
      .catch(err => {
        if (!controller.signal.aborted) setError(errorMessage(err))
      })
    return () => controller.abort()
  }, [filterSignature, reloadTick])

  useEffect(() => {
    const controller = new AbortController()
    if (section === 'paths') {
      api.trafficPaths({
        ...filterParams,
        q: debouncedPathsQuery.trim() || undefined,
        sort: pathsSort,
        page: pathsPage,
        per_page: pathsPerPage,
      }, controller.signal)
        .then(setPaths)
        .catch(err => {
          if (!controller.signal.aborted) setError(errorMessage(err))
        })
    } else if (section === 'clients') {
      api.trafficClients({
        ...filterParams,
        q: debouncedClientsQuery.trim() || undefined,
        sort: clientsSort,
        page: clientsPage,
        per_page: clientsPerPage,
      }, controller.signal)
        .then(setClients)
        .catch(err => {
          if (!controller.signal.aborted) setError(errorMessage(err))
        })
    } else if (section === 'logs') {
      api.trafficDays({
        kind: filterParams.kind,
        method: filterParams.method,
        status: filterParams.status,
        ip: filterParams.ip,
        ip_exact: filterParams.ip_exact,
        path: filterParams.path,
        path_exact: filterParams.path_exact,
        ua: filterParams.ua,
        request_id: filterParams.request_id,
        sensitive: filterParams.sensitive,
      }, controller.signal)
        .then(res => setDays(res.items))
        .catch(err => {
          if (!controller.signal.aborted) setError(errorMessage(err))
        })
      api.trafficLogs({
        ...filterParams,
        page: logsPage,
        per_page: logsPerPage,
      }, controller.signal)
        .then(setLogs)
        .catch(err => {
          if (!controller.signal.aborted) setError(errorMessage(err))
        })
    }
    return () => controller.abort()
  }, [
    section, filterSignature, reloadTick,
    debouncedPathsQuery, pathsSort, pathsPage, pathsPerPage,
    debouncedClientsQuery, clientsSort, clientsPage, clientsPerPage,
    logsPage, logsPerPage,
  ])

  const methods = summary?.methods ?? [
    { code: '', label: '全部方法' },
    { code: 'GET', label: 'GET' },
    { code: 'POST', label: 'POST' },
    { code: 'PUT', label: 'PUT' },
    { code: 'PATCH', label: 'PATCH' },
    { code: 'DELETE', label: 'DELETE' },
    { code: 'HEAD', label: 'HEAD' },
  ]

  return (
    <>
      <div className="traffic-head">
        <h1 className="page-title">流量统计</h1>
        {summary && section !== 'bans' && (
          <div className="traffic-controls">
            <div className={dayFilter ? 'traffic-is-dimmed' : undefined} title={dayFilter ? '已按指定 UTC 日期筛选，点击任意范围可切换回滚动窗口' : undefined}>
              <SegmentedControl
                ariaLabel="时间范围"
                options={summary.ranges.map(item => ({ value: item.code, label: item.label }))}
                value={range}
                onChange={next => {
                  setDayFilter('')
                  setRange(next)
                  resetPages()
                }}
              />
            </div>
            <SegmentedControl
              ariaLabel="请求类型"
              options={summary.kinds.map(item => ({ value: item.code, label: item.label }))}
              value={kind}
              onChange={next => {
                setKind(next)
                resetPages()
              }}
            />
          </div>
        )}
      </div>

      {error && <p className="error" role="alert">{error}</p>}
      {notice && (
        <div className="traffic-notice" role="status">
          <span>{notice}</span>
          <button type="button" className="traffic-chip-reset" onClick={() => setNotice('')}>关闭</button>
        </div>
      )}

      <SubNavLayout
        ariaLabel="流量统计导航"
        groups={trafficNavGroups}
        activeId={section}
        onSelect={selectSection}
      >
        {section !== 'bans' && (
        <section className="traffic-global-bar" aria-label="全局筛选">
          <div className="traffic-filter-bar">
            <select
              aria-label="HTTP 方法筛选"
              value={methodFilter}
              onChange={e => { setMethodFilter(e.target.value); resetPages() }}
            >
              {methods.map(m => (
                <option key={m.code || 'all'} value={m.code}>{m.label}</option>
              ))}
            </select>
            <select
              aria-label="状态码筛选"
              value={statusFilter}
              onChange={e => { setStatusFilter(e.target.value); resetPages() }}
            >
              <option value="">全部状态</option>
              {(summary?.statuses ?? []).map(s => (
                <option key={s.code} value={s.code}>{s.code} {s.label}</option>
              ))}
            </select>
            <input
              type="search"
              placeholder="按 IP 筛选…"
              value={ipFilter}
              onChange={e => { setIpFilter(e.target.value); setIpExact(false); resetPages() }}
            />
            <input
              type="search"
              placeholder="按请求路径筛选…"
              value={pathFilter}
              onChange={e => { setPathFilter(e.target.value); setPathExact(false); resetPages() }}
            />
            <label className="notify-switch is-inline">
              <input
                type="checkbox"
                checked={sensitiveOnly}
                onChange={e => { setSensitiveOnly(e.target.checked); resetPages() }}
              />
              <span>仅看敏感</span>
            </label>
            {hasSubFilter && (
              <button
                type="button"
                className="button secondary traffic-btn-sm traffic-danger-btn"
                onClick={() => setDeleteTarget({
                  label: scopeLabel,
                  request: { ...filterParams },
                })}
              >
                清理匹配记录
              </button>
            )}
          </div>

          {activeChips.length > 0 && (
            <div className="traffic-chip-bar">
              {activeChips.map(chip => (
                <button
                  key={chip.key}
                  type="button"
                  className="traffic-chip"
                  onClick={chip.clear}
                  title="点击移除此筛选条件"
                >
                  <span>{chip.label}</span>
                  <span aria-hidden="true">×</span>
                </button>
              ))}
              <button
                type="button"
                className="traffic-chip-reset"
                onClick={clearAllFilters}
              >
                重置筛选
              </button>
            </div>
          )}
        </section>
        )}

        <AnimatePresence mode="wait">
          <motion.div
            key={section}
            style={{ minInlineSize: 0 }}
            {...sectionMotion}
          >
            {section === 'overview' && summary && (
              <OverviewSection
                summary={summary}
                filter={filterParams}
                onDrillDown={handleDrillDown}
                onRequestDelete={setDeleteTarget}
              />
            )}
            {section === 'paths' && (
              <PathsSection
                data={paths}
                scopeLabel={scopeLabel}
                scopeRequest={filterParams}
                query={pathsQuery}
                sort={pathsSort}
                perPage={pathsPerPage}
                onQueryChange={q => { setPathsQuery(q); setPathsPage(1) }}
                onSortChange={s => { setPathsSort(s); setPathsPage(1) }}
                onPerPageChange={n => { setPathsPerPage(n); setPathsPage(1) }}
                onPageChange={setPathsPage}
                onDrillDown={handleDrillDown}
                onRequestDelete={setDeleteTarget}
              />
            )}
            {section === 'clients' && (
              <ClientsSection
                data={clients}
                scopeLabel={scopeLabel}
                scopeRequest={filterParams}
                query={clientsQuery}
                sort={clientsSort}
                perPage={clientsPerPage}
                onQueryChange={q => { setClientsQuery(q); setClientsPage(1) }}
                onSortChange={s => { setClientsSort(s); setClientsPage(1) }}
                onPerPageChange={n => { setClientsPerPage(n); setClientsPage(1) }}
                onPageChange={setClientsPage}
                onDrillDown={handleDrillDown}
                onRequestDelete={setDeleteTarget}
                onBanIP={ip => setBanModalState({ open: true, ip })}
              />
            )}
            {section === 'logs' && (
              <LogsSection
                days={days}
                logs={logs}
                dayFilter={dayFilter}
                uaFilter={uaFilter}
                requestIdFilter={requestIdFilter}
                perPage={logsPerPage}
                selectionResetKey={`${filterSignature}:${reloadTick}`}
                onSelectDay={day => { setDayFilter(day); resetPages() }}
                onUaChange={v => { setUaFilter(v); resetPages() }}
                onRequestIdChange={v => { setRequestIdFilter(v); resetPages() }}
                onPerPageChange={n => { setLogsPerPage(n); setLogsPage(1) }}
                onPageChange={setLogsPage}
                onDrillDown={handleDrillDown}
                onRequestDelete={setDeleteTarget}
                onBanIP={ip => setBanModalState({ open: true, ip })}
                onRefresh={() => setReloadTick(v => v + 1)}
              />
            )}
            {section === 'bans' && (
              <BansSection
                onDrillDown={handleDrillDown}
                onOpenBanModal={ip => setBanModalState({ open: true, ip })}
                reloadTick={reloadTick}
                onChanged={msg => {
                  setNotice(msg)
                  setReloadTick(v => v + 1)
                }}
              />
            )}
          </motion.div>
        </AnimatePresence>
      </SubNavLayout>

      <BanIPModal
        open={banModalState.open}
        initialIP={banModalState.ip}
        onClose={() => setBanModalState({ open: false })}
        onSaved={item => {
          setBanModalState({ open: false })
          setNotice(`已封禁 IP ${item.ip}${item.expires_at ? '' : '（永久）'}。`)
          setReloadTick(v => v + 1)
        }}
      />

      <DeleteConfirmModal
        target={deleteTarget}
        onClose={() => setDeleteTarget(null)}
        onDeleted={res => {
          const clearedDay = deleteTarget?.request.day
          setDeleteTarget(null)
          if (clearedDay && clearedDay === dayFilter && !deleteTarget?.request.ip && !deleteTarget?.request.path && !deleteTarget?.request.method && !deleteTarget?.request.status && !deleteTarget?.request.sensitive) {
            setDayFilter('')
          }
          const summaryMsg = res.rollup_deleted > 0
            ? `已清理 ${res.events_deleted} 条请求明细与 ${res.rollup_deleted} 条分钟汇总。`
            : `已清理 ${res.events_deleted} 条请求明细。`
          setNotice(summaryMsg)
          resetPages()
          setReloadTick(v => v + 1)
        }}
      />
    </>
  )
}
