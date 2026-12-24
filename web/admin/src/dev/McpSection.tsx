import { useEffect, useState } from 'react'
import { api, errorMessage, type MCPInfo } from '../api'
import { Badge, Card, Icon } from '../components'

export function McpSection({ onOpenScopes }: {
  onOpenScopes: () => void
}) {
  const [info, setInfo] = useState<MCPInfo | null>(null)
  const [copied, setCopied] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    const controller = new AbortController()
    api.mcpInfo(controller.signal).then(setInfo).catch(err => {
      if (!controller.signal.aborted) setError(errorMessage(err))
    })
    return () => controller.abort()
  }, [])

  async function toggleEnabled(enabled: boolean) {
    setBusy(true)
    setError('')
    try {
      const next = await api.setMCPConfig(enabled)
      setInfo(next)
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  if (!info) {
    return error ? <p className="error" role="alert">{error}</p> : <p className="data-state" role="status">加载中…</p>
  }

  const endpointURL = `${window.location.origin}${info.endpoint}`
  const snippet = JSON.stringify({
    mcpServers: {
      moshiro: {
        url: endpointURL,
        headers: {
          Authorization: 'Bearer msk_YOUR_API_KEY',
        },
      },
    },
  }, null, 2)

  async function copyConfig() {
    try {
      await navigator.clipboard.writeText(snippet)
      setCopied(true)
    } catch {
      setCopied(false)
    }
  }

  return (
    <div className="ui-stack">
      <div className="ui-section-head">
        <div>
          <h2>MCP 运维</h2>
          <p className="ui-section-desc">按需开启或关闭内置 MCP 端点。</p>
        </div>
        <label className="notify-switch">
          <input
            type="checkbox"
            checked={info.enabled}
            disabled={busy}
            onChange={e => void toggleEnabled(e.target.checked)}
          />
          <span>{info.enabled ? '已启用' : '已关闭'}</span>
        </label>
      </div>

      {error && <p className="error" role="alert">{error}</p>}

      <Card>
        <dl className="about-list">
          <div><dt>状态</dt><dd><Badge tone={info.enabled ? 'success' : 'neutral'}>{info.enabled ? '运行中' : '已停用'}</Badge></dd></div>
          <div><dt>协议</dt><dd><code>{info.protocol}</code></dd></div>
          <div><dt>端点</dt><dd><code>{endpointURL}</code></dd></div>
          <div><dt>鉴权</dt><dd><code>Bearer msk_...</code></dd></div>
          <div>
            <dt>可用工具</dt>
            <dd style={{ display: 'inline-flex', alignItems: 'center', gap: '0.6rem' }}>
              <span>{info.tools.length} 个</span>
              <button type="button" className="perm-link-btn" onClick={onOpenScopes}>
                前往权限配置 →
              </button>
            </dd>
          </div>
        </dl>
        <div className="about-action-bar">
          <span className="about-hint">客户端接入配置：</span>
          <button type="button" className="button secondary" onClick={() => void copyConfig()}>
            <Icon name={copied ? 'check' : 'copy'} size={16} />
            <span>{copied ? '已复制' : '复制'}</span>
          </button>
        </div>
        <pre className="ui-code-block"><code>{snippet}</code></pre>
      </Card>
    </div>
  )
}
