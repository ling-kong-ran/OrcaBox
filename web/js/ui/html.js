// Only nested templates are markup. Interpolated text, including all server data,
// is escaped for HTML text and quoted attributes.
class Markup {
  constructor(value) { this.value = value }
  toString() { return this.value }
}

const entities = {'&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;'}
function escape(value) {
  if (Array.isArray(value)) return value.map(escape).join('')
  if (value instanceof Markup) return value.value
  return String(value ?? '').replace(/[&<>"']/g, char => entities[char])
}

export function html(parts, ...values) {
  return new Markup(values.reduce((out, val, i) => out + escape(val) + parts[i + 1], parts[0]))
}

export const $ = (selector, root = document) => root.querySelector(selector)

const paths = {
  sync: 'M21 12a9 9 0 1 1-2.64-6.36M21 3v6h-6',
  check: 'm5 12 4 4L19 6',
  plus: 'M12 5v14M5 12h14',
  folder: 'M3 5h6l2 3h10a1 1 0 0 1 1 1v10a1 1 0 0 1-1 1H3a1 1 0 0 1-1-1V6a1 1 0 0 1 1-1Z',
  search: 'M19 11a8 8 0 1 1-16 0 8 8 0 0 1 16 0Zm-2 6 5 5',
  download: 'M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4M7 10l5 5 5-5M12 15V3',
  close: 'M6 6l12 12M18 6 6 18',
  trash: 'M3 6h18M5 6l1 14h12l1-14M9 6V3h6v3M10 10v6m4 0v-6',
  app: 'M3 6a3 3 0 0 1 3-3h12a3 3 0 0 1 3 3v12a3 3 0 0 1-3 3H6a3 3 0 0 1-3-3ZM9 9h6v6H9Z',
  down: 'm6 9 6 6 6-6',
  up: 'm6 15 6-6 6 6',
  lock: 'M5 10h14v11H5zm3 0V7a4 4 0 0 1 8 0v3m-4 4v3',
  alert: 'M12 7v6m0 4h.01M22 12a10 10 0 1 1-20 0 10 10 0 0 1 20 0Z',
  rewind: 'M3 4v6h6M4 10a8.5 8.5 0 1 1 1.3 8M12 8v5l3 2'
}

export function icon(name, size = 15) {
  return html`<svg width="${size}" height="${size}" viewBox="0 0 24 24" aria-hidden="true"
    fill="none" stroke="currentColor" stroke-width="2.15" stroke-linecap="round" stroke-linejoin="round">
    <path d="${paths[name]}"/></svg>`
}

export function options(items, selected) {
  return Object.entries(items).map(([value, title]) =>
    html`<option value="${value}" ${selected === value ? 'selected' : ''}>${title}</option>`)
}
