import { useEffect, useState } from 'react'
import { AnimatePresence, motion } from 'motion/react'
import { backdropMotion, bannerMotion } from '@shared/motion'
import { type UpdateSnapshot } from '../api'
import { isUpdateActiveState } from './useUpdateController'

function formatBytes(bytes?: number) {
  if (!bytes || bytes <= 0) return '0 B'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`
}

function formatRemaining(deadlineAt?: string, nowMs?: number) {
  if (!deadlineAt) return ''
  const target = Date.parse(deadlineAt)
  if (!Number.isFinite(target)) return ''
  const sec = Math.max(0, Math.ceil((target - (nowMs ?? Date.now())) / 1000))
  const m = Math.floor(sec / 60)
  const s = sec % 60
  return `兜底剩余 ${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`
}

export function UpdateOverlay({ update, isContainer, onPause, onCancel }: {
  update: UpdateSnapshot | null
  isContainer?: boolean
  onPause: () => void
  onCancel: () => void
}) {
  const active = isUpdateActiveState(update?.state)
  const [nowMs, setNowMs] = useState(() => Date.now())

  useEffect(() => {
    if (!active || !update?.deadline_at) return
    setNowMs(Date.now())
    const timer = window.setInterval(() => setNowMs(Date.now()), 1000)
    return () => window.clearInterval(timer)
  }, [active, update?.deadline_at])

  const isWebHotUpdate = update?.update_scope === 'web'
  const containerMode = !isWebHotUpdate && (isContainer || update?.trigger_mode === 'container')
  const hasBytes = Boolean((update?.downloaded_bytes && update.downloaded_bytes > 0) || (update?.total_bytes && update.total_bytes > 0))
  const progress = Math.min(100, Math.max(0, update?.progress ?? 0))
  const indeterminate = active && containerMode && progress === 0 && !hasBytes
  const remaining = formatRemaining(update?.deadline_at, nowMs)
  const canPause = update?.state === 'downloading' && !containerMode
  const canCancel = update?.state === 'downloading' || (containerMode && (update?.state === 'applying' || update?.state === 'rolling_back'))

  return (
    <AnimatePresence>
      {active && update && (
        <motion.div
          className="update-overlay"
          {...backdropMotion}
          aria-live="polite"
        >
          <motion.div
            className="update-banner"
            {...bannerMotion}
            role="status"
          >
            <div className="update-banner-head">
              <strong>
                {update.message || update.state_label || update.state}
              </strong>
              <span>{indeterminate ? '等待接管' : `${progress}%`}</span>
            </div>
            <div className="progress-track" role="progressbar" aria-valuemin={0} aria-valuemax={100} aria-valuenow={indeterminate ? undefined : progress}>
              <div
                className={`progress-fill${indeterminate ? ' is-indeterminate' : ''}`}
                data-state={update.state}
                style={indeterminate ? undefined : { width: `${progress}%` }}
              />
            </div>
            <div className="update-banner-foot">
              <span className="update-banner-bytes">
                {hasBytes ? (
                  <>
                    {formatBytes(update.downloaded_bytes)}
                    {update.total_bytes ? ` / ${formatBytes(update.total_bytes)}` : ''}
                    {remaining ? ` · ${remaining}` : ''}
                  </>
                ) : (
                  remaining || (containerMode ? '等待宿主机镜像拉取进度' : '准备中')
                )}
              </span>
              {(canPause || canCancel) && (
                <div className="update-banner-actions">
                  {canPause && (
                    <button type="button" className="button secondary" onClick={onPause}>暂停</button>
                  )}
                  {canCancel && (
                    <button type="button" className="button danger-ghost" onClick={onCancel}>
                      {containerMode ? '取消触发' : '取消'}
                    </button>
                  )}
                </div>
              )}
            </div>
          </motion.div>
        </motion.div>
      )}
    </AnimatePresence>
  )
}
