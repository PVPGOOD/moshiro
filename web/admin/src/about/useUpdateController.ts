import { useCallback, useEffect, useRef, useState } from 'react'
import {
  api,
  errorMessage,
  type BuildInfo,
  type RuntimeInfo,
  type SystemState,
  type UpdateLogsResponse,
  type UpdateSnapshot,
} from '../api'
import { type UpdateAction } from './UpdateSection'
import { saveJustUpdated } from './UpdateNoticeModal'

export function isUpdateActiveState(state?: UpdateSnapshot['state']) {
  return state === 'downloading' || state === 'applying' || state === 'rolling_back'
}

export function useUpdateController(autoCheckActive: boolean) {
  const [build, setBuild] = useState<BuildInfo | null>(null)
  const [runtime, setRuntime] = useState<RuntimeInfo | null>(null)
  const [state, setState] = useState<SystemState | null>(null)
  const [stateLabel, setStateLabel] = useState<string | undefined>(undefined)
  const [update, setUpdate] = useState<UpdateSnapshot | null>(null)
  const [logs, setLogs] = useState<UpdateLogsResponse | null>(null)
  const [logsLoading, setLogsLoading] = useState(false)
  const [policySaving, setPolicySaving] = useState(false)
  const [loaded, setLoaded] = useState(false)
  const [busy, setBusy] = useState<UpdateAction | null>(null)
  const [error, setError] = useState('')
  const autoCheckedRef = useRef(false)
  const wasActiveRef = useRef(false)
  const updateStateRef = useRef<UpdateSnapshot['state'] | undefined>(undefined)
  updateStateRef.current = update?.state

  const refreshLogs = useCallback(async () => {
    setLogsLoading(true)
    try {
      const res = await api.updateLogs(200)
      setLogs(res)
    } catch {
      // Keep previous logs if backend is briefly restarting.
    } finally {
      setLogsLoading(false)
    }
  }, [])

  useEffect(() => {
    const controller = new AbortController()
    Promise.all([api.adminHealth(controller.signal), api.updateStatus(controller.signal)])
      .then(([health, snap]) => {
        if (health.build) setBuild(health.build)
        if (health.runtime) setRuntime(health.runtime)
        setState(health.state)
        setStateLabel(health.state_label)
        setUpdate(snap)
        setLoaded(true)
      })
      .catch(err => {
        if (!controller.signal.aborted) {
          setError(errorMessage(err))
          setLoaded(true)
        }
      })
    return () => controller.abort()
  }, [])

  const waitForRestartAndReload = useCallback((prevVersion?: string) => {
    let attempts = 0
    const timer = window.setInterval(() => {
      attempts += 1
      api.adminHealth().then(res => {
        if (attempts >= 2 || (res.build && prevVersion && res.build.version !== prevVersion)) {
          window.clearInterval(timer)
          window.location.href = '/overview'
        }
      }).catch(() => {
        if (attempts > 30) {
          window.clearInterval(timer)
          window.location.href = '/overview'
        }
      })
    }, 1000)
  }, [])

  const runAction = useCallback(async (kind: UpdateAction) => {
    setBusy(kind)
    setError('')
    try {
      let snap: UpdateSnapshot
      switch (kind) {
        case 'check':
          snap = await api.checkUpdate()
          break
        case 'download':
          snap = await api.downloadUpdate()
          break
        case 'apply':
          snap = await api.applyUpdate()
          if (snap.state === 'succeeded') {
            saveJustUpdated({
              fromVersion: snap.previous_version || build?.version || snap.current_version,
              toVersion: snap.target_version || snap.web_version || snap.current_version,
              notes: snap.release_notes || snap.message || '',
              categories: snap.changelog_categories,
            })
            if (snap.update_scope === 'web') {
              window.location.href = '/overview'
            } else {
              waitForRestartAndReload(build?.version)
            }
          }
          break
        case 'pause':
          snap = await api.pauseUpdate()
          break
        case 'resume':
          snap = await api.resumeUpdate()
          break
        case 'cancel':
          snap = await api.cancelUpdate()
          break
        case 'rollback':
          snap = await api.rollbackUpdate()
          if (snap.state === 'succeeded') {
            if (snap.update_scope === 'web') {
              window.location.reload()
            } else {
              waitForRestartAndReload(build?.version)
            }
          }
          break
        case 'agents':
          snap = await api.setAgentsPaused(!update?.agents_paused)
          break
      }
      setUpdate(snap)
      if (snap.state === 'failed' || snap.state === 'cancelled') {
        void refreshLogs()
      }
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(null)
    }
  }, [build?.version, refreshLogs, update?.agents_paused, waitForRestartAndReload])

  useEffect(() => {
    if (!autoCheckActive || !loaded) {
      autoCheckedRef.current = false
      return
    }
    if (autoCheckedRef.current) return
    if (isUpdateActiveState(updateStateRef.current)) return
    autoCheckedRef.current = true
    void runAction('check')
  }, [autoCheckActive, loaded, runAction])

  const isActive = isUpdateActiveState(update?.state)
  useEffect(() => {
    if (!isActive) return
    wasActiveRef.current = true
    const timer = window.setInterval(() => {
      api.updateStatus().then(snap => {
        setUpdate(snap)
        if (wasActiveRef.current && snap.state === 'succeeded') {
          wasActiveRef.current = false
          saveJustUpdated({
            fromVersion: snap.previous_version || build?.version || snap.current_version,
            toVersion: snap.target_version || snap.web_version || snap.current_version,
            notes: snap.release_notes || snap.message || '',
            categories: snap.changelog_categories,
          })
          if (snap.update_scope === 'web') {
            window.location.href = '/overview'
          } else {
            waitForRestartAndReload(build?.version)
          }
        } else if (wasActiveRef.current && (snap.state === 'failed' || snap.state === 'cancelled')) {
          wasActiveRef.current = false
          void refreshLogs()
        }
      }).catch(() => {
        // Backend may restart briefly during container/binary swap; keep polling.
      })
    }, 600)
    return () => window.clearInterval(timer)
  }, [isActive, build?.version, refreshLogs, waitForRestartAndReload])

  const saveMirrorPolicy = useCallback(async (input: { policy: string; mirror?: string; github_mirror?: string; agent_github_mirror?: string }) => {
    setPolicySaving(true)
    setError('')
    try {
      const snap = await api.setContainerPolicy(input)
      setUpdate(snap)
      return true
    } catch (err) {
      setError(errorMessage(err))
      return false
    } finally {
      setPolicySaving(false)
    }
  }, [])

  return {
    build,
    runtime,
    state,
    stateLabel,
    update,
    logs,
    logsLoading,
    policySaving,
    busy,
    error,
    runAction,
    refreshLogs,
    saveMirrorPolicy,
  }
}
