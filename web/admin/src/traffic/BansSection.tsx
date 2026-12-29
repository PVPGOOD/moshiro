import { useEffect, useState } from 'react'
import {
  api,
  errorMessage,
  type TrafficBanPolicy,
  type TrafficBansResponse,
  type TrafficFilterParams,
  type TrafficIPBan,
} from '../api'
import { EmptyState, Modal } from '../components'
import { formatCompactTime, formatLocalTime } from '../time'

const DURATION_PRESETS = [
  { label: '1 小时', minutes: 60 },
  { label: '24 小时', minutes: 1440 },
  { label: '7 天', minutes: 10080 },
  { label: '永久', minutes: 0 },
]

export function BanIPModal({
  open,
  initialIP,
  onClose,
  onSaved,
}: {
  open: boolean
  initialIP?: string
  onClose: () => void
  onSaved: (item: TrafficIPBan) => void
}) {
  const [ip, setIp] = useState('')
  const [reason, setReason] = useState('')
  const [minutes, setMinutes] = useState(1440)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    if (open) {
      setIp(initialIP ?? '')
      setReason('')
      setMinutes(1440)
      setError('')
    }
  }, [open, initialIP])

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!ip.trim()) {
      setError('请输入需要封禁的 IP 地址。')
      return
    }
    setSaving(true)
    setError('')
    try {
      const created = await api.trafficBanAdd({
        ip: ip.trim(),
        reason: reason.trim() || undefined,
        ban_minutes: minutes,
      })
      onSaved(created)
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setSaving(false)
    }
  }

  return (
    <Modal open={open} title="封禁来源 IP" onClose={() => { if (!saving) onClose() }}>
      <form className="notify-form" onSubmit={submit}>
        <label className="notify-field">
          <span>IP 地址</span>
          <input
            type="text"
            placeholder="例如 203.0.113.10 或 2001:db8::1"
            value={ip}
            onChange={e => setIp(e.target.value)}
            required
          />
        </label>
        <label className="notify-field">
          <span>封禁原因（可选）</span>
          <input
            type="text"
            placeholder="例如：异常扫描 / 恶意爆破"
            value={reason}
            onChange={e => setReason(e.target.value)}
          />
        </label>
        <div className="notify-field">
          <span>封禁时长</span>
          <div className="row-actions" style={{ flexWrap: 'wrap', gap: '0.45rem' }}>
            {DURATION_PRESETS.map(preset => (
              <button
                key={preset.minutes}
                type="button"
                className={`button ${minutes === preset.minutes ? 'primary' : 'secondary'} traffic-btn-sm`}
                onClick={() => setMinutes(preset.minutes)}
              >
                {preset.label}
              </button>
            ))}
          </div>
        </div>
        <label className="notify-field">
          <span>自定义分钟数（0 为永久）</span>
          <input
            type="number"
            min={0}
            max={525600}
            value={minutes}
            onChange={e => setMinutes(Math.max(0, Number(e.target.value) || 0))}
          />
        </label>
        {error && <p className="error" role="alert">{error}</p>}
        <div className="row-actions" style={{ justifyContent: 'flex-end' }}>
          <button type="button" className="button secondary" disabled={saving} onClick={onClose}>取消</button>
          <button type="submit" className="button primary" disabled={saving}>
            {saving ? '封禁中…' : '确认封禁'}
          </button>
        </div>
      </form>
    </Modal>
  )
}

export function BansSection({
  onDrillDown,
  onOpenBanModal,
  reloadTick,
  onChanged,
}: {
  onDrillDown: (patch: Partial<TrafficFilterParams>) => void
  onOpenBanModal: (ip?: string) => void
  reloadTick: number
  onChanged: (msg: string) => void
}) {
  const [data, setData] = useState<TrafficBansResponse | null>(null)
  const [policyDraft, setPolicyDraft] = useState<TrafficBanPolicy | null>(null)
  const [policyLoaded, setPolicyLoaded] = useState(false)
  const [whitelistText, setWhitelistText] = useState('')
  const [scanPatternsText, setScanPatternsText] = useState('')
  const [query, setQuery] = useState('')
  const [activeOnly, setActiveOnly] = useState(true)
  const [savingPolicy, setSavingPolicy] = useState(false)
  const [removingIP, setRemovingIP] = useState('')
  const [error, setError] = useState('')

  useEffect(() => {
    const controller = new AbortController()
    const timer = window.setTimeout(() => {
      api.trafficBansList({ q: query.trim() || undefined, active_only: activeOnly }, controller.signal)
        .then(res => {
          setData(res)
          if (!policyLoaded) {
            setPolicyDraft(res.policy)
            setWhitelistText(res.policy.whitelist.join('\n'))
            setScanPatternsText(res.policy.scan_patterns.join('\n'))
            setPolicyLoaded(true)
          }
        })
        .catch(err => {
          if (!controller.signal.aborted) setError(errorMessage(err))
        })
    }, 150)
    return () => {
      window.clearTimeout(timer)
      controller.abort()
    }
  }, [query, activeOnly, reloadTick, policyLoaded])

  const savePolicy = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!policyDraft) return
    setSavingPolicy(true)
    setError('')
    try {
      const whitelist = whitelistText
        .split(/[\n,]+/)
        .map(s => s.trim())
        .filter(Boolean)
      const scan_patterns = scanPatternsText
        .split(/[\n,]+/)
        .map(s => s.trim())
        .filter(Boolean)
      const saved = await api.trafficBanSetPolicy({
        enabled: policyDraft.enabled,
        max_404: policyDraft.max_404,
        window_sec: policyDraft.window_sec,
        ban_minutes: policyDraft.ban_minutes,
        include_static: policyDraft.include_static,
        auth_ban_enabled: policyDraft.auth_ban_enabled,
        max_auth_fail: policyDraft.max_auth_fail,
        auth_window_sec: policyDraft.auth_window_sec,
        scan_ban_enabled: policyDraft.scan_ban_enabled,
        scan_max_hits: policyDraft.scan_max_hits,
        scan_patterns,
        whitelist,
      })
      setPolicyDraft(saved)
      setWhitelistText(saved.whitelist.join('\n'))
      setScanPatternsText(saved.scan_patterns.join('\n'))
      onChanged('已保存自动封禁规则。')
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setSavingPolicy(false)
    }
  }

  const handleUnban = async (ip: string) => {
    setRemovingIP(ip)
    setError('')
    try {
      await api.trafficBanRemove(ip)
      onChanged(`已解除 ${ip} 的封禁。`)
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setRemovingIP('')
    }
  }

  return (
    <div className="traffic-stack">
      {error && <p className="error" role="alert">{error}</p>}

      {policyDraft && (
        <section className="traffic-card" aria-labelledby="traffic-ban-policy-head">
          <div className="traffic-card-head">
            <h2 id="traffic-ban-policy-head">自动封禁规则</h2>
            <span
              className="traffic-tone-pill is-text"
              data-tone={(policyDraft.enabled || policyDraft.auth_ban_enabled || policyDraft.scan_ban_enabled) ? 'success' : 'info'}
            >
              {(policyDraft.enabled || policyDraft.auth_ban_enabled || policyDraft.scan_ban_enabled) ? '防护中' : '已关闭'}
            </span>
          </div>

          <form className="traffic-policy-form" onSubmit={savePolicy}>
            <div className="traffic-policy-group">
              <div className="traffic-policy-switches">
                <label className="notify-switch is-inline">
                  <input
                    type="checkbox"
                    checked={policyDraft.enabled}
                    onChange={e => setPolicyDraft({ ...policyDraft, enabled: e.target.checked })}
                  />
                  <span>启用 404 过多自动封禁</span>
                </label>
                <label className="notify-switch is-inline">
                  <input
                    type="checkbox"
                    checked={policyDraft.include_static}
                    onChange={e => setPolicyDraft({ ...policyDraft, include_static: e.target.checked })}
                  />
                  <span>静态资源 404 计入统计</span>
                </label>
              </div>
              <div className="traffic-policy-grid">
                <label className="notify-field">
                  <span>404 阈值（次）</span>
                  <input
                    type="number"
                    min={3}
                    max={1000}
                    value={policyDraft.max_404}
                    onChange={e => setPolicyDraft({ ...policyDraft, max_404: Number(e.target.value) || 0 })}
                  />
                </label>
                <label className="notify-field">
                  <span>404 窗口（秒）</span>
                  <input
                    type="number"
                    min={10}
                    max={3600}
                    value={policyDraft.window_sec}
                    onChange={e => setPolicyDraft({ ...policyDraft, window_sec: Number(e.target.value) || 0 })}
                  />
                </label>
                <label className="notify-field">
                  <span>通用封禁时长（分钟，0 为永久）</span>
                  <input
                    type="number"
                    min={0}
                    max={525600}
                    value={policyDraft.ban_minutes}
                    onChange={e => setPolicyDraft({ ...policyDraft, ban_minutes: Number(e.target.value) || 0 })}
                  />
                </label>
              </div>
            </div>

            <div className="traffic-policy-group">
              <label className="notify-switch is-inline">
                <input
                  type="checkbox"
                  checked={policyDraft.auth_ban_enabled}
                  onChange={e => setPolicyDraft({ ...policyDraft, auth_ban_enabled: e.target.checked })}
                />
                <span>启用登录与敏感接口爆破封禁（登录成功自动清零失败计数）</span>
              </label>
              <div className="traffic-policy-grid traffic-policy-grid-2">
                <label className="notify-field">
                  <span>失败阈值（次，含 401/403/429 及认证 400）</span>
                  <input
                    type="number"
                    min={3}
                    max={200}
                    value={policyDraft.max_auth_fail}
                    onChange={e => setPolicyDraft({ ...policyDraft, max_auth_fail: Number(e.target.value) || 0 })}
                  />
                </label>
                <label className="notify-field">
                  <span>统计窗口（秒）</span>
                  <input
                    type="number"
                    min={10}
                    max={7200}
                    value={policyDraft.auth_window_sec}
                    onChange={e => setPolicyDraft({ ...policyDraft, auth_window_sec: Number(e.target.value) || 0 })}
                  />
                </label>
              </div>
            </div>

            <div className="traffic-policy-group">
              <div className="traffic-policy-switches">
                <label className="notify-switch is-inline">
                  <input
                    type="checkbox"
                    checked={policyDraft.scan_ban_enabled}
                    onChange={e => setPolicyDraft({ ...policyDraft, scan_ban_enabled: e.target.checked })}
                  />
                  <span>启用常见脚本与漏洞扫描特征封禁（仅在 400/403/404 时匹配）</span>
                </label>
              </div>
              <div className="traffic-policy-grid traffic-policy-grid-2">
                <label className="notify-field">
                  <span>命中次数阈值（次）</span>
                  <input
                    type="number"
                    min={1}
                    max={50}
                    value={policyDraft.scan_max_hits}
                    onChange={e => setPolicyDraft({ ...policyDraft, scan_max_hits: Number(e.target.value) || 0 })}
                  />
                </label>
                <div className="notify-field">
                  <span>当前规则条数</span>
                  <p className="traffic-muted" style={{ margin: '0.65rem 0 0' }}>
                    {scanPatternsText.split(/[\n,]+/).map(s => s.trim()).filter(Boolean).length} 条路径/后缀特征
                  </p>
                </div>
              </div>
              <label className="notify-field">
                <span>扫描特征列表（每行一个或逗号分隔，支持路径片段与扩展名如 .php / /.env / /wp-login.php）</span>
                <textarea
                  className="traffic-whitelist-input"
                  rows={4}
                  value={scanPatternsText}
                  onChange={e => setScanPatternsText(e.target.value)}
                />
              </label>
            </div>

            <label className="notify-field">
              <span>白名单 IP / CIDR（每行一个或逗号分隔，永远不被自动或手动封禁）</span>
              <textarea
                className="traffic-whitelist-input"
                rows={3}
                placeholder={'127.0.0.1/32\n::1/128'}
                value={whitelistText}
                onChange={e => setWhitelistText(e.target.value)}
              />
            </label>

            <div className="traffic-policy-foot">
              <span className="traffic-muted">
                触发任一规则后将封禁来源 IP{' '}
                {policyDraft.ban_minutes === 0 ? '永久' : `${policyDraft.ban_minutes} 分钟`}，并记录管理审计。
              </span>
              <button type="submit" className="button primary traffic-btn-sm" disabled={savingPolicy}>
                {savingPolicy ? '保存中…' : '保存规则'}
              </button>
            </div>
          </form>
        </section>
      )}

      <section className="traffic-card" aria-labelledby="traffic-bans-head">
        <div className="traffic-card-head">
          <h2 id="traffic-bans-head">IP 封禁列表</h2>
          <div className="row-actions">
            <span className="traffic-muted">{data?.total ?? 0} 条记录</span>
            <button type="button" className="button primary traffic-btn-sm" onClick={() => onOpenBanModal()}>
              手动封禁
            </button>
          </div>
        </div>

        <div className="traffic-filter-bar">
          <input
            type="search"
            placeholder="搜索 IP 或封禁原因…"
            value={query}
            onChange={e => setQuery(e.target.value)}
          />
          <label className="notify-switch is-inline">
            <input
              type="checkbox"
              checked={activeOnly}
              onChange={e => setActiveOnly(e.target.checked)}
            />
            <span>仅看生效中</span>
          </label>
        </div>

        {!data || data.items.length === 0 ? (
          <div className="ui-table-card">
            <EmptyState
              title="暂无封禁记录"
              description={activeOnly ? '当前没有生效中的 IP 封禁。' : '尚未产生自动或手动封禁记录。'}
            />
          </div>
        ) : (
          <div className="ui-table-card">
            <div className="traffic-table-wrap">
              <table className="traffic-table traffic-table-fixed">
                <colgroup>
                  <col style={{ width: '9.5rem' }} />
                  <col style={{ width: '5.5rem' }} />
                  <col />
                  <col style={{ width: '6.5rem' }} />
                  <col style={{ width: '8rem' }} />
                  <col style={{ width: '8rem' }} />
                  <col style={{ width: '7.5rem' }} />
                </colgroup>
                <thead>
                  <tr>
                    <th>IP</th>
                    <th>来源</th>
                    <th>原因</th>
                    <th className="is-num">触发 / 拦截</th>
                    <th>封禁时间</th>
                    <th>到期时间</th>
                    <th className="is-num">操作</th>
                  </tr>
                </thead>
                <tbody>
                  {data.items.map(item => (
                    <tr key={item.ip}>
                      <td className="traffic-nowrap"><code>{item.ip}</code></td>
                      <td className="traffic-nowrap">
                        <span className="traffic-tone-pill is-text" data-tone={item.source_tone}>
                          {item.source_label}
                        </span>
                      </td>
                      <td className="traffic-ua-cell" title={item.reason}>{item.reason}</td>
                      <td className="is-num traffic-nowrap">{item.trigger_count} / {item.blocked_count}</td>
                      <td className="traffic-nowrap" title={formatLocalTime(item.created_at)}>
                        <time dateTime={item.created_at}>{formatCompactTime(item.created_at)}</time>
                      </td>
                      <td className="traffic-nowrap" title={item.expires_at ? formatLocalTime(item.expires_at) : '永久封禁'}>
                        {item.expires_at ? (
                          <span className={item.active ? undefined : 'traffic-muted'}>
                            {formatCompactTime(item.expires_at)}
                            {!item.active && '（已过期）'}
                          </span>
                        ) : (
                          <span>永久</span>
                        )}
                      </td>
                      <td className="is-num traffic-nowrap">
                        <div className="row-actions traffic-row-actions">
                          <button
                            type="button"
                            className="button secondary traffic-btn-sm"
                            onClick={() => onDrillDown({ ip: item.ip, ip_exact: true })}
                          >
                            明细
                          </button>
                          <button
                            type="button"
                            className="button secondary traffic-btn-sm traffic-danger-btn"
                            disabled={removingIP === item.ip}
                            onClick={() => handleUnban(item.ip)}
                          >
                            {removingIP === item.ip ? '处理中' : '解封'}
                          </button>
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        )}
      </section>
    </div>
  )
}
