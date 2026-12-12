// Run with node scripts/tests/site_copy_test.mjs
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'

const src = readFileSync(new URL('../../site/copy.js', import.meta.url), 'utf8')
for (const clipboard of ['allowed', 'legacy', 'blocked']) {
  let button, status, reset, selected, written
  const code = {
    textContent: 'mewla pair',
    parentElement: { classList: { add() {} } },
    closest() { return null },
    after(b, s) { button = b; status = s },
  }
  runInNewContext(src, {
    document: {
      querySelectorAll: () => [code],
      createElement: () => ({ dataset: {}, setAttribute(k, v) { this[k] = v } }),
      execCommand: () => clipboard === 'legacy',
    },
    navigator: { clipboard: clipboard === 'allowed' ? { writeText(text) { written = text } } : undefined },
    window: { getSelection: () => ({ selectAllChildren(node) { selected = node } }) },
    clearTimeout() {},
    setTimeout(fn, ms) { assert.equal(ms, 1500); reset = fn },
  })
  const original = button.innerHTML
  await button.onclick()
  if (clipboard === 'allowed') assert.equal(written, code.textContent)
  else assert.equal(selected, code)
  assert.equal(button['aria-label'], clipboard === 'blocked' ? 'Selected' : 'Copied')
  assert.equal(status['aria-live'], 'polite')
  assert.equal(status.textContent, button['aria-label'])
  assert.match(button.innerHTML, /^<svg width="21" height="21"/)
  assert.notEqual(button.innerHTML, original)
  assert.doesNotMatch(button.innerHTML, /Copied|Selected/)
  assert.equal(button.textContent, undefined)
  reset()
  assert.equal(button.innerHTML, original)
  assert.equal(button['aria-label'], 'Copy command')
  assert.equal(status.textContent, '')
}

// Every docs code block gets a button, not only the install commands.
{
  let button
  const block = {
    textContent: 'mewla doctor',
    parentElement: { classList: { add() {} } },
    closest: (sel) => (sel === 'pre' ? {} : null),
    after(b) { button = b },
  }
  runInNewContext(src, {
    document: { querySelectorAll: () => [block], createElement: () => ({ dataset: {}, setAttribute(k, v) { this[k] = v } }) },
    navigator: {}, window: {}, clearTimeout() {}, setTimeout() {},
  })
  assert.ok(button, 'a docs code block gets a copy button')
}
