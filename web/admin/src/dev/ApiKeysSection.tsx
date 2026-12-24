import { useEffect, useState, type FormEvent } from 'react'
import { api, errorMessage, type APIKey, type APIKeyListView, type MCPToolInfo } from '../api'
import { Badge, Card, CardHeader, EmptyState, Icon, Modal, PaginationBar, SegmentedControl } from '../components'
import { formatLocalTime } from '../time'

function groupScopes(scopes: APIKeyListView['scopes']) {
  return Array.from(
    scopes.reduce((map, opt) => {
      const current = map.get(opt.group) ?? { label: opt.group_label, items: [] as typeof scopes }
      current.items.push(opt)
      map.set(opt.group, current)
      return map
    }, new Map<string, { label: string; items: typeof scopes }>()),
  )
}

export function ApiKeysSection({ onEditScopes }: { onEditScopes: (id: number) => void }) {
  const [data, setData] = useState<APIKeyListView | null>(null)
  const [query, setQuery] = useState('')
  const [createOpen, setCreateOpen] = useState(false)
  const [name, setName] = useState('')
  const [preset, setPreset] = useState('readonly')
  const [scopes, setScopes] = useState<string[]>([])
  const [expiresDays, setExpiresDays] = useState(90)
  const [createdSecret, setCreatedSecret] = useState<{ name: string; secret: string } | null>(null)
  const [copied, setCopied] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    const controller = new AbortController()
    api.apiKeys(controller.signal).then(res => {
      setData(res)
      const readonlyPreset = res.presets.find(p => p.code === 'readonly')
      if (readonlyPreset) setScopes(readonlyPreset.scopes)
    }).catch(err => {
      if (!controller.signal.aborted) setError(errorMessage(err))
    })
    return () => controller.abort()
  }, [])

  function applyPreset(code: string) {
    setPreset(code)
    const found = data?.presets.find(p => p.code === code)
    if (found && code !== 'custom') setScopes(found.scopes)
  }

  function toggleScope(code: string) {
    setPreset('custom')
    setScopes(prev => prev.includes(code) ? prev.filter(item => item !== code) : [...prev, code])
  }

  async function create(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setBusy(true)
    setError('')
    try {
      const res = await api.createAPIKey({ name: name.trim(), scopes, expires_days: expiresDays })
      setData(prev => prev ? { ...prev, items: [res.key, ...prev.items] } : prev)
      setCreatedSecret({ name: res.key.name, secret: res.secret_key })
      setCopied(false)
      setName('')
      setCreateOpen(false)
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  async function revoke(key: APIKey) {
    setBusy(true)
    setError('')
    try {
      const updated = await api.revokeAPIKey(key.id)
      setData(prev => prev ? { ...prev, items: prev.items.map(it => it.id === updated.id ? updated : it) } : prev)
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  async function copySecret(text: string) {
    try {
      await navigator.clipboard.writeText(text)
      setCopied(true)
    } catch {
      setCopied(false)
    }
  }

  if (!data) {
    return error ? <p className="error" role="alert">{error}</p> : <p className="data-state" role="status">加载中…</p>
  }

  const grouped = groupScopes(data.scopes)
  const needle = query.trim().toLowerCase()
  const filteredItems = needle
    ? data.items.filter(k => k.name.toLowerCase().includes(needle) || k.prefix.toLowerCase().includes(needle))
    : data.items

  return (
    <div className="ui-stack">
      <div className="ui-section-head">
        <div>
          <h2>密钥管理</h2>
          <p className="ui-section-desc">创建和管理用于脚本与 MCP 运维的 API Key。</p>
        </div>
        <button type="button" className="button primary" onClick={() => {
          setError('')
          applyPreset('readonly')
          setCreateOpen(true)
        }}>
          <Icon name="plus" size={16} />
          <span>创建 API Key</span>
        </button>
      </div>

      <div className="ui-callout" role="note">
        <Icon name="info" size={16} />
        <p>明文密钥仅在创建时展示一次，请勿写入客户端代码或公开仓库。</p>
      </div>

      {createdSecret && (
        <Card>
          <CardHeader
            title={`已创建：${createdSecret.name}`}
            extra={<button type="button" className="button secondary is-icon" aria-label="关闭" title="关闭" onClick={() => setCreatedSecret(null)}><Icon name="close" size={16} /></button>}
          />
          <div className="ui-secret-line">
            <code>{createdSecret.secret}</code>
            <button type="button" className="button primary" onClick={() => void copySecret(createdSecret.secret)}>
              <Icon name={copied ? 'check' : 'copy'} size={16} />
              <span>{copied ? '已复制' : '复制'}</span>
            </button>
          </div>
        </Card>
      )}

      {error && <p className="error" role="alert">{error}</p>}

      <div className="ui-search-wrap">
        <Icon name="search" size={16} />
        <input
          type="search"
          className="ui-search-input"
          placeholder="搜索名称或前缀…"
          value={query}
          onChange={e => setQuery(e.target.value)}
        />
      </div>

      <div className="ui-table-card">
        <div className="traffic-table-wrap">
          <table className="traffic-table">
            <thead>
              <tr>
                <th>名称</th>
                <th>前缀</th>
                <th>权限</th>
                <th>最近使用</th>
                <th>状态</th>
                <th className="is-num">操作</th>
              </tr>
            </thead>
            {filteredItems.length > 0 && (
              <tbody>
                {filteredItems.map(key => (
                  <tr key={key.id}>
                    <td>{key.name}</td>
                    <td><code>{key.prefix}…</code></td>
                    <td>{key.scopes.length} 项</td>
                    <td className="traffic-nowrap">{key.last_used_at ? <time dateTime={key.last_used_at}>{formatLocalTime(key.last_used_at)}</time> : '未使用'}</td>
                    <td><Badge tone={key.status_tone}>{key.status_label}</Badge></td>
                    <td className="is-num">
                      {key.status === 'active' ? (
                        <div className="row-actions" style={{ justifyContent: 'flex-end' }}>
                          <button type="button" className="button secondary" onClick={() => onEditScopes(key.id)}>
                            编辑权限
                          </button>
                          <button type="button" className="button danger-ghost" disabled={busy} onClick={() => void revoke(key)}>
                            吊销
                          </button>
                        </div>
                      ) : '—'}
                    </td>
                  </tr>
                ))}
              </tbody>
            )}
          </table>
        </div>
        {filteredItems.length === 0 && (
          <EmptyState
            title={needle ? '未找到匹配密钥' : '暂无 API Key'}
            description={needle ? '请更换关键词重试。' : '点击右上角“创建 API Key”开始接入。'}
          />
        )}
      </div>

      <PaginationBar summary={`共 ${filteredItems.length} 条`} />

      <Modal open={createOpen} title="创建 API Key" size="wide" onClose={() => setCreateOpen(false)}>
        <form className="notify-form" onSubmit={create}>
          <label className="notify-field">
            <span>名称</span>
            <input required maxLength={64} placeholder="例如：mcp-ops" value={name} onChange={e => setName(e.target.value)} />
          </label>
          <label className="notify-field">
            <span>有效期</span>
            <select value={expiresDays} onChange={e => setExpiresDays(Number(e.target.value))}>
              <option value={30}>30 天</option>
              <option value={90}>90 天</option>
              <option value={365}>1 年</option>
              <option value={0}>永久有效</option>
            </select>
          </label>
          <div className="notify-field">
            <span>权限预设</span>
            <SegmentedControl
              ariaLabel="权限预设"
              options={data.presets.map(p => ({ value: p.code, label: p.label }))}
              value={preset}
              onChange={applyPreset}
            />
          </div>
          <div className="notify-groups">
            {grouped.map(([groupKey, group]) => (
              <div key={groupKey} className="notify-group">
                <h3 className="notify-group-title">{group.label}</h3>
                <div className="notify-event-grid">
                  {group.items.map(opt => {
                    const checked = scopes.includes(opt.code)
                    return (
                      <label key={opt.code} className={checked ? 'notify-event-item is-checked' : 'notify-event-item'}>
                        <input type="checkbox" checked={checked} onChange={() => toggleScope(opt.code)} />
                        <span>{opt.label}</span>
                      </label>
                    )
                  })}
                </div>
              </div>
            ))}
          </div>
          {error && <p className="error" role="alert">{error}</p>}
          <div className="modal-actions">
            <button type="button" className="button secondary" onClick={() => setCreateOpen(false)}>取消</button>
            <button type="submit" className="button primary" disabled={busy || scopes.length === 0 || !name.trim()}>
              {busy ? '创建中…' : '创建'}
            </button>
          </div>
        </form>
      </Modal>
    </div>
  )
}

export function ApiKeyScopesSection({ initialKeyId }: { initialKeyId: number | null }) {
  const [data, setData] = useState<APIKeyListView | null>(null)
  const [tools, setTools] = useState<MCPToolInfo[]>([])
  const [selectedId, setSelectedId] = useState<number | null>(initialKeyId)
  const [name, setName] = useState('')
  const [preset, setPreset] = useState('custom')
  const [scopes, setScopes] = useState<string[]>([])
  const [activeGroup, setActiveGroup] = useState('')
  const [search, setSearch] = useState('')
  const [filterMode, setFilterMode] = useState<'all' | 'granted'>('all')
  const [busy, setBusy] = useState(false)
  const [message, setMessage] = useState('')
  const [error, setError] = useState('')

  useEffect(() => {
    const controller = new AbortController()
    api.mcpInfo(controller.signal).then(res => setTools(res.tools)).catch(() => {})
    api.apiKeys(controller.signal).then(res => {
      setData(res)
      const activeKeys = res.items.filter(k => k.status === 'active')
      const target = activeKeys.find(k => k.id === (initialKeyId ?? selectedId)) ?? activeKeys[0]
      if (target) {
        setSelectedId(target.id)
        setName(target.name)
        setScopes(target.scopes)
        setPreset('custom')
      }
    }).catch(err => {
      if (!controller.signal.aborted) setError(errorMessage(err))
    })
    return () => controller.abort()
  }, [initialKeyId])

  if (!data) {
    return error ? <p className="error" role="alert">{error}</p> : <p className="data-state" role="status">加载中…</p>
  }

  const activeKeys = data.items.filter(k => k.status === 'active')
  const currentKey = activeKeys.find(k => k.id === selectedId) ?? null
  const needle = search.trim().toLowerCase()

  const allGroups = groupScopes(data.scopes).map(([groupKey, group]) => ({
    key: groupKey,
    label: group.label,
    total: group.items.length,
    granted: group.items.filter(item => scopes.includes(item.code)).length,
    items: group.items.filter(item => {
      if (filterMode === 'granted' && !scopes.includes(item.code)) return false
      if (!needle) return true
      const linkedTools = tools.filter(t => t.scope === item.code)
      return (
        item.label.toLowerCase().includes(needle) ||
        item.code.toLowerCase().includes(needle) ||
        group.label.toLowerCase().includes(needle) ||
        linkedTools.some(t => t.name.toLowerCase().includes(needle) || t.description.toLowerCase().includes(needle))
      )
    }),
  }))

  const currentGroupKey = activeGroup && allGroups.some(g => g.key === activeGroup)
    ? activeGroup
    : allGroups[0]?.key ?? ''
  const currentGroup = allGroups.find(g => g.key === currentGroupKey) ?? null
  const readItems = currentGroup ? currentGroup.items.filter(opt => !opt.code.endsWith(':write')) : []
  const writeItems = currentGroup ? currentGroup.items.filter(opt => opt.code.endsWith(':write')) : []

  const isDirty = currentKey
    ? name.trim() !== currentKey.name ||
      scopes.length !== currentKey.scopes.length ||
      scopes.some(s => !currentKey.scopes.includes(s))
    : false

  function selectKey(id: number) {
    const found = activeKeys.find(k => k.id === id)
    if (!found) return
    setSelectedId(id)
    setName(found.name)
    setScopes(found.scopes)
    setPreset('custom')
    setMessage('')
    setError('')
  }

  function applyPreset(code: string) {
    setPreset(code)
    const found = data?.presets.find(p => p.code === code)
    if (found && code !== 'custom') setScopes(found.scopes)
  }

  function toggleScope(code: string, checked: boolean) {
    setPreset('custom')
    setScopes(prev => {
      const next = new Set(prev)
      if (checked) {
        next.add(code)
        // Write implies read on the same resource prefix.
        const [resource, action] = code.split(':')
        if (action === 'write') {
          const readCode = `${resource}:read`
          if (data?.scopes.some(s => s.code === readCode)) next.add(readCode)
        }
      } else {
        next.delete(code)
        const [resource, action] = code.split(':')
        if (action === 'read') {
          next.delete(`${resource}:write`)
        }
      }
      return Array.from(next)
    })
  }

  function toggleGroupAll(groupKey: string, grantAll: boolean) {
    const targetGroup = groupScopes(data?.scopes ?? []).find(([k]) => k === groupKey)
    if (!targetGroup) return
    const codes = targetGroup[1].items.map(i => i.code)
    setPreset('custom')
    setScopes(prev => {
      const next = new Set(prev)
      for (const c of codes) {
        if (grantAll) next.add(c)
        else next.delete(c)
      }
      return Array.from(next)
    })
  }

  function resetChanges() {
    if (!currentKey) return
    setName(currentKey.name)
    setScopes(currentKey.scopes)
    setPreset('custom')
    setMessage('')
    setError('')
  }

  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!currentKey) return
    setBusy(true)
    setMessage('')
    setError('')
    try {
      const updated = await api.updateAPIKey(currentKey.id, { name: name.trim(), scopes })
      setData(prev => prev ? { ...prev, items: prev.items.map(it => it.id === updated.id ? updated : it) } : prev)
      setMessage('权限已保存。')
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="ui-stack">
      <div className="ui-section-head">
        <div>
          <h2>权限配置</h2>
          <p className="ui-section-desc">展开分组按细粒度权限项逐一授权，写入权限自动包含同资源只读权限。</p>
        </div>
        {currentKey && <Badge tone={isDirty ? 'warning' : 'neutral'}>{isDirty ? '有未保存变更' : `已授权 ${scopes.length} / ${data.scopes.length}`}</Badge>}
      </div>

      {activeKeys.length === 0 ? (
        <div className="ui-table-card">
          <div className="ui-empty-state">
            <strong>暂无可编辑的密钥</strong>
            <span>请先在「密钥管理」中创建一个有效的 API Key。</span>
          </div>
        </div>
      ) : (
        <form className="ui-stack" onSubmit={save}>
          <Card>
            <div className="perm-key-bar">
              <label className="notify-field">
                <span>目标密钥</span>
                <select value={currentKey?.id ?? ''} onChange={e => selectKey(Number(e.target.value))}>
                  {activeKeys.map(k => (
                    <option key={k.id} value={k.id}>{k.name}（{k.prefix}…）</option>
                  ))}
                </select>
              </label>
              <label className="notify-field">
                <span>名称</span>
                <input required maxLength={64} value={name} onChange={e => setName(e.target.value)} />
              </label>
              <div className="notify-field">
                <span>快速预设</span>
                <SegmentedControl
                  ariaLabel="快速预设"
                  options={data.presets.map(p => ({ value: p.code, label: p.label }))}
                  value={preset}
                  onChange={applyPreset}
                />
              </div>
            </div>
          </Card>

          <div className="perm-toolbar">
            <div className="ui-search-wrap">
              <Icon name="search" size={16} />
              <input
                type="search"
                className="ui-search-input"
                placeholder="搜索权限或 scope…"
                value={search}
                onChange={e => setSearch(e.target.value)}
              />
            </div>
            <SegmentedControl
              ariaLabel="权限筛选"
              options={[
                { value: 'all', label: '全部' },
                { value: 'granted', label: '仅已授权' },
              ]}
              value={filterMode}
              onChange={setFilterMode}
            />
          </div>

          <div className="perm-split">
            <nav className="perm-group-nav" aria-label="权限分组">
              {allGroups.map(group => (
                <button
                  key={group.key}
                  type="button"
                  className="perm-group-nav-item"
                  aria-current={group.key === currentGroupKey ? 'true' : undefined}
                  onClick={() => setActiveGroup(group.key)}
                >
                  <span>{group.label}</span>
                  <span className="perm-group-nav-count">{group.granted}/{group.total}</span>
                </button>
              ))}
            </nav>

            <div className="ui-table-card">
              {!currentGroup || currentGroup.items.length === 0 ? (
                <EmptyState title="未找到匹配权限" description="请更换搜索关键词或切换为「全部」。" />
              ) : (
                <>
                  <div className="perm-group-head">
                    <strong style={{ fontSize: '0.875rem', fontWeight: 600 }}>{currentGroup.label}</strong>
                    <div className="perm-group-actions">
                      <span>{currentGroup.granted} / {currentGroup.total}</span>
                      <button
                        type="button"
                        className="perm-link-btn"
                        onClick={() => toggleGroupAll(currentGroup.key, currentGroup.granted !== currentGroup.total)}
                      >
                        {currentGroup.granted === currentGroup.total ? '清空' : '全选'}
                      </button>
                    </div>
                  </div>

                  {readItems.length > 0 && (
                    <>
                      <div className="perm-section-label">只读权限</div>
                      {readItems.map(opt => {
                        const checked = scopes.includes(opt.code)
                        const linkedTools = tools.filter(t => t.scope === opt.code)
                        return (
                          <label key={opt.code} className="perm-item-row">
                            <input
                              type="checkbox"
                              checked={checked}
                              onChange={e => toggleScope(opt.code, e.target.checked)}
                            />
                            <div className="perm-item-body">
                              <div className="perm-title-line">
                                <span className="perm-title">{opt.label}</span>
                                <code className="perm-codes">{opt.code}</code>
                              </div>
                              {linkedTools.length > 0 && (
                                <div className="perm-tools-list">
                                  {linkedTools.map(t => (
                                    <div key={t.name} className="perm-tool-item">
                                      <code>{t.name}</code>
                                      <span>{t.description}</span>
                                    </div>
                                  ))}
                                </div>
                              )}
                            </div>
                          </label>
                        )
                      })}
                    </>
                  )}

                  {writeItems.length > 0 && (
                    <>
                      <div className="perm-section-label">写入权限（自动包含同资源只读）</div>
                      {writeItems.map(opt => {
                        const checked = scopes.includes(opt.code)
                        const linkedTools = tools.filter(t => t.scope === opt.code)
                        return (
                          <label key={opt.code} className="perm-item-row">
                            <input
                              type="checkbox"
                              checked={checked}
                              onChange={e => toggleScope(opt.code, e.target.checked)}
                            />
                            <div className="perm-item-body">
                              <div className="perm-title-line">
                                <span className="perm-title">{opt.label}</span>
                                <code className="perm-codes">{opt.code}</code>
                              </div>
                              {linkedTools.length > 0 && (
                                <div className="perm-tools-list">
                                  {linkedTools.map(t => (
                                    <div key={t.name} className="perm-tool-item">
                                      <code>{t.name}</code>
                                      <span>{t.description}</span>
                                    </div>
                                  ))}
                                </div>
                              )}
                            </div>
                          </label>
                        )
                      })}
                    </>
                  )}
                </>
              )}
            </div>
          </div>

          {message && <p className="notice" role="status" style={{ marginBlockEnd: 0 }}>{message}</p>}
          {error && <p className="error" role="alert" style={{ marginBlockEnd: 0 }}>{error}</p>}

          <div className="perm-footer-bar">
            <span className="traffic-muted">已授权 {scopes.length} / {data.scopes.length} 项细粒度权限</span>
            <div className="row-actions">
              <button type="button" className="button secondary" disabled={busy || !isDirty} onClick={resetChanges}>
                重置
              </button>
              <button type="submit" className="button primary" disabled={busy || scopes.length === 0 || !name.trim() || !isDirty}>
                {busy ? '保存中…' : '保存权限'}
              </button>
            </div>
          </div>
        </form>
      )}
    </div>
  )
}
