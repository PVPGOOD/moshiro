import type { ReactNode } from 'react'

export type SubNavItem<T extends string> = {
  id: T
  label: string
}

export type SubNavGroup<T extends string> = {
  label?: string
  items: readonly SubNavItem<T>[]
}

type SubNavLayoutProps<T extends string> = {
  ariaLabel: string
  groups: readonly SubNavGroup<T>[]
  activeId: T
  onSelect: (id: T) => void
  contentClassName?: string
  children: ReactNode
}

export function SubNavLayout<T extends string>({
  ariaLabel,
  groups,
  activeId,
  onSelect,
  contentClassName,
  children,
}: SubNavLayoutProps<T>) {
  return (
    <div className="ui-subnav-layout">
      <nav className="ui-subnav" aria-label={ariaLabel}>
        {groups.map((group, idx) => {
          const buttons = group.items.map(item => (
            <button
              key={item.id}
              type="button"
              className="ui-subnav-item"
              aria-current={activeId === item.id ? 'page' : undefined}
              onClick={() => onSelect(item.id)}
            >
              {item.label}
            </button>
          ))
          if (!group.label) return buttons
          return (
            <div key={group.label || idx} style={{ display: 'grid', gap: '0.2rem' }}>
              <span className="ui-subnav-group-label">{group.label}</span>
              <div className="ui-subnav-group">{buttons}</div>
            </div>
          )
        })}
      </nav>
      <div className={contentClassName ? `ui-subnav-content ${contentClassName}` : 'ui-subnav-content'}>
        {children}
      </div>
    </div>
  )
}
