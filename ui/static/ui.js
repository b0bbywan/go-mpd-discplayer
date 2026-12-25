'use strict';

// htmx binds the buttons it adds after this delay, and a click before is lost. It
// is for CSS transitions, which the page has none of.
htmx.config.defaultSettleDelay = 0;

// ── Errors ──────────────────────────────────────────────────────────────────

function showToast(message) {
  const toast = document.createElement('p');
  toast.className = 'toast';
  toast.textContent = message;
  document.getElementById('toasts').append(toast);
  setTimeout(() => toast.remove(), 6000);
}

// The API answers errors as plain text.
document.addEventListener('htmx:responseError', e => {
  const xhr = e.detail.xhr;
  showToast(xhr.responseText.trim() || `${xhr.status} ${xhr.statusText}`);
});
document.addEventListener('htmx:sendError', () => showToast('discplayer cannot be reached'));

document.addEventListener('htmx:sseError', () => { document.getElementById('disconnected').hidden = false; });
document.addEventListener('htmx:sseOpen', () => { document.getElementById('disconnected').hidden = true; });

// ── Stream form ─────────────────────────────────────────────────────────────

// The webradio form adds one, or edits the one of its id: Save then changes
// the fields changed, Remove deletes it.
//
// The values the form was filled with for an edit. Save leaves out the fields
// still holding them, so that what the form cannot show is kept: an image
// that is not an http URL is shown empty, a webradio without name has its host.
let prefilled = {};

function editWebradio(id, name, url, image) {
  const form = document.getElementById('stream');
  prefilled = {name, url, image};
  for (const [field, value] of Object.entries(prefilled)) form.elements[field].value = value;
  setWebradioForm(form, id);
  form.closest('details').open = true;
  form.elements.name.focus();
}

function setWebradioForm(form, id) {
  form.dataset.id = id;
  if (!id) prefilled = {};
  document.getElementById('stream-edit').hidden = !id;
  if (id) {
    form.removeAttribute('hx-post');
    form.setAttribute('hx-patch', `player/webradios/${id}`);
    document.getElementById('stream-remove').setAttribute('hx-delete', `player/webradios/${id}`);
  } else {
    form.removeAttribute('hx-patch');
    form.setAttribute('hx-post', 'player/webradios');
  }
  htmx.process(form);
}

function resetStreamForm(form) {
  form.reset();
  if (form.dataset.id) setWebradioForm(form, '');
  // Only the form saving webradios folds
  const fold = form.closest('details');
  if (fold) fold.open = false;
}

// Folding the form gives an edit up, but keeps what is typed to add one
document.getElementById('stream-fold')?.addEventListener('toggle', e => {
  const form = document.getElementById('stream');
  if (e.target.open) form.scrollIntoView({block: 'nearest'}); // under the page on a phone
  else if (form.dataset.id) resetStreamForm(form);
});

document.addEventListener('click', e => {
  const edit = e.target.closest('[data-edit-webradio]');
  if (edit) editWebradio(edit.dataset.editWebradio, edit.dataset.name, edit.dataset.url, edit.dataset.image);
  if (e.target.closest('#stream-cancel')) resetStreamForm(document.getElementById('stream'));
});

document.addEventListener('htmx:configRequest', e => {
  if (e.detail.verb !== 'patch' || !e.target.closest('#stream')) return;
  for (const [field, value] of Object.entries(prefilled)) {
    if (e.detail.parameters[field] === value) delete e.detail.parameters[field];
  }
});

document.addEventListener('htmx:afterRequest', e => {
  const form = e.target.closest('#stream');
  if (e.detail.successful && form) resetStreamForm(form);
});

// ── Webradio search ─────────────────────────────────────────────────────────

// Without a directory to search, the page has no search form.
const search = document.getElementById('search');
const orders = ['popularity', 'bitrate', 'name'];
const countryNames = new Intl.DisplayNames(navigator.languages, {type: 'region'});

function searching() {
  return [...new FormData(search)].some(([name, value]) => name !== 'order' && value.trim() !== '');
}

function showResults(shown) {
  document.getElementById('results').hidden = !shown;
  document.getElementById('saved').hidden = shown;
}

// setFilter searches with the value of a filter, '' for none.
function setFilter(filter, value, name) {
  const {param, label} = filter.dataset;
  const chip = filter.querySelector('summary');
  search.elements[param].value = value;
  chip.title = value ? `${label}: ${name}` : label;
  chip.setAttribute('aria-label', chip.title);
  chip.querySelector('.value').textContent = value;
  filter.classList.toggle('on', value !== '');
  filter.querySelector('[data-clear]').hidden = value === '';
  filter.open = false;
  chip.focus(); // the button clicked is folded with its list

  const count = document.getElementById('filters-count');
  count.textContent = document.querySelectorAll('.filter.on').length;
  count.hidden = count.textContent === '0';
  search.requestSubmit();
}

// Accents are left out: "bre" finds Brésil.
function foldText(text) {
  return text.normalize('NFD').replace(/\p{M}/gu, '').toLowerCase();
}

// The countries are listed whole, with their code: they are translated here, and
// found by their code or their name, in the language of the browser or English.
function translateCountries(filter) {
  for (const option of filter.querySelectorAll('.option')) {
    const name = option.querySelector('.name');
    const code = option.dataset.value;
    const translated = countryNames.of(code);
    option.dataset.text = foldText(`${code} ${name.textContent} ${translated}`);
    if (translated !== code) name.textContent = translated;
  }
}

function filterCountries(filter) {
  const text = foldText(filter.querySelector('input').value.trim());
  for (const option of filter.querySelectorAll('.option')) {
    option.parentElement.hidden = !option.dataset.text.includes(text);
  }
}

// The stars follow the webradios saved, from here or by another client.
function updateStars() {
  const saved = new Set([...document.querySelectorAll('[data-edit-webradio]')].map(el => el.dataset.editWebradio));
  for (const star of document.querySelectorAll('.star')) {
    star.setAttribute('aria-pressed', String(saved.has(star.dataset.id)));
  }
}

function closeFilters() {
  for (const filter of document.querySelectorAll('.filter[open]')) filter.open = false;
}

if (search) {
  document.addEventListener('click', e => {
    const filter = e.target.closest('.filter');
    if (!filter) closeFilters();

    const option = e.target.closest('.option');
    if (option) {
      const picked = option.getAttribute('aria-pressed') === 'true';
      setFilter(filter, picked ? '' : option.dataset.value, option.querySelector('.name').textContent);
    }
    if (e.target.closest('[data-clear]')) setFilter(filter, '');

    const toggle = e.target.closest('#filters-toggle');
    if (toggle) {
      const filters = document.getElementById('filters');
      filters.hidden = !filters.hidden;
      toggle.setAttribute('aria-expanded', String(!filters.hidden));
    }

    const order = e.target.closest('#order');
    if (order) {
      const next = orders[(orders.indexOf(order.dataset.order) + 1) % orders.length];
      order.dataset.order = search.elements.order.value = next;
      order.title = `Sorted by ${next}`;
      order.setAttribute('aria-label', order.title);
      search.requestSubmit();
    }
  });

  document.addEventListener('keydown', e => {
    const filter = document.querySelector('.filter[open]');
    if (e.key !== 'Escape' || !filter) return;
    filter.open = false;
    filter.querySelector('summary').focus();
  });

  for (const filter of document.querySelectorAll('.filter')) {
    // Its list is asked again when it opens, whole
    filter.addEventListener('toggle', () => { if (filter.open) filter.querySelector('input').value = ''; });
    if (filter.dataset.param === 'countrycode') filter.addEventListener('input', () => filterCountries(filter));
  }

  document.addEventListener('htmx:configRequest', e => {
    if (e.target === search && !searching()) {
      e.preventDefault();
      showResults(false);
    }
    // The star of a webradio saved removes it
    if (e.target.matches('.star[aria-pressed="true"]')) {
      e.detail.verb = 'delete';
      e.detail.path = `player/webradios/${e.target.dataset.id}`;
      e.detail.parameters = {};
      e.detail.useUrlParams = true;
    }
  });

  document.addEventListener('htmx:afterRequest', e => {
    if (!e.detail.successful) return;
    if (e.target === search) showResults(true);
    // A list replaced starts at its top, at once: the page after it would else be
    // asked too. The target of a next page is not a list.
    if (e.detail.target.matches('#results ul, .options')) e.detail.target.scrollTop = 0;
    // A page of its values
    const filter = e.target.closest('.filter');
    if (!filter) return;
    const {param} = filter.dataset;
    for (const option of filter.querySelectorAll('.option')) {
      option.setAttribute('aria-pressed', String(option.dataset.value === search.elements[param].value));
    }
    if (param === 'countrycode') translateCountries(filter);
  });

  document.addEventListener('htmx:sseMessage', e => {
    if (e.detail.type === 'webradios') updateStars();
  });
}

// ── Tabs ────────────────────────────────────────────────────────────────────

// The CSS shows the source of data-tab on a narrow screen, both on a wide one.
// The last one chosen is kept for the next visit.
const sources = document.getElementById('sources');

function showTab(name) {
  sources.dataset.tab = name;
  for (const tab of sources.querySelectorAll('[role="tab"]')) {
    tab.setAttribute('aria-selected', String(tab.dataset.tab === name));
  }
}
showTab(localStorage.getItem('tab') || 'local');

sources.querySelector('[role="tablist"]').addEventListener('click', e => {
  const tab = e.target.closest('[role="tab"]');
  if (!tab) return;
  showTab(tab.dataset.tab);
  localStorage.setItem('tab', tab.dataset.tab);
});

// ── Progress ────────────────────────────────────────────────────────────────

// When the time played on the page was received. It is counted from there, not
// from a time given by the player, whose clock may differ.
let receivedAt = performance.now();

function formatTime(seconds) {
  const s = Math.floor(seconds);
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
}

function updateProgress() {
  const el = document.querySelector('.progress[data-ticking="true"]');
  if (!el) return;
  const duration = Number(el.dataset.duration);
  let elapsed = Number(el.dataset.elapsed) + (performance.now() - receivedAt) / 1000;
  if (duration > 0) {
    elapsed = Math.min(elapsed, duration);
    el.querySelector('.bar div').style.width = `${100 * elapsed / duration}%`;
  }
  el.querySelector('.elapsed').textContent = formatTime(elapsed);
}
setInterval(updateProgress, 500);

document.addEventListener('htmx:sseMessage', e => {
  if (e.target.matches('.player')) receivedAt = performance.now();
});

// ── Covers ──────────────────────────────────────────────────────────────────

// A cover that cannot be loaded is hidden, showing the icon behind it: the song
// may have none. The cover of the player zooms once its picture is loaded. Both
// events do not bubble, so they are captured.
// Covers only: an SVG without a size, like the logo, has a naturalWidth of 0 once
// loaded in some browsers.
const covers = '.cover img, .thumb img';
function showCover(img, loaded) {
  img.hidden = !loaded;
  if (img.parentElement.matches('button.cover')) img.parentElement.disabled = !loaded;
}

document.addEventListener('error', e => {
  if (e.target instanceof HTMLImageElement && e.target.matches(covers)) showCover(e.target, false);
}, true);
document.addEventListener('load', e => {
  if (e.target instanceof HTMLImageElement && e.target.matches(covers)) showCover(e.target, true);
}, true);
// The ones loaded or failed before this script ran
for (const img of document.querySelectorAll(covers)) {
  if (img.complete) showCover(img, img.naturalWidth > 0);
}

// ── Cover zoom ──────────────────────────────────────────────────────────────

// The cover of the player opens full screen once loaded: a new song keeps the
// button enabled until its own picture is loaded or fails. Modal, it keeps the
// buttons under it from the keyboard; a click or Escape closes it, giving the
// focus back to the cover.
const zoom = document.getElementById('cover-zoom');
let zoomedFrom = null;

document.addEventListener('click', e => {
  const button = e.target.closest('.player button.cover');
  const img = button?.querySelector('img');
  if (img && img.complete && img.naturalWidth > 0) {
    zoom.querySelector('img').src = img.src;
    zoomedFrom = button;
    zoom.showModal();
  }
});
zoom.addEventListener('click', () => zoom.close());
zoom.addEventListener('close', () => {
  zoom.querySelector('img').removeAttribute('src');
  if (zoomedFrom?.isConnected) zoomedFrom.focus();
  zoomedFrom = null;
});

// The player renders the cover without knowing whether it is loaded
Idiomorph.defaults.callbacks.beforeAttributeUpdated = (name, el) =>
  !(name === 'hidden' && el instanceof HTMLImageElement && el.matches(covers)) &&
  !(name === 'disabled' && el.matches('button.cover'));
