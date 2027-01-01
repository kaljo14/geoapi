// Replay the local, potentially partial inventory hint path. This is
// independent of the market detail query and its full-city ambiguity test.
import { readFileSync } from 'node:fs'
import { register } from 'node:module'
import { resolve } from 'node:path'
import { pathToFileURL } from 'node:url'

const [directory, frontend] = process.argv.slice(2)
const load = name => pathToFileURL(resolve(frontend, name)).href
register(load('tests/source-loader.mjs'), import.meta.url)
const { category, matchListings } = await import(load('src/api/adresLocations.ts'))
const { checkPortalPin } = await import(load('src/api/portalPins.ts'))
const key = o => o.source + ':' + o.offer_id
const num = x => x == null ? null : Number(x)
const pilot = o => category(o) === 'Shop' && o.price_eur != null && o.price_eur <= 2000 &&
  o.area_sqm <= 150 && (o.area_max_sqm ?? o.area_sqm) >= 50
function evaluate(rows, market) {
  const offers = rows.filter(r => r.market === market).map(r => checkPortalPin({
    offer_id: Number(r.id), source: r.source.replace(/_sale$/, ''), url: r.url,
    lat: r.lat, lng: r.lng, floor: r.floor, vat: r.vat, lifecycle: 'active', missing_count: r.missing,
    property_type: r.raw_kind, neighborhood: r.district, area_sqm: num(r.area), area_max_sqm: num(r.max_area),
    price_eur: num(r.price), price_from: r.price_from,
  }))
  if (new Set(offers.map(key)).size !== offers.length) throw Error('repeated or rounded identifier')
  const candidates = matchListings(offers)
  const selected = new Set(offers.filter((_, n) => n % 5 === 0).map(key))
  const subset = matchListings(offers, selected)
  const counts = { offers: offers.length, subjects: candidates.size, pairs: 0, same_portal: 0,
    multi_candidate: 0, known_vat_mismatch: 0, unknown_vat_on_either: 0, equal_known_floor: 0,
    missing: 0, asymmetric: 0, pilot_pairs: 0, shop_pairs: 0, hidden: 0, subset_disagreements: 0 }
  const known = x => x === 'included' || x === 'excluded'
  const members = new Set()
  for (const a of offers) {
    const near = candidates.get(key(a)) ?? []
    if (selected.has(key(a)) && JSON.stringify((subset.get(key(a)) ?? []).map(key).sort()) !==
        JSON.stringify(near.map(key).sort())) counts.subset_disagreements++
    for (const b of near) {
      const pair = [key(a),key(b)].sort().join('/')
      if (members.has(pair)) continue
      members.add(pair)
      const other = candidates.get(key(b)) ?? []
      counts.pairs++
      counts.same_portal += a.source === b.source
      counts.multi_candidate += near.length > 1 || other.length > 1
      counts.missing += !!(a.missing_count || b.missing_count)
      counts.hidden += !!(a.hiddenPin || b.hiddenPin)
      counts.known_vat_mismatch += known(a.vat) && known(b.vat) && a.vat !== b.vat
      counts.unknown_vat_on_either += !known(a.vat) || !known(b.vat)
      counts.equal_known_floor += a.floor != null && a.floor === b.floor
      counts.asymmetric += !other.some(o => key(o) === key(a))
      counts.pilot_pairs += market === 'rent' && (pilot(a) || pilot(b))
      counts.shop_pairs += category(a) === 'Shop'
    }
  }
  return counts
}

const report = {}
for (const snapshot of ['prior','early','quality']) {
  let records
  try {
    records = readFileSync(resolve(directory, snapshot + '.v2.jsonl'), 'utf8')
  } catch (e) {
    if (e.code === 'ENOENT' && snapshot !== 'quality') continue
    throw e
  }
  const rows = records.trim().split('\n').map(line => JSON.parse(line))
  report[snapshot] = Object.fromEntries(['rent','sale'].map(market => [market, evaluate(rows, market)]))
}
console.log(JSON.stringify(report))
