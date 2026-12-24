import { useCallback, useEffect, useState } from 'react'
import { createRoot } from 'react-dom/client'
import './style.css'

type ThemePalette = 'neutral' | 'cool' | 'warm'

type StateOption = {
  code: string
  label: string
  tone?: string
}

type PublicNode = {
  name: string
  region: string
  state: string
  state_label: string
  state_tone: string
  work_state: string
  work_state_label: string
  work_state_tone: string
  protocols: string[]
  last_heartbeat_at?: string
}

type PublicSummary = {
  total: number
  online: number
  degraded: number
  offline: number
  pending: number
}

type AgentsResponse = {
  summary: PublicSummary
  items: PublicNode[]
  state_options: StateOption[]
}

const THEME_KEY = 'moshiro_theme_palette'
const THEMES: readonly { code: ThemePalette; label: string; color: string }[] = [
  { code: 'neutral', label: '纯净中性白', color: '#fafafa' },
  { code: 'cool', label: '微冷白', color: '#eef1f5' },
  { code: 'warm', label: '微暖纸白', color: '#f3f1eb' },
]

function initTheme(): ThemePalette {
  try {
    const saved = localStorage.getItem(THEME_KEY) as ThemePalette | null
    if (saved === 'neutral' || saved === 'cool' || saved === 'warm') {
      document.documentElement.dataset.theme = saved
      return saved
    }
  } catch {
    // ignore storage errors
  }
  document.documentElement.dataset.theme = 'neutral'
  return 'neutral'
}

const initialPalette = initTheme()

function relativeTime(iso?: string): string {
  if (!iso) return '尚未上报'
  const diffSec = Math.max(0, Math.floor((Date.now() - new Date(iso).getTime()) / 1000))
  if (Number.isNaN(diffSec)) return '—'
  if (diffSec < 60) return `${diffSec} 秒前`
  if (diffSec < 3600) return `${Math.floor(diffSec / 60)} 分钟前`
  if (diffSec < 86400) return `${Math.floor(diffSec / 3600)} 小时前`
  return `${Math.floor(diffSec / 86400)} 天前`
}

function backendTone(state: string): string {
  if (state === 'healthy' || state === 'online') return 'success'
  if (state === 'initializing' || state === 'checking') return 'warning'
  return 'danger'
}

function App() {
  const [theme, setTheme] = useState<ThemePalette>(initialPalette)
  const [backendState, setBackendState] = useState('checking')
  const [backendLabel, setBackendLabel] = useState('检查中')
  const [data, setData] = useState<AgentsResponse | null>(null)
  const [filter, setFilter] = useState('all')
  const [refreshing, setRefreshing] = useState(false)

  function pickTheme(next: ThemePalette) {
    setTheme(next)
    document.documentElement.dataset.theme = next
    try { localStorage.setItem(THEME_KEY, next) } catch {}
  }

  const refresh = useCallback(async (signal?: AbortSignal) => {
    setRefreshing(true)
    try {
      const [hRes, aRes] = await Promise.all([
        fetch('/api/v1/display/healthz', { signal }),
        fetch('/api/v1/display/agents', { signal }),
      ])
      if (hRes.ok) {
        const health = await hRes.json()
        if (health.status === 'ok') {
          setBackendState(typeof health.state === 'string' ? health.state : 'online')
          setBackendLabel(typeof health.state_label === 'string' ? health.state_label : '正常')
        } else {
          setBackendState('offline')
          setBackendLabel('异常')
        }
      } else {
        setBackendState('offline')
        setBackendLabel('离线')
      }
      if (aRes.ok) {
        const agents = await aRes.json() as AgentsResponse
        setData(agents)
      }
    } catch {
      if (!signal?.aborted) {
        setBackendState('offline')
        setBackendLabel('连接失败')
      }
    } finally {
      if (!signal?.aborted) setRefreshing(false)
    }
  }, [])

  useEffect(() => {
    const controller = new AbortController()
    void refresh(controller.signal)
    const timer = window.setInterval(() => {
      void refresh()
    }, 5000)
    return () => {
      controller.abort()
      window.clearInterval(timer)
    }
  }, [refresh])

  const summary = data?.summary ?? { total: 0, online: 0, degraded: 0, offline: 0, pending: 0 }
  const items = data?.items ?? []
  const filtered = filter === 'all' ? items : items.filter(n => n.state === filter)

  return (
    <main className="display-shell">
      <header className="display-head">
        <h1 className="display-brand">Moshiro</h1>
        <div className="display-actions">
          <div className="theme-dots" role="group" aria-label="亮色白系主题">
            {THEMES.map(t => (
              <button
                key={t.code}
                type="button"
                className="theme-dot"
                title={t.label}
                aria-label={t.label}
                aria-pressed={theme === t.code}
                style={{ backgroundColor: t.color }}
                onClick={() => pickTheme(t.code)}
              />
            ))}
          </div>
          <button
            type="button"
            className="icon-btn"
            aria-label="刷新状态"
            title="刷新"
            disabled={refreshing}
            onClick={() => void refresh()}
          >
            <svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="M21 12a9 9 0 11-2.64-6.36L21 8" />
              <path d="M21 3v5h-5" />
            </svg>
          </button>
        </div>
      </header>

      <section className="summary-bar" aria-label="节点状态总览">
        <dl className="summary-stats">
          <div className="summary-stat"><dt>节点</dt><dd>{summary.total}</dd></div>
          <span className="summary-divider" aria-hidden="true" />
          <div className="summary-stat"><dt>在线</dt><dd>{summary.online}</dd></div>
          <div className="summary-stat"><dt>异常</dt><dd>{summary.degraded}</dd></div>
          <div className="summary-stat"><dt>离线</dt><dd>{summary.offline}</dd></div>
          <div className="summary-stat"><dt>待接入</dt><dd>{summary.pending}</dd></div>
        </dl>
        <span className="badge" data-tone={backendTone(backendState)} role="status">
          后端 {backendLabel}
        </span>
      </section>

      <div className="filter-bar">
        <div className="segmented" role="group" aria-label="状态筛选">
          <button type="button" aria-pressed={filter === 'all'} onClick={() => setFilter('all')}>
            全部 ({summary.total})
          </button>
          {(data?.state_options ?? []).map(opt => (
            <button key={opt.code} type="button" aria-pressed={filter === opt.code} onClick={() => setFilter(opt.code)}>
              {opt.label}
            </button>
          ))}
        </div>
        <p className="muted-note">每 5 秒自动刷新</p>
      </div>

      {filtered.length === 0 ? (
        <div className="empty-card">
          <strong>{summary.total === 0 ? '暂无在线节点' : '当前筛选无匹配节点'}</strong>
          <span>{summary.total === 0 ? '节点接入后将自动出现在此页面。' : '尝试切换上方状态筛选。'}</span>
        </div>
      ) : (
        <section className="node-grid" aria-label="节点列表">
          {filtered.map(node => (
            <article key={node.name} className="node-card">
              <div className="node-card-head">
                <h2 className="node-name">{node.name}</h2>
                <span className="badge" data-tone={node.state_tone}>{node.state_label}</span>
              </div>
              <div className="node-meta">
                {node.region && <span>{node.region}</span>}
                <span className="node-proto">{node.protocols.map(p => p.toUpperCase()).join(' / ')}</span>
              </div>
              <div className="node-meta">
                <span>{node.work_state_label}</span>
                <span>·</span>
                <span>{relativeTime(node.last_heartbeat_at)}</span>
              </div>
            </article>
          ))}
        </section>
      )}
    </main>
  )
}

createRoot(document.getElementById('root')!).render(<App />)
