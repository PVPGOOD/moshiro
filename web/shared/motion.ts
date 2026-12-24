/* Unified motion presets for motion/react across web/admin and web/display.
 * Keeps transitions calm, consistent, and respectful of prefers-reduced-motion.
 */

export const MOTION_EASE = [0.22, 1, 0.36, 1] as const

export const MOTION_CONFIG = {
  reducedMotion: 'user' as const,
  transition: { duration: 0.17, ease: MOTION_EASE },
}

export const pageMotion = {
  initial: { opacity: 0, y: 6 },
  animate: { opacity: 1, y: 0 },
  exit: { opacity: 0, y: -4 },
}

export const sectionMotion = {
  initial: { opacity: 0, y: 4 },
  animate: { opacity: 1, y: 0 },
  exit: { opacity: 0, y: -4 },
}

export const stepMotion = {
  initial: { opacity: 0, x: 8 },
  animate: { opacity: 1, x: 0 },
  exit: { opacity: 0, x: -8 },
}

export const backdropMotion = {
  initial: { opacity: 0 },
  animate: { opacity: 1 },
  exit: { opacity: 0 },
}

export const dialogMotion = {
  initial: { opacity: 0, y: 10, scale: 0.985 },
  animate: { opacity: 1, y: 0, scale: 1 },
  exit: { opacity: 0, y: 6, scale: 0.985 },
}

export const bannerMotion = {
  initial: { opacity: 0, y: -20 },
  animate: { opacity: 1, y: 0 },
  exit: { opacity: 0, y: -20 },
  transition: { duration: 0.2, ease: MOTION_EASE },
}

export const cardMotion = {
  initial: { opacity: 0, y: 5 },
  animate: { opacity: 1, y: 0 },
  exit: { opacity: 0, y: -3 },
}

export const tabIndicatorTransition = {
  type: 'spring' as const,
  stiffness: 460,
  damping: 36,
}
