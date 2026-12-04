import { useCallback, useEffect, useRef, useState } from 'react'
import { Copy, KeyRound, Network, Plus, RefreshCw } from 'lucide-react'
import { configForClient, configureGatewayClient, copyClientToken, copyToClipboard, desktop, useResource } from './api.js'
import { Button, Dialog, IconButton, Notice, RequireConnection, Results, SelectField, StatusTag, TextField } from './components.jsx'

const newConnection = { id: '', url: '', token_env: '', enabled: true }
const authenticationOptions = [
  { value: 'keychain', label: 'API Key · macOS 钥匙串' },
  { value: 'none', label: '无需认证' },
  { value: 'environment', label: '环境变量' },
]

const connectionStatuses = {
  ready: '可用', pending: '等待检查', disabled: '已停用', credential: '待配置凭据',
  unavailable: '连接失败', degraded: '目录部分可用',
}
const callFailures = { connection: '连接失败', upstream: '上游请求失败', tool: '工具返回错误', timeout: '调用超时', cancelled: '已取消' }
const capabilityLabels = { tools: '工具', prompts: '提示', resources: '资源', 'resource templates': '资源模板' }
const shortTime = new Intl.DateTimeFormat('zh-CN', { hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23' })
const duration = (milliseconds) => milliseconds === 0 ? '< 1 ms' : `${milliseconds} ms`
const capabilityCounts = (item) => `${item.tool_count} 工具 · ${item.prompt_count} 提示 · ${item.resource_count} 资源`

export function Gateway({ request, credentials, notify, address }) {
  const [revision, setRevision] = useState(0)
  const [editor, setEditor] = useState(null)
  const [clientSetup, setClientSetup] = useState(false)
  const gateway = useResource(request, '/v1/mcp/gateway', revision)
  const connections = gateway.data?.connections || []
  const localEndpoint = mcpEndpoint(address || gateway.data?.public_url)
  const publishedEndpoint = mcpEndpoint(gateway.data?.public_url)
  const endpoint = desktop ? localEndpoint : publishedEndpoint || localEndpoint
  const externalEndpoint = desktop && publishedEndpoint !== localEndpoint ? publishedEndpoint : ''
  const refresh = useCallback(() => setRevision((current) => current + 1), [])
  const checking = connections.some((item) => item.checking)
  const [startingCheck, setStartingCheck] = useState(false)
  const stats = gateway.data?.stats

  useEffect(() => {
    if (!gateway.data || gateway.loading || editor) return
    const onVisible = () => { if (!document.hidden) refresh() }
    const timer = setTimeout(onVisible, checking ? 750 : 5000)
    document.addEventListener('visibilitychange', onVisible)
    return () => {
      clearTimeout(timer)
      document.removeEventListener('visibilitychange', onVisible)
    }
  }, [checking, editor, gateway.data, gateway.loading, refresh])

  async function checkConnections(id = '') {
    setStartingCheck(true)
    try {
      await request('/v1/mcp/refresh', { method: 'POST', json: { id } })
      refresh()
    } catch (error) {
      notify(error.message, true)
    } finally {
      setStartingCheck(false)
    }
  }

  return <div className="page">
    <header className="page-heading"><h1>MCP 网关</h1></header>
    {gateway.data ? <>
      <section className="panel exposure-panel" aria-label="网关接入">
        <header className="panel-heading"><h2>{desktop ? '本机接入' : '网关接入'}</h2><span className="transport">Streamable HTTP</span></header>
        {endpoint ? <Endpoint label={desktop ? '本机 MCP 地址' : 'MCP 地址'} url={endpoint} notify={notify} /> : null}
        {externalEndpoint ? <Endpoint label="对外 MCP 地址" url={externalEndpoint} notify={notify} /> : null}
        <div className="exposure-footer">
          <p className="muted">{gateway.data.has_client_token ? '客户端使用 Bearer 令牌连接。' : '设置 AGENTHUB_MCP_TOKEN 后，客户端即可接入。'}</p>
          <div className="actions">
            {desktop && <Button disabled={!gateway.data.has_client_token} onClick={() => copyToken(notify)}><KeyRound size={15} />复制客户端令牌</Button>}
            <Button disabled={!endpoint || !gateway.data.has_client_token} onClick={() => setClientSetup(true)}><Network size={15} />{desktop ? '一键接入' : '接入客户端'}</Button>
          </div>
        </div>
      </section>
      <Results title="上游连接" actions={<div className="actions">
        <Button disabled={startingCheck || !connections.some((item) => item.enabled)} onClick={() => checkConnections()}>
          <RefreshCw size={15} />检查全部
        </Button>
        <Button variant="primary" onClick={() => setEditor({ connection: null })}><Plus size={16} />添加上游</Button>
      </div>}>
        {connections.length ? <ul className="record-list gateway-connections">
          {connections.map((item) => <ConnectionRow key={item.id} item={item} endpoint={endpoint} notify={notify}
            check={() => checkConnections(item.id)} startingCheck={startingCheck}
            edit={() => setEditor({ connection: item })} />)}
        </ul> : <p className="muted">添加本机或远程的 Streamable HTTP MCP 服务。</p>}
      </Results>
      <Results title="最近聚合工具调用">
        {stats?.sample_count > 0 ? <p className="gateway-activity-summary muted">
          {stats.sample_count} 次调用 · {stats.errors} 次失败 · P95 {duration(stats.p95_ms)}
        </p> : null}
        {gateway.data.calls?.length ? <ul className="record-list">
          {gateway.data.calls.map((call) => <li key={`${call.at}-${call.tool}`}>
            <div><code>{call.tool}</code><small>{new Date(call.at).toLocaleString('zh-CN')} · {duration(call.duration_ms)}</small></div>
            <StatusTag attention={call.outcome !== 'ok'}>{call.outcome === 'ok' ? '成功' : callFailures[call.reason] || '失败'}</StatusTag>
          </li>)}
        </ul> : <p className="muted">暂无工具调用。</p>}
      </Results>
      {editor ? <ConnectionEditor request={request} connection={editor.connection}
        keychain={gateway.data.supports_keychain} endpoint={endpoint} notify={notify}
        onClose={() => setEditor(null)} onSaved={(id) => {
          setEditor(null)
          refresh()
          notify(`已保存 ${id}`)
        }} /> : null}
      {clientSetup && (desktop
        ? <DesktopGatewaySetup hasToken={gateway.data.has_client_token} close={() => setClientSetup(false)} />
        : <ManualGatewaySetup endpoint={endpoint} hasToken={gateway.data.has_client_token}
            notify={notify} close={() => setClientSetup(false)} />)}
    </> : <RequireConnection resource={gateway} reconnect={refresh} credentials={credentials} />}
  </div>
}

function ConnectionRow({ item, endpoint, notify, check, edit, startingCheck }) {
  const status = item.status || (!item.enabled ? 'disabled' : item.credential_ready ? 'ready' : 'credential')
  const details = [item.checked_at && `上次检查 ${shortTime.format(new Date(item.checked_at))}`,
    item.latency_ms != null && `耗时 ${duration(item.latency_ms)}`].filter(Boolean).join(' · ')
  const warning = item.warnings?.length ? `未能读取${item.warnings.map((name) => capabilityLabels[name] || name).join('、')}` : ''
  return <li>
    <div className="gateway-connection">
      <div className="connection-title"><strong>{item.id}</strong><span className="source-label">{isLocalUpstream(item.url) ? '本机' : '远程'}</span></div><small>{item.url}</small>
      {item.enabled && item.checked_at ? <small>{capabilityCounts(item)}{details ? ` · ${details}` : ''}</small> : null}
      {item.issue || warning ? <small className="gateway-issue">{item.issue || warning}</small> : null}
    </div>
    <div className="gateway-connection-actions">
      <StatusTag attention={['credential', 'unavailable', 'degraded'].includes(status)}>
        {item.checking ? '检查中…' : connectionStatuses[status]}
      </StatusTag>
      {endpoint && item.enabled ? <IconButton label={`复制 ${item.id} 的直连地址`}
        onClick={() => copy(`${endpoint}/${encodeURIComponent(item.id)}`, notify)}><Copy size={15} /></IconButton> : null}
      {item.enabled ? <IconButton label={`检查 ${item.id}`} disabled={item.checking || startingCheck} onClick={check}>
        <RefreshCw size={15} />
      </IconButton> : null}
      <Button aria-label={`编辑 ${item.id}`} onClick={edit}>编辑</Button>
    </div>
  </li>
}

function Endpoint({ label, url, notify }) {
  return <div className="endpoint">
    <span className="muted">{label}</span><code>{url}</code>
    <IconButton label={`复制${label}`} onClick={() => copy(url, notify)}><Copy size={15} /></IconButton>
  </div>
}

function ConnectionEditor({ request, connection, keychain, endpoint, onClose, onSaved, notify }) {
  const [input, setInput] = useState(connection || newConnection)
  const [authMode, setAuthMode] = useState(connection?.has_api_key ? 'keychain'
    : connection?.token_env ? 'environment' : 'none')
  const keyInput = useRef(null)
  const [working, setWorking] = useState('')
  const [feedback, setFeedback] = useState(null)
  const [probe, setProbe] = useState(null)

  function change(event) {
    const { name, type, value, checked } = event.target
    setInput({ ...input, [name]: type === 'checkbox' ? checked : value })
    setFeedback(null)
    setProbe(null)
  }

  async function submit(event) {
    event.preventDefault()
    const testing = event.nativeEvent.submitter?.value === 'probe'
    setWorking(testing ? 'probe' : 'save')
    setFeedback(null)
    setProbe(null)
    const json = Object.fromEntries(Object.entries(input)
      .filter(([key]) => Object.hasOwn(newConnection, key)).map(([key, value]) => [key, typeof value === 'string' ? value.trim() : value]))
    if (keychain) json.auth_mode = authMode
    const key = keyInput.current?.value.trim()
    if (key) json.api_key = key
    try {
      if (testing) {
        const result = await request('/v1/mcp/probe', { method: 'POST', json })
        setProbe(result)
        setFeedback({ text: `已读取 ${result.tools.length} 个工具、${result.prompt_count} 个提示、${result.resource_count} 项资源${result.latency_ms != null ? `，耗时 ${duration(result.latency_ms)}` : ''}。` })
      } else {
        const saved = await request(`/v1/mcp/connections/${encodeURIComponent(json.id)}`, { method: 'PUT', json })
        onSaved(saved.id)
      }
    } catch (error) {
      setFeedback({ error: true, text: error.message })
    } finally {
      setWorking('')
    }
  }

  const directURL = connection && endpoint && `${endpoint}/${encodeURIComponent(connection.id)}`
  return <Dialog title={connection ? `编辑 ${connection.id}` : '添加 HTTP 上游'} onClose={() => { if (!working) onClose() }}>
    {directURL ? <Endpoint label="直连地址" url={directURL} notify={notify} /> : null}
    <form className="form" onSubmit={submit}>
      {!connection ? <TextField label="标识" name="id" value={input.id} onChange={change} required maxLength={40}
        pattern="[a-z0-9]+(?:-[a-z0-9]+)*" placeholder="devboard" disabled={Boolean(working)} /> : null}
      <TextField label="上游 URL" name="url" type="url" value={input.url} onChange={change} required placeholder="http://127.0.0.1:3000/mcp" disabled={Boolean(working)} />
      {keychain ? <SelectField label="认证方式" value={authMode} options={authenticationOptions} disabled={Boolean(working)} onValueChange={(value) => {
        setAuthMode(value)
        setFeedback(null)
        setProbe(null)
      }} /> : null}
      {keychain && authMode === 'keychain' ? <TextField label="API Key" ref={keyInput} type="password" autoComplete="new-password"
        spellCheck={false} autoCapitalize="off" maxLength={4096} disabled={Boolean(working)} required={!connection?.has_api_key}
        placeholder={connection?.has_api_key ? '已保存在钥匙串，留空保留原 Key' : '粘贴上游 API Key'} /> : null}
      {keychain ? authMode === 'environment' ? <TokenEnvironment input={input} change={change} working={working} required /> : null
        : connection?.has_api_key ? <p className="muted">上游 API Key 已存入钥匙串。</p>
        : <TokenEnvironment input={input} change={change} working={working} />}
      {desktop && !keychain ? <p className="muted">当前服务支持环境变量。更新本机 AirCat 服务后可使用 macOS 钥匙串。</p> : null}
      <label className="check-field"><input name="enabled" type="checkbox" checked={input.enabled} onChange={change} disabled={Boolean(working)} />启用上游</label>
      <div className="actions dialog-actions">
        <Button type="submit" name="operation" value="probe" disabled={Boolean(working)}>{working === 'probe' ? '正在测试…' : '测试连接'}</Button>
        <Button onClick={onClose} disabled={Boolean(working)}>取消</Button>
        <Button variant="primary" type="submit" name="operation" value="save" disabled={Boolean(working)}>{working === 'save' ? '正在保存…' : connection ? '保存' : '添加'}</Button>
      </div>
      <Notice error={feedback?.error}>{feedback?.text}</Notice>
    </form>
    {probe ? <details className="tools">
      <summary>查看 {probe.tools.length} 个工具</summary>
      {probe.warnings?.map((warning) => <Notice key={warning}>未能读取{capabilityLabels[warning] || warning}。</Notice>)}
      <ul>{probe.tools.map((tool) => <li key={tool}><code>{tool}</code></li>)}</ul>
    </details> : null}
  </Dialog>
}

function TokenEnvironment({ input, change, working, required = false }) {
  return <TextField label="令牌环境变量" name="token_env" value={input.token_env || ''} onChange={change}
    pattern="[A-Za-z_][A-Za-z0-9_]*" placeholder="填写服务端变量名" disabled={Boolean(working)} required={required} />
}

const supportedClients = [['pi', 'Pi'], ['codex', 'Codex'], ['cursor', 'Cursor']]

function DesktopGatewaySetup({ hasToken, close }) {
  const [active, setActive] = useState('')
  const [results, setResults] = useState({})
  const [error, setError] = useState('')

  async function configure(id, label) {
    setActive(id)
    setError('')
    try {
      const { server } = await configureGatewayClient(id)
      setResults((previous) => ({ ...previous, [id]: server }))
    } catch (failure) {
      setError(`${label} 配置失败。 ${failure?.message || String(failure)}`)
    } finally {
      setActive('')
    }
  }

  return <Dialog title="一键接入 MCP 网关" onClose={() => { if (!active) close() }}>
    <ul className="record-list">
      {supportedClients.map(([id, label]) => <li key={id}>
        <div>
          <strong>{label}</strong>
          {results[id] ? <small role="status">已配置 · {results[id]}</small> : null}
        </div>
        <Button aria-label={`配置 ${label}`} disabled={Boolean(active) || !hasToken} onClick={() => configure(id, label)}>
          {active === id ? '正在配置…' : results[id] ? '更新配置' : '配置'}
        </Button>
      </li>)}
    </ul>
    {!hasToken ? <Notice>当前 AirCat 服务没有客户端令牌。</Notice> : null}
    <Notice error>{error}</Notice>
    {Object.keys(results).length > 0 ? <p className="muted">如果客户端已经打开，重新打开一次以加载配置。</p> : null}
  </Dialog>
}

function ManualGatewaySetup({ endpoint, hasToken, close, notify }) {
  const [client, setClient] = useState('Pi')
  const config = configForClient(client, endpoint)
  return <Dialog title="接入 MCP 网关" onClose={close}>
    <div className="form">
      <code>{endpoint}</code>
      <div className="segmented" aria-label="客户端">
        {['Pi', 'Codex', 'Cursor'].map((item) => <button key={item} aria-pressed={item === client} onClick={() => setClient(item)}>{item}</button>)}
      </div>
      <pre>{config}</pre>
      <p className="muted">{hasToken ? '在客户端的启动环境设置 AGENTHUB_TOKEN。' : '先在 AirCat 服务设置 AGENTHUB_MCP_TOKEN。'}</p>
      <div className="actions dialog-actions">
        <Button onClick={() => copy(config, notify)}>复制配置</Button>
        <Button variant="primary" onClick={close}>完成</Button>
      </div>
    </div>
  </Dialog>
}

function mcpEndpoint(base) {
  return base ? base.replace(/\/+$/, '') + '/mcp' : ''
}

function isLocalUpstream(url) {
  const host = new URL(url).hostname.toLowerCase()
  return host === 'localhost' || /^127(?:\.\d{1,3}){3}$/.test(host) || host === '[::1]'
}

async function copyToken(notify) {
  try {
    if (await copyClientToken()) notify('已复制客户端令牌')
    else notify('无法读取本机服务的客户端令牌。', true)
  } catch (error) {
    notify(error?.message || String(error), true)
  }
}

async function copy(text, notify) {
  try { await copyToClipboard(text); notify('已复制') }
  catch { notify('无法复制，可以手动选中文本。', true) }
}
