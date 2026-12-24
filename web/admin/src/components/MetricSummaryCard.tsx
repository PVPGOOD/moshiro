import type { ReactNode } from 'react'
import { Icon } from './Icon'

export type MetricItem = {
  label: string
  value: ReactNode
  hint?: string
}

type MetricSummaryCardProps = {
  label: string
  value: ReactNode
  badge?: ReactNode
  actions?: ReactNode
  metrics: readonly MetricItem[]
  footnote?: ReactNode
}

export function MetricSummaryCard({
  label,
  value,
  badge,
  actions,
  metrics,
  footnote,
}: MetricSummaryCardProps) {
  return (
    <section className="ui-metric-hero">
      <div className="ui-metric-hero-head">
        <div className="ui-metric-hero-main">
          <span className="ui-metric-hero-label">{label}</span>
          <div className="ui-metric-hero-value-row">
            <strong className="ui-metric-hero-value">{value}</strong>
            {badge}
          </div>
        </div>
        {actions && <div className="ui-metric-hero-actions">{actions}</div>}
      </div>

      {metrics.length > 0 && (
        <dl className="ui-metric-row">
          {metrics.map(item => (
            <div key={item.label} className="ui-metric-cell">
              <dt>{item.label}</dt>
              <dd>
                <span>{item.value}</span>
                {item.hint && <small>{item.hint}</small>}
              </dd>
            </div>
          ))}
        </dl>
      )}

      {footnote && (
        <div className="ui-metric-footnote">
          <Icon name="info" size={14} />
          <span>{footnote}</span>
        </div>
      )}
    </section>
  )
}
