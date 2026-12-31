import {api} from '../api.js'
import {app, publish} from '../store.js'

function validModel(value) {
  // A gateway ID is opaque. Mirror the launch safety checks in ValidateModel.
  return typeof value === 'string' && value.length > 0 && value.length <= 504 && value.trim() === value &&
    !/^[-/]|\/\/|[<>"'\\`$;|&%!^\uFFFD]/.test(value) && /^[\p{L}\p{M}\p{N}\p{P}\p{S} ]+$/u.test(value)
}

export function serviceText(value, key, fallback) {
  return typeof value === 'string' && value && !(key && value.includes(key)) && !value.includes('://') ? value : fallback
}

export function availableModels(service) {
  const options = Array.isArray(service?.models) ? service.models : []
  return [...new Set(options.filter(validModel))]
}

// A service report belongs to the shared gateway and persists across ZIP previews.
export function serviceReport(state) {
  return state?.nativeConfig
}

export function modelOptions(select, service, selected = service?.model) {
  const choices = availableModels(service)
  // A pre-catalog installation can still use its saved model offline. Never
  // add that ID back after the gateway has supplied a different catalog.
  const verified = !!service?.catalogReady || !!service?.models?.length
  if (!verified && validModel(service?.model)) choices.push(service.model)
  const current = choices.includes(selected) ? selected : ''
  const placeholder = !verified ? '使用默认模型' : !choices.length ? '暂无可用模型'
    : current ? '暂不指定模型' : '请选择默认模型'
  const actions = select.closest('.gateway-actions')
  let filter = actions.parentElement.querySelector('.model-search')
  if (choices.length <= 12) {
    filter?.remove()
    filter = null
  } else if (!filter) {
    filter = document.createElement('div')
    filter.className = 'model-search'
    filter.innerHTML = '<input type="search" placeholder="搜索网关模型" aria-label="搜索网关模型" autocomplete="off" spellcheck="false"><span role="status"></span>'
    actions.before(filter)
  }
  function draw(query = '') {
    const fragment = document.createDocumentFragment()
    fragment.append(new Option(placeholder, ''))
    const term = query.trim().toLowerCase()
    let count = 0
    for (const id of choices) {
      const match = id.toLowerCase().includes(term)
      if (match) count++
      // Keep the selection even when the filter matches a different ID.
      if (match || id === current) fragment.append(new Option(id, id))
    }
    select.replaceChildren(fragment)
    select.value = current
    select.title = current
    if (filter) filter.lastElementChild.textContent = term && !count ? '没有匹配项' : `${count} / ${choices.length}`
  }
  if (filter) {
    const input = filter.firstElementChild
    input.value = ''
    input.oninput = () => draw(input.value)
  }
  draw()
}

function serviceResult(result, installDir) {
  if (!installDir) {
    if (app.detectedState || !result.hasPendingService || !result.gateway) throw new Error('未能确认本机服务配置，请重试。')
    return {gateway: result.gateway, hasApiKey: true, model: result.model || '', models: result.models || [], catalogReady: !!result.catalogReady}
  }
  const next = result.detectedState
  if (next?.installDir !== installDir || app.detectedState?.installDir !== installDir) {
    throw new Error('无法确认保存结果，请重新检查安装目录。')
  }
  if (!next.hasApiKey) throw new Error('无法确认密钥已保存，请检查服务配置后重试。')
  return next
}

export async function saveService(installDir, inputs, signal) {
  const result = await api('gateway', {installDir, ...inputs}, 'POST', signal)
  const next = serviceResult(result, installDir)
  if (!installDir && next.gateway !== inputs.gateway) throw new Error('未能确认保存的服务地址，请重试。')
  if (inputs.model !== undefined && (next.model || '') !== inputs.model) throw new Error('无法确认模型已保存，请检查后重试。')
  return next
}

// The installer fetches and stores the list for the saved account, together
// with the final default. A refresh never needs credentials from the UI.
export async function refreshModels(service, signal) {
  const installDir = service.installDir || ''
  const result = await api('gateway/catalog', {installDir}, 'POST', signal)
  const next = serviceResult(result, installDir)
  if (service.gateway !== next.gateway) throw new Error('服务地址已变化，请重新获取模型。')
  const models = availableModels(next)
  if (next.catalogReady && !next.models?.length) {
    return {next, removed: true, notice: '此账号暂无可用的对话模型，请检查网关权限。'}
  }
  if (!models.length) throw new Error('没有可用的模型，请检查服务配置后重试。')
  const removed = !!service.model && !models.includes(service.model)
  const notice = removed ? '原模型已不在列表中，请重新选择。'
    : !service.model && next.model && models.length === 1 ? '已自动选择唯一可用的模型。'
    : `已获取 ${models.length} 个模型。` + (next.model ? '已保留默认模型。' : '可选择默认模型。')
  return {next, removed, notice}
}

export function catalogFailure(service) {
  return availableModels(service).length ? '已保留上次的模型列表。' : ''
}

export function publishService(state) {
  const summary = {gateway: state.gateway || '', model: state.model || '', models: state.models || [], catalogReady: !!state.catalogReady}
  if (state.installDir) publish({...app, ...summary, detectedState: state})
  else publish({...app, ...summary, hasPendingService: true})
}
