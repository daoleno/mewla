// The onboarding screen uses the same install command.
const links = { installScript: 'https://mewla.ai/install.sh' }
for (const node of document.querySelectorAll('[data-link]')) {
  const code = node.querySelector('[data-cmd]')
  code.textContent = code.dataset.cmd.replace('{}', links[node.dataset.link])
}

const all = selector => Array.from(document.querySelectorAll(selector))
function pickPlatform(platform) {
  all('[data-platform]').forEach(button => button.setAttribute('aria-pressed', button.dataset.platform === platform))
  all('[data-for]').forEach(panel => panel.hidden = !panel.dataset.for.split(' ').includes(platform))
}
all('[data-platform]').forEach(button => button.onclick = () => pickPlatform(button.dataset.platform))
// Which tab is open first; all three are there for everybody. X11 is a Linux desktop.
pickPlatform(/Windows/.test(navigator.userAgent) ? 'ps' : /X11/.test(navigator.userAgent) ? 'sh' : 'mac')

const one = selector => document.querySelector(selector)

// Follow the Android guide's public Play switch. Until then the guide starts with joining the testers group.
fetch('get/moved.json', { cache: 'no-store' })
  .then(response => response.ok ? response.json() : null)
  .then(moved => {
    if (typeof moved?.play !== 'string' || !moved.play.startsWith('https://play.google.com/')) return
    const button = one('.apps a[href="get/android/"]')
    button.href = moved.play
    button.textContent = 'Google Play'
  })
  .catch(() => {})

// These steps, to the computer: the system's own share sheet, or the link copied where there is none.
const send = one('.send')
const SEND = {title: 'Mewla', url: 'https://mewla.ai/#get'}
function showSend(icon, label) {
  send.querySelector('use').setAttribute('href', '#' + icon)
  send.querySelector('span').textContent = label
}
if (!navigator.share) showSend('copy', 'Copy link for your computer')
send.onclick = async () => {
  if (navigator.share) return navigator.share(SEND).catch(() => {})
  try {
    await navigator.clipboard.writeText(SEND.url)
    showSend('tick', 'Link copied')
    setTimeout(() => showSend('copy', 'Copy link for your computer'), 1500)
  } catch {
    showSend('copy', 'mewla.ai')
  }
}

const reduceMotion = matchMedia('(prefers-reduced-motion: reduce)')

// Three goals to try. Each row: agent, name, while it runs, once it is back.
const GOALS = [
  ['Plan a week in Portugal for four.', [
    ['claude', 'Flights', 'Comparing 26 flights', 'Direct, $212 each'],
    ['codex', 'Places to stay', 'Reading reviews', '3 near the beach'],
    ['opencode', 'Day plan', 'Mapping the week', '7 days, one page']]],
  ['Get Monday’s sales meeting ready.', [
    ['claude', 'Sales totals', 'Checking orders', 'Matched 412 orders'],
    ['codex', 'Feedback', 'Reading interviews', '3 quotes selected'],
    ['opencode', 'Slides', 'Building the deck', '6 slides exported']]],
  ['Fix the checkout bug and get it ready to ship.', [
    ['claude', 'The fix', 'Tracing the cart', 'Found and fixed'],
    ['codex', 'Tests', 'Running the suite', '148 tests passed'],
    ['opencode', 'Release notes', 'Writing them up', 'Draft ready']]],
]
const tracks = all('.track')
let workTimer
function setGoal(index) {
  const goal = GOALS[index]
  one('.me').textContent = goal[0]
  tracks.forEach((row, i) => {
    const part = goal[1][i]
    const name = row.querySelector('.jobname')
    name.querySelector('use').setAttribute('href', '#a-' + part[0])
    name.lastChild.textContent = part[1]
    row.querySelector('progress').setAttribute('aria-label', part[1])
    const status = row.querySelector('.status')
    status.dataset.active = part[2]
    status.dataset.done = part[3]
  })
}
function runWork() {
  clearInterval(workTimer)
  const start = performance.now()
  const tick = () => {
    const elapsed = reduceMotion.matches ? 10000 : (performance.now() - start) * 1.52
    let checked = 0
    let running = 0
    tracks.forEach((row, i) => {
      const finish = 2300 + 1400 * i
      const progress = Math.min(100, Math.floor(100 * elapsed / finish))
      const status = row.querySelector('.status')
      const approved = elapsed >= finish + 950
      const active = progress < 100
      row.querySelector('output').textContent = progress + '%'
      row.querySelector('progress').value = progress
      status.textContent = active ? status.dataset.active : status.dataset.done
      row.classList.toggle('checked', approved)
      row.querySelector('.verdict').textContent = approved ? '✓ Brain checked' : active ? 'In progress' : 'Brain is checking…'
      if (active) running++
      if (approved) checked++
    })
    const label = checked === tracks.length ? '✓ Brain checked all three' : running + ' running · ' + checked + ' checked'
    if (one('.runline b').textContent !== label) one('.runline b').textContent = label
    if (checked === tracks.length) clearInterval(workTimer)
  }
  workTimer = setInterval(tick, 75)
  tick()
}
const goals = all('.goals button')
goals.forEach((button, i) => button.onclick = () => {
  goals.forEach(item => item.setAttribute('aria-pressed', item === button))
  setGoal(i)
  runWork()
})

if ('IntersectionObserver' in window && !reduceMotion.matches) {
  const observer = new IntersectionObserver(entries => {
    entries.forEach(entry => {
      if (!entry.isIntersecting) return
      observer.unobserve(entry.target)
      entry.target.classList.add('enter')
      if (entry.target.classList.contains('tracks')) runWork()
    })
  }, {threshold:0.16})
  all('.scene,#get,.tracks').forEach(scene => observer.observe(scene))
} else runWork()

const warm = node => node?.querySelectorAll('img[loading="lazy"]').forEach(img => img.loading = 'eager')
// "Get Mewla" scrolls past the whole page; start its picture with the press, not when the smooth scroll lands.
all('a[href="#get"]').forEach(link => link.onpointerenter = link.onpointerdown = link.onfocus = () => warm(one('#get')))
