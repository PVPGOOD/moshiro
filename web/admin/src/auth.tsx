import { createContext, useCallback, useContext, useEffect, useState, type ReactNode } from 'react'
import { api, ApiError, loginTo, setCsrf } from '@shared/api/client'
import { getBase, normalizeBase, setSource, setToken } from '@shared/api/source'
import type { LoginResponse, MeDto, SetupStatusDto } from '@shared/api/types'
import { signInWithPasskey } from '@shared/api/webauthn'

interface Auth {
  me: MeDto | null
  ready: boolean
  /** 用户名密码登录。`base` 是新添加的后端地址（登录成功才保存）；不给就登录当前连着的后端。 */
  login: (username: string, password: string, base?: string) => Promise<void>
  /** passkey 登录（只对页面所在的后端；passkey 绑定在后端的域名上）。 */
  loginWithPasskey: (opts?: { conditional?: boolean; signal?: AbortSignal }) => Promise<void>
  logout: () => Promise<void>
  /** 面板里还没有任何用户：显示认领向导（创建管理员 → 注册 passkey → 建立信任根）。向导走完（或离开）之前一直为真。 */
  setupActive: boolean
  /** 向导第一步：用后端日志里的认领码创建第一个管理员，并马上以他登录。 */
  completeSetup: (claimCode: string, username: string, password: string) => Promise<void>
  /** 离开向导，进入面板。 */
  finishSetup: () => void
}

const AuthContext = createContext<Auth | null>(null)

export function AuthProvider({ children }: { children: ReactNode }) {
  const [me, setMe] = useState<MeDto | null>(null)
  const [ready, setReady] = useState(false)
  const [setupActive, setSetupActive] = useState(false)

  useEffect(() => {
    api
      .get<MeDto>('/api/admin/auth/me')
      .then((m) => {
        setCsrf(m.csrf_token ?? null)
        setMe(m)
      })
      .catch(async (e: unknown) => {
        if (!(e instanceof ApiError) || (e.status !== 401 && e.status !== 403)) {
          console.error(e)
          return
        }
        // 没登录：如果面板里连一个用户都没有，就是第一次打开，进认领向导（只对页面所在的这个后端）
        if (!getBase()) {
          try {
            const status = await api.get<SetupStatusDto>('/api/admin/auth/setup')
            if (status.needs_setup) setSetupActive(true)
          } catch {
            // 取不到就当作普通登录页
          }
        }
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
    // 登录响应没有能力列表：登录后取一次当前身份
    setMe(await api.get<MeDto>('/api/admin/auth/me'))
  }, [])

  const loginWithPasskey = useCallback(async (opts?: { conditional?: boolean; signal?: AbortSignal }) => {
    const r = await signInWithPasskey(opts)
    setCsrf(r.csrf_token)
    setMe(await api.get<MeDto>('/api/admin/auth/me'))
  }, [])

  const completeSetup = useCallback(async (claimCode: string, username: string, password: string) => {
    const r = await api.post<LoginResponse>('/api/admin/auth/setup', { claim_code: claimCode, username, password })
    setCsrf(r.csrf_token)
    setMe(await api.get<MeDto>('/api/admin/auth/me'))
  }, [])

  const finishSetup = useCallback(() => setSetupActive(false), [])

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

  return <AuthContext.Provider value={{ me, ready, login, loginWithPasskey, logout, setupActive, completeSetup, finishSetup }}>{children}</AuthContext.Provider>
}

export function useAuth(): Auth {
  const value = useContext(AuthContext)
  if (!value) throw new Error('AuthProvider is missing')
  return value
}
