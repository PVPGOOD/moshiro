import { ShieldCheck } from 'lucide-react'
import { api } from '@shared/api/client'
import type { TrustStateDto } from '@shared/api/types'
import { signStatement } from '@shared/api/webauthn'
import { useQuery } from '@shared/hooks'
import { CopyButton, ErrorNotice, Spinner, useAction, useToast } from '@shared/ui'

/**
 * 信任根：你的 Passkey 是整个系统的根。节点安装时把下面这个指纹和属主（passkey）固定在本地，之后只认从它出发、由你的 Passkey 签过名的
 * 操作员集合，面板自己改不了，也签不出新的版本。
 */
export function Trust() {
  const trust = useQuery(() => api.get<TrustStateDto>('/api/admin/trust'), [])
  const { busy, run } = useAction()
  const toast = useToast()
  const state = trust.data

  const sign = async () => {
    if (!state?.proposal) return
    const proposal = state.proposal
    const ok = await run(async () => {
      const signed = await signStatement(proposal.statement)
      await api.post('/api/admin/trust', signed)
    })
    if (ok) {
      toast(state.initialized ? `操作员集合已更新到第 ${proposal.version} 版，会随名册下发给节点。` : '信任根已建立。现在可以添加 Agent 和 Probe 了。', false, { title: '已用 Passkey 签名', ms: 8000 })
      trust.reload()
    }
  }

  return (
    <div className="card">
      <ErrorNotice error={trust.error} />
      {!state ? (
        <Spinner />
      ) : !state.initialized ? (
        <div className="stack">
          <div className="row" style={{ gap: 8 }}>
            <ShieldCheck size={18} />
            <b>还没有建立信任根</b>
          </div>
          <p className="muted">
            建立之后，新装的节点会把你的信任根指纹和属主固定在本地：以后 web ssh 等敏感操作只认你的 Passkey，Backend 被攻破也改不了。添加节点本身不需要触碰 Passkey。
            这一步会把账号下已有的 Passkey 登记为操作员，并需要你触碰两次 Passkey（确认身份、给集合签名）。
          </p>
          {state.proposal ? (
            <div>
              <button type="button" className="btn primary" disabled={busy} onClick={() => void sign()}>
                用 Passkey 建立信任根
              </button>
            </div>
          ) : (
            <div className="notice warn">先在「用户 → 我的 Passkey」添加一个 Passkey，才能建立信任根。</div>
          )}
        </div>
      ) : (
        <div className="stack">
          <div className="row" style={{ gap: 8 }}>
            <ShieldCheck size={18} />
            <b>信任根已建立</b>
            <span className="muted">操作员集合第 {state.version} 版</span>
          </div>
          <div>
            <div className="muted" style={{ marginBottom: 4 }}>
              创世指纹（安装命令里的 MOSHIRO_GENESIS，节点把它固定下来）
            </div>
            <pre className="code" style={{ wordBreak: 'break-all', whiteSpace: 'pre-wrap' }}>
              {state.genesis}
            </pre>
            <CopyButton text={state.genesis ?? ''} label="复制指纹" />
          </div>
          <div>
            <div className="muted" style={{ marginBottom: 4 }}>
              服务器身份密钥（面板用它向节点证明自己；登记进操作员集合之后，节点只认带这把密钥签名的服务器，链路用应用层加密）
              {state.server_key_listed ? '：已登记' : '：还没有登记，需要签名更新操作员集合'}
            </div>
            <pre className="code" style={{ wordBreak: 'break-all', whiteSpace: 'pre-wrap' }}>{state.server_key}</pre>
          </div>
          <div>
            <div className="muted" style={{ marginBottom: 4 }}>
              安装脚本的 SHA-256（命令会先核对它再执行）{state.install_matches_release === true ? '：与 CI 签名的发布清单一致' : state.install_matches_release === false ? '：与 CI 签名的发布清单不一致' : '：发布清单里还没有记录'}
            </div>
            {state.install_matches_release === false ? <div className="notice bad">这个面板提供的安装脚本和 CI 构建时记下的不一样，先不要用它装节点，去发布页核对。</div> : null}
            <pre className="code" style={{ wordBreak: 'break-all', whiteSpace: 'pre-wrap' }}>install.sh   {state.install_sh_sha256}</pre>
            <pre className="code" style={{ wordBreak: 'break-all', whiteSpace: 'pre-wrap' }}>install.ps1  {state.install_ps1_sha256}</pre>
          </div>
          {state.in_sync ? (
            <p className="muted">操作员集合和账号下的 Passkey 一致。</p>
          ) : (
            <div className="notice warn stack">
              <div>
                账号下的 Passkey（或站点域名）和生效的操作员集合不一致，比如新添加或删除了 Passkey。需要用一把<b>现有操作员的 Passkey</b>签一个新版本，节点才会采用。
              </div>
              <div>
                <b>注意</b>：从集合里去掉一把 Passkey 之后，由它批准过的节点会被固定了信任根的对端拒绝。
              </div>
              {state.proposal ? (
                <div>
                  <button type="button" className="btn primary" disabled={busy} onClick={() => void sign()}>
                    签名更新到第 {state.proposal.version} 版
                  </button>
                </div>
              ) : null}
            </div>
          )}
        </div>
      )}
    </div>
  )
}
