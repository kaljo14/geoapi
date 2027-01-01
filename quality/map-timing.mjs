// Run the actual map loader, display validator and location predicates on a
// frozen, unclustered city view. Keep individual responses in memory only.
import { readFileSync } from 'node:fs'
import { register } from 'node:module'
import { resolve } from 'node:path'
import { pathToFileURL } from 'node:url'

const [directory, frontend] = process.argv.slice(2)
const load = name => pathToFileURL(resolve(frontend, name)).href
register(load('tests/source-loader.mjs'), import.meta.url)
globalThis.window = { location: { pathname: '/business', search: '' } }
const { businessSelector } = await import(load('src/businessSelector.ts'))
delete globalThis.window
if (!businessSelector) throw Error('Expected the commercial workspace')
const { checkPortalPin } = await import(load('src/api/portalPins.ts'))
const { defaults, matches, inside } = await import(load('src/api/monitor.ts'))
const { useAdresLocationsLayer } = await import(load('src/composables/useAdresLocationsLayer.ts'))
const { default: http } = await import(load('src/api/httpClient.ts'))
const { aliases, snapshots, controls, expected, edges } = JSON.parse(readFileSync(0, 'utf8'))
const point = o => o.lng + ',' + o.lat

async function render(offers, phase) {
  let ready = phase === 'ready', style = phase === 'pending_tiles' || ready, calls = 0
  const sources = new Map()
  const events = new Map()
  http.get = http.post = async () => {
    calls++
    return new Response(JSON.stringify({version: 'offline', offers}), {headers: {'X-Market-View':'viewport'}})
  }
  const map = {
    on(event, fn) {
      if (typeof fn !== 'function') return
      if (!events.has(event)) events.set(event, new Set())
      events.get(event).add(fn)
    },
    off(event, fn) { events.get(event)?.delete(fn) },
    addLayer() {}, getLayer() {}, isStyleLoaded: () => ready,
    getStyle: () => style ? { layers: [] } : undefined,
    addSource(id, src) {
      if (sources.has(id)) throw Error('Repeated source')
      sources.set(id, {data: src.data, setData(data) { this.data = data }})
    },
    getSource: id => sources.get(id),
    getZoom: () => 17,
    getBounds: () => ({ getWest: () => 22, getEast: () => 25, getSouth: () => 42, getNorth: () => 43.5 }),
  }
  const layer = useAdresLocationsLayer()
  await layer.toggleAdresLocations(map)
  if (layer.failed.value || !layer.hasSnapshot.value || calls !== 1) throw Error('Unusable viewport')
  style = true
  const pending = phase === 'pending_tiles' || phase === 'late_style_pending_tiles'
  ready = !pending
  const arrived = pending ? (phase === 'pending_tiles' ? [] : ['style.load']) : ['load', 'idle']
  for (const event of arrived) for (const f of [...(events.get(event) ?? [])]) f()
  const wanted = new Map()
  for (const o of offers.map(o => checkPortalPin(o))) {
    if (o.lat != null) wanted.set(point(o), (wanted.get(point(o)) ?? 0) + 1)
  }
  const drawn = sources.get('adres-locations')?.data.features ?? []
  const labels = sources.get('adres-location-counts')?.data.features
  if (labels) {
    const groups = new Map([...wanted].filter(([,n]) => n > 1))
    for (const {geometry, properties} of labels) {
      const key = geometry.coordinates.join(',')
      if (Object.keys(properties).sort().join() !== 'aggregate,count' || properties.aggregate ||
          groups.get(key) !== properties.count) throw Error('Unbound property group label')
      groups.delete(key)
    }
    if (groups.size) throw Error('Missing property group label')
  }
  let shown = 0, incorrect = 0
  for (const f of drawn) {
    const where = f.geometry.coordinates.join(',')
    const count = f.properties.count
    if (wanted.get(where) !== count) incorrect += count
    wanted.delete(where)
    shown += count
  }
  await layer.toggleAdresLocations(map)
  return { calls, markers: drawn.length, shown, incorrect,
    missing: [...wanted.values()].reduce((s,n) => s+n,0) }
}

function filters(offers, mask) {
  const mapped = {...defaults(), location: 'mapped'}
  const unplaced = {...defaults(), location: 'unplaced'}
  const counts = {api_mapped: 0, api_unplaced: 0, mapped: 0, unplaced: 0, lost: 0, false_mapped: 0, false_unplaced: 0}
  for (const {offer, reason} of offers) {
    const accepted = offer.lat != null && !(mask && reason)
    const result = checkPortalPin(mask && reason ? {...offer, lat: null, lng: null, hiddenPin: reason} : offer)
    const show = matches(result, mapped)
    const hide = matches(result, unplaced)
    if (show === hide) throw Error('Browser location predicates are not exclusive')
    counts.api_mapped += accepted
    counts.api_unplaced += !accepted
    counts.mapped += accepted && show
    counts.unplaced += !accepted && hide
    counts.false_mapped += accepted && !show
    counts.false_unplaced += !accepted && !hide
    counts.lost += accepted !== show
  }
  return counts
}

const checks = {cases: controls.length, allowed: 0, blocked: 0, overblocked: 0, missed: 0, different_reasons: 0}
for (const [n, test] of controls.entries()) {
  const actual = checkPortalPin({...test, neighborhood: test.district}).hiddenPin ?? ''
  checks.allowed += !actual
  checks.blocked += !!actual
  checks.overblocked += !actual && !!expected[n]
  checks.missed += !!actual && !expected[n]
  checks.different_reasons += actual !== expected[n]
}
// ST_Covers includes all four edges and corners. Include just-outside
// negative controls and a missing point. No approximate tolerance.
const polygon = [[23,42],[24,42],[24,43],[23,43]]
const counts = () => ({cases: 0, true_positive: 0, false_positive: 0, missed: 0, correct_negative: 0})
function score(rows, keep, expected) {
  rows.cases++
  rows[keep ? (expected ? 'true_positive' : 'false_positive') :
    (expected ? 'missed' : 'correct_negative')]++
}
const boundary = counts()
for (const lng of [22.999999,23,23.5,24,24.000001,null]) {
  for (const lat of [41.999999,42,42.5,43,43.000001]) {
    const expected = lng != null && lng >= 23 && lng <= 24 && lat >= 42 && lat <= 43
    score(boundary, matches({lng, lat}, {...defaults(), polygon}), expected)
  }
}
const slopes = {}
// Diagnostic intermediate step. Adding an exact edge test to the old
// division-based ray still rounds some points onto the wrong side.
const inclusive = counts()
for (const [family, polygon, lng, lat, covered, exact] of edges) {
  const onEdge = polygon.some(([ax, ay], index) => {
    const [bx, by] = polygon[(index + 1) % polygon.length]
    return lng >= Math.min(ax, bx) && lng <= Math.max(ax, bx) &&
      lat >= Math.min(ay, by) && lat <= Math.max(ay, by) &&
      (lng - ax) * (by - ay) === (lat - ay) * (bx - ax)
  })
  score(inclusive, onEdge || inside([lng, lat], polygon), covered)
  const rows = slopes[family] ??= {...counts(), server_vs_rational: 0}
  score(rows, matches({lng, lat, property_type: 'Office'}, {...defaults(), polygon}), covered)
  rows.server_vs_rational += covered !== exact
}
const summary = {controls: checks, boundary, slopes, inclusive}
for (const [db, decisions] of Object.entries(snapshots)) {
  const lines = readFileSync(resolve(directory, db + '.v2.jsonl'), 'utf8').trim().split('\n')
  let index = 0, disagreement = 0, aliasChange = 0
  const cases = lines.map(s => {
    const r = JSON.parse(s)
    const raw = r.district?.trim() ?? ''
    const offer = {offer_id:Number(r.id), source:r.source.replace(/_sale$/, ''), lat:r.lat, lng:r.lng,
      property_type:r.raw_kind, neighborhood:aliases[raw.toLowerCase()] ?? raw}
    const reason = r.pin ? decisions[index++] : ''
    const browser = checkPortalPin(offer).hiddenPin ?? ''
    aliasChange += browser !== (checkPortalPin({...offer, neighborhood:raw}).hiddenPin ?? '')
    disagreement += reason !== browser
    return {offer, reason, market:r.market}
  })
  if (index !== decisions.length) throw Error('Pin decisions out of alignment')
  const rows = {disagreement, aliasChange}
  for (const market of ['rent','sale']) {
    const selected = cases.filter(c => c.market === market)
    const raw = selected.filter(c => c.offer.lat != null).map(c => c.offer)
    rows[market] = {active:selected.length, saved:raw.length, before:filters(selected, false), after:filters(selected, true)}
    if (raw.length) {
      // Each version receives identical coordinates and the same events.
      for (const phase of ['ready', 'delayed', 'pending_tiles', 'late_style_pending_tiles'])
        rows[market][phase] = await render(raw, phase)
    }
  }
  summary[db] = rows
}
console.log(JSON.stringify(summary))
