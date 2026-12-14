import { useEffect } from 'react'
import { api } from '@shared/api/client'
import type { Page, PasskeyDto, TrustStateDto } from '@shared/api/types'
import { useQuery } from '@shared/hooks'
import { ErrorNotice } from '@shared/ui'

export function OwnerPicker({ value, onChange }: { value: string[] | null; onChange: (next: string[]) => void }) {
  const options = useQuery(async () => {
    const [trust, passkeys] = await Promise.all([
      api.get<TrustStateDto>('/api/admin/trust'),
      api.get<Page<PasskeyDto>>('/api/admin/auth/passkeys'),
    ])
    const operators = new Set(trust.operators ?? [])
    return { initialized: trust.initialized, eligible: passkeys.items.filter((key) => operators.has(key.id)) }
  }, [])

  useEffect(() => {
    if (value === null && options.data) onChange(options.data.eligible.map((key) => key.id))
  }, [value, onChange, options.data])

  if (options.error) return <ErrorNotice error={options.error} />
  if (!options.data) return null
  if (!options.data.initialized) {
    return (
      <div className="notice warn">
        请先到「系统 → 信任」初始化信任根。
      </div>
    )
  }
  if (options.data.eligible.length === 0) {
    return <div className="notice warn">请先注册自己的 Passkey，并将其加入「系统 → 信任」中的操作员集合。</div>
  }

  const chosen = new Set(value ?? [])
  return (
    <div className="stack" style={{ gap: 4 }}>
      {options.data.eligible.map(({ id, name }) => (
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
          {name}
        </label>
      ))}
    </div>
  )
}
