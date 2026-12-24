import { useEffect, useState } from 'react'
import { createRoot } from 'react-dom/client'
import './style.css'

function App() {
  const [status, setStatus] = useState<string>('checking')
  const [label, setLabel] = useState<string>('检查中')

  async function checkBackend() {
    setStatus('checking')
    setLabel('检查中')
    try {
      const response = await fetch('/api/v1/display/healthz', { signal: AbortSignal.timeout(5000) })
      if (!response.ok) throw new Error(`HTTP ${response.status}`)
      const health = await response.json()
      if (health.status !== 'ok') {
        setStatus('offline')
        setLabel('连接失败')
      } else {
        setStatus(typeof health.state === 'string' ? health.state : 'online')
        setLabel(typeof health.state_label === 'string' ? health.state_label : '已连接')
      }
    } catch {
      setStatus('offline')
      setLabel('连接失败')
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
          <p className="status" data-state={status} role="status">{label}</p>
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
