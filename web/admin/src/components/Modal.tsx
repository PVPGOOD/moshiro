import { useEffect, type ReactNode } from 'react'
import { AnimatePresence, motion } from 'motion/react'
import { backdropMotion, dialogMotion } from '@shared/motion'

import { Icon } from './Icon'

type ModalProps = {
  open: boolean
  title: string
  size?: 'default' | 'wide'
  onClose: () => void
  children: ReactNode
}

export function Modal({ open, title, size = 'default', onClose, children }: ModalProps) {
  useEffect(() => {
    if (!open) return
    function onKeyDown(event: KeyboardEvent) {
      if (event.key === 'Escape') onClose()
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [open, onClose])

  return (
    <AnimatePresence>
      {open && (
        <motion.div
          className="modal-backdrop"
          {...backdropMotion}
          onMouseDown={event => {
            if (event.target === event.currentTarget) onClose()
          }}
        >
          <motion.div
            className={size === 'wide' ? 'modal-dialog modal-wide' : 'modal-dialog'}
            role="dialog"
            aria-modal="true"
            aria-label={title}
            {...dialogMotion}
          >
            <div className="modal-header">
              <h2>{title}</h2>
              <button type="button" className="modal-close" aria-label="关闭" title="关闭" onClick={onClose}>
                <Icon name="close" size={18} />
              </button>
            </div>
            <div className="modal-body">{children}</div>
          </motion.div>
        </motion.div>
      )}
    </AnimatePresence>
  )
}
