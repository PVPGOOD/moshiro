import type { ReactNode } from 'react'

export function Card({ className, children }: { className?: string; children: ReactNode }) {
  return <section className={className ? `ui-card ${className}` : 'ui-card'}>{children}</section>
}

export function CardHeader({ title, extra }: { title: string; extra?: ReactNode }) {
  return (
    <div className="ui-card-head">
      <h2 className="ui-card-title">{title}</h2>
      {extra}
    </div>
  )
}
