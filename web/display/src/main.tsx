import { useEffect, useState } from 'react'
import { createRoot } from 'react-dom/client'
import './style.css'

const statusText: Record<string, string> = {
  checking: '检查中',
  initializing: '初始化中',
  healthy: '健康中',
  updating: '更新中',
  maintenance: '维护中',
  degraded: '降级',
  online: '已连接',
  offline: '连接失败',
}

function App() {
  const [status, setStatus] = useState<string>('checking')

  async function checkBackend() {
    setStatus('checking')
    try {
      const response = await fetch('/api/v1/display/healthz', { signal: AbortSignal.timeout(5000) })
      if (!response.ok) throw new Error(`HTTP ${response.status}`)
      const health = await response.json()
      if (health.status !== 'ok') {
        setStatus('offline')
      } else {
        setStatus(typeof health.state === 'string' && health.state in statusText ? health.state : 'online')
      }
    } catch {
      setStatus('offline')
    }
  }

  useEffect(() => {
    void checkBackend()
  }, [])

  return (
    <main>
      <h1>Moshiro</h1>
      <section aria-labelledby="backend-heading">
        <div className="connection">
          <h2 id="backend-heading">后端连接</h2>
          <p className="status" data-state={status} role="status">{statusText[status]}</p>
        </div>
        <button type="button" disabled={status === 'checking'} onClick={checkBackend}>
          重新检查
        </button>
        {status === 'offline' && <p className="hint">检查后端是否已启动，然后重试。</p>}
      </section>
    </main>
  )
}

createRoot(document.getElementById('root')!).render(<App />)
