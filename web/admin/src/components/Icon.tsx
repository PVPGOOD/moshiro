export type IconName =
  | 'dashboard'
  | 'monitoring'
  | 'shield'
  | 'terminal'
  | 'settings'
  | 'chevron_left'
  | 'chevron_right'
  | 'logout'
  | 'refresh'
  | 'copy'
  | 'check'
  | 'close'
  | 'plus'
  | 'delete'
  | 'key'
  | 'warning'
  | 'sliders'
  | 'search'
  | 'info'
  | 'nodes'

type IconProps = {
  name: IconName
  size?: number
  className?: string
}

export function Icon({ name, size = 18, className }: IconProps) {
  return (
    <svg
      className={className ? `ui-icon ${className}` : 'ui-icon'}
      viewBox="0 0 24 24"
      width={size}
      height={size}
      fill="none"
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      {name === 'dashboard' && (
        <>
          <rect x="3" y="3" width="7" height="7" rx="1.5" />
          <rect x="14" y="3" width="7" height="7" rx="1.5" />
          <rect x="3" y="14" width="7" height="7" rx="1.5" />
          <rect x="14" y="14" width="7" height="7" rx="1.5" />
        </>
      )}
      {name === 'monitoring' && <path d="M3 16l4-5 4 3 4-6 6 5" />}
      {name === 'shield' && <path d="M12 3l7 3v5c0 4.5-3 8.2-7 10-4-1.8-7-5.5-7-10V6l7-3z" />}
      {name === 'terminal' && <path d="M4 17l6-5-6-5M12 19h8" />}
      {name === 'settings' && (
        <>
          <circle cx="12" cy="12" r="3" />
          <path d="M19.4 15a1.65 1.65 0 00.33 1.82l.06.06a2 2 0 11-2.83 2.83l-.06-.06a1.65 1.65 0 00-1.82-.33 1.65 1.65 0 00-1 1.51V21a2 2 0 11-4 0v-.09a1.65 1.65 0 00-1-1.51 1.65 1.65 0 00-1.82.33l-.06.06a2 2 0 11-2.83-2.83l.06-.06a1.65 1.65 0 00.33-1.82 1.65 1.65 0 00-1.51-1H3a2 2 0 110-4h.09a1.65 1.65 0 001.51-1 1.65 1.65 0 00-.33-1.82l-.06-.06a2 2 0 112.83-2.83l.06.06a1.65 1.65 0 001.82.33H9a1.65 1.65 0 001-1.51V3a2 2 0 114 0v.09a1.65 1.65 0 001 1.51 1.65 1.65 0 001.82-.33l.06-.06a2 2 0 112.83 2.83l-.06.06a1.65 1.65 0 00-.33 1.82V9c.26.6.77 1 1.51 1H21a2 2 0 110 4h-.09a1.65 1.65 0 00-1.51 1z" />
        </>
      )}
      {name === 'chevron_left' && <path d="M15 6l-6 6 6 6" />}
      {name === 'chevron_right' && <path d="M9 6l6 6-6 6" />}
      {name === 'logout' && (
        <>
          <path d="M9 21H5a2 2 0 01-2-2V5a2 2 0 012-2h4" />
          <path d="M16 17l5-5-5-5M21 12H9" />
        </>
      )}
      {name === 'refresh' && (
        <>
          <path d="M21 12a9 9 0 11-2.64-6.36L21 8" />
          <path d="M21 3v5h-5" />
        </>
      )}
      {name === 'copy' && (
        <>
          <rect x="9" y="9" width="11" height="11" rx="2" />
          <path d="M5 15H4a2 2 0 01-2-2V4a2 2 0 012-2h9a2 2 0 012 2v1" />
        </>
      )}
      {name === 'check' && <path d="M5 12l5 5L20 7" />}
      {name === 'close' && <path d="M18 6L6 18M6 6l12 12" />}
      {name === 'plus' && <path d="M12 5v14M5 12h14" />}
      {name === 'delete' && (
        <>
          <path d="M3 6h18M8 6V4h8v2M19 6l-1 14a2 2 0 01-2 2H8a2 2 0 01-2-2L5 6" />
        </>
      )}
      {name === 'key' && (
        <>
          <circle cx="8" cy="15" r="4" />
          <path d="M10.85 12.15L20 3M17 6l3 3M14 9l2 2" />
        </>
      )}
      {name === 'warning' && (
        <>
          <path d="M12 3l9 16H3L12 3z" />
          <path d="M12 10v4M12 17h.01" />
        </>
      )}
      {name === 'sliders' && (
        <>
          <path d="M4 6h16M4 12h16M4 18h16" />
          <circle cx="8" cy="6" r="2" fill="var(--md-sys-color-surface)" />
          <circle cx="16" cy="12" r="2" fill="var(--md-sys-color-surface)" />
          <circle cx="10" cy="18" r="2" fill="var(--md-sys-color-surface)" />
        </>
      )}
      {name === 'search' && (
        <>
          <circle cx="11" cy="11" r="7" />
          <path d="M20 20l-3.5-3.5" />
        </>
      )}
      {name === 'info' && (
        <>
          <circle cx="12" cy="12" r="9" />
          <path d="M12 16v-4M12 8h.01" />
        </>
      )}
      {name === 'nodes' && (
        <>
          <rect x="3" y="4" width="18" height="6" rx="1.5" />
          <rect x="3" y="14" width="18" height="6" rx="1.5" />
          <path d="M7 7h.01M7 17h.01" />
        </>
      )}
    </svg>
  )
}
