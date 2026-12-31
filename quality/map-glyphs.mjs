// Standalone, optional Chrome check. Only the in-memory browser process sees
// the historical locations. No portal IDs, tiles, fonts or live API calls.
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { readFileSync } from 'node:fs'
import { createServer } from 'node:http'
import { createRequire } from 'node:module'
import { resolve, join } from 'node:path'

const [privateDir, clientDir, browserDir] = process.argv.slice(2)
if (!browserDir) throw Error('Expected replay directory, frontend root and Playwright project')
const client = resolve(clientDir)
const { build } = createRequire(join(client, 'package.json'))('esbuild')
const { chromium } = createRequire(resolve(browserDir, 'package.json'))('playwright')
const previous = '62edfa0422ea99bbc379fb03f289965ceabf84be'
const file = 'src/composables/useAdresLocationsLayer.ts'
const expected = JSON.parse(readFileSync(new URL('results/maps.json', import.meta.url))).pin_validation.after
const input = {}
for (const snapshot of ['prior', 'early', 'quality']) {
  const text = readFileSync(resolve(privateDir, snapshot + '.v2.jsonl'), 'utf8')
  input[snapshot] = text
    .trim()
    .split('\n')
    .map((line) => JSON.parse(line))
    .filter((r) => r.market === 'rent' && r.pin)
    .map((r, i) => ({
      offer_id: i + 1,
      source: r.source,
      lat: r.lat,
      lng: r.lng,
      property_type: r.raw_kind,
      neighborhood: r.district,
      lifecycle: 'active',
    }))
  assert.equal(input[snapshot].length, expected[snapshot].rent.saved)
}

const app = `
import http from './src/api/httpClient.ts'
import {useAdresLocationsLayer} from './src/composables/useAdresLocationsLayer.ts'
import {Map as GLMap} from '/maplibre-gl.mjs'
const map = new GLMap({container:'map',center:[23.322,42.693],zoom:Number(location.hash.slice(1)),attributionControl:false,
  fadeDuration:0,style:{version:8,glyphs:location.origin+'/font/{fontstack}/{range}.pbf',sources:{},
  layers:[{id:'empty',type:'background'}]}})
const layer = useAdresLocationsLayer()
let calls=0
window.start = async offers => {
  http.get = http.post = () => {
    calls++
    return Promise.resolve(new Response(JSON.stringify({version:'test',offers}),
      {headers:{'X-Market-View':'viewport'}}))
  }
  await layer.toggleAdresLocations(map,true)
  if (layer.failed.value || !layer.hasSnapshot.value) throw Error('Viewport failed')
}
window.ready = () => !!map.isStyleLoaded()
window.measure = async () => {
  const circle = 'adres-locations-circle'
  const source = map.getSource('adres-locations')
  if (!source) throw Error('No marker source')
  const locations = (await source.getData()).features
  const wanted = new Map()
  for (const offer of layer.listings.value) {
    const key = offer.lng + ',' + offer.lat
    const bucket = wanted.get(key) ?? []
    bucket.push(offer.offer_id)
    wanted.set(key, bucket)
  }
  const eligible = wanted.size
  const ids = new Map()
  let misplaced = 0
  for (const point of locations) {
    const key = point.geometry.coordinates.join(',')
    const members = wanted.get(key)
    const {offer_id, count} = point.properties
    if (!members?.includes(offer_id) || count !== members?.length) misplaced++
    ids.set(offer_id,count)
    wanted.delete(key)
  }
  if (wanted.size || misplaced) throw Error('Point or group mismatch')
  const rendered = map.queryRenderedFeatures({layers:[circle]})
  let shown=0, wrong=0, grouped=0, seen=0
  for (const {properties:{offer_id,count}} of rendered) {
    if (ids.get(offer_id)!==count) {wrong++;continue}
    ids.delete(offer_id)
    shown+=count
    seen++
    if (count>1) grouped+=count
  }
  return {calls,eligible_offers:layer.listings.value.length,eligible_markers:eligible,
    markers:seen,shown,missing:layer.listings.value.length-shown,grouped_offers_shown:grouped,wrong,misplaced}
}
`

async function bundle(stage) {
  const src =
    stage === 'before'
      ? execFileSync('git', ['show', previous + ':' + file], { cwd: client, encoding: 'utf8' })
      : readFileSync(join(client, file), 'utf8')
  const result = await build({
    stdin: { contents: app, resolveDir: client, loader: 'ts' },
    absWorkingDir: client,
    bundle: true,
    write: false,
    platform: 'browser',
    format: 'esm',
    external: ['/maplibre-gl.mjs'],
    alias: { '@': join(client, 'src') },
    define: { 'import.meta.env': '{"DEV":false}' },
    plugins: [
      {
        name: 'map-version',
        setup(b) {
          b.onLoad({ filter: /useAdresLocationsLayer\.ts$/ }, () => ({ contents: src, loader: 'ts' }))
        },
      },
    ],
  })
  return result.outputFiles[0].contents
}

async function measure(browser, code, offers, zoom) {
  const [width, height] = zoom === 13 ? [2300, 2250] : [1400, 930]
  const context = await browser.newContext({
    viewport: { width: width + 40, height: height + 40 },
    serviceWorkers: 'block',
  })
  const hold = Promise.withResolvers()
  let glyphs = 0,
    errors = 0,
    external = 0
  const server = createServer(async (req, res) => {
    const path = req.url.split('?')[0]
    res.setHeader('cache-control', 'no-store')
    if (path === '/business') {
      res.setHeader('content-type', 'text/html')
      return res.end(
        '<div id="map" style="width:' +
          width +
          'px;height:' +
          height +
          'px;position:relative"></div><script type=module src="/entry.mjs"></script>',
      )
    }
    if (path.startsWith('/font/')) {
      glyphs++
      await hold.promise
      return res.end()
    }
    res.setHeader('content-type', 'text/javascript')
    if (path === '/entry.mjs') return res.end(code)
    if (/^\/maplibre-gl(-shared|-worker)?\.mjs$/.test(path)) {
      return res.end(readFileSync(join(client, 'node_modules/maplibre-gl/dist', path.slice(1))))
    }
    res.writeHead(404)
    res.end()
  })
  try {
    await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve))
    const origin = 'http://127.0.0.1:' + server.address().port
    await context.route('**/*', (route) => {
      if (
        route
          .request()
          .url()
          .startsWith(origin + '/')
      )
        return route.continue()
      external++
      return route.abort()
    })
    const page = await context.newPage()
    page.on('pageerror', () => errors++)
    page.setDefaultTimeout(15000)
    await page.goto(origin + '/business#' + zoom)
    await page.waitForFunction(() => window.ready?.())
    await page.evaluate((rows) => window.start(rows), offers)
    const started = Date.now()
    while (!glyphs && Date.now() - started < 12000) await page.waitForTimeout(20)
    assert.ok(glyphs > 0, 'Expected at least one group label')
    // Use a fixed measurement window after receiving the font request.
    await page.waitForTimeout(2000)
    const pending = await page.evaluate(() => window.measure())
    hold.resolve()
    await page.waitForFunction(() => window.ready())
    const settled = await page.evaluate(() => window.measure())
    assert.equal(errors + external, 0)
    return { pending, settled }
  } finally {
    hold.resolve()
    server.closeAllConnections()
    server.close()
    await context.close()
  }
}

const browser = await chromium.launch({
  channel: 'chrome',
  headless: true,
  args: [
    '--enable-unsafe-swiftshader',
    '--disable-background-networking',
    '--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1',
  ],
})
try {
  const result = {}
  for (const stage of ['before', 'after']) {
    const code = await bundle(stage)
    result[stage] = {}
    for (const zoom of [10, 13]) {
      result[stage][zoom] = {}
      for (const [db, offers] of Object.entries(input)) {
        const row = await measure(browser, code, offers, zoom)
        const reference = expected[db].rent.ready
        for (const [phase, reading] of Object.entries(row)) {
          assert.equal(reading.calls, 1)
          assert.equal(reading.wrong + reading.misplaced, 0)
          assert.equal(reading.eligible_offers, reference.shown)
          assert.equal(reading.eligible_markers, reference.markers)
          if (phase === 'settled' || stage === 'after') assert.equal(reading.missing, 0)
        }
        result[stage][zoom][db] = row
      }
    }
  }
  console.log(JSON.stringify(result, null, 2))
} finally {
  await browser.close()
}
