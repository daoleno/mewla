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
pickPlatform(/Windows/.test(navigator.userAgent) ? 'ps' : /Macintosh/.test(navigator.userAgent) ? 'mac' : 'sh')

const one = selector => document.querySelector(selector)

// Follow the Android guide's public Play switch. Until then the guide starts with joining the testers group.
if (document.documentElement.dataset.phone !== 'ios') {
  fetch('get/moved.json', { cache: 'no-store' })
    .then(response => response.ok ? response.json() : null)
    .then(moved => {
      if (typeof moved?.play !== 'string' || !moved.play.startsWith('https://play.google.com/')) return
      const button = one('.on-android .download')
      button.href = moved.play
      button.lastChild.textContent = ' Get it on Google Play'
      one('.apps a[href="get/android/"]').lastChild.textContent = ' Android · Google Play'
    })
    .catch(() => {})
}

// The address beside step 2 on a phone: the phone's own share sheet, or a copy where it has none.
const send = one('.send')
const sendIcon = name => send.querySelector('use').setAttribute('href', '#' + name)
const sendsBy = navigator.share ? 'share' : 'copy'
const SEND = {title: 'Mewla', url: 'https://mewla.ai/#get'}
if (sendsBy === 'copy') {
  sendIcon('copy')
  send.setAttribute('aria-label', 'Copy mewla.ai')
}
send.onclick = async () => {
  if (sendsBy === 'share') return navigator.share(SEND).catch(() => {})
  try {
    await navigator.clipboard.writeText(SEND.url)
  } catch {
    getSelection().selectAllChildren(one('.address strong'))
    return
  }
  sendIcon('tick')
  send.setAttribute('aria-label', 'Copied')
  setTimeout(() => {
    sendIcon('copy')
    send.setAttribute('aria-label', 'Copy mewla.ai')
  }, 1500)
}

// The film loads on the tap that plays it; a tap on it pauses, and the still comes back at the end.
const film = one('.film video')
const still = one('.film button')
const showStill = shown => {
  still.hidden = !shown
  film.hidden = shown
}
still.onclick = () => {
  if (!film.src) film.src = 'film/first-minute.mp4'
  showStill(false)
  film.play().catch(() => showStill(true))
}
film.onclick = () => film.paused ? film.play() : film.pause()
film.onended = () => {
  film.currentTime = 0
  showStill(true)
}
const tracks = all('.track')
let workTimer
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
const reduceMotion = matchMedia('(prefers-reduced-motion: reduce)')
if ('IntersectionObserver' in window && !reduceMotion.matches) {
  const observer = new IntersectionObserver(entries => {
    entries.forEach(entry => {
      if (!entry.isIntersecting) return
      observer.unobserve(entry.target)
      entry.target.classList.add('enter')
      if (entry.target.classList.contains('tracks')) runWork()
      if (entry.target.id === 'take') typeDemo()
    })
  }, {threshold:0.16})
  all('.scene,#get,.tracks').forEach(scene => observer.observe(scene))
} else runWork()

// A lazy picture inside a hidden pane only starts downloading when the pane is shown, so every tap on a case
// waited a full round trip to GitHub Pages. Fetch just ahead instead: the next pane once someone has stayed on a
// viewer for a moment (not while flicking past, when the bandwidth belongs to the pictures coming into view) or
// a pane is shown, and whatever a pointer or keyboard focus lands on.
const warm = node => node?.querySelectorAll('img[loading="lazy"]').forEach(img => img.loading = 'eager')
const dwell = 'IntersectionObserver' in window && new IntersectionObserver(entries => entries.forEach(entry => {
  const viewer = entry.target
  clearTimeout(viewer.dwelling)
  if (entry.isIntersecting) viewer.dwelling = setTimeout(() => {
    dwell.unobserve(viewer)
    viewer.onstay()
  }, 600)
}), {threshold: 0.5})
all('.viewer').forEach(viewer => {
  const buttons = viewer.querySelectorAll('.tabs button')
  const panes = viewer.querySelectorAll('figure')
  buttons.forEach((button,index) => {
    button.onpointerenter = button.onpointerdown = button.onfocus = () => warm(panes[index])
    button.onclick = () => {
      if (viewer.closest('#take') && index === 0) typeDemo()
      buttons.forEach(item => item.setAttribute('aria-pressed', item === button))
      panes.forEach((panel,i) => {
        panel.hidden = i !== index
        panel.scrollTop = 0
      })
      warm(panes[index + 1])
    }
  })
  viewer.onstay = () => warm(panes[1])
  dwell ? dwell.observe(viewer) : warm(viewer)
})
// "Get Mewla" scrolls past the whole page; start its picture with the press, not when the smooth scroll lands.
all('a[href="#get"]').forEach(link => link.onpointerenter = link.onpointerdown = link.onfocus = () => warm(one('#get')))
let resetAsk
const answers = one('.answers')
const answered = one('.answered')
const notice = one('.notice')
notice.onclick = () => {
  one('.call').classList.add('engaged')
  notice.hidden = true
  one('.question').classList.add('flash')
  one('.answers button').focus({preventScroll:true})
}
all('.answers button').forEach((button,i) => {
  button.onclick = () => {
    one('.call').classList.add('engaged')
    notice.hidden = answers.hidden = true
    answered.hidden = false
    one('.answered b').textContent = ['✓ Updating billing to 14 days.', '✓ Updating the page to 7 days.', '✓ Page on hold.'][i]
    // No replay button: the question comes back by itself after a pause.
    clearTimeout(resetAsk)
    resetAsk = setTimeout(() => {
      notice.hidden = answers.hidden = false
      answered.hidden = true
      one('.question').classList.remove('flash')
    }, 7000)
  }
})


const result = one('.termresult')
const script = result.textContent
let typing
function typeDemo() {
  clearInterval(typing)
  if (reduceMotion.matches) {
    result.textContent = script
    return
  }
  let length = 0
  result.textContent = ''
  typing = setInterval(() => {
    result.textContent = script.slice(0, ++length)
    if (length >= script.length) clearInterval(typing)
  }, 30)
}
reduceMotion.addEventListener?.('change', () => {
  if (reduceMotion.matches) {
    typeDemo()
    runWork()
  }
})

const gallery = one('.exhibits')
const devices = all('.exhibits figure')
const arrows = all('.gallery-head button')
function currentDevice() {
  const center = gallery.scrollLeft + gallery.clientWidth / 2
  return devices.findIndex(item => item.offsetLeft + item.offsetWidth >= center)
}
function updateArrows() {
  const index = currentDevice()
  arrows[0].disabled = index <= 0
  arrows[1].disabled = index === devices.length - 1
}
arrows.forEach((button, i) => {
  button.onclick = () => {
    const item = devices[currentDevice() + (i ? 1 : -1)]
    if (item) gallery.scrollTo({
      left: item.offsetLeft + (item.offsetWidth - gallery.clientWidth) / 2,
      behavior: reduceMotion.matches ? 'instant' : 'smooth'
    })
  }
})
gallery.addEventListener('scroll', updateArrows)
window.addEventListener('resize', updateArrows)

const enlarged = one('#gallery dialog')
devices.forEach(item => {
  item.querySelector('button').onclick = () => {
    const pictures = Array.from(item.querySelectorAll('picture'), picture => picture.cloneNode(true))
    enlarged.querySelector('div').replaceChildren(...pictures)
    enlarged.setAttribute('aria-label', item.querySelector('figcaption').textContent)
    enlarged.classList.remove('full')
    enlarged.showModal()
  }
})
enlarged.onclick = event => {
  if (event.target.tagName === 'IMG') enlarged.classList.toggle('full')
  else enlarged.close()
}

function setupDeck() {
  const deck = one('.deck')
  const slides = all('.slides article')
  const pause = one('.pause')
  let current = 0
  let playing = !reduceMotion.matches
  let timer
  let visible = true

  function show(index) {
    current = (index + slides.length) % slides.length
    slides.forEach((slide, i) => slide.inert = current !== i)
    one('.count').textContent = [current + 1, slides.length].map(n => String(n).padStart(2, '0')).join(' / ')
  }
  function sync() {
    clearInterval(timer)
    if (playing && visible && !document.hidden) timer = setInterval(() => show(current + 1), 7000)
    pause.setAttribute('aria-label', playing ? 'Pause slideshow' : 'Play slideshow')
    pause.classList.toggle('paused', !playing)
    one('.slides').setAttribute('aria-live', playing ? 'off' : 'polite')
  }
  function stop() {
    playing = false
    sync()
  }
  function step(delta) {
    stop()
    if (one('.slides').contains(document.activeElement)) one(delta > 0 ? '.next' : '.prev').focus({preventScroll:true})
    show(current + delta)
  }

  one('.controls').hidden = false
  pause.onclick = () => {
    playing = !playing
    sync()
  }
  one('.prev').onclick = () => step(-1)
  one('.next').onclick = () => step(1)
  one('.slides').onfocusin = stop
  deck.onkeydown = event => {
    if (event.key === 'ArrowRight' || event.key === 'ArrowLeft') {
      event.preventDefault()
      step(event.key === 'ArrowRight' ? 1 : -1)
    }
  }
  let start
  deck.ontouchstart = event => start = event.touches.length === 1 ? event.touches[0] : null
  deck.ontouchend = event => {
    if (!start) return
    const end = event.changedTouches[0]
    const dx = end.clientX - start.clientX
    if (Math.abs(dx) > 50 && Math.abs(dx) > Math.abs(end.clientY - start.clientY)) step(dx < 0 ? 1 : -1)
  }
  const options = all('.options button')
  options.forEach(button => button.onclick = () => {
    stop()
    options.forEach(item => item.setAttribute('aria-pressed', item === button))
  })
  document.addEventListener('visibilitychange', sync)
  reduceMotion.addEventListener?.('change', stop)
  if ('IntersectionObserver' in window) {
    new IntersectionObserver(([entry]) => {
      visible = entry.isIntersecting
      sync()
    }).observe(deck)
  }
  sync()
}
setupDeck()
