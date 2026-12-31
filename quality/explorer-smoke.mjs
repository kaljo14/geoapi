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
  console.log(cases + ' evidence selections and ' + scans + ' historical scan checks passed across four widths.')
} finally {
  await browser.close()
}
