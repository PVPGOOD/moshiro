import { useEffect, useState } from 'react'

export function SessionLink() {
  const [role, setRole] = useState('')

  useEffect(() => {
    let current: AbortController | undefined
    async function sync() {
      if (document.hidden) return
      current?.abort()
      const controller = new AbortController()
      current = controller
      try {
        const response = await fetch('/api/v1/auth/status', { cache: 'no-store', signal: controller.signal })
        const session = response.ok ? await response.json() : null
        if (!controller.signal.aborted) setRole(session?.role ?? '')
      } catch {
        if (!controller.signal.aborted) setRole('')
      }
    }

    void sync()
    document.addEventListener('visibilitychange', sync)
    window.addEventListener('pageshow', sync)
    const timer = window.setInterval(sync, 60000)
    return () => {
      current?.abort()
      window.clearInterval(timer)
      window.removeEventListener('pageshow', sync)
      document.removeEventListener('visibilitychange', sync)
    }
  }, [])

  if (role === 'admin') return <a className="tonal-btn session-link" href="/overview">进入后台</a>
  return <a className="tonal-btn session-link" href="/login">{role ? '切换账号' : '登录'}</a>
}
