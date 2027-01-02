import { useEffect, useState } from 'react'
import { api, errorMessage, type ProcessSnapshot } from '../api'

const columns = [
  ['comm','进程'], ['pid','PID'], ['ppid','父 PID'], ['cpu_percent','CPU'],
  ['rss_bytes','内存'], ['threads','线程'], ['io_read_bps','读取/s'], ['io_write_bps','写入/s'],
] as const

function bytes(n: number) {
  if (n < 1024) return n + ' B'
  return n < 1048576 ? (n / 1024).toFixed(1) + ' KiB' : (n / 1048576).toFixed(1) + ' MiB'
}

export function ProcessView({ id, command }: { id: number; command: boolean }) {
  const [snap, setSnap] = useState<ProcessSnapshot>()
  const [error, setError] = useState('')
  const [refresh, setRefresh] = useState(0)
  const [search, setSearch] = useState('')
  const [sort, setSort] = useState<typeof columns[number][0]>('cpu_percent')
  const [asc, setAsc] = useState(false)
  useEffect(() => {
    let timer: number | undefined
    let request: AbortController | undefined
    async function load() {
      window.clearTimeout(timer)
      request?.abort()
      if (document.hidden) { setSnap(undefined); return }
      const controller = new AbortController()
      request = controller
      try {
        const data = await api.processes(id, controller.signal)
        if (controller.signal.aborted) return
        setSnap(data)
        setError('')
        timer = window.setTimeout(load, 3000)
      } catch (err) {
        if (controller.signal.aborted) return
        setSnap(undefined)
        setError(errorMessage(err))
      }
    }
    void load()
    document.addEventListener('visibilitychange', load)
    return () => {
      document.removeEventListener('visibilitychange', load)
      request?.abort()
      window.clearTimeout(timer)
    }
  }, [id, refresh])
  const q = search.trim().toLowerCase()
  const rows = (snap?.entries ?? []).filter(p => p.comm.toLowerCase().includes(q) || String(p.pid).includes(q))
  rows.sort((a,b) => (asc ? 1 : -1) * (sort === 'comm' ? a.comm.localeCompare(b.comm) : (a[sort] ?? 0) - (b[sort] ?? 0)))
  return <section className="process-view">
    <div className="process-tools">
      <input type="search" aria-label="搜索进程或 PID" placeholder="搜索进程或 PID" value={search}
        onKeyDown={e => { if (e.key === 'Enter') e.preventDefault() }} onChange={e => setSearch(e.target.value)} />
      <small>{snap ? rows.length + ' / ' + (snap.total ?? rows.length) + ' · ' + new Date(snap.ts * 1000).toLocaleTimeString() : error ? '已暂停' : '采集中…'}</small>
      <button type="button" className="button secondary" onClick={() => setRefresh(v => v + 1)}>刷新</button>
    </div>
    {error && <p className="error" role="alert">{error} 请确认节点在线且已同步查看权限。</p>}
    {snap && <>
      {snap.total > snap.entries.length && <p>快照达到大小上限，仅显示部分进程。</p>}
      <div className="traffic-table-wrap"><table className="traffic-table"><thead><tr>
        {columns.map(([key,label]) => <th key={key} aria-sort={key !== sort ? 'none' : asc ? 'ascending' : 'descending'}>
          <button type="button" onClick={() => { setSort(key); setAsc(key === sort ? !asc : key === 'comm') }}>{label}{sort === key && (asc ? ' ↑' : ' ↓')}</button>
        </th>)}
      </tr></thead><tbody>{rows.map(p => <tr key={p.pid}>
        <td>{p.comm}{command && p.cmdline && <small>{p.cmdline}</small>}</td>
        <td>{p.pid}</td><td>{p.ppid ?? '—'}</td><td>{p.cpu_percent}%</td><td>{bytes(p.rss_bytes)}</td>
        <td>{p.threads ?? '—'}</td><td>{bytes(p.io_read_bps ?? 0)}</td><td>{bytes(p.io_write_bps ?? 0)}</td>
      </tr>)}</tbody></table></div>
      {!rows.length && <p>没有匹配的进程</p>}
    </>}
  </section>
}
