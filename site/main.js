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
one('#run').onclick = runWork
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

all('.viewer').forEach(viewer => {
  const buttons = viewer.querySelectorAll('.tabs button')
  buttons.forEach((button,index) => {
    button.onclick = () => {
      if (viewer.closest('#take') && index === 0) typeDemo()
      buttons.forEach(item => item.setAttribute('aria-pressed', item === button))
      viewer.querySelectorAll('figure').forEach((panel,i) => {
        panel.hidden = i !== index
        panel.scrollTop = 0
      })
    }
  })
})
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
    one('.answered button').focus({preventScroll:true})
  }
})
one('.answered button').onclick = () => {
  notice.hidden = answers.hidden = false
  answered.hidden = true
  one('.question').classList.remove('flash')
  notice.focus({preventScroll:true})
}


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
one('#term').onclick = typeDemo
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
