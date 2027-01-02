import { useEffect, useState } from 'react'
import { type UpdateLogsResponse, type UpdateSnapshot } from '../api'
import { Badge, Card, CardHeader, Icon } from '../components'
import { formatLocalTime } from '../time'
import { UpdateNoticeModal } from './UpdateNoticeModal'
import { isUpdateActiveState } from './useUpdateController'

export type UpdateAction = 'check' | 'download' | 'apply' | 'pause' | 'resume' | 'cancel' | 'rollback' | 'agents'

function formatBytes(bytes?: number) {
  if (!bytes || bytes <= 0) return '0 B'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`
}

export function UpdateSection({
  currentVersion,
  update,
  isContainer,
  busy,
  logs,
  logsLoading,
  policySaving,
  onAction,
  onRefreshLogs,
  onSaveMirrorPolicy,
}: {
  currentVersion?: string
  update: UpdateSnapshot | null
  isContainer: boolean
  busy: UpdateAction | null
  logs?: UpdateLogsResponse | null
  logsLoading?: boolean
  policySaving?: boolean
  onAction: (action: UpdateAction) => void
  onRefreshLogs?: () => void
  onSaveMirrorPolicy?: (input: { policy: string; mirror?: string; github_mirror?: string; agent_github_mirror?: string }) => Promise<boolean>
}) {
  const [silentUpdate, setSilentUpdate] = useState(() => {
    try { return localStorage.getItem('moshiro_silent_update') === '1' } catch { return false }
  })
  const [notesOpen, setNotesOpen] = useState(false)
  const [logsOpen, setLogsOpen] = useState(false)
  const [pullPolicy, setPullPolicy] = useState(update?.container_pull_policy || 'mirror')
  const [containerMirror, setContainerMirror] = useState(update?.container_mirror || 'docker.qwq.lu')
  const [agentMirror, setAgentMirror] = useState(update?.agent_github_mirror ?? '')
  const [githubMirror, setGithubMirror] = useState(update?.github_mirror ?? 'https://gh.qwq.lu/')
  const [policySaved, setPolicySaved] = useState(false)

  useEffect(() => {
    if (update?.container_pull_policy) setPullPolicy(update.container_pull_policy)
    if (update?.container_mirror !== undefined) setContainerMirror(update.container_mirror)
    if (update?.agent_github_mirror !== undefined) setAgentMirror(update.agent_github_mirror)
    if (update?.github_mirror !== undefined) setGithubMirror(update.github_mirror || 'off')
  }, [update?.container_pull_policy, update?.container_mirror, update?.github_mirror, update?.agent_github_mirror])

  useEffect(() => {
    if (update?.state === 'failed' && !logsOpen) {
      setLogsOpen(true)
      onRefreshLogs?.()
    }
  }, [update?.state])

  function toggleSilent(checked: boolean) {
    setSilentUpdate(checked)
    try { localStorage.setItem('moshiro_silent_update', checked ? '1' : '0') } catch {}
  }

  function toggleLogs() {
    const next = !logsOpen
    setLogsOpen(next)
    if (next) {
      onRefreshLogs?.()
    }
  }

  const isWebHotUpdate = update?.update_scope === 'web'
  const containerMode = isContainer || update?.trigger_mode === 'container'
  const isActive = isUpdateActiveState(update?.state)
  const showProgress = isActive || update?.state === 'paused' || update?.state === 'pending'
  const effectiveVersion = isWebHotUpdate ? (update?.web_version || currentVersion) : currentVersion
  const hasNewTarget = Boolean(update?.target_version && effectiveVersion && update.target_version !== effectiveVersion)
  const canDownload = (update?.state === 'available' || update?.state === 'cancelled') && (!containerMode || isWebHotUpdate)
  const canApplyNative = update?.state === 'pending' && (!containerMode || isWebHotUpdate)
  const canApplyDirect = (containerMode || isWebHotUpdate) && !isActive && hasNewTarget && (
    update?.state === 'available' || update?.state === 'cancelled' || update?.state === 'failed'
  )
  const canApply = canApplyNative || canApplyDirect
  const canPause = update?.state === 'downloading' && (!containerMode || isWebHotUpdate)
  const canResume = update?.state === 'paused' && (!containerMode || isWebHotUpdate)
  const canCancel = update?.state === 'downloading' || update?.state === 'paused' || update?.state === 'pending' || (containerMode && !isWebHotUpdate && isActive)
  const canRollback = Boolean(update?.has_backup) && !isActive
  const hasNewVersion = (update?.state === 'available' || update?.state === 'pending' || update?.state === 'downloading' || update?.state === 'paused' || update?.state === 'applying') && hasNewTarget
  const hasBytes = Boolean((update?.downloaded_bytes && update.downloaded_bytes > 0) || (update?.total_bytes && update.total_bytes > 0))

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
          {update?.web_version && update.web_version !== currentVersion && (
            <div><dt>前端版本</dt><dd><code>{update.web_version}</code></dd></div>
          )}
          <div>
            <dt>目标版本</dt>
            <dd>
              {hasNewVersion && update?.target_version ? (
                <code>{effectiveVersion} → {update.target_version}</code>
              ) : update?.target_version ? (
                <code>{update.target_version}</code>
              ) : '—'}
              {update?.update_scope_label && hasNewTarget && (
                <> <Badge tone="neutral">{update.update_scope_label}</Badge></>
              )}
            </dd>
          </div>
          <div><dt>上次检查</dt><dd>{update?.checked_at ? <time dateTime={update.checked_at}>{formatLocalTime(update.checked_at)}</time> : '尚未检查'}</dd></div>
          {update?.deadline_at && isActive && (
            <div><dt>超时兜底</dt><dd><time dateTime={update.deadline_at}>{formatLocalTime(update.deadline_at)}</time>（10 分钟未完成将自动取消或回退）</dd></div>
          )}
          {update?.message && <div><dt>状态说明</dt><dd>{update.message}</dd></div>}
        </dl>

        {showProgress && update && (
          <div className="update-progress" aria-label="更新进度">
            <div className="progress-track" role="progressbar" aria-valuemin={0} aria-valuemax={100} aria-valuenow={update.progress}>
              <div className="progress-fill" data-state={update.state} style={{ width: `${Math.min(100, Math.max(0, update.progress))}%` }} />
            </div>
            <div className="progress-meta">
              <span>{update.progress}%</span>
              <span>
                {hasBytes ? (
                  <>
                    {formatBytes(update.downloaded_bytes)}
                    {update.total_bytes ? ` / ${formatBytes(update.total_bytes)}` : ''}
                  </>
                ) : (
                  containerMode ? '容器镜像拉取与重启' : '准备中'
                )}
              </span>
            </div>
          </div>
        )}

        {isWebHotUpdate && update?.state === 'available' && (
          <p className="about-hint">
            本次为纯前端热更新，点击「立即更新」将由后端下载校验并原子替换访客端与管理端静态资源，无需重启进程或容器。
          </p>
        )}

        {containerMode && !isWebHotUpdate && update?.state === 'available' && (
          <p className="about-hint">
            点击「立即更新」将触发宿主机 Podman Quadlet 拉取镜像并重启（10 分钟超时自动取消或回退上一版本）；未启用宿主机自动触发时，可执行 <code>docker compose pull &amp;&amp; docker compose up -d</code> 或 <code>podman auto-update</code>。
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
                {busy === 'apply' ? '正在触发…' : isWebHotUpdate ? '立即更新前端' : containerMode ? '立即更新' : '立即安装'}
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
                {containerMode ? '取消触发' : '取消'}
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
            <button type="button" className="button secondary" onClick={toggleLogs}>
              {logsOpen ? '收起日志' : '更新日志'}
            </button>
          </div>
          <label className="remember-field" style={{ margin: 0 }}>
            <input type="checkbox" checked={silentUpdate} onChange={event => toggleSilent(event.target.checked)} />
            <span>静默更新</span>
          </label>
        </div>

        {logsOpen && (
          <div className="update-log-panel">
            <div className="update-log-head">
              <strong>更新与容器执行日志</strong>
              <button type="button" className="button secondary" disabled={logsLoading} onClick={() => onRefreshLogs?.()}>
                {logsLoading ? '刷新中…' : '刷新日志'}
              </button>
            </div>
            <pre className="update-log-box">
              {logs && logs.lines.length > 0 ? logs.lines.join('\n') : '暂无更新日志。'}
            </pre>
          </div>
        )}

        <UpdateNoticeModal
          open={notesOpen}
          summary={{
            fromVersion: hasNewTarget ? effectiveVersion : undefined,
            toVersion: update?.target_version || effectiveVersion || '',
            notes: update?.release_notes || update?.message || '暂无更新说明。',
            categories: update?.changelog_categories,
          }}
          celebrate
          onClose={() => setNotesOpen(false)}
        />

        <div className="about-mirror-block">
          <div className="about-mirror-head">
            <div>
              <strong>更新源与镜像加速</strong>
              <p className="about-hint">
                后端优先直连。节点安装和更新优先使用默认镜像，可在节点的「更新策略」单独设置。填 off 仅直连。
              </p>
            </div>
            <button
              type="button"
              className="button secondary"
              disabled={Boolean(policySaving) || !onSaveMirrorPolicy || update?.agent_github_mirror === undefined}
              onClick={() => {
                if (!onSaveMirrorPolicy) return
                setPolicySaved(false)
                void onSaveMirrorPolicy({
                  policy: pullPolicy,
                  mirror: containerMirror.trim(),
                  github_mirror: githubMirror.trim() || 'off',
                  agent_github_mirror: agentMirror.trim() || 'off',
                }).then(ok => {
                  if (ok) {
                    setPolicySaved(true)
                    window.setTimeout(() => setPolicySaved(false), 2500)
                  }
                })
              }}
            >
              {policySaving ? '保存中…' : policySaved ? '已保存' : '保存配置'}
            </button>
          </div>
          <div className="about-mirror-grid">
            <label className="field">
              <span>Backend GitHub 镜像</span>
              <input
                type="text"
                value={githubMirror}
                placeholder="https://gh.qwq.lu/（填 off 关闭）"
                onChange={e => setGithubMirror(e.target.value)}
              />
            </label>
            <label className="field">
              <span>Agent 默认 GitHub 镜像</span>
              <input value={agentMirror} placeholder="填 off 仅直连" onChange={e => setAgentMirror(e.target.value)} />
            </label>
            {containerMode && (
              <>
                <label className="field">
                  <span>容器拉取策略</span>
                  <select value={pullPolicy} onChange={e => setPullPolicy(e.target.value)}>
                    {(update?.container_pull_policy_options ?? [
                      { code: 'auto', label: '直连优先 + 镜像兜底' },
                      { code: 'mirror', label: '镜像优先 + 直连兜底' },
                      { code: 'direct', label: '仅直连官方源' },
                    ]).map(opt => (
                      <option key={opt.code} value={opt.code}>{opt.label}</option>
                    ))}
                  </select>
                </label>
                <label className="field">
                  <span>容器加速镜像（Backend / Agent）</span>
                  <input
                    type="text"
                    value={containerMirror}
                    placeholder="docker.qwq.lu"
                    onChange={e => setContainerMirror(e.target.value)}
                  />
                </label>
              </>
            )}
          </div>
        </div>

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
