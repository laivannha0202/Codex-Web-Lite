'use strict';
// cwl dashboard. Everything here talks only to this origin; the session cookie
// is HttpOnly, so no script ever holds a credential.
let csrf = '';
let settings = { connections: [], workspaces: [], dashboard: {}, active_connection: '' };
let keys = {};
let lastApprovals = '';

const $ = (s, r = document) => r.querySelector(s);
const $$ = (s, r = document) => [...r.querySelectorAll(s)];
const el = (tag, attrs = {}, ...kids) => {
  const n = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (k === 'class') n.className = v;
    else if (k.startsWith('on')) n.addEventListener(k.slice(2), v);
    else n.setAttribute(k, v);
  }
  for (const kid of kids) n.append(kid instanceof Node ? kid : document.createTextNode(String(kid ?? '')));
  return n;
};

async function api(path, body, method = 'GET') {
  const opt = { method, headers: {} };
  if (body !== undefined) {
    opt.method = 'POST';
    opt.headers['Content-Type'] = 'application/json';
    opt.headers['X-CWL-CSRF'] = csrf;
    opt.body = JSON.stringify(body);
  }
  const res = await fetch(path, opt);
  const text = await res.text();
  let data = null;
  try { data = text ? JSON.parse(text) : null; } catch { data = { error: text }; }
  if (!res.ok) throw new Error((data && data.error) || res.statusText);
  return data;
}

function showError(err) {
  const box = $('#ov-error');
  box.textContent = err ? String(err) : '';
  box.classList.toggle('hidden', !err);
}

// nav
for (const b of $$('#nav button')) {
  b.addEventListener('click', () => {
    $$('#nav button').forEach(x => x.classList.toggle('on', x === b));
    $$('.page').forEach(p => p.classList.toggle('on', p.id === 'page-' + b.dataset.page));
    if (b.dataset.page === 'tools') loadTools();
    if (b.dataset.page === 'diagnostics') loadDiagnostics();
    if (b.dataset.page === 'settings') loadSettings();
  });
}

function fmtUp(s) {
  if (!s) return '—';
  const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60);
  return (h ? h + ' giờ ' : '') + m + ' phút';
}

function renderStatus(st) {
  const pill = $('#pill');
  pill.textContent = st.state;
  pill.className = 'pill ' + st.state;
  $('#ov-state').textContent = st.state;
  $('#ov-conn').textContent = st.connection || '—';
  $('#ov-ws').textContent = st.workspace || '—';
  $('#ov-tun').textContent = st.tunnel ? st.tunnel + (st.detail ? ' · ' + st.detail : '') : '—';
  $('#ov-up').textContent = fmtUp(st.uptime_s);
  if (st.error) showError(st.error);
  const pick = $('#ov-pick');
  if (!pick.options.length) fillConnPicks();
  if (st.connection) pick.value = st.connection;
}

function renderApprovals(list) {
  $('#ov-pend').textContent = String((list || []).length);
  const key = JSON.stringify(list || []);
  if (key === lastApprovals) return;
  lastApprovals = key;
  for (const host of [$('#approvals'), $('#ov-approvals')]) {
    host.replaceChildren();
    if (!list || !list.length) {
      if (host.id === 'approvals') host.append(el('p', { class: 'hint' }, 'Không có yêu cầu nào đang chờ.'));
      continue;
    }
    for (const req of list) {
      const high = /^high/i.test(req.Risk || '');
      const box = el('div', { class: 'req' },
        el('h3', {}, req.Tool, ' ', el('span', { class: 'tag' + (high ? ' high' : '') }, req.Risk || '')),
        el('dl', {},
          el('dt', {}, 'Workspace'), el('dd', { class: 'mono' }, req.Workspace || ''),
          el('dt', {}, 'Đối tượng'), el('dd', { class: 'mono' }, req.Detail || ''),
          el('dt', {}, 'Mã'), el('dd', { class: 'mono' }, req.ID),
        ),
        req.Preview ? el('pre', {}, req.Preview) : el('span'),
        el('div', { class: 'row' },
          el('button', { class: 'primary', onclick: () => decide(req.ID, true) }, 'Cho phép một lần'),
          el('button', { class: 'danger', onclick: () => decide(req.ID, false) }, 'Từ chối'),
        ),
      );
      host.append(box);
    }
  }
}

async function decide(id, approve) {
  try {
    await api('/api/approvals/decide', { id, approve });
    lastApprovals = '';
    const st = await api('/api/status');
    renderStatus(st);
    renderApprovals(await api('/api/approvals'));
  } catch (e) { showError(e); }
}

function renderSettings(data) {
  settings = data.settings || settings;
  keys = data.keys || {};
  $('#settings-path').textContent = data.path || '';
  const addrInput = $('#f-settings [name=addr]');
  if (addrInput) addrInput.value = (settings.dashboard || {}).addr || '';
  fillConnPicks();
  renderConnectionTable();
  renderWorkspaceTable();
}

function fillConnPicks() {
  const conns = settings.connections || [];
  for (const sel of [$('#ov-pick'), $('#key-name'), $('#f-settings [name=active]')]) {
    if (!sel) continue;
    const keep = sel.value;
    sel.replaceChildren();
    if (sel.id === 'key-name' || sel.name === 'active') sel.append(el('option', { value: '' }, '—'));
    for (const c of conns) sel.append(el('option', { value: c.name }, c.name));
    if (keep) sel.value = keep;
  }
  if (settings.active_connection) {
    const a = $('#f-settings [name=active]');
    if (a) a.value = settings.active_connection;
  }
  const wsSel = $('#f-conn [name=workspace]');
  if (wsSel) {
    const keep = wsSel.value;
    wsSel.replaceChildren();
    for (const w of settings.workspaces || []) wsSel.append(el('option', { value: w.name }, w.name + ' — ' + w.path));
    if (keep) wsSel.value = keep;
  }
}

function renderConnectionTable() {
  const body = $('#t-conn tbody');
  body.replaceChildren();
  for (const c of settings.connections || []) {
    const perms = [c.allow_write ? 'ghi' : '', c.allow_exec ? 'lệnh' : ''].filter(Boolean).join(', ') || 'chỉ đọc';
    body.append(el('tr', {},
      el('td', {}, c.name),
      el('td', { class: 'mono' }, c.tunnel_id),
      el('td', {}, c.workspace || '—'),
      el('td', {}, perms),
      el('td', {}, keys[c.name] ? 'đã lưu' : '—'),
      el('td', {},
        el('button', { class: 'small', onclick: () => startConn(c.name) }, 'Bắt đầu'),
        ' ',
        el('button', { class: 'small danger', onclick: () => delConn(c.name) }, 'Xoá')),
    ));
  }
}

function renderWorkspaceTable() {
  const body = $('#t-ws tbody');
  body.replaceChildren();
  for (const w of settings.workspaces || []) {
    body.append(el('tr', {},
      el('td', {}, w.name),
      el('td', { class: 'mono' }, w.path),
      el('td', {}, el('button', { class: 'small danger', onclick: () => delWs(w.name) }, 'Xoá')),
    ));
  }
}

async function startConn(name) {
  try {
    await api('/api/start', { name });
    renderStatus(await api('/api/status'));
  } catch (e) { showError(e); }
}
async function delConn(name) {
  if (!confirm('Xoá kết nối ' + name + ' và key đã lưu?')) return;
  try { await api('/api/connections/delete', { name }); await loadSettings(); } catch (e) { showError(e); }
}
async function delWs(name) {
  if (!confirm('Xoá workspace ' + name + '?')) return;
  try { await api('/api/workspaces/delete', { name }); await loadSettings(); } catch (e) { showError(e); }
}

async function loadSettings() {
  try { renderSettings(await api('/api/settings')); } catch (e) { showError(e); }
}

async function loadTools() {
  const tbody = $('#t-tools tbody');
  tbody.replaceChildren(el('tr', {}, el('td', { colspan: '3', class: 'hint' }, 'Đang đọc registry…')));
  try {
    const list = await api('/api/tools');
    tbody.replaceChildren();
    const readOnly = list.filter(t => t.ReadOnly).length;
    $('#tools-hint').textContent = list.length + ' tool (' + readOnly + ' chỉ đọc) — đọc từ một phiên MCP thật.';
    for (const t of list) {
      tbody.append(el('tr', {},
        el('td', { class: 'mono' }, t.Name),
        el('td', {}, t.ReadOnly ? 'đọc' : 'ghi/lệnh'),
        el('td', {}, t.Description || '')));
    }
  } catch (e) {
    tbody.replaceChildren(el('tr', {}, el('td', { colspan: '3', class: 'err' }, String(e))));
  }
}

async function loadDiagnostics() {
  try {
    const d = await api('/api/diagnostics');
    $('#diag').textContent = JSON.stringify(d, null, 2);
  } catch (e) { $('#diag').textContent = String(e); }
}

// forms
$('#f-conn').addEventListener('submit', async ev => {
  ev.preventDefault();
  const f = new FormData(ev.target);
  try {
    await api('/api/connections', {
      name: f.get('name').trim(),
      tunnel_id: f.get('tunnel_id').trim(),
      workspace: f.get('workspace'),
      addr: f.get('addr').trim(),
      health_addr: f.get('health').trim(),
      allow_write: f.get('allow_write') === 'on',
      allow_exec: f.get('allow_exec') === 'on',
    });
    await loadSettings();
    showError('');
  } catch (e) { showError(e); }
});

$('#f-key').addEventListener('submit', async ev => {
  ev.preventDefault();
  const f = new FormData(ev.target);
  try {
    await api('/api/connections/key', { name: f.get('name'), key: String(f.get('key') || '') });
    ev.target.reset();
    await loadSettings();
    showError('');
  } catch (e) { showError(e); }
});

$('#key-del').addEventListener('click', async () => {
  const name = $('#key-name').value;
  if (!name || !confirm('Xoá key đã lưu của ' + name + '?')) return;
  try { await api('/api/connections/key', { name, key: '' }); await loadSettings(); } catch (e) { showError(e); }
});

$('#f-ws').addEventListener('submit', async ev => {
  ev.preventDefault();
  const f = new FormData(ev.target);
  try {
    await api('/api/workspaces', { name: f.get('name').trim(), path: f.get('path').trim() });
    ev.target.reset();
    await loadSettings();
    showError('');
  } catch (e) { showError(e); }
});

$('#f-settings').addEventListener('submit', async ev => {
  ev.preventDefault();
  const f = new FormData(ev.target);
  try {
    await api('/api/settings/save', { addr: f.get('addr').trim(), active: f.get('active') || '' });
    await loadSettings();
    showError('');
  } catch (e) { showError(e); }
});

$('#ov-start').addEventListener('click', () => {
  const name = $('#ov-pick').value;
  if (!name) return showError('Chưa có kết nối nào. Tạo ở tab Kết nối.');
  startConn(name);
});
$('#ov-stop').addEventListener('click', async () => {
  try { await api('/api/stop', {}); renderStatus(await api('/api/status')); } catch (e) { showError(e); }
});
$('#ov-restart').addEventListener('click', async () => {
  try { await api('/api/restart', {}); renderStatus(await api('/api/status')); } catch (e) { showError(e); }
});
$('#diag-run').addEventListener('click', loadDiagnostics);

// live stream
function connectStream() {
  const es = new EventSource('/api/stream');
  es.addEventListener('state', ev => {
    try {
      const d = JSON.parse(ev.data);
      renderStatus(d.status);
      renderApprovals(d.approvals);
      const pre = $('#logs');
      if (document.getElementById('page-logs').classList.contains('on')) {
        pre.textContent = (d.logs || []).join('\n');
        pre.scrollTop = pre.scrollHeight;
      }
    } catch { /* one malformed frame is not fatal */ }
  });
  es.onerror = () => {
    es.close();
    setTimeout(connectStream, 2000);
  };
}

(async function boot() {
  try {
    const s = await api('/api/session');
    csrf = s.csrf;
    $('#about-ver').textContent = 'phiên bản ' + s.version + ' · keystore ' + s.secrets;
    await loadSettings();
    renderStatus(await api('/api/status'));
    renderApprovals(await api('/api/approvals'));
    const active = settings.active_connection || (settings.connections[0] || {}).name || '';
    if (active) $('#ov-pick').value = active;
    connectStream();
    if (s.first_run) {
      $$('#nav button').find(b => b.dataset.page === 'connections').click();
      showError('Lần chạy đầu: tạo một workspace, một kết nối, rồi lưu Runtime API key.');
    }
  } catch (e) {
    showError(e);
  }
})();
