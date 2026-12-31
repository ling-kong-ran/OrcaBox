export function requestID() {
  return [...crypto.getRandomValues(new Uint8Array(16))].map(n => n.toString(16).padStart(2, '0')).join('')
}

export async function api(route, data, method = data === undefined ? 'GET' : 'POST', signal) {
  let res
  try {
    res = await fetch('/api/' + route, {
      method, cache: 'no-store', signal, keepalive: route === 'system/cancel-pick' || route === 'gateway' || route === 'guide/dismiss',
      headers: data === undefined ? {} : {'Content-Type': 'application/json'},
      body: JSON.stringify(data)
    })
  } catch {
    throw new Error('无法连接本机应用，请检查 OrcaBox 是否仍在运行。')
  }
  if (res.status === 204) return {}
  const result = await res.json().catch(() => null)
  if (!res.ok) {
    const error = new Error(result?.error || `请求失败（${res.status}）`)
    error.status = res.status
    throw error
  }
  if (result === null) throw new Error('应用未返回有效数据，请重试。')
  return result
}

// A session is scoped to this window. Never persist keys or deployment data here.
export async function startSession() {
  let token = new URLSearchParams(location.hash.slice(1)).get('token')
  if (token) history.replaceState(null, '', location.pathname + location.search)
  try {
    if (token) sessionStorage.setItem('orcabox.token', token)
    else token = sessionStorage.getItem('orcabox.token')
  } catch { /* Session storage can be disabled by browser policy. */ }
  if (token) await api('session', {token})
  watchWindow()
}

// A frozen document cannot run setInterval. Keep its authenticated window
// stream separate from task progress and fall back to timers only on failure.
function watchWindow() {
  let query, source, timer
  function connect() {
    if (!query || !window.EventSource || (source && source.readyState !== EventSource.CLOSED)) return
    try { source = new EventSource('/api/app/events' + query) }
    catch { source = null }
  }
  function notify(route) {
    if (navigator.sendBeacon?.(route)) return
    fetch(route, {method: 'POST', keepalive: true}).catch(() => {})
  }
  function pulse(background = document.hidden) {
    if (!query) return
    if (background) notify('/api/app/heartbeat' + query + '&background=1')
    else api('app/heartbeat' + query, {}).catch(() => {})
    connect()
  }
  function start() {
    if (query) return
    query = '?window=' + requestID()
    connect()
    if (!source || document.hidden) pulse()
    timer = setInterval(() => {
      if (!source || source.readyState !== EventSource.OPEN) pulse()
    }, 15000)
  }
  document.addEventListener('visibilitychange', () => pulse())
  document.addEventListener('freeze', () => pulse(true))
  document.addEventListener('resume', () => pulse())
  window.addEventListener('pagehide', () => {
    if (!query) return
    clearInterval(timer)
    source?.close()
    source = null
    notify('/api/app/bye' + query)
    query = ''
  })
  window.addEventListener('pageshow', event => {
    if (event.persisted) start()
  })
  start()
}
