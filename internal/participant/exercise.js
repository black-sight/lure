(() => {
 const form = document.querySelector('[data-exercise]');
 if (!form) return;
 let recorded = false;
 const markEntry = () => {
  if (recorded) return;
  recorded = true;
  fetch(form.dataset.eventUrl, {method:'POST', credentials:'omit', headers:{'Content-Type':'application/json'}, body:'{"event":"entered"}', keepalive:true}).catch(() => { recorded = false; });
 };
 // Never read input values, clipboard contents, keystrokes or input lengths.
 form.querySelectorAll('input').forEach(input => {
  input.addEventListener('input', markEntry, {passive:true});
  input.addEventListener('paste', markEntry, {passive:true});
 });
 form.addEventListener('submit', event => {
  event.preventDefault();
  fetch(form.dataset.eventUrl, {method:'POST', credentials:'omit', headers:{'Content-Type':'application/json'}, body:'{"event":"submitted"}', keepalive:true}).catch(() => {});
  form.querySelectorAll('input').forEach(input => { input.value = ''; });
  window.location.assign(form.dataset.feedbackUrl);
 });
})();
