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
  console.log(cases + ' local report combinations passed across four widths.')
} finally {
  await browser.close()
}
