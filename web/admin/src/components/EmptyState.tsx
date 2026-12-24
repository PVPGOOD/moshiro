import type { ReactNode } from 'react'

type EmptyStateProps = {
  title: string
  description?: string
  action?: ReactNode
}

export function EmptyState({ title, description, action }: EmptyStateProps) {
  return (
    <div className="ui-empty-state">
      <strong>{title}</strong>
      {description && <span>{description}</span>}
      {action && <div style={{ marginBlockStart: '0.5rem' }}>{action}</div>}
    </div>
  )
}
