import {$} from './html.js'

const clamp = (value, min, max) => Math.max(min, Math.min(value, max))
const margin = 12, gap = 20, padding = 6

// Keep the live form in place, including labels and search controls that
// belong to the current step. No copies of the fields or their values.
export function spotlightArea(target) {
  if (target.matches('[data-pick="zip"]')) return [target.closest('.path')]
  if (target.matches('.recheck-desktop')) return [target.closest('.desktop-issue')]
  if (target.matches('.grid')) return [...target.parentElement.querySelectorAll('.toolbar:not([hidden]), .grid, .catalog-info')]
  const field = target.closest('.field') || target
  const search = target.id === 'model' && $('.model-search', target.closest('.credentials'))
  return search ? [search, field] : [field]
}

function bounds(target) {
  const rects = spotlightArea(target).map(el => el.getBoundingClientRect())
  return {
    left: Math.min(...rects.map(r => r.left)), top: Math.min(...rects.map(r => r.top)),
    right: Math.max(...rects.map(r => r.right)), bottom: Math.max(...rects.map(r => r.bottom))
  }
}

// Prefer a side with enough space. On small screens keep the controls and
// the card separate, even when a long grid continues below the viewport.
export function placement(box, card, width, height, top, bottom) {
  const left = clamp(box.left - padding, 4, width - 4)
  const right = clamp(box.right + padding, left, width - 4)
  let y = clamp(box.top - padding, top, bottom)
  let end = clamp(box.bottom + padding, y, bottom)
  const horizontal = card.width + gap + margin
  const vertical = card.height + gap + margin
  let side, x, cardY, arrow
  if (width - right >= horizontal || left >= horizontal) {
    side = width - right >= horizontal ? 'right' : 'left'
    x = side === 'right' ? right + gap : left - gap - card.width
    cardY = clamp((end + y - card.height) / 2, margin, height - card.height - margin)
    arrow = clamp((end + y) / 2 - cardY, 24, card.height - 24)
  } else {
    const above = y >= vertical || (height - end < vertical && y > height - end)
    side = above ? 'above' : 'below'
    x = clamp((left + right - card.width) / 2, margin, width - card.width - margin)
    if (above) y = Math.max(y, vertical)
    else end = Math.min(end, height - vertical)
    cardY = above ? y - gap - card.height : end + gap
    arrow = clamp((right + left) / 2 - x, 24, card.width - 24)
  }
  return {left, right, top: y, bottom: Math.max(y, end), x, y: cardY, side, arrow}
}

// The mask is a sibling of the card. Its transparent opening also lets
// pointer events through, without moving controls across stacking contexts.
export function spotlight(layer, card, target, page) {
  const dock = $('.dock', page), inDock = dock?.contains(target)
  const header = $('header')
  let frame = 0
  function place(reveal = false) {
    const width = layer.clientWidth, height = layer.clientHeight
    if (!width || !height) return
    const top = inDock ? 4 : Math.min(header.getBoundingClientRect().bottom + 5, height - 4)
    const bottom = dock && !inDock ? Math.max(top, dock.getBoundingClientRect().top - 6) : height - 4
    let rect = bounds(target)
    const size = card.getBoundingClientRect()
    const overflows = Math.max(rect.left, width - rect.right) < size.width + gap + margin + padding &&
      rect.top < size.height + gap + margin + padding && height - rect.bottom < size.height + gap + margin + padding
    if (reveal && !inDock && (overflows || rect.top < top + padding || rect.bottom > bottom - padding)) {
      const desired = overflows ? top + margin : Math.max(top + margin, (top + bottom - rect.bottom + rect.top) / 2)
      window.scrollBy({top: rect.top - desired, behavior: 'instant'})
      rect = bounds(target)
    }
    const pos = placement(rect, size, width, height, top, bottom)
    layer.dataset.side = pos.side
    layer.classList.toggle('guide-offscreen', pos.bottom <= pos.top || pos.right <= pos.left)
    for (const [key, value] of Object.entries(pos)) {
      if (key !== 'side') layer.style.setProperty('--guide-' + key, Math.round(value) + 'px')
    }
  }
  let revealNext = false
  function schedule(event) {
    revealNext ||= event?.type === 'resize'
    if (!frame) frame = requestAnimationFrame(() => { frame = 0; place(revealNext); revealNext = false })
  }
  place(true)
  // Changing a ZIP, loading a catalog or opening a details panel can move
  // the highlighted control without resizing the browser window.
  const resize = new ResizeObserver(schedule)
  for (const el of [layer, card, page, target, dock]) if (el) resize.observe(el)
  const changes = new MutationObserver(schedule)
  changes.observe(page, {subtree: true, childList: true, attributes: true, attributeFilter: ['open', 'hidden']})
  window.addEventListener('scroll', schedule, true)
  window.addEventListener('resize', schedule)
  return () => {
    cancelAnimationFrame(frame)
    resize.disconnect()
    changes.disconnect()
    window.removeEventListener('scroll', schedule, true)
    window.removeEventListener('resize', schedule)
  }
}
