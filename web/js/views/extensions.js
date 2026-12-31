import {api} from '../api.js'
import {app, observe, online, publish} from '../store.js'
import {$, html, icon, options} from '../ui/html.js'
import {busy, pathField, report, toast} from '../ui/controls.js'
import {modal} from '../ui/modal.js'

import {documentScope, documents, isDocument, kinds} from '../ui/extension-types.js'
export {isDocument, kinds}

export const editable = item => isDocument(item) || item.kind === 'plugin'
export const typeTabs = () => Object.entries(kinds).map(([type, label]) =>
  html`<button type="button" data-kind="${type}">${label}</button>`)
const route = builtin => builtin ? 'builtins' : 'user-extras'

export async function editExtra(item, builtin) {
  const doc = documents[item.kind] ? await api(`${route(builtin)}?id=${encodeURIComponent(item.id)}`) : {}
  addExtra(builtin, item.kind, {...item, content: doc.content})
}
export const sources = {local: '本地目录', http: '服务地址', npm: '在线 npm 包', uvx: '在线 Python 包'}

export function removeExtra(item, builtin) {
  const text = builtin
    ? '所有方案都会移除这项内置扩展。已生成的分发版应用不受影响。'
    : '本次及以后的操作将不再附带这项个人扩展。原始文件不受影响。'
  modal(`移除「${item.name}」？`, html`<p>${text}</p>`, '确认移除', async () => {
    publish(await api(builtin ? 'builtins' : 'user-extras', {id: item.id}, 'DELETE'))
    toast('已移除扩展')
  }, true)
}

export function addExtra(builtin, kind = 'skill', existing) {
  const choices = online() ? sources : {local: sources.local, http: sources.http}
  const title = existing ? `编辑${kinds[kind]}` : builtin ? '添加内置扩展' : '添加个人扩展'
  const form = modal(title, html`
    ${existing ? '' : html`<div class="extension-types" aria-label="扩展类型">${typeTabs()}</div>`}
    <label class="field"><span id="name-label">名称</span>
      <input name="name" placeholder="为这项扩展取个名字" maxlength="100" value="${existing?.name}" autofocus>
    </label>
    <label class="field" id="alias-field">调用名
      <input name="alias" value="${existing?.alias}" placeholder="可选，例如 review" spellcheck="false"
        pattern="[a-z][a-z0-9]*(-[a-z0-9]+)*" maxlength="48" ${existing ? 'readonly' : ''}>
      <small>${existing ? '调用名用于识别更新。要更改调用名，请新建一项。' : '用小写字母开头，可含数字和短横线。留空时自动生成。'}</small>
    </label>
    <div class="field document-field">
      <div class="line">
        <label for="doc-content"></label>
        <button type="button" class="small import-doc">${icon('folder', 14)}导入文件</button>
        <input hidden type="file" class="doc-file">
      </div>
      <textarea id="doc-content" name="content" rows="6" spellcheck="false">${existing?.content}</textarea>
      <small class="doc-help"></small>
      <small class="doc-file-help"></small>
    </div>
    <label class="field" id="source-field">来源方式
      <select name="source">${options(choices, 'local')}</select>
    </label>
    <div id="path-fields">
      ${pathField('target', '目录路径')}
      <p id="target-help" class="muted"></p>
    </div>
    <label class="field" id="entry-field">目录中的启动文件
      <input name="entry" placeholder="例如 dist/index.js 或 server.exe" spellcheck="false" required>
      <small>填写相对路径。请连同所需文件一起放入目录。</small>
    </label>
    <label class="field" id="args-field">启动参数（选填）
      <textarea name="args" rows="2" placeholder="每行一个参数，不用加引号" spellcheck="false"></textarea>
    </label>
    <label class="field">简短说明（选填）
      <input name="description" maxlength="450" value="${existing?.description}" placeholder="一句话说明用途">
    </label>`, '保存', async data => {
      if (importButton.disabled) throw new Error('正在读取文件，请稍候')
      const extra = {
        name: data.name.trim(), kind, source: data.source || 'local',
        target: data.target?.trim() || '', description: data.description.trim()
      }
      if (!extra.name && kind !== 'plugin') throw new Error('请填写名称。')
      if (documents[kind]) {
        if (!data.content?.trim()) throw new Error('请填写正文或导入文件。')
        extra.content = data.content
        if (data.alias?.trim()) extra.alias = data.alias.trim()
      } else if (!extra.target) throw new Error('请选择目录或填写来源。')
      if (data.entry) extra.entry = data.entry.trim()
      if (data.args) extra.args = data.args.split('\n').map(arg => arg.trim()).filter(Boolean)
      if (existing) extra.id = existing.id
      const next = await api(route(builtin), extra, existing ? 'PUT' : 'POST')
      const items = builtin ? next.admin.builtins : next.extras
      const previous = builtin ? app.admin.builtins : app.extras
      const added = items?.find(x => !previous?.some(old => old.id === x.id))
      publish(next)
      const message = existing ? '扩展已更新' : builtin ? '已添加并启用于当前方案' : '已添加个人扩展'
      toast(added?.alias ? `${message} · ${added.alias}` : message)
    })
  const {source, target, args, entry, alias, content, description} = form.elements
  const name = form.elements.namedItem('name')
  const fileInput = $('.doc-file', form)
  const importButton = $('.import-doc', form)
  importButton.onclick = () => fileInput.click()
  fileInput.onchange = () => {
    const file = fileInput.files[0]
    if (!file) return
    fileInput.value = ''
    const ruleFile = app.ruleFileNames?.includes(file.name.toLowerCase())
    if (ruleFile && kind !== 'rule' && !existing) {
      kind = 'rule'
      render()
    }
    const originalKind = kind
    busy(importButton, async () => {
      if (file.size > 128 * 1024) throw new Error('文件过大，请选择不超过 128 KiB 的文件。')
      if (ruleFile && originalKind !== 'rule') throw new Error('这是通用规则文件，请在「团队规则」中导入。')
      let body
      try { body = new TextDecoder('utf-8', {fatal: true}).decode(await file.arrayBuffer()) }
      catch { throw new Error('请先将文件保存为 UTF-8 文本。') }
      const doc = await api('extension-document', {kind: originalKind, filename: file.name, content: body})
      if (!form.isConnected || originalKind !== kind) return
      if (!name.value.trim()) name.value = doc.name
      if (!description.value.trim()) description.value = doc.description
      if (!existing && !alias.value) alias.value = doc.alias
      content.value = doc.content
      report($('.error', form), '')
    }, message => report($('.error', form), message))
  }
  const hints = {
    local: ['目录路径', '选择文件夹，或输入完整路径', '会复制整个目录，请勿包含密钥等敏感文件。'],
    plugin: ['插件目录', '选择含 orca-plugin.json 的文件夹', '选择已备齐依赖的本地插件目录。将复制整个目录，请移除密钥。需要权限的插件会等你确认。'],
    skill: ['技能包目录', '选择包含 SKILL.md 的文件夹', '将分发到所有支持技能的助手，保留个人同名技能。请勿包含密钥等敏感文件。'],
    http: ['服务地址', 'https://wiki.example.com/mcp', '填写目标电脑能访问的地址，请勿包含密钥。'],
    npm: ['npm 包名', '@modelcontextprotocol/server-filesystem', '打包时下载，请仅使用可信来源的工具。'],
    uvx: ['Python 包名', 'mcp-server-time', '打包时下载，请仅使用可信来源的工具。']
  }
  const values = new Map()
  let previous
  function render() {
    const mcp = kind === 'mcp'
    const mode = mcp ? source.value : kind
    if (previous) {
      values.set(previous, {target: target.value, name: name.value, content: content.value, alias: alias.value,
        description: description.value, entry: entry.value, args: args.value})
      if (mode !== previous) {
        const fields = [target, content, alias, entry, args]
        if (documents[previous] || documents[mode] || [previous, mode].includes('plugin')) fields.push(name, description)
        for (const field of fields) field.value = values.get(mode)?.[field.name] || ''
      }
    }
    previous = mode
    for (const button of form.querySelectorAll('[data-kind]')) {
      button.setAttribute('aria-pressed', button.dataset.kind === kind)
    }
    const doc = documents[kind]
    name.required = kind !== 'plugin'
    $('#name-label', form).textContent = name.required ? '名称' : '名称（留空沿用插件名称）'
    $('#alias-field', form).hidden = alias.disabled = !doc || kind === 'rule'
    $('.document-field', form).hidden = content.disabled = !doc
    content.required = !!doc
    $('#path-fields', form).hidden = target.disabled = !!doc
    $('#source-field', form).hidden = source.disabled = !mcp
    $('#entry-field', form).hidden = entry.disabled = mode !== 'local'
    $('#args-field', form).hidden = args.disabled = !mcp || mode === 'http'
    $('[data-pick]', form).hidden = !['local', 'skill', 'plugin'].includes(mode)
    report($('.error', form), '')
    if (doc) {
      $('label[for=doc-content]', form).textContent = doc.title
      content.placeholder = doc.example
      $('.doc-help', form).textContent = doc.help + documentScope
      $('.doc-file-help', form).textContent = `可导入 ${doc.file}，最多 128 KiB。`
      fileInput.accept = '.md,.markdown,.txt' + (kind === 'rule' ? '' : ',.toml,.json,.yaml,.yml')
      return
    }
    const [label, placeholder, help] = hints[mode]
    $('[for=target]', form).textContent = label
    target.type = mode === 'http' ? 'url' : 'text'
    target.placeholder = placeholder
    $('#target-help', form).textContent = help
  }
  for (const button of form.querySelectorAll('[data-kind]')) {
    button.addEventListener('click', () => { kind = button.dataset.kind; render() })
  }
  source.addEventListener('change', render)
  render()
}

export function personalExtras(root) {
  observe(() => {
    const extras = app.extras || []
    root.innerHTML = html`
      <div class="line">
        <span>我的个人扩展${extras.length ? `（${extras.length}）` : '（选填）'}</span>
        <button class="small" type="button">${icon('plus', 13)}添加</button>
      </div>
      ${extras.length ? html`<div class="chips">${extras.map(item => html`
        <span class="chip"><b>${kinds[item.kind]}</b>${item.name}
          ${editable(item) ? html`<button type="button" class="link edit-extra" aria-label="编辑${item.name}">编辑</button>` : ''}
          <button type="button" class="icon danger" aria-label="移除${item.name}">${icon('close', 13)}</button>
        </span>`)}</div>` : ''}`
    $('.small', root).addEventListener('click', () => addExtra(false))
    root.querySelectorAll('.chip').forEach((chip, index) => {
      const edit = $('.edit-extra', chip)
      if (edit) edit.onclick = () => busy(edit, () => editExtra(extras[index], false))
      $('.danger', chip).onclick = () => removeExtra(extras[index], false)
    })
  })
}
