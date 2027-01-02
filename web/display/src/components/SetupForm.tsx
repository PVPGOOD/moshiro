import { useState, type FormEvent } from 'react'

export function SetupForm() {
  const [pending, setPending] = useState(false)
  const [problem, setProblem] = useState('')
  const [showPassword, setShowPassword] = useState(false)

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (pending) return
    const data = new FormData(event.currentTarget)
    setPending(true)
    setProblem('')
    try {
      const response = await fetch('/api/v1/auth/initialize', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        credentials: 'omit',
        body: JSON.stringify(Object.fromEntries(data)),
      })
      if (response.ok || response.status === 409 || response.status === 404) {
        window.location.replace('/')
        return
      }
      const result = await response.json()
      setProblem(result.message || '设置未完成，请检查填写的内容。')
    } catch {
      setProblem('暂时无法连接服务，请稍后重试。')
    } finally {
      setPending(false)
    }
  }

  return (
    <main className="setup-pending">
      <section className="setup-pending-card" aria-labelledby="setup-title">
        <header>
          <span>Moshiro</span>
          <svg aria-hidden="true" width="34" height="32" viewBox="0 0 34 32" fill="none"
            stroke="currentColor" strokeWidth="1.5" strokeLinecap="round">
            <rect x="2" y="3" width="26" height="10" rx="3" />
            <rect x="2" y="17" width="26" height="10" rx="3" />
            <path d="M7 8h4M7 22h4M22 8h.5" />
            <circle className="setup-clock" cx="26" cy="23" r="7" />
            <path className="setup-clock" d="M26 19.5V23l2.5 1.5" />
          </svg>
        </header>
        <h1 id="setup-title">创建管理员</h1>
        <p>认领码可在后端启动日志中查看。</p>
        <form onSubmit={submit} method="post">
          <label htmlFor="claim">认领码</label>
          <input id="claim" name="claim_code" required autoComplete="off" spellCheck={false}
            placeholder="XXXX-XXXX-XXXX" maxLength={32} />
          <label htmlFor="username">用户名</label>
          <input id="username" name="username" required autoComplete="username" autoCapitalize="none"
            pattern="[a-zA-Z0-9_]{3,32}" maxLength={32} placeholder="3–32 位字母、数字或下划线" />
          <label htmlFor="email">邮箱</label>
          <input id="email" name="email" type="email" required autoComplete="email" maxLength={254} />
          <label htmlFor="password">密码</label>
          <div className="setup-password">
            <input id="password" name="password" type={showPassword ? 'text' : 'password'}
              autoComplete="new-password" required minLength={8} maxLength={128}
              placeholder="至少 8 位，包含字母和数字" />
            <button type="button" aria-controls="password" onClick={() => setShowPassword(value => !value)}>
              {showPassword ? '隐藏' : '显示'}
            </button>
          </div>
          {problem && <p role="alert">{problem}</p>}
          <button className="setup-submit" type="submit" disabled={pending}>
            {pending ? '正在创建…' : '完成设置'}
          </button>
        </form>
      </section>
    </main>
  )
}
