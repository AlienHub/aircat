import { useEffect, useState } from 'react'
import { invoke, isTauri } from '@tauri-apps/api/core'

export const desktop = isTauri()
export const serviceAddress = desktop ? null : window.location.origin
export const copyToClipboard = (text) => desktop ? invoke('copy_text', { text }) : navigator.clipboard.writeText(text)
export const configureGatewayClient = (client) => invoke('configure_gateway_client', { client })
export const clientStatuses = () => desktop ? invoke('gateway_client_status') : Promise.resolve([])
export const copyClientToken = () => invoke('copy_client_token')

export function makeClient(token) {
  return async function request(path, { method, json, signal } = {}) {
    if (desktop) {
      try {
        return await invoke('gateway_request', { method: method || 'GET', path, token, json: json || null })
      } catch (failure) {
        const error = new Error(failure?.message || String(failure))
        error.status = failure?.status
        throw error
      }
    }
    const headers = new Headers()
    if (token) headers.set('Authorization', `Bearer ${token}`)
    if (json) headers.set('Content-Type', 'application/json')
    const response = await fetch(path, {
      method, headers, body: json ? JSON.stringify(json) : undefined, signal, cache: 'no-store',
    })
    if (!response.ok) {
      const data = await response.json().catch(() => ({}))
      const error = new Error(data.error || `请求失败（HTTP ${response.status}）`)
      error.status = response.status
      throw error
    }
    return response.json()
  }
}

export function useResource(request, path, revision) {
  const [result, setResult] = useState(null)

  useEffect(() => {
    if (!path) return
    const controller = new AbortController()
    request(path, { signal: controller.signal }).then(
      (data) => {
        if (!controller.signal.aborted) setResult({ path, request, revision, data })
      },
      (error) => {
        if (!controller.signal.aborted) setResult({ path, request, revision, error })
      },
    )
    return () => controller.abort()
  }, [request, path, revision])

  if (result && result.path === path && result.request === request) {
    if (result.revision === revision) return result
    if (result.data) return { data: result.data, loading: true }
  }
  return { loading: Boolean(path) }
}

export function shellQuote(value) {
  return "'" + value.replaceAll("'", "'\"'\"'") + "'"
}

export function configForClient(client, endpoint) {
  if (client === 'Cursor') {
    return JSON.stringify({
      mcpServers: { aircat: { url: endpoint, headers: { Authorization: 'Bearer ${env:AGENTHUB_TOKEN}' } } },
    }, null, 2)
  }
  return `${client.toLowerCase()} mcp add aircat --url ${shellQuote(endpoint)} --bearer-token-env-var AGENTHUB_TOKEN`
}
