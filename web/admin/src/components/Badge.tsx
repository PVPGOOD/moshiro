import type { ReactNode } from 'react'

export type BadgeTone = 'success' | 'warning' | 'danger' | 'info' | 'neutral'

type BadgeProps = {
  tone?: string
  mono?: boolean
  children: ReactNode
}

export function Badge({ tone, mono, children }: BadgeProps) {
  const className = mono ? 'ui-badge is-mono' : 'ui-badge'
  return (
    <span className={className} data-tone={tone || undefined}>
      {children}
    </span>
  )
}
