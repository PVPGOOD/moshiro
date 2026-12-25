/* Lightweight inline 24px vector icons for web/display. */

export type DisplayIconName =
  | 'arrow_back'
  | 'refresh'
  | 'chevron_left'
  | 'chevron_right'
  | 'dns'
  | 'hub'
  | 'radar'
  | 'cpu'
  | 'memory'
  | 'storage'
  | 'swap_vert'
  | 'speed'
  | 'schedule'
  | 'power'
  | 'computer'
  | 'layers'
  | 'show_chart'
  | 'scatter_plot'
  | 'arrow_forward'
  | 'calendar'
  | 'wb_sunny'
  | 'dark_mode'
  | 'arrow_up'
  | 'arrow_down'

const PATHS: Record<DisplayIconName, string> = {
  arrow_back: 'M20 11H7.83l5.59-5.59L12 4l-8 8 8 8 1.41-1.41L7.83 13H20v-2z',
  arrow_forward: 'M12 4l-1.41 1.41L16.17 11H4v2h12.17l-5.58 5.59L12 20l8-8-8-8z',
  refresh: 'M17.65 6.35A7.95 7.95 0 0 0 12 4a8 8 0 1 0 7.45 10.9l-1.86-.68A6 6 0 1 1 12 6c1.66 0 3.14.69 4.22 1.78L13 11h7V4l-2.35 2.35z',
  chevron_left: 'M15.41 7.41 14 6l-6 6 6 6 1.41-1.41L10.83 12z',
  chevron_right: 'M10 6 8.59 7.41 13.17 12l-4.58 4.59L10 18l6-6z',
  dns: 'M19 3H5c-1.1 0-2 .9-2 2v4c0 1.1.9 2 2 2h14c1.1 0 2-.9 2-2V5c0-1.1-.9-2-2-2zm0 6H5V5h14v4zM7 8a1 1 0 1 0 0-2 1 1 0 0 0 0 2zm12 5H5c-1.1 0-2 .9-2 2v4c0 1.1.9 2 2 2h14c1.1 0 2-.9 2-2v-4c0-1.1-.9-2-2-2zm0 6H5v-4h14v4zM7 18a1 1 0 1 0 0-2 1 1 0 0 0 0 2z',
  hub: 'M12 2a2.5 2.5 0 0 0-1 4.79V9.1a4 4 0 0 0-2.64 2.1L6.1 10.1a2.5 2.5 0 1 0-.9 1.79l2.24 1.1a4.1 4.1 0 0 0 .14 1.45l-1.92 1.92a2.5 2.5 0 1 0 1.41 1.41l1.92-1.92a4 4 0 0 0 5.02 0l1.92 1.92a2.5 2.5 0 1 0 1.41-1.41l-1.92-1.92a4.1 4.1 0 0 0 .14-1.45l2.24-1.1a2.5 2.5 0 1 0-.9-1.79l-2.26 1.1A4 4 0 0 0 13 9.1V6.79A2.5 2.5 0 0 0 12 2zm0 9a2 2 0 1 1 0 4 2 2 0 0 1 0-4z',
  radar: 'M12 2C6.48 2 2 6.48 2 12s4.48 10 10 10 10-4.48 10-10S17.52 2 12 2zm0 18c-4.41 0-8-3.59-8-8s3.59-8 8-8 8 3.59 8 8-3.59 8-8 8zm0-14a6 6 0 1 0 6 6h-2a4 4 0 1 1-4-4V6zm0 4a2 2 0 1 0 2 2h-2v-2z',
  cpu: 'M9 3v2H7a2 2 0 0 0-2 2v2H3v2h2v2H3v2h2v2a2 2 0 0 0 2 2h2v2h2v-2h2v2h2v-2h2a2 2 0 0 0 2-2v-2h2v-2h-2v-2h2V9h-2V7a2 2 0 0 0-2-2h-2V3h-2v2h-2V3H9zm8 4v10H7V7h10zm-7 2v6h4V9h-4z',
  memory: 'M4 7a2 2 0 0 0-2 2v6a2 2 0 0 0 2 2h1v2h2v-2h2v2h2v-2h2v2h2v-2h2v2h2v-2h1a2 2 0 0 0 2-2V9a2 2 0 0 0-2-2H4zm0 2h16v6H4V9zm2 1.5v3h2v-3H6zm4 0v3h2v-3h-2zm4 0v3h2v-3h-2z',
  storage: 'M4 5a2 2 0 0 0-2 2v10a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2V7a2 2 0 0 0-2-2H4zm0 2h16v10H4V7zm2 6v2h8v-2H6zm10 0v2h2v-2h-2z',
  swap_vert: 'M16 17.01V10h-2v7.01h-3L15 21l4-3.99h-3zM9 3 5 6.99h3V14h2V6.99h3L9 3z',
  speed: 'M20.38 8.57l-1.23 1.85a8 8 0 0 1-.22 7.58H5.07A8 8 0 0 1 15.58 6.85l1.85-1.23A10 10 0 0 0 3.35 19a2 2 0 0 0 1.72 1h13.85a2 2 0 0 0 1.74-1 10 10 0 0 0-.27-10.44zm-9.79 6.84a2 2 0 0 0 2.83 0l5.66-8.49-8.49 5.66a2 2 0 0 0 0 2.83z',
  schedule: 'M12 2a10 10 0 1 0 0 20 10 10 0 0 0 0-20zm0 18a8 8 0 1 1 0-16 8 8 0 0 1 0 16zm.5-13H11v6l5.25 3.15.75-1.23-4.5-2.67V7z',
  power: 'M13 3h-2v10h2V3zm4.83 2.17-1.42 1.42A6.92 6.92 0 0 1 19 12c0 3.87-3.13 7-7 7s-7-3.13-7-7c0-2.16.98-4.08 2.58-5.42L6.17 5.17A8.93 8.93 0 0 0 3 12a9 9 0 0 0 18 0c0-2.74-1.23-5.18-3.17-6.83z',
  computer: 'M20 4H4a2 2 0 0 0-2 2v10a2 2 0 0 0 2 2h6v2H7v2h10v-2h-3v-2h6a2 2 0 0 0 2-2V6a2 2 0 0 0-2-2zm0 12H4V6h16v10z',
  layers: 'M11.99 18.54 4.62 12.81 3 14.07l9 7 9-7-1.63-1.27-7.38 5.74zM12 16l7.36-5.73L21 9l-9-7-9 7 1.63 1.27L12 16zm0-11.47L17.74 9 12 13.47 6.26 9 12 4.53z',
  show_chart: 'M3.5 18.49l6-6.01 4 4L22 6.92l-1.41-1.41-7.09 7.97-4-4L2 16.99z',
  scatter_plot: 'M7 14a3 3 0 1 0 0-6 3 3 0 0 0 0 6zm4-8a3 3 0 1 0 0-6 3 3 0 0 0 0 6zm5.6 11.6a3 3 0 1 0 0-6 3 3 0 0 0 0 6z',
  calendar: 'M19 4h-1V2h-2v2H8V2H6v2H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2V6a2 2 0 0 0-2-2zm0 16H5V10h14v10zm0-12H5V6h14v2z',
  wb_sunny: 'M6.76 4.84 4.96 3.05 3.55 4.46l1.79 1.79 1.42-1.41zM1 10.5h3v2H1v-2zm10-9.5h2v3h-2V1zm8.45 3.46-1.41-1.41-1.79 1.79 1.41 1.41 1.79-1.79zm-1.41 14.59 1.79 1.8 1.41-1.41-1.8-1.79-1.4 1.4zM20 10.5h3v2h-3v-2zm-8-5a6 6 0 1 0 0 12 6 6 0 0 0 0-12zm0 10a4 4 0 1 1 0-8 4 4 0 0 1 0 8zm-1 4.5h2v3h-2v-3zM3.55 18.54l1.41 1.41 1.79-1.8-1.41-1.41-1.79 1.8z',
  dark_mode: 'M12 3a9 9 0 1 0 9 9c0-.46-.04-.92-.1-1.36a5.389 5.389 0 0 1-4.4 2.26 5.403 5.403 0 0 1-3.14-9.8c-.44-.06-.9-.1-1.36-.1z',
  arrow_up: 'M12 4l-6 6h4v10h4V10h4l-6-6z',
  arrow_down: 'M12 20l6-6h-4V4h-4v10H6l6 6z',
}

export function DisplayIcon({ name, size = 15, className }: { name: DisplayIconName; size?: number; className?: string }) {
  return (
    <svg
      className={className ? `m-icon ${className}` : 'm-icon'}
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="currentColor"
      aria-hidden="true"
    >
      <path d={PATHS[name]} />
    </svg>
  )
}
