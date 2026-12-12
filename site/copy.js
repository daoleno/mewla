// Use the same feedback for the landing commands, setup guide and pairing command.
for (const code of document.querySelectorAll('.cmd-card code, .pair-command, .d-doc pre > code')) {
  if (code.closest('pre') && !code.textContent.includes('https://mewla.ai/install.')) continue
  const button = document.createElement('button')
  button.type = 'button'
  button.className = 'copy'
  button.dataset.copy = ''
  const status = document.createElement('span')
  status.className = 'copy-status'
  status.setAttribute('aria-live', 'polite')
  code.parentElement.classList.add('copy-row')
  code.after(button, status)

  const icons = {
    'Copy command': '<rect width="14" height="14" x="8" y="8" rx="2"/><path d="M4 16a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2"/>',
    Copied: '<path d="M20 6 9 17l-5-5"/>',
    Selected: '<path d="M5 3h14M5 21h14M12 3v18M8 8h8M8 16h8"/>'
  }
  function show(label) {
    button.setAttribute('aria-label', label)
    button.title = label
    button.innerHTML = `<svg width="21" height="21" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">${icons[label]}</svg>`
    status.textContent = label === 'Copy command' ? '' : label
  }
  show('Copy command')
  let timer
  button.onclick = async () => {
    let copied = true
    try {
      await navigator.clipboard.writeText(code.textContent.trim())
    } catch {
      window.getSelection().selectAllChildren(code)
      copied = false
      try { copied = document.execCommand('copy') } catch {}
    }
    clearTimeout(timer)
    show(copied ? 'Copied' : 'Selected')
    timer = setTimeout(() => show('Copy command'), 1500)
  }
}
