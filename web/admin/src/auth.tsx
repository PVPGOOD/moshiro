import { createContext, useCallback, useContext, useEffect, useState, type ReactNode } from 'react'
import { api, ApiError, loginTo, setCsrf } from '@shared/api/client'
import { getBase, normalizeBase, setSource, setToken } from '@shared/api/source'
import type { LoginResponse, MeDto } from '@shared/api/types'

interface Auth {
  me: MeDto | null
  ready: boolean
  /** 用户名密码登录。`base` 是新添加的后端地址（登录成功才保存）；不给就登录当前连着的后端。 */
  login: (username: string, password: string, base?: string) => Promise<void>
  logout: () => Promise<void>
}

const AuthContext = createContext<Auth | null>(null)

export function AuthProvider({ children }: { children: ReactNode }) {
  const [me, setMe] = useState<MeDto | null>(null)
  const [ready, setReady] = useState(false)

  useEffect(() => {
    api
      .get<MeDto>('/api/admin/auth/me')
      .then((m) => {
        setCsrf(m.csrf_token ?? null)
        setMe(m)
      })
      .catch((e: unknown) => {
        if (!(e instanceof ApiError) || (e.status !== 401 && e.status !== 403)) console.error(e)
      })
      .finally(() => setReady(true))
  }, [])

  const login = useCallback(async (username: string, password: string, newBase?: string) => {
    const base = newBase ? normalizeBase(newBase) : getBase()
    if (base) {
      // 别的后端：跨域用不了 Cookie，登录后拿回会话令牌存进浏览器（对用户不可见）
      const session = await loginTo(base, username, password)
      setSource(base, session)
      try {
        const m = await api.get<MeDto>('/api/admin/auth/me')
        setCsrf(m.csrf_token ?? null)
        setMe(m)
      } catch (e) {
        setToken('')
        throw e
      }
      return
    }
    const r = await api.post<LoginResponse>('/api/admin/auth/login', { username, password })
    setCsrf(r.csrf_token)
    setMe({ kind: 'user', scope: 'admin', user_id: r.user_id, username: r.username, csrf_token: r.csrf_token })
  }, [])

  const logout = useCallback(async () => {
    try {
      await api.post('/api/admin/auth/logout')
    } catch {
      // 会话已经失效也没关系，下面照样清掉本地的
    } finally {
      setToken('')
      setCsrf(null)
      setMe(null)
    }
  }, [])

  return <AuthContext.Provider value={{ me, ready, login, logout }}>{children}</AuthContext.Provider>
}

export function useAuth(): Auth {
  const value = useContext(AuthContext)
  if (!value) throw new Error('AuthProvider is missing')
  return value
}
