import { ShieldCheck } from 'lucide-react'
import { useCallback, useEffect, useState } from 'react'
import { api, ApiError, setElevationHandler } from '@shared/api/client'
import type { ElevationDto, Page } from '@shared/api/types'
import { ELEVATED_EVENT, elevate, passkeySupported, type ElevationClass } from '@shared/api/webauthn'
import { useAuth } from './auth'

const NAMES: Record<string, string> = { enroll: '添加节点', revoke: '吊销', credential: '改凭证' }

function remaining(until: string, now: number): string {
  const seconds = Math.max(0, Math.round((Date.parse(until) - now) / 1000))
  return seconds >= 60 ? `${Math.ceil(seconds / 60)} 分钟` : `${seconds} 秒`
}

/**
 * 敏感操作要先触碰 passkey：这里注册全局的处理函数（API 返回 `elevation_required` 时自动弹出触碰，成功后重试原请求），
 * 并在侧栏显示当前会话开着的提权窗口和剩余时间，可以提前结束。
 */
export function ElevationBar() {
  const { me } = useAuth()
  const [windows, setWindows] = useState<ElevationDto[]>([])
  const [now, setNow] = useState(() => Date.now())
  const signedIn = !!me?.user_id

  const refresh = useCallback(() => {
    if (!signedIn) return
    api
      .get<Page<ElevationDto>>('/api/admin/auth/elevation')
      .then((page) => setWindows(page.items))
      .catch(() => undefined)
  }, [signedIn])

  useEffect(() => {
    if (!signedIn || !passkeySupported()) return undefined
    setElevationHandler(async (kind) => {
      try {
        return await elevate(kind as ElevationClass)
      } catch (e) {
        if (e instanceof ApiError && e.status === 400) throw new Error('先添加一个 Passkey 才能做这个操作（系统 → 用户 → 我的 Passkey）')
        throw e
      }
    })
    refresh()
    window.addEventListener(ELEVATED_EVENT, refresh)
    const tick = setInterval(() => setNow(Date.now()), 1000)
    return () => {
      setElevationHandler(null)
      window.removeEventListener(ELEVATED_EVENT, refresh)
      clearInterval(tick)
    }
  }, [signedIn, refresh])

  const open = windows.filter((w) => Date.parse(w.expires_at) > now)
  if (open.length === 0) return null
  return (
    <div className="notice" style={{ margin: '0 0 8px', padding: '8px 10px' }}>
      <div className="row" style={{ gap: 6 }}>
        <ShieldCheck size={16} />
        <b>已用 Passkey 确认</b>
        <button
          type="button"
          className="btn small text right"
          onClick={() => {
            api.del('/api/admin/auth/elevation').then(() => setWindows([])).catch(() => undefined)
          }}
        >
          结束
        </button>
      </div>
      {open.map((w) => (
        <div key={w.class} className="faint" style={{ fontSize: 12 }}>
          {NAMES[w.class] ?? w.class}：还剩 {remaining(w.expires_at, now)}
        </div>
      ))}
    </div>
  )
}
