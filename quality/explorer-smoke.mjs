// Optional browser test for a locally generated, standalone report.
// node quality/explorer-smoke.mjs /path/to/playwright-project /path/to/report.html [screenshots]
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { resolve } from 'node:path'
import { pathToFileURL } from 'node:url'

const { chromium } = createRequire(resolve(process.argv[2], 'package.json'))('playwright')
const report = pathToFileURL(resolve(process.argv[3])).href
const scores = JSON.parse(readFileSync(new URL('results/outcomes.json', import.meta.url))).combined
const membership = JSON.parse(readFileSync(new URL('results/membership.json', import.meta.url)))
const trials = JSON.parse(readFileSync(new URL('results/regressions.json', import.meta.url)))
function expected(table) {
  if (!table) return Array(5).fill('—')
  const marks = { TP: 0, FP: 0, TN: 0, FN: 0 }
  for (const [family, entries] of Object.entries(table)) {
    for (const [key, n] of typeof entries === 'number' ? [[family, entries]] : Object.entries(entries)) {
      const label = key.split('_').at(-1)
      assert.ok(label in marks)
      marks[label] += n
    }
  }
  const { TP: hit, FP: wrong, TN: withheld, FN: miss } = marks
  const total = hit + wrong + withheld + miss
  return [[hit+wrong,total],[hit+withheld,total],[hit,hit+wrong],[hit,hit+miss],[wrong,wrong+withheld]]
    .map(([n, d]) => d ? n + ' / ' + d + ' ' + (n / d * 100).toFixed(1) + '%' : '—')
}
const dates = Object.values(membership.sources).flatMap(source => source.history)
  .sort((a,b) => a.observed.localeCompare(b.observed))
const eligible = {pilot: 5, inventory: 42, rent: 42, sale: 0, matched: 0, attempted: 0}
const stages = ['saved', 'panel_floor', 'panel_binary', 'panel_treatment', 'conflict_guard', 'with_text', 'screened',
  'undisputed_structured']
const text = n => new Intl.NumberFormat('en-GB').format(n)
const browser = await chromium.launch({ channel: 'chrome', headless: true })
try {
  const page = await browser.newPage()
  const errors = []
  page.on('pageerror', err => errors.push(err.message))
  page.on('console', msg => { if (msg.type() === 'error') errors.push(msg.text()) })
  await page.route('**/*', route => {
    if (route.request().url() === report) return route.continue()
    errors.push('The local report tried to load an external asset')
    return route.abort()
  })
  let cases = 0
  let scans = 0
  let groups = 0
  for (const width of [320, 390, 740, 1280]) {
    await page.setViewportSize({ width, height: 900 })
    await page.goto(report)
    assert.equal(await page.locator('#stage').inputValue(), '7')
    assert.equal(await page.locator('#scopes button[aria-pressed=true]').textContent(), 'Shop pilot')
    if (process.argv[4]) await page.screenshot({ path: resolve(process.argv[4], 'explorer-' + width + '.png'), fullPage:true })
    await page.locator('#previous').click()
    assert.equal(await page.locator('#stage').inputValue(), '6')
    await page.locator('#next').click()
    assert.ok(await page.locator('#next').isDisabled())
    assert.ok(await page.locator('#earlier').isDisabled())
    assert.equal(await page.locator('#scan option').count(), dates.length)
    for (const [i, record] of dates.entries()) {
      if (i) await page.locator('#later').click()
      assert.equal(await page.locator('#scan').inputValue(), String(i))
      const countBounds = await page.locator('#ranges tr').evaluateAll(rows => rows.map(row =>
        [...row.cells].slice(1).map(cell => cell.textContent)))
      assert.deepEqual(countBounds, ['commercial','shops','floor','vat','street'].map(key =>
        ['direct','clocks','policy'].map(method => {
          const [low, high] = record.bounds[method][key]
          return low === high ? text(low) : text(low) + '–' + text(high)
        })))
      assert.equal(await page.locator('#proof').evaluate(el => el.classList.contains('warning')),
        !record.complete_by || record.complete_by === 'policy')
      assert.ok(await page.evaluate(() => document.body.scrollWidth <= innerWidth &&
        [...document.querySelectorAll('.scans .cell')].every(el => el.scrollWidth <= el.clientWidth)))
      scans++
    }
    assert.ok(await page.locator('#later').isDisabled())
    await page.locator('#earlier').click()
    assert.equal(await page.locator('#scan').inputValue(), String(dates.length - 2))
    await page.locator('#scan').selectOption({index: 0})
    const options = await page.locator('#challenge option').evaluateAll(nodes => nodes.map(n => n.value))
    assert.deepEqual([...options].sort(), Object.keys(trials).sort())
    assert.ok(await page.locator('#prevTest').isDisabled())
    for (const [i, code] of options.entries()) {
      if (i) await page.locator('#nextTest').click()
      assert.equal(await page.locator('#challenge').inputValue(), code)
      const results = trials[code]
      const original = expected(results.before)
      const updated = expected(results.after || results)
      const got = await page.locator('#decisions tr').evaluateAll(rows => rows.map(row =>
        Array.from(row.cells).slice(1).map(cell => cell.textContent)))
      assert.deepEqual(got, original.map((v, j) => [v, updated[j]]))
      assert.ok(await page.evaluate(() => document.body.scrollWidth <= innerWidth &&
        Array.from(document.querySelectorAll('#decisions td')).every(c => c.scrollWidth <= c.clientWidth + 1)))
      groups++
    }
    assert.ok(await page.locator('#nextTest').isDisabled())
    await page.locator('#prevTest').click()
    assert.equal(await page.locator('#challenge').inputValue(), options.at(-2))
    await page.locator('#challenge').selectOption({index: 0})
    for (const [scope, sample] of Object.entries(scores)) {
      await page.locator('#scopes button[value="' + scope + '"]').click()
      for (const [i, rule] of stages.entries()) {
        const row = sample.field_stages[rule]
        await page.locator('#stage').selectOption({ index: i })
        const ui = await page.evaluate(() => {
          const read = query => document.querySelector(query).textContent
          return [read('#count'), read('#floors b'), read('#treatments b'), read('#matched_floor td:nth-child(2)'),
            read('#matched_vat td:nth-child(2)'), read('#matched_vat td:nth-child(4)'),
            read('#pins').split(' · ').slice(0, 2), document.body.scrollWidth <= innerWidth,
            document.querySelector('#previous').disabled]
        })
        assert.deepEqual(ui, [text(row.n) + ' offers', text(row.floors), text(row.treatments),
          ...[row.matched_floor, row.matched_vat].map(ref => text(ref.exact) + ' / ' + text(ref.labelled)),
          text(row.matched_vat.unsupported), [text(row.pins)+' saved approximate points',
            text(eligible[scope])+' pass map checks'], true, i === 0])
        cases++
      }
    }
  }
  assert.deepEqual(errors, [])
  console.log(cases + ' evidence selections, ' + scans + ' historical scans and ' + groups +
    ' synthetic comparisons passed across four widths.')
} finally {
  await browser.close()
}
