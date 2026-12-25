import { useState } from 'react'
import { type UpdateSnapshot } from '../api'
import { Badge, Card, CardHeader, Icon } from '../components'
import { formatLocalTime } from '../time'
import { UpdateNoticeModal } from './UpdateNoticeModal'

export type UpdateAction = 'check' | 'download' | 'apply' | 'pause' | 'resume' | 'cancel' | 'rollback' | 'agents'

function formatBytes(bytes?: number) {
  if (!bytes || bytes <= 0) return '0 B'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`
}

export function UpdateSection({ currentVersion, update, isContainer, busy, onAction }: {
  currentVersion?: string
  update: UpdateSnapshot | null
  isContainer: boolean
  busy: UpdateAction | null
  onAction: (action: UpdateAction) => void
}) {
  const [silentUpdate, setSilentUpdate] = useState(() => {
    try { return localStorage.getItem('moshiro_silent_update') === '1' } catch { return false }
  })
  const [notesOpen, setNotesOpen] = useState(false)

  function toggleSilent(checked: boolean) {
    setSilentUpdate(checked)
    try { localStorage.setItem('moshiro_silent_update', checked ? '1' : '0') } catch {}
  }

  const isActive = update?.state === 'downloading' || update?.state === 'applying'
  const showProgress = isActive || update?.state === 'paused' || update?.state === 'pending'
  const canDownload = (update?.state === 'available' || update?.state === 'cancelled') && !isContainer
  const canApply = update?.state === 'pending' && !isContainer
  const canPause = update?.state === 'downloading'
  const canResume = update?.state === 'paused' && !isContainer
  const canCancel = update?.state === 'downloading' || update?.state === 'paused' || update?.state === 'pending'
  const canRollback = Boolean(update?.has_backup) && !isContainer
  const hasNewVersion = (update?.state === 'available' || update?.state === 'pending' || update?.state === 'downloading' || update?.state === 'paused') && update.target_version && currentVersion

  return (
    <div className="ui-stack">
      <div className="ui-section-head">
        <div>
          <h2>更新与回滚</h2>
          <p className="ui-section-desc">检查新版本、下载安装并支持回滚到上一版本。</p>
        </div>
        <button type="button" className="button secondary is-icon" aria-label="检查更新" title="检查更新" disabled={busy !== null || isActive} onClick={() => onAction('check')}>
          <Icon name="refresh" size={16} />
        </button>
      </div>
      <Card>
        <CardHeader
          title="版本状态"
          extra={update ? <Badge tone={update.state === 'succeeded' ? 'success' : update.state === 'failed' ? 'danger' : 'neutral'}>{update.state_label ?? update.state}</Badge> : undefined}
        />

      <dl className="about-list">
        <div><dt>当前版本</dt><dd>{currentVersion ? <code>{currentVersion}</code> : '—'}</dd></div>
        <div>
          <dt>目标版本</dt>
          <dd>
            {hasNewVersion ? (
              <code>{currentVersion} → {update.target_version}</code>
            ) : update?.target_version ? (
              <code>{update.target_version}</code>
            ) : '—'}
          </dd>
        </div>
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
          已触发容器更新；未启用宿主机自动触发时，可执行 <code>docker compose pull &amp;&amp; docker compose up -d</code> 或 <code>podman auto-update</code>。
        </p>
      )}

      <div className="about-action-bar">
        <div className="about-actions">
          <button type="button" className="button secondary" disabled={busy !== null || isActive} onClick={() => onAction('check')}>
            {busy === 'check' ? '检查中…' : '检查更新'}
          </button>
          {canDownload && (
            <button type="button" className="button primary" disabled={busy !== null} onClick={() => onAction('download')}>
              {busy === 'download' ? '启动下载…' : '下载更新'}
            </button>
          )}
          {canApply && (
            <button type="button" className="button primary" disabled={busy !== null} onClick={() => onAction('apply')}>
              {busy === 'apply' ? '正在安装…' : '立即安装'}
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
          <button type="button" className="button secondary" onClick={() => setNotesOpen(true)}>
            更新说明
          </button>
        </div>
        <label className="remember-field" style={{ margin: 0 }}>
          <input type="checkbox" checked={silentUpdate} onChange={event => toggleSilent(event.target.checked)} />
          <span>静默更新</span>
        </label>
      </div>

      <UpdateNoticeModal
        open={notesOpen}
        summary={{
          fromVersion: update?.previous_version || '',
          toVersion: update?.target_version || currentVersion || '',
          fromNotes: update?.previous_release_notes,
          notes: update?.release_notes || update?.message || '暂无更新说明。',
          categories: update?.changelog_categories,
        }}
        onClose={() => setNotesOpen(false)}
      />

      <div className="about-policy-row">
        <div>
          <strong>Agent 更新建议</strong>
          <p className="about-hint">
            {update?.agents_paused ? '已暂停向 Agent 推送更新。' : '检查更新时同步广播在线 Agent 静默更新。'}
          </p>
        </div>
        <button type="button" className="button secondary" disabled={busy === 'agents'} onClick={() => onAction('agents')}>
          {update?.agents_paused ? '恢复 Agent 更新' : '暂停 Agent 更新'}
        </button>
      </div>
      </Card>
    </div>
  )
}
