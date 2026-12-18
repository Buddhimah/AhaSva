const menu = document.querySelector('.menu');
const nav = document.querySelector('#navigation');
const mobile = window.matchMedia('(max-width: 820px)');

function setMenu(open) {
  nav.classList.toggle('open', open);
  menu.setAttribute('aria-expanded', String(open));
}

menu.hidden = false;
menu.closest('header').classList.add('enhanced');
menu.addEventListener('click', () => {
  const opening = !nav.classList.contains('open');
  setMenu(opening);
  if (opening) nav.querySelector('a').focus();
});
document.addEventListener('click', event => {
  if (!menu.contains(event.target)) setMenu(false);
});
document.addEventListener('keydown', event => {
  if (event.key === 'Escape' && nav.classList.contains('open')) {
    setMenu(false);
    menu.focus();
  }
});
mobile.addEventListener('change', () => setMenu(false));

const feedback = document.querySelector('#feedback');
let clearMessage;
async function copyCommand(code) {
  try {
    await navigator.clipboard.writeText(code.textContent);
    return true;
  } catch {
    // Older browsers and file previews may block the Clipboard API.
    const selection = window.getSelection();
    const range = document.createRange();
    range.selectNodeContents(code);
    selection.removeAllRanges();
    selection.addRange(range);
    try {
      if (document.execCommand('copy')) {
        selection.removeAllRanges();
        return true;
      }
    } catch { /* Leave the command selected for manual copying. */ }
    return false;
  }
}

for (const code of document.querySelectorAll('.command code')) {
  const button = document.createElement('button');
  button.type = 'button';
  button.className = 'copy';
  button.title = 'Copy command';
  button.setAttribute('aria-label', 'Copy ' + code.textContent);
  button.innerHTML = '<svg aria-hidden="true"><use href="#copy"/></svg>';
  const icon = button.querySelector('use');
  let reset;
  button.addEventListener('click', async () => {
    const copied = await copyCommand(code);
    clearTimeout(clearMessage);
    clearTimeout(reset);
    feedback.textContent = copied ? 'Command copied' : 'Command selected. Use your device’s Copy action.';
    icon.setAttribute('href', copied ? '#tick' : '#copy');
    button.classList.toggle('done', copied);
    clearMessage = setTimeout(() => { feedback.textContent = ''; }, copied ? 2000 : 5000);
    reset = setTimeout(() => {
      button.classList.remove('done');
      icon.setAttribute('href', '#copy');
    }, 2000);
  });
  code.after(button);
}
