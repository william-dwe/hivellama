'use strict';
// Workers and config supply names and error text, so everything is put on the
// page with textContent or text nodes, never parsed as HTML.

const API = '/hive/api/v1';
const $ = id => document.getElementById(id);
let key = sessionStorage.getItem('hive-key') || '';
let data = null;    // the last overview
let editing = null; // {revision, workers, isNew} while the model form is open
let timer = 0;
let latest = 0;     // drops replies that a newer refresh has overtaken

function el(tag, text, className) {
  const e = document.createElement(tag);
  if (text !== undefined) e.textContent = text;
  if (className) e.className = className;
  return e;
}

function cell(...content) {
  const td = el('td');
  td.append(...content);
  return td;
}

function row(...cells) {
  const tr = el('tr');
  tr.append(...cells);
  return tr;
}

function button(text, action) {
  const b = el('button', text);
  b.type = 'button';
  b.addEventListener('click', action);
  return b;
}

function lines(list) {
  return list.map(text => el('div', text));
}

const gb = bytes => (bytes / 1e9).toFixed(1) + ' GB';

const STATES = {
  online: 'good', draining: 'warn', offline: 'bad', never_seen: '',
  loaded: 'good', ready: 'good', downloading: 'busy', pending: '',
  failed: 'bad', too_big_memory: 'warn', too_big_disk: 'warn', worker_offline: 'bad',
};

const badge = state => el('span', state.replaceAll('_', ' '), 'state ' + (STATES[state] || ''));

function showError(message) {
  $('error').textContent = message;
  $('error').hidden = !message;
}

async function api(method, path, body, revision) {
  const headers = { Authorization: 'Bearer ' + key };
  if (body) headers['Content-Type'] = 'application/json';
  if (revision) headers['If-Match'] = revision;
  const res = await fetch(API + path, {
    method, headers, body: body && JSON.stringify(body), credentials: 'omit', cache: 'no-store',
  });
  if (res.status === 204) return null;
  const reply = await res.json().catch(() => ({}));
  if (!res.ok) {
    const err = new Error((reply.error && reply.error.message) || 'HTTP ' + res.status);
    err.status = res.status;
    throw err;
  }
  return reply;
}

function signOut(message) {
  key = '';
  data = editing = null;
  sessionStorage.removeItem('hive-key');
  clearTimeout(timer);
  latest++;
  for (const id of ['main', 'logout', 'newkey', 'model']) $(id).hidden = true;
  $('newkey-value').textContent = '';
  $('meta').textContent = '';
  $('login').hidden = false;
  showError(message);
}

let lost = false; // the last refresh failed

async function refresh() {
  clearTimeout(timer);
  const mine = ++latest;
  try {
    const overview = await api('GET', '/overview');
    if (mine !== latest) return;
    data = overview;
    if (lost) showError('');
    lost = false;
    sessionStorage.setItem('hive-key', key);
    $('login').hidden = true;
    $('main').hidden = $('logout').hidden = false;
    render();
  } catch (err) {
    if (mine !== latest) return;
    if (err.status === 401) return signOut('That key was not accepted.');
    lost = true;
    showError('Cannot read the hub: ' + err.message);
  }
  timer = setTimeout(refresh, 5000);
}

// change runs one action, then shows the new state whether or not it worked.
async function change(action) {
  showError('');
  try {
    await action();
  } catch (err) {
    if (err.status === 401) return signOut('That key was not accepted.');
    showError(err.message);
  }
  await refresh();
}

function render() {
  $('meta').textContent = 'hub ' + data.version;
  $('differs').hidden = !data.differs_from_file;

  $('workers').replaceChildren(...data.workers.map(w => {
    const seen = w.state !== 'never_seen';
    const state = cell(badge(w.state));
    if (seen) state.append(el('div', 'seen ' + new Date(w.last_seen).toLocaleTimeString(), 'muted'));
    const limits = seen ? [
      'model ≤ ' + (w.limits.max_memory_bytes ? gb(w.limits.max_memory_bytes) : 'no limit'),
      'disk ≤ ' + (w.limits.max_disk_bytes ? gb(w.limits.max_disk_bytes) : 'no limit'),
      'at once ≤ ' + (w.limits.max_parallel || 'no limit'),
    ] : [];
    const loaded = new Set(seen ? w.loaded : []);
    return row(
      cell(el('strong', w.name), el('div', seen ? w.address + ' · Ollama ' + w.ollama_version : '', 'muted')),
      state,
      cell(seen ? gb(w.ram_bytes) : '—'),
      cell(seen ? gb(w.free_disk_bytes) : '—'),
      cell(...lines(limits)),
      cell(...lines(seen ? w.installed.map(m => m.name + ' (' + gb(m.size) + (loaded.has(m.name) ? ', loaded' : '') + ')') : [])),
      cell(button('New key', () => rotate(w.name)), button('Revoke', () => revoke(w.name))),
    );
  }));
  if (!data.workers.length) $('workers').append(row(cell('No workers yet.')));

  $('models').replaceChildren(...data.models.map(m => {
    const assignments = m.assignments.map(a => {
      const line = el('div');
      line.append(el('span', a.worker + ': '), badge(a.state));
      if (a.detail) line.append(el('span', ' — ' + a.detail, 'muted'));
      return line;
    });
    return row(
      cell(el('strong', m.name)),
      cell(m.type),
      cell(m.keep_loaded ? 'yes' : 'no'),
      cell(m.size_gb ? m.size_gb + ' GB' : '—'),
      cell(el('span', m.available ? 'yes' : 'no', 'state ' + (m.available ? 'good' : 'bad'))),
      cell(...(assignments.length ? assignments : [el('span', 'not assigned', 'muted')])),
      cell(button('Edit', () => openModel(m)), button('Remove', () => removeModel(m))),
    );
  }));
  if (!data.models.length) $('models').append(row(cell('No models yet.')));
}

function showKey(reply) {
  $('newkey-title').textContent = 'Key for ' + reply.name + '.';
  $('newkey-value').textContent = reply.key;
  $('newkey').hidden = false;
}

const workerPath = name => '/workers/' + encodeURIComponent(name);

function rotate(name) {
  if (!confirm('Give ' + name + ' a new key? The old one stops working at once, and the device needs the new one.')) return;
  change(async () => showKey(await api('POST', workerPath(name) + '/key')));
}

function revoke(name) {
  const text = 'Revoke ' + name + '? It can no longer check in, so it keeps the models it has downloaded. ' +
    'To free its disk, first unassign its models and wait until it has deleted them.';
  if (!confirm(text)) return;
  change(() => api('DELETE', workerPath(name)));
}

const deletes = names => 'These workers delete their downloaded copy of this model after their ' +
  '--keep-unused time (10 minutes unless changed): ' + names.join(', ') + '.';

function openModel(m) {
  // The revision is the one the form was filled from, so a change made
  // meanwhile by someone else is refused instead of overwritten.
  editing = { revision: data.revision, workers: m ? m.workers : [], isNew: !m };
  $('model-title').textContent = m ? 'Edit ' + m.name : 'Add model';
  $('model-name').value = m ? m.name : '';
  $('model-name').readOnly = !!m;
  $('model-type').value = m ? m.type : 'chat';
  $('model-keep').checked = !!m && m.keep_loaded;
  $('model-size').value = m && m.size_gb ? m.size_gb : '';
  const names = data.workers.map(w => w.name);
  $('model-workers').replaceChildren(...names.map(name => {
    const box = el('input');
    box.type = 'checkbox';
    box.value = name;
    box.checked = editing.workers.includes(name);
    const label = el('label');
    label.append(box, ' ' + name);
    return label;
  }));
  if (!names.length) $('model-workers').append(el('p', 'Add a worker first.', 'muted'));
  $('model').hidden = false;
  $('model-name').focus();
}

function closeModel() {
  editing = null;
  $('model').hidden = true;
}

const canonical = name => name.slice(name.lastIndexOf('/') + 1).includes(':') ? name : name + ':latest';

function saveModel(event) {
  event.preventDefault();
  const form = editing;
  const model = {
    name: $('model-name').value.trim(),
    type: $('model-type').value,
    workers: Array.from($('model-workers').querySelectorAll('input:checked'), box => box.value),
    keep_loaded: $('model-keep').checked,
    size_gb: Number($('model-size').value) || 0,
  };
  if (form.isNew && data.models.some(m => canonical(m.name) === canonical(model.name))) {
    return showError(model.name + ' is already listed: use its Edit button.');
  }
  // Workers that no longer exist are dropped, but have nothing left to delete.
  const exists = new Set(data.workers.map(w => w.name));
  const dropped = form.workers.filter(w => exists.has(w) && !model.workers.includes(w));
  if (dropped.length && !confirm('Unassign ' + model.name + '? ' + deletes(dropped))) return;
  change(async () => {
    try {
      await api('PUT', '/models', model, form.revision);
    } catch (err) {
      if (err.status === 412) err.message += '. Close the form and open it again.';
      throw err;
    }
    closeModel();
  });
}

function removeModel(m) {
  const revision = data.revision;
  const text = 'Remove ' + m.name + '?' + (m.workers.length ? ' ' + deletes(m.workers) : '');
  if (!confirm(text)) return;
  change(async () => {
    await api('DELETE', '/models?name=' + encodeURIComponent(m.name), null, revision);
    closeModel();
  });
}

$('login').addEventListener('submit', event => {
  event.preventDefault();
  key = $('key').value.trim();
  $('key').value = '';
  showError('');
  refresh();
});
$('logout').addEventListener('click', () => signOut(''));
$('newkey-done').addEventListener('click', () => {
  $('newkey').hidden = true;
  $('newkey-value').textContent = '';
});
$('add-worker').addEventListener('submit', event => {
  event.preventDefault();
  change(async () => {
    showKey(await api('POST', '/workers', { name: $('worker-name').value.trim() }));
    $('worker-name').value = '';
  });
});
$('add-model').addEventListener('click', () => openModel(null));
$('model-cancel').addEventListener('click', closeModel);
$('model').addEventListener('submit', saveModel);

if (key) refresh(); else $('login').hidden = false;
