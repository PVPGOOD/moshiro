import { useEffect, useState } from 'react'
import { api } from '@shared/api/client'
import type { TrustStateDto } from '@shared/api/types'

/**
 * 选这个节点的属主（必选，至少一把）：节点绑定在哪几个账户的哪几把 passkey 上，它的 extension 会话（web ssh 等，以后）和加密内容只认它们。只是选，不需要触碰 Passkey：
 * 选定的凭证 id 会写进安装命令，节点装上时固定在本地，之后面板改不了。默认是操作员集合里的全部。
 * 还没有建立信任根时不显示选项，只提示去建立。
 */
export function OwnerPicker({ value, onChange }: { value: string[] | null; onChange: (next: string[]) => void }) {
  const [trust, setTrust] = useState<TrustStateDto>()

  useEffect(() => {
    let alive = true
    api
      .get<TrustStateDto>('/api/admin/trust')
      .then((t) => {
        if (!alive) return
        setTrust(t)
        if (value === null) onChange(t.operators ?? [])
      })
      .catch(() => undefined)
    return () => {
      alive = false
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  if (!trust) return null
  if (!trust.initialized) {
    return (
      <div className="notice warn">
        还没有建立信任根，所以现在无法添加 Agent 和 Probe：每个节点都要绑定到属主的 Passkey 上，节点只信任由 Passkey 签名的信任根。没有信任根时只能进入面板做基础管理，这是架构如此。请先到「系统 → 信任」注册 Passkey 并建立信任根。
      </div>
    )
  }

  const chosen = new Set(value ?? [])
  const details = new Map((trust.operator_details ?? []).map((d) => [d.credential_id, d] as const))
  // 绑定到哪个账户的哪把 Passkey：「Passkey 名称 · 账户」；对不上任何已注册的 Passkey 时标明
  const name = (id: string) => {
    const d = details.get(id)
    return d?.passkey ? `${d.passkey}${d.account ? ` · ${d.account}` : ''}` : `未知 Passkey（${id.slice(0, 8)}…）`
  }
  return (
    <div className="stack" style={{ gap: 4 }}>
      {(trust.operators ?? []).map((id) => (
        <label key={id} className="switch">
          <input
            type="checkbox"
            checked={chosen.has(id)}
            onChange={(e) => {
              const next = new Set(chosen)
              if (e.target.checked) next.add(id)
              else next.delete(id)
              onChange([...next])
            }}
          />
          {name(id)}
        </label>
      ))}
    </div>
  )
}
