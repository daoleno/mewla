// Each drawing keeps its original WebP. The sidecar contains local SVG contours,
// a mask for vacated pixels and only the paint hidden behind moving parts.
;(() => {
  const reduced = matchMedia('(prefers-reduced-motion: reduce)')
  if (!window.IntersectionObserver || !Element.prototype.animate) return

  function svg(tag, attrs, parent) {
    const node = document.createElementNS('http://www.w3.org/2000/svg', tag)
    for (const [key, value] of Object.entries(attrs)) node.setAttribute(key, value)
    parent.append(node)
    return node
  }

  function loop(node, duration, phase, frames, easing = 'ease-in-out') {
    return node.animate(frames.map(([offset, transform]) => ({ offset, transform, easing })), {
      duration: duration * 1000, delay: -phase * 1000, iterations: Infinity
    })
  }

  function sway(node, angle, phase) {
    const offsets = [0, .14, .32, .49, .68, .84, 1]
    return loop(node, 6.8, phase, [0, .17, 1, .36, -.41, .3, 0].map((amount, i) =>
      [offsets[i], 'rotate(' + amount * angle + 'deg)']))
  }

  function animatePart(node, motion, x, i, blinkPhase) {
    const degrees = { tree: 1.62, fir: 3.2, bloom: 4.4, grass: 5.6 }
    if (degrees[motion]) {
      const angle = degrees[motion] * (.85 + .16 * Math.sin(i * 10))
      return sway(node, angle, 6.8 * (1 - x * .68 + .023 * Math.sin(i * 7)))
    }
    switch (motion) {
      case 'cloud': {
        const distance = [13, 22, 25, 20][i]
        const start = i === 1 ? 38 : 0
        const shift = amount => 'translateX(' + (start + amount) + '%)'
        return loop(node, 24 + i * 2, 6 + i, [[0, shift(-distance)], [.5, shift(distance)], [1, shift(-distance)]])
      }
      case 'breathing':
        return loop(node, 4.1, 0, [[0, 'scaleY(1)'], [.43, 'scaleY(1.043)'], [1, 'scaleY(1)']])
      case 'blink':
        return loop(node, 5.6, blinkPhase, [[0, 'scaleY(1)'], [.49, 'scaleY(1)'], [.51, 'scaleY(.13)'], [.535, 'scaleY(1)'], [1, 'scaleY(1)']])
      case 'seal':
        return loop(node, 4.1, 0, [[0, 'scale(1)'], [.18, 'scale(1.09)'], [.35, 'scale(1)'], [1, 'scale(1)']])
      case 'minute':
      case 'hour':
        return loop(node, motion === 'minute' ? 32 : 384, 0, [[0, 'rotate(0)'], [1, 'rotate(360deg)']], 'linear')
      case 'light':
        return node.animate([{ opacity: 1 }, { opacity: .25 }, { opacity: 1 }], { duration: 2500, iterations: Infinity, delay: -i * 530 })
      case 'screenCloud':
        return loop(node, 18, 0, [[0, 'translateX(0)'], [.5, 'translateX(-32%)'], [1, 'translateX(0)']])
      case 'sun':
        return loop(node, 14, 0, [[0, 'translateY(0)'], [.5, 'translateY(9%)'], [1, 'translateY(0)']])
      case 'brush': return sway(node, -6, 1)
      case 'page': return sway(node, 1.8, 1)
      case 'pencil': return sway(node, -5, 2)
      case 'mail': return sway(node, 4, 0)
    }
  }

  function birds(layer, data, animations) {
    const [width, height] = data.size
    for (const [i, [cx, cy, scale]] of data.birds.entries()) {
      const bird = svg('svg', { viewBox: '-20 -20 40 40', fill: '#382d23' }, layer)
      Object.assign(bird.style, {
        width: 8000 / width + '%', height: 8000 / height + '%',
        left: (cx - 20) * 200 / width + '%', top: (cy - 20) * 200 / height + '%'
      })
      const group = svg('g', { transform: 'scale(' + scale + ')' }, bird)
      const wings = [
        'M-1 1Q-6 -8 -16 -10L-17 -12L-15 -13Q-5 -10 1 -1L1 1Z',
        'M-1 0Q4 -11 16 -14L18 -12L15 -11Q6 -9 1 1Z'
      ]
      wings.forEach((d, side) => {
        const wing = svg('path', { d, class: 'wing' }, group)
        const offsets = [0, .09, .21, .32, .43, .56, .7, 1]
        animations.push(loop(wing, 1.76 + .08 * i, i * .37, [0, 14, -43, 17, -39, 10, 0, 0].map((a, j) =>
          [offsets[j], 'rotate(' + (side ? -a : a) + 'deg)'])))
      })
      svg('path', { d: 'M-2 -1Q0 -4 2 -1L.7 2L-1 2Z' }, group)
      const travel = width / 80 + 2
      const phase = (cx / 40 + 1) / travel
      animations.push(loop(bird, 32, 32 * (phase + .106), Array.from({ length: 17 }, (_, step) => {
        const t = step / 16
        let lift = (i < 3 ? -43 : -71) * Math.sin((t - phase) * Math.PI * 5)
        // The middle of the sky shares space with the handwritten headline.
        if (width === 2880 && t >= .25 && t <= .75) {
          lift = (110 + (i % 3) * 9 - cy) * 2.5 + lift * .18
        }
        return [t, 'translate(' + ((t - phase) * travel * 100) + '%, ' + lift + '%)']
      }), 'linear'))
    }
  }

  function calendar(root, animations) {
    const watch = root.parentElement
    animations.push(
      animatePart(watch.querySelector('.sleeper'), 'breathing'),
      loop(watch.querySelector('.needle'), 7.6, 0, [[0, 'rotate(-52deg)'], [.4, 'rotate(-6deg)'], [.55, 'rotate(61deg)'], [.61, 'rotate(48deg)'], [1, 'rotate(-52deg)']]),
      watch.querySelector('.flip').animate([
        { offset: 0, opacity: 1, transform: 'rotate(-3deg)' },
        { offset: .66, opacity: 1, transform: 'rotate(-3deg)' },
        { offset: .8, opacity: 0, transform: 'perspective(460px) rotate(-3deg) rotateX(126deg)' },
        { offset: .94, opacity: 0, transform: 'rotate(-3deg)' },
        { offset: 1, opacity: 1, transform: 'rotate(-3deg)' }
      ], { duration: 7600, iterations: Infinity })
    )
  }

  async function bitmap(bytes) {
    if (!bytes) return
    const img = new Image()
    img.src = 'data:image/webp;base64,' + bytes
    img.alt = ''
    await img.decode()
    return img
  }

  async function prepare(scene) {
    const { root, image, layer } = scene
    const name = root.dataset.art
    const response = await fetch('landing/motion/' + name + '.json')
    if (!response.ok) throw new Error('Missing drawing: ' + name)
    const data = await response.json()
    const [width, height] = data.size
    const [mask, patch] = await Promise.all([bitmap(data.mask), bitmap(data.repair), image.decode()])
    if (patch) layer.append(patch)
    scene.mask = mask ? 'url("' + mask.src + '")' : ''
    scene.data = data
    data.parts.forEach(({ rect, pivot, path }, i) => {
      const [x, y, w, h] = rect
      const id = 'ink-' + name + '-' + i
      const node = svg('svg', { viewBox: '0 0 ' + w + ' ' + h, preserveAspectRatio: 'none' }, layer)
      Object.assign(node.style, {
        left: x / width * 100 + '%', top: y / height * 100 + '%',
        width: w / width * 100 + '%', height: h / height * 100 + '%',
        transformOrigin: pivot[0] / w * 100 + '% ' + pivot[1] / h * 100 + '%'
      })
      const pattern = svg('pattern', { id, width: w, height: h, patternUnits: 'userSpaceOnUse' }, node)
      svg('image', { href: image.currentSrc || image.src, x: -x, y: -y, width, height }, pattern)
      svg('path', { d: path, 'fill-rule': 'evenodd', fill: 'url(#' + id + ')' }, node)
      scene.nodes.push(node)
    })
    // Load and decode texture references before making holes in the still drawing.
    await Promise.all(Array.from(layer.querySelectorAll('image'), el => el.decode?.()))
    scene.ready = true
    sync(scene)
  }

  function sync(scene) {
    const { root, image, layer, animations, data } = scene
    if (reduced.matches) {
      layer.remove()
      image.style.maskImage = ''
      for (const animation of animations) animation.cancel()
      return
    }
    const active = scene.visible && !document.hidden
    if (active && !scene.loading) {
      scene.loading = true
      prepare(scene).catch(() => { scene.loading = false })
    }
    if (!scene.ready || (!active && !layer.isConnected)) return
    if (active && !layer.isConnected) {
      root.append(layer)
      image.style.maskImage = scene.mask
      if (!animations.length) {
        data.parts.forEach(({ motion, rect }, i) => {
          animations.push(animatePart(scene.nodes[i], motion, rect[0] / data.size[0], i, scene.index * .63))
        })
        if (data.birds) birds(layer, data, animations)
        if (root.dataset.art === 'watch') calendar(root, animations)
      }
    }
    for (const animation of animations) {
      if (active) animation.play()
      else animation.pause()
    }
  }

  const scenes = new Map()
  const observer = new IntersectionObserver(entries => {
    for (const entry of entries) {
      const scene = scenes.get(entry.target)
      scene.visible = entry.isIntersecting
      sync(scene)
    }
  })
  document.querySelectorAll('[data-art]').forEach((root, index) => {
    const layer = document.createElement('span')
    layer.setAttribute('aria-hidden', 'true')
    scenes.set(root, { root, index, image: root.firstElementChild, layer, animations: [], nodes: [] })
    observer.observe(root)
  })
  document.addEventListener('visibilitychange', () => scenes.forEach(sync))
  reduced.addEventListener('change', () => scenes.forEach(sync))
})()
