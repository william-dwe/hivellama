// Where everything on the hub map goes. The hub's middle is at 0,0; sizes are
// in pixels at 100% zoom, and the component sets them on the boxes.
export const HUB = { w: 132, h: 48 }
export const NODE = { h: 52 }
const WIDE = 184
const NARROW = 164
const GUTTER = 28 // between the two columns, where their lines run
const GAP = 10
const TALLEST = 640

export type Place = { x: number; y: number }
export type Layout = {
  kind: 'ring' | 'columns'
  nodes: Place[]
  nodeWidth: number
  bounds: { right: number; top: number; bottom: number } // the left mirrors the right
  height: number // of the canvas
}
// x and y are how far the hub is from the middle of the canvas.
export type View = { k: number; x: number; y: number }

// Room to leave around the map. Below the columns are the zoom buttons.
const PAD = { ring: { side: 24, top: 24, bottom: 24 }, columns: { side: 4, top: 16, bottom: 56 } }

// A ring around the hub or, where that would be too small to read, two columns
// with the hub between the rows.
export function layout(count: number, width: number): Layout {
  const around = ring(count)
  const k = fit(around, width).k
  if (k >= 0.75) return around
  const stacked = columns(count, width < 440 ? NARROW : WIDE)
  return fit(stacked, width).k > k ? stacked : around
}

function finish(kind: Layout['kind'], nodes: Place[], nodeWidth: number): Layout {
  const ys = nodes.map(n => n.y)
  const bounds = {
    right: Math.max(HUB.w / 2, ...nodes.map(n => Math.abs(n.x) + nodeWidth / 2)),
    top: Math.min(-HUB.h / 2, ...ys.map(y => y - NODE.h / 2)),
    bottom: Math.max(HUB.h / 2, ...ys.map(y => y + NODE.h / 2)),
  }
  const pad = PAD[kind]
  const height = Math.min(TALLEST, Math.max(kind === 'ring' ? 300 : 200, bounds.bottom - bounds.top + pad.top + pad.bottom))
  return { kind, nodes, nodeWidth, bounds, height }
}

// Clockwise from the top; one worker is to the right of the hub, two are on either side.
function ring(count: number): Layout {
  const start = count === 1 ? 0 : count === 2 ? Math.PI : -Math.PI / 2
  for (let grow = 1; ; grow *= 1.05) {
    const nodes = Array.from({ length: count }, (_, i) => {
      const angle = start + (i * 2 * Math.PI) / count
      return { x: Math.round(300 * grow * Math.cos(angle)), y: Math.round(150 * grow * Math.sin(angle)) }
    })
    const apart = nodes.every((a, i) => nodes.slice(i + 1).every(b =>
      Math.abs(a.x - b.x) >= WIDE + GAP || Math.abs(a.y - b.y) >= NODE.h + GAP))
    if (apart) return finish('ring', nodes, WIDE)
  }
}

// Half the workers above the hub, the rest below. An odd one is in the middle of
// the row farthest from the hub, so that no line has to pass it.
function columns(count: number, nodeWidth: number): Layout {
  const above = Math.floor(count / 2)
  const side = (n: number, direction: 1 | -1) => Array.from({ length: n }, (_, i) => {
    const alone = i === n - 1 && n % 2 === 1
    return {
      x: alone ? 0 : (i % 2 ? 1 : -1) * (nodeWidth + GUTTER) / 2,
      y: direction * (HUB.h / 2 + 32 + NODE.h / 2 + Math.floor(i / 2) * (NODE.h + GAP)),
    }
  })
  return finish('columns', [...side(above, -1), ...side(count - above, 1)], nodeWidth)
}

// The curve from the edge of the hub to the nearest edge of a worker's box.
export function link({ x, y }: Place, nodeWidth: number): string {
  const sx = Math.sign(x)
  const sy = Math.sign(y)
  const from = sx * HUB.w / 2
  const to = x - sx * nodeWidth / 2
  if ((to - from) * sx > 16) {
    const middle = (from + to) / 2
    return `M${from} 0C${middle} 0 ${middle} ${y} ${to} ${y}`
  }
  const top = sy * HUB.h / 2
  // Two columns: along the gutter, then aside.
  if (Math.abs(to) < HUB.w / 2 && to * sx > 0) return `M${sx * 9} ${top}C${sx * 9} ${y} ${sx * 9} ${y} ${to} ${y}`
  const end = y - sy * NODE.h / 2
  return `M0 ${top}C0 ${(top + end) / 2} ${x} ${(top + end) / 2} ${x} ${end}`
}

export function fit(l: Layout, width: number): View {
  const { right, top, bottom } = l.bounds
  const pad = PAD[l.kind]
  const k = Math.max(0.1, Math.min(1, (width / 2 - pad.side) / right, (l.height - pad.top - pad.bottom) / (bottom - top)))
  return { k, x: 0, y: (pad.top - pad.bottom) / 2 - ((top + bottom) / 2) * k }
}

// Keeps the zoom sensible and part of the map in the middle of the canvas.
export function clamp({ k, x, y }: View, { bounds }: Layout): View {
  const within = (value: number, low: number, high: number) => Math.min(high, Math.max(low, value))
  k = within(k, 0.25, 2.5)
  return { k, x: within(x, -bounds.right * k, bounds.right * k), y: within(y, -bounds.bottom * k, -bounds.top * k) }
}
