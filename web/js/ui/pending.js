import {app, online, packTypes, platform, systems} from '../store.js'
import {html} from './html.js'

export function cacheSize(n) {
  if (n < 1024) return n + ' B'
  if (n < 1048576) return (n / 1024).toFixed(1) + ' KB'
  if (n < 1073741824) return (n / 1048576).toFixed(1) + ' MB'
  return (n / 1073741824).toFixed(1) + ' GB'
}

// Do not replay UI-only metadata, old extension definitions or credentials.
export function packRequest({packType, targetOS, targetArch, agentIds, outputDir}) {
  return {packType, targetOS, targetArch, agentIds: agentIds || [], outputDir}
}

export function pendingPack(request) {
  const p = app.pendingPack
  if (!online() || app.taskId || !p || !p.outputDir || !Object.hasOwn(packTypes, p.packType)) return
  if (!Object.hasOwn(systems, platform(p))) return
  if (p.packType !== 'update-ext' && !p.agentIds?.length) return
  // A rejected new task must not offer to resume a different previous pack.
  if (request && JSON.stringify(packRequest(request)) !== JSON.stringify(packRequest(p))) return
  return p
}

export function pendingInfo(p) {
  const names = p.agentNames?.length ? p.agentNames : p.agentIds || []
  const assistants = names.length > 2 ? `${names.slice(0, 2).join('、')} 等 ${names.length} 个助手` : names.join('、')
  const selection = [packTypes[p.packType], systems[platform(p)], assistants].filter(Boolean).join(' · ')
  return html`<div class="pending-info">
    <strong>打包未完成</strong>
    <span>${p.downloadedBytes > 0 ? `已保留 ${cacheSize(p.downloadedBytes)}` : '已保存打包选项'}</span>
    <p>${selection}</p>
    <details>
      <summary>上次打包详情</summary>
      ${names.length > 2 ? html`<p>${names.join('、')}</p>` : ''}
      <p>输出目录 · ${p.outputDir}</p>
      ${p.packType !== 'update-agents' ? html`<p>继续时会使用当前的技能与 MCP 配置。</p>` : ''}
    </details>
  </div>`
}

export function resumeLabel(p) {
  return p.packType === 'update-ext' && !p.downloadedBytes ? '继续打包' : '继续下载'
}
