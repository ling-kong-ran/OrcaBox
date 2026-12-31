import {api} from './api.js'

export let app
// The packer and its preset editor share the live catalog, including
// locally added recipes. A bootstrap refresh does not replace it.
export let packCatalog
const listeners = new Set()

export function observe(fn) {
  listeners.add(fn)
  fn(app)
}

export function publish(snapshot) {
  app = snapshot
  for (const fn of listeners) fn(app)
}

export function publishCatalog(snapshot) {
  packCatalog = snapshot
  publish(app)
}

export async function refresh() {
  publish(await api('bootstrap'))
}

export function current(admin = app.admin) {
  return admin.presets.find(p => p.id === admin.activeId)
}

export function online() {
  return app.appKind === 'online-packer'
}

export const packTypes = {
  full: '完整离线安装包',
  'update-agents': '助手更新包',
  'update-ext': '扩展更新包'
}

export const systems = {
  'windows/amd64': 'Windows 电脑 (x64)',
  'darwin/arm64': 'Mac 电脑 (Apple 芯片)',
  'darwin/amd64': 'Mac 电脑 (Intel 芯片)',
  'linux/amd64': 'Linux 工作站 (x64)',
  'linux/arm64': 'Linux 工作站 (ARM64)'
}

export function platform(data) {
  return data.targetOS + '/' + data.targetArch
}
