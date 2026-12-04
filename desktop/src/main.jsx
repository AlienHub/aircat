import { useCallback, useEffect, useMemo, useState } from 'react'
import { createRoot } from 'react-dom/client'
import { KeyRound, Network, SunMoon } from 'lucide-react'
import { desktop, makeClient, serviceAddress, useResource } from './api.js'
import { Gateway } from './Gateway.jsx'
import { Button, Dialog, IconButton, TextField } from './components.jsx'
import './styles.css'

function App() {
  const [token, setToken] = useState('')
  const [showCredentials, setShowCredentials] = useState(false)
  const [toast, setToast] = useState(null)
  const [theme, setTheme] = useState(() => localStorage.getItem('aircat-appearance') || 'system')
  const request = useMemo(() => makeClient(token), [token])
  const health = useResource(request, '/healthz', 0)
  const notify = useCallback((message, error = false) => setToast({ message, error }), [])
  const credentials = () => setShowCredentials(true)
  const serviceStatus = health.data ? '本机服务已连接' : health.error ? '本机服务不可用' : '正在连接本机服务…'
  const drag = desktop || undefined
  const hasTrafficLights = desktop && navigator.userAgent.includes('Macintosh')

  useEffect(() => {
    document.documentElement.dataset.theme = theme
    localStorage.setItem('aircat-appearance', theme)
  }, [theme])

  useEffect(() => {
    if (!toast) return
    const timer = setTimeout(() => setToast(null), 3400)
    return () => clearTimeout(timer)
  }, [toast])

  return <div className={`app-shell${desktop ? ' desktop' : ''}${hasTrafficLights ? ' traffic-lights' : ''}`}>
    <header className="window-strip" data-tauri-drag-region={drag}>
      <div className="brand" data-tauri-drag-region={drag}><Network size={18} aria-hidden /><span data-tauri-drag-region={drag}>AirCat</span></div>
      <div className="window-actions">
        <span className="service-status" role="status"><i className={`status-dot${health.data ? ' online' : ''}`} aria-hidden />{serviceStatus}</span>
        <IconButton label="管理令牌" onClick={credentials}><KeyRound size={16} /></IconButton>
        <IconButton label="切换外观" onClick={() => setTheme((current) => {
          const dark = current === 'dark' || current === 'system' && matchMedia('(prefers-color-scheme: dark)').matches
          return dark ? 'light' : 'dark'
        })}><SunMoon size={16} /></IconButton>
      </div>
    </header>
    <main className="workspace">
      <Gateway request={request} notify={notify} credentials={credentials} address={health.data?.address || serviceAddress} />
    </main>
    {showCredentials ? <CredentialsDialog hasOverride={desktop && Boolean(token)} close={() => setShowCredentials(false)} onConnect={(value) => {
      setToken(value)
      setShowCredentials(false)
    }} /> : null}
    {toast ? <div className="toast" role={toast.error ? 'alert' : 'status'}>{toast.message}</div> : null}
  </div>
}

function CredentialsDialog({ close, onConnect, hasOverride }) {
  return <Dialog title="管理令牌" onClose={close}>
    <form className="form" onSubmit={(event) => {
      event.preventDefault()
      onConnect(new FormData(event.currentTarget).get('token').trim())
    }}>
      <p className="muted">用于管理上游连接，仅在当前窗口使用。</p>
      <TextField label="访问令牌" type="password" name="token" required autoComplete="off" autoFocus />
      <div className="actions dialog-actions">
        {hasOverride ? <Button onClick={() => onConnect('')}>使用本机凭据</Button> : null}
        <Button onClick={close}>取消</Button>
        <Button variant="primary" type="submit">连接</Button>
      </div>
    </form>
  </Dialog>
}

createRoot(document.getElementById('root')).render(<App />)
