import { KeyRound } from 'lucide-react'
import { useEffect, useState } from 'react'
import { api } from '@shared/api/client'
import { getBase } from '@shared/api/source'
import type { Page, PasskeyDto } from '@shared/api/types'
import { passkeySupported } from '@shared/api/webauthn'
import { Dialog } from '@shared/ui'
import { useAuth } from './auth'
import { PasskeyAddForm } from './pages/PasskeyAdd'

const SNOOZE_KEY = 'moshiro.passkey_nag_until'
const SNOOZE_MS = 7 * 24 * 3600 * 1000

function snoozed(): boolean {
  try {
    return Number(localStorage.getItem(SNOOZE_KEY) ?? 0) > Date.now()
  } catch {
    return false
  }
}

/**
 * 登录之后，如果这个用户还没有 Passkey，提醒他添加：Passkey 登录不用输密码，而且只有 passkey 登录的会话以后能做加节点这类信任操作。
 * 只对页面所在的后端提醒（passkey 绑定在后端的域名上）；「稍后提醒」7 天内不再出现。
 */
export function PasskeyNotice() {
  const { me } = useAuth()
  const [missing, setMissing] = useState(false)
  const [adding, setAdding] = useState(false)

  useEffect(() => {
    if (!me?.user_id || getBase() || !passkeySupported() || snoozed()) return
    let alive = true
    api
      .get<Page<PasskeyDto>>('/api/admin/auth/passkeys')
      .then((list) => alive && setMissing(list.items.length === 0))
      .catch(() => undefined)
    return () => {
      alive = false
    }
  }, [me?.user_id])

  if (!missing) return null
  const later = () => {
    try {
      localStorage.setItem(SNOOZE_KEY, String(Date.now() + SNOOZE_MS))
    } catch {
      // 存不了也只是下次还会提醒
    }
    setMissing(false)
  }
  return (
    <div className="notice" style={{ marginBottom: 16 }}>
      <div className="row wrap">
        <KeyRound size={16} />
        <span>
          <b>还没有 Passkey</b>：不注册 Passkey、不建立信任根就无法添加 Agent 和 Probe，现在只能做基础管理（架构如此：节点只信任由 Passkey 签名的信任根）。Passkey 也可以用来登录，不用输密码。
        </span>
        <span className="right row">
          <button type="button" className="btn small text" onClick={later}>
            7 天后再提醒
          </button>
          <button type="button" className="btn small primary" onClick={() => setAdding(true)}>
            现在添加
          </button>
        </span>
      </div>
      {adding ? (
        <Dialog
          title="添加 Passkey"
          onClose={() => setAdding(false)}
          actions={
            <button type="button" className="btn text" onClick={() => setAdding(false)}>
              关闭
            </button>
          }
        >
          <p className="muted" style={{ marginBottom: 12 }}>
            建议至少注册两个（比如这台电脑和手机），其中一个丢了还能登录。也可以随时在「系统 → 用户 → 我的 Passkey」里管理。
          </p>
          <PasskeyAddForm
            compact
            onAdded={() => {
              setAdding(false)
              setMissing(false)
            }}
          />
        </Dialog>
      ) : null}
    </div>
  )
}
