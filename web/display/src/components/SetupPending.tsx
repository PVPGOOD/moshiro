import { DisplayIcon } from '../Icon'

interface SetupPendingProps {
  label: string
  refreshing: boolean
  onRefresh: () => void
}

export function SetupPending({ label, refreshing, onRefresh }: SetupPendingProps) {
  return (
    <main className="setup-pending">
      <section className="setup-pending-card" aria-labelledby="setup-title">
        <header>
          <span>Moshiro</span>
          <button type="button" disabled={refreshing} onClick={onRefresh}>
            <DisplayIcon name="refresh" size={16} />
            重新检查
          </button>
        </header>
        <div className="setup-illustration" aria-hidden="true">
          <svg viewBox="0 0 280 100" fill="none" stroke="currentColor" strokeLinecap="round" strokeLinejoin="round">
            <g className="setup-wires" strokeWidth="1.4">
              <path d="M48 29h24q6 0 6 6v9q0 6 6 6h32m48 0h32q6 0 6 6v9q0 6 6 6h24" />
              <path d="M57 71h30q6 0 6-6v-9q0-6 6-6m82 0q6 0 6-6v-9q0-6 6-6h30" />
              <circle cx="45" cy="29" r="3" /><circle cx="54" cy="71" r="3" />
              <circle cx="235" cy="71" r="3" /><circle cx="226" cy="29" r="3" />
            </g>
            <g className="setup-server" strokeWidth="1.65">
              <rect x="115" y="27" width="50" height="20" rx="6" />
              <rect x="115" y="53" width="50" height="20" rx="6" />
              <path d="M123 37h7m-7 26h7m20-26h.5m6 0h.5" strokeWidth="2.5" />
              <circle className="setup-clock" cx="162" cy="68" r="13" />
              <path className="setup-clock" d="M162 61.5V68l4.5 3" />
            </g>
          </svg>
        </div>
        <h1 id="setup-title">{label}</h1>
        <p>设置完成后，这里会自动显示节点状态。</p>
      </section>
    </main>
  )
}
