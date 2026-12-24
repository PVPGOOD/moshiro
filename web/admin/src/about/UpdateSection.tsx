import { type UpdateSnapshot, type UpdateState } from '../api'
import { formatLocalTime } from '../time'

export type UpdateAction = 'check' | 'apply' | 'pause' | 'resume' | 'cancel' | 'rollback' | 'agents'

const updateStateLabels: Record<UpdateState, string> = {
  idle: '已最新',
  healthy: '健康',
  available: '有更新',
  pending: '待更新',
  downloading: '下载中',
  applying: '更新中',
  running: '运行中',
  succeeded: '成功',
  failed: '失败',
  paused: '已暂停',
  cancelled: '已取消',
  rolling_back: '回滚中',
}

function formatBytes(bytes?: number) {
  if (!bytes || bytes <= 0) return '0 B'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`
}

export function UpdateSection({ update, isContainer, busy, onAction }: {
  update: UpdateSnapshot | null
  isContainer: boolean
  busy: UpdateAction | null
  onAction: (action: UpdateAction) => void
}) {
  const isActive = update?.state === 'downloading' || update?.state === 'applying'
  const showProgress = isActive || update?.state === 'paused'
  const canApply = (update?.state === 'available' || update?.state === 'cancelled') && !isContainer
  const canPause = update?.state === 'downloading'
  const canResume = update?.state === 'paused' && !isContainer
  const canCancel = update?.state === 'downloading' || update?.state === 'paused'
  const canRollback = Boolean(update?.has_backup) && !isContainer

  return (
    <section className="about-card" aria-labelledby="about-update">
      <div className="about-card-head">
        <h2 id="about-update">更新与回滚</h2>
        {update && <span className="role">{updateStateLabels[update.state] ?? update.state}</span>}
      </div>

      <dl className="about-list">
        <div><dt>目标版本</dt><dd>{update?.target_version ? <code>{update.target_version}</code> : '—'}</dd></div>
        <div><dt>上次检查</dt><dd>{update?.checked_at ? <time dateTime={update.checked_at}>{formatLocalTime(update.checked_at)}</time> : '尚未检查'}</dd></div>
        {update?.message && <div><dt>状态说明</dt><dd>{update.message}</dd></div>}
      </dl>

      {showProgress && update && (
        <div className="update-progress" aria-label="下载进度">
          <div className="progress-track" role="progressbar" aria-valuemin={0} aria-valuemax={100} aria-valuenow={update.progress}>
            <div className="progress-fill" data-state={update.state} style={{ width: `${Math.min(100, Math.max(0, update.progress))}%` }} />
          </div>
          <div className="progress-meta">
            <span>{update.progress}%</span>
            <span>
              {formatBytes(update.downloaded_bytes)}
              {update.total_bytes ? ` / ${formatBytes(update.total_bytes)}` : ''}
            </span>
          </div>
        </div>
      )}

      {isContainer && update?.state === 'available' && (
        <p className="about-hint">
          容器运行请执行 <code>docker compose pull &amp;&amp; docker compose up -d</code>（或 Podman 重启对应 Quadlet 服务）。
        </p>
      )}

      <div className="about-action-bar">
        <div className="about-actions">
          <button type="button" className="button secondary" disabled={busy !== null || isActive} onClick={() => onAction('check')}>
            {busy === 'check' ? '检查中…' : '检查更新'}
          </button>
          {canApply && (
            <button type="button" className="button primary" disabled={busy !== null} onClick={() => onAction('apply')}>
              {busy === 'apply' ? '启动中…' : '立即更新'}
            </button>
          )}
          {canPause && (
            <button type="button" className="button secondary" disabled={busy === 'pause'} onClick={() => onAction('pause')}>
              暂停
            </button>
          )}
          {canResume && (
            <button type="button" className="button primary" disabled={busy !== null} onClick={() => onAction('resume')}>
              继续下载
            </button>
          )}
          {canCancel && (
            <button type="button" className="button danger-ghost" disabled={busy === 'cancel'} onClick={() => onAction('cancel')}>
              取消
            </button>
          )}
          {canRollback && (
            <button type="button" className="button danger-ghost" disabled={busy !== null || isActive} onClick={() => onAction('rollback')}>
              {busy === 'rollback' ? '回滚中…' : '回到上一版本'}
            </button>
          )}
        </div>
        <a
          className="button secondary"
          href={update?.release_url || 'https://github.com/PVPGOOD/moshiro/releases'}
          target="_blank"
          rel="noreferrer"
        >
          查看 Releases
        </a>
      </div>

      <div className="about-policy-row">
        <div>
          <strong>Agent 更新建议</strong>
          <p className="about-hint">
            {update?.agents_paused ? '已暂停向在线 Agent 推送新版本建议。' : '正常向在线 Agent 推送建议，由节点自行决定是否更新。'}
          </p>
        </div>
        <button type="button" className="button secondary" disabled={busy === 'agents'} onClick={() => onAction('agents')}>
          {update?.agents_paused ? '恢复 Agent 更新' : '暂停 Agent 更新'}
        </button>
      </div>
    </section>
  )
}
