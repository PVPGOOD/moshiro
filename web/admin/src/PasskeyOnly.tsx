import { KeyRound, LogOut } from 'lucide-react'
import { useEffect, useState } from 'react'
import { api } from '@shared/api/client'
import { getBase } from '@shared/api/source'
import type { Page, PasskeyDto } from '@shared/api/types'
import { passkeySupported } from '@shared/api/webauthn'
import { useAuth } from './auth'
import { PasskeyAddForm } from './pages/PasskeyAdd'

/**
 * 用密码登录的会话没有任何管理能力，只能做一件事：添加 Passkey。
 * 之后要用 Passkey 登录才能管理节点、令牌和设置——密码泄露最多只能让人给你的账号加一个 Passkey 的机会（还要你已有的 Passkey 批准第二个）。
 */
export function PasskeyOnly() {
  const { me, logout } = useAuth()
  const [count, setCount] = useState<number | null>(null)

  const load = () => {
    api
      .get<Page<PasskeyDto>>('/api/admin/auth/passkeys')
      .then((list) => setCount(list.items.length))
      .catch(() => setCount(null))
  }
  useEffect(load, [])

  const remote = !!getBase()
  return (
    <div className="login">
      <div className="card stack" style={{ maxWidth: 520 }}>
        <div>
          <h1>MoShiro</h1>
          <p className="muted">
            {me?.username}，你是用密码登录的。
          </p>
        </div>
        <div className="notice">用密码登录的会话不能管理任何东西，只能添加 Passkey。添加之后退出，用 Passkey 重新登录。</div>
        {remote ? (
          <div className="notice warn">这是另一个后端：Passkey 绑定在后端自己的域名上，请直接打开那个后端的管理端地址再登录。</div>
        ) : !passkeySupported() ? (
          <div className="notice warn">这个浏览器不支持 Passkey（需要 HTTPS 或 localhost）。</div>
        ) : count === 0 || count === null ? (
          <div className="stack">
            <div className="row" style={{ gap: 8 }}>
              <KeyRound size={16} />
              <b>添加你的第一个 Passkey</b>
            </div>
            <PasskeyAddForm compact onAdded={load} />
          </div>
        ) : (
          <div className="notice">你已经有 {count} 个 Passkey。退出后用 Passkey 登录即可。</div>
        )}
        <div>
          <button type="button" className="btn primary" onClick={() => void logout()}>
            <LogOut size={16} />
            退出，用 Passkey 登录
          </button>
        </div>
      </div>
    </div>
  )
}
