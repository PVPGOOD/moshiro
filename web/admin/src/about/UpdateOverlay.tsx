import { AnimatePresence, motion } from 'motion/react'
import { backdropMotion, bannerMotion } from '@shared/motion'
import { type UpdateSnapshot } from '../api'

function formatBytes(bytes?: number) {
  if (!bytes || bytes <= 0) return '0 B'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`
}

export function UpdateOverlay({ update, onPause, onCancel }: {
  update: UpdateSnapshot | null
  onPause: () => void
  onCancel: () => void
}) {
  const active = update?.state === 'downloading' || update?.state === 'applying'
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
              <span>{update.progress}%</span>
            </div>
            <div className="progress-track" role="progressbar" aria-valuemin={0} aria-valuemax={100} aria-valuenow={update.progress}>
              <div className="progress-fill" data-state={update.state} style={{ width: `${Math.min(100, Math.max(0, update.progress))}%` }} />
            </div>
            <div className="update-banner-foot">
              <span className="update-banner-bytes">
                {formatBytes(update.downloaded_bytes)}
                {update.total_bytes ? ` / ${formatBytes(update.total_bytes)}` : ''}
              </span>
              {update.state === 'downloading' && (
                <div className="update-banner-actions">
                  <button type="button" className="button secondary" onClick={onPause}>暂停</button>
                  <button type="button" className="button danger-ghost" onClick={onCancel}>取消</button>
                </div>
              )}
            </div>
          </motion.div>
        </motion.div>
      )}
    </AnimatePresence>
  )
}
