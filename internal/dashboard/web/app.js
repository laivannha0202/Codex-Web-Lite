'use strict';
// cwl dashboard. Talks only to this origin; the session cookie is HttpOnly, so
// no script ever holds a credential.
let csrf = '';
let settings = { connections: [], workspaces: [], dashboard: {}, active_connection: '' };
let keys = {};
let lastApprovals = '';
let logs = [];
const firstSeen = new Map(); // approval id -> {expires at ms}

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
const errText = e => String((e && e.message) || e);

async function api(path, body) {
  const opt = { method: 'GET', headers: {} };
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
  box.textContent = err ? errText(err) : '';
  box.classList.toggle('hidden', !err);
}

function go(page) {
  const b = $$('#nav button').find(x => x.dataset.page === page);
  if (b) b.click();
}
for (const b of $$('#nav button')) {
  b.addEventListener('click', () => {
    $$('#nav button').forEach(x => x.classList.toggle('on', x === b));
    $$('.page').forEach(p => p.classList.toggle('on', p.id === 'page-' + b.dataset.page));
    if (b.dataset.page === 'tools') loadTools();
    if (b.dataset.page === 'diagnostics') loadDiagnostics();
    if (b.dataset.page === 'settings') loadSettings();
    if (b.dataset.page === 'logs') renderLogs();
  });
}
for (const b of $$('[data-goto]')) b.addEventListener('click', () => go(b.dataset.goto));

function fmtUp(s) {
  if (!s) return '—';
  const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60);
  return (h ? h + ' giờ ' : '') + m + ' phút';
}

function renderStatus(st) {
  const pill = $('#pill');
  const label = { stopped: 'đã dừng', starting: 'đang khởi động', running: 'sẵn sàng', failed: 'lỗi' }[st.state] || st.state;
  pill.textContent = label;
  pill.className = 'pill ' + st.state;
  $('#ov-state').textContent = label;
  $('#ov-conn').textContent = st.connection || '—';
  $('#ov-ws').textContent = st.workspace || '—';
  $('#ov-tun').textContent = st.tunnel || '—';
  $('#ov-mcp').textContent = st.mcp_url || '—';
  $('#ov-up').textContent = fmtUp(st.uptime_s);
  $('#ov-detail').textContent = st.detail || '';
  if (st.error) showError(st.error);
  const pick = $('#ov-pick');
  if (st.connection) pick.value = st.connection;
  $('#ov-start').disabled = st.state !== 'stopped' && st.state !== 'failed';
  $('#ov-stop').disabled = st.state === 'stopped';
  $('#ov-restart').disabled = st.state === 'stopped';
  $('#ov-reconnect').disabled = st.state === 'stopped';
}

function renderApprovals(list) {
  list = list || [];
  $('#ov-pend').textContent = String(list.length);
  const badge = $('#nav-pend');
  badge.textContent = String(list.length);
  badge.classList.toggle('hidden', !list.length);
  const key = JSON.stringify(list);
  if (key === lastApprovals) return;
  lastApprovals = key;
  const now = Date.now();
  const ids = new Set(list.map(r => r.ID));
  for (const id of [...firstSeen.keys()]) if (!ids.has(id)) firstSeen.delete(id);
  for (const host of [$('#approvals'), $('#ov-approvals')]) {
    host.replaceChildren();
    if (!list.length) {
      if (host.id === 'approvals') host.append(el('p', { class: 'hint' }, 'Không có yêu cầu nào đang chờ.'));
      continue;
    }
    for (const req of list) {
      if (!firstSeen.has(req.ID)) firstSeen.set(req.ID, now + (req.TTL || 0) / 1e6);
      const left = Math.max(0, Math.round((firstSeen.get(req.ID) - Date.now()) / 1000));
      const high = /^high/i.test(req.Risk || '');
      const box = el('div', { class: 'req' },
        el('h3', {}, req.Tool, ' ', el('span', { class: 'tag' + (high ? ' high' : '') }, req.Risk || '')),
        el('dl', {},
          el('dt', {}, 'Workspace'), el('dd', { class: 'mono' }, req.Workspace || ''),
          el('dt', {}, 'Đối tượng'), el('dd', { class: 'mono' }, req.Detail || ''),
          el('dt', {}, 'Mã'), el('dd', { class: 'mono' }, req.ID),
          el('dt', {}, 'Còn lại'), el('dd', {}, left + ' giây'),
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
  if (!approve && !confirm('Từ chối yêu cầu này?')) return;
  try {
    await api('/api/approvals/decide', { id, approve });
    lastApprovals = '';
    renderStatus(await api('/api/status'));
    renderApprovals(await api('/api/approvals'));
  } catch (e) { showError(e); lastApprovals = ''; }
}

function renderSettings(data) {
  // The server omits empty lists (omitempty), so every consumer needs the
  // shape this file assumes rather than the absence of a key.
  settings = Object.assign({ connections: [], workspaces: [], dashboard: {}, active_connection: '' }, data.settings || {});
  keys = data.keys || {};
  $('#settings-path').textContent = data.path || '';
  const addr = $('#f-settings [name=addr]');
  if (addr) addr.value = (settings.dashboard || {}).addr || '';
  const exec = $('#f-settings [name=exec]');
  if (exec) exec.checked = !!(settings.dashboard || {}).exec;
  const missing = [];
  if (!(settings.workspaces || []).length) missing.push('workspace');
  if (!(settings.connections || []).length) missing.push('kết nối');
  else if (!Object.values(keys).some(Boolean)) missing.push('Runtime API key');
  const wiz = $('#wizard');
  wiz.classList.toggle('hidden', !missing.length);
  if (missing.length) {
    wiz.querySelector('li').textContent = 'Còn thiếu: ' + missing.join(', ') + '. Làm theo thứ tự dưới đây.';
  }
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
  const formSel = $('#f-conn [name=workspace]');
  if (formSel) {
    const keep = formSel.value;
    formSel.replaceChildren();
    for (const w of settings.workspaces || []) formSel.append(el('option', { value: w.name }, w.name + ' — ' + w.path));
    if (keep) formSel.value = keep;
  }
  const wsPick = $('#ov-ws-pick');
  wsPick.replaceChildren();
  for (const w of settings.workspaces || []) wsPick.append(el('option', { value: w.name }, w.name + ' — ' + w.path));
}

function editConn(name) {
  const c = (settings.connections || []).find(x => x.name === name);
  if (!c) return;
  const f = $('#f-conn').elements;
  f.name.value = c.name;
  f.tunnel_id.value = c.tunnel_id;
  f.workspace.value = c.workspace || '';
  f.addr.value = c.addr || '127.0.0.1:8765';
  f.health.value = c.health_addr || '127.0.0.1:8790';
  f.allow_write.checked = !!c.allow_write;
  f.allow_exec.checked = !!c.allow_exec;
  f.tunnel_id.focus();
}

function renderConnectionTable() {
  const body = $('#t-conn tbody');
  body.replaceChildren();
  if (!(settings.connections || []).length) {
    body.append(el('tr', {}, el('td', { colspan: '6', class: 'hint' }, 'Chưa có kết nối nào.')));
    return;
  }
  for (const c of settings.connections) {
    const perms = [c.allow_write ? 'ghi' : '', c.allow_exec ? 'lệnh' : ''].filter(Boolean).join(', ') || 'chỉ đọc';
    body.append(el('tr', {},
      el('td', {}, c.name),
      el('td', { class: 'mono' }, c.tunnel_id),
      el('td', {}, c.workspace || '—'),
      el('td', {}, perms),
      el('td', {}, keys[c.name] ? 'đã lưu' : '—'),
      el('td', { class: 'actions' },
        el('button', { class: 'small', onclick: () => startConn(c.name) }, 'Bắt đầu'),
        el('button', { class: 'small', onclick: () => editConn(c.name) }, 'Sửa'),
        el('button', { class: 'small danger', onclick: () => delConn(c.name) }, 'Xoá')),
    ));
  }
}

function renderWorkspaceTable() {
  const body = $('#t-ws tbody');
  body.replaceChildren();
  if (!(settings.workspaces || []).length) {
    body.append(el('tr', {}, el('td', { colspan: '3', class: 'hint' }, 'Chưa có workspace nào.')));
    return;
  }
  for (const w of settings.workspaces) {
    body.append(el('tr', {},
      el('td', {}, w.name),
      el('td', { class: 'mono' }, w.path),
      el('td', { class: 'actions' },
        el('button', { class: 'small', onclick: () => { const f = $('#f-ws').elements; f.name.value = w.name; f.path.value = w.path; f.path.focus(); } }, 'Sửa'),
        el('button', { class: 'small danger', onclick: () => delWs(w.name) }, 'Xoá')),
    ));
  }
}

async function startConn(name, ws) {
  try {
    await api('/api/start', ws ? { name, workspace: ws } : { name });
    renderStatus(await api('/api/status'));
    if (!ws) go('overview');
  } catch (e) { showError(e); }
}
async function delConn(name) {
  if (!confirm('Xoá kết nối ' + name + ' và key đã lưu?')) return;
  try { await api('/api/connections/delete', { name }); await loadSettings(); } catch (e) { showError(e); }
}
async function delWs(name) {
  if (!confirm('Xoá workspace ' + name + '? Tệp dự án không bị xoá.')) return;
  try { await api('/api/workspaces/delete', { name }); await loadSettings(); } catch (e) { showError(e); }
}

async function loadSettings() {
  try { renderSettings(await api('/api/settings')); } catch (e) { showError(e); }
}

let toolList = [];
async function loadTools() {
  const tbody = $('#t-tools tbody');
  tbody.replaceChildren(el('tr', {}, el('td', { colspan: '3', class: 'hint' }, 'Đang đọc registry…')));
  try {
    toolList = await api('/api/tools');
    const readOnly = toolList.filter(t => t.ReadOnly).length;
    $('#tools-hint').textContent = toolList.length + ' tool (' + readOnly + ' chỉ đọc) — đọc từ một phiên MCP thật.';
    paintTools();
  } catch (e) {
    tbody.replaceChildren(el('tr', {}, el('td', { colspan: '3', class: 'err' }, errText(e))));
  }
}
function paintTools() {
  const q = $('#tools-filter').value.toLowerCase();
  const tbody = $('#t-tools tbody');
  tbody.replaceChildren();
  for (const t of toolList.filter(t => t.Name.toLowerCase().includes(q))) {
    tbody.append(el('tr', {},
      el('td', { class: 'mono' }, t.Name),
      el('td', {}, t.ReadOnly ? 'đọc' : 'ghi/lệnh'),
      el('td', {}, t.Description || '')));
  }
}
$('#tools-filter').addEventListener('input', paintTools);

async function loadDiagnostics() {
  try {
    const d = await api('/api/diagnostics');
    $('#diag').textContent = JSON.stringify(d, null, 2);
  } catch (e) { $('#diag').textContent = errText(e); }
}

// logs
function renderLogs() {
  const q = $('#log-q').value.toLowerCase();
  const level = $('#log-level').value;
  const match = line => {
    if (q && !line.toLowerCase().includes(q)) return false;
    if (level === 'err' && !/\b(err|error|fail|failed|denied|expired)\b/i.test(line)) return false;
    if (level === 'tunnel' && !/tunnel/i.test(line)) return false;
    if (level === 'approval' && !/approval|duyệt/i.test(line)) return false;
    if (level === 'start' && !/start|stop|connection/i.test(line)) return false;
    return true;
  };
  const pre = $('#logs');
  pre.textContent = logs.filter(match).join('\n') || 'Chưa có dòng log nào.';
  pre.scrollTop = pre.scrollHeight;
}
$('#log-q').addEventListener('input', renderLogs);
$('#log-level').addEventListener('change', renderLogs);
$('#log-copy').addEventListener('click', async () => {
  try { await navigator.clipboard.writeText($('#logs').textContent); } catch (e) { showError(e); }
});
$('#log-export').addEventListener('click', () => {
  const blob = new Blob([$('#logs').textContent + '\n'], { type: 'text/plain' });
  const a = el('a', { href: URL.createObjectURL(blob), download: 'cwl-logs.txt' });
  document.body.append(a); a.click(); a.remove();
  setTimeout(() => URL.revokeObjectURL(a.href), 5000);
});

// forms
$('#f-conn').addEventListener('submit', async ev => {
  ev.preventDefault();
  const f = new FormData(ev.target);
  try {
    await api('/api/connections', {
      name: String(f.get('name') || '').trim(),
      tunnel_id: String(f.get('tunnel_id') || '').trim(),
      workspace: f.get('workspace'),
      addr: String(f.get('addr') || '').trim(),
      health_addr: String(f.get('health') || '').trim(),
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
  const name = f.get('name');
  if (!name) return showError('Chọn một kết nối trước khi lưu key.');
  try {
    await api('/api/connections/key', { name, key: String(f.get('key') || '') });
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
    await api('/api/workspaces', {
      name: String(f.get('name') || '').trim(),
      path: String(f.get('path') || '').trim(),
      create: f.get('create') === 'on',
    });
    ev.target.reset();
    await loadSettings();
    showError('');
  } catch (e) { showError(e); }
});

$('#ws-pick').addEventListener('click', async () => {
  try {
    const r = await api('/api/workspaces/pick', {});
    const form = $('#f-ws').elements;
    form.path.value = r.path;
    if (!form.name.value) {
      const base = r.path.split(/[\\/]/).filter(Boolean).pop() || '';
      form.name.value = base.toLowerCase().replace(/[^a-z0-9_-]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 48);
    }
  } catch (e) { showError(e); }
});

$('#f-settings').addEventListener('submit', async ev => {
  ev.preventDefault();
  const f = new FormData(ev.target);
  try {
    await api('/api/settings/save', {
      addr: String(f.get('addr') || '').trim(),
      active: f.get('active') || '',
      exec: f.get('exec') === 'on',
    });
    await loadSettings();
    showError('');
  } catch (e) { showError(e); }
});

$('#ov-start').addEventListener('click', () => {
  const name = $('#ov-pick').value;
  if (!name) return showError('Chưa có kết nối nào. Tạo ở tab Kết nối.');
  startConn(name, $('#ov-ws-pick').value);
});
$('#ov-stop').addEventListener('click', async () => {
  try { await api('/api/stop', {}); renderStatus(await api('/api/status')); } catch (e) { showError(e); }
});
$('#ov-restart').addEventListener('click', async () => {
  try { await api('/api/restart', {}); renderStatus(await api('/api/status')); } catch (e) { showError(e); }
});
$('#ov-reconnect').addEventListener('click', async ev => {
  ev.target.disabled = true;
  ev.target.textContent = 'Đang kiểm tra…';
  try {
    const st = await api('/api/reconnect', {});
    renderStatus(st);
    showError(st.state === 'running' ? '' : 'Tunnel chưa sẵn sàng: ' + (st.detail || st.tunnel || 'không rõ'));
  } catch (e) { showError(e); } finally {
    ev.target.disabled = false;
    ev.target.textContent = 'Kết nối lại & kiểm tra';
  }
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
      logs = d.logs || [];
      if ($('#page-logs').classList.contains('on')) renderLogs();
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
      showError('Lần chạy đầu: làm theo hướng dẫn ở tab Tổng quan — workspace, kết nối, rồi Runtime API key.');
    }
  } catch (e) {
    showError(e);
  }
})();

'use strict';
// cwl dashboard. Talks only to this origin; the session cookie is HttpOnly, so
// no script ever holds a credential.
let csrf = '';
let settings = { connections: [], workspaces: [], dashboard: {}, active_connection: '' };
let keys = {};
let lastApprovals = '';
let logs = [];
const firstSeen = new Map(); // approval id -> {expires at ms}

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
const errText = e => String((e && e.message) || e);

async function api(path, body) {
  const opt = { method: 'GET', headers: {} };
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
  box.textContent = err ? errText(err) : '';
  box.classList.toggle('hidden', !err);
}

function go(page) {
  const b = $$('#nav button').find(x => x.dataset.page === page);
  if (b) b.click();
}
for (const b of $$('#nav button')) {
  b.addEventListener('click', () => {
    $$('#nav button').forEach(x => x.classList.toggle('on', x === b));
    $$('.page').forEach(p => p.classList.toggle('on', p.id === 'page-' + b.dataset.page));
    if (b.dataset.page === 'tools') loadTools();
    if (b.dataset.page === 'diagnostics') loadDiagnostics();
    if (b.dataset.page === 'settings') loadSettings();
    if (b.dataset.page === 'logs') renderLogs();
    if (b.dataset.page === 'provider') loadProvider();
    if (b.dataset.page === 'codex') loadCodex();
  });
}
for (const b of $$('[data-goto]')) b.addEventListener('click', () => go(b.dataset.goto));

function fmtUp(s) {
  if (!s) return '—';
  const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60);
  return (h ? h + ' giờ ' : '') + m + ' phút';
}

function renderStatus(st) {
  const pill = $('#pill');
  const label = { stopped: 'đã dừng', starting: 'đang khởi động', running: 'sẵn sàng', failed: 'lỗi' }[st.state] || st.state;
  pill.textContent = label;
  pill.className = 'pill ' + st.state;
  $('#ov-state').textContent = label;
  $('#ov-conn').textContent = st.connection || '—';
  $('#ov-ws').textContent = st.workspace || '—';
  $('#ov-tun').textContent = st.tunnel || '—';
  $('#ov-mcp').textContent = st.mcp_url || '—';
  $('#ov-up').textContent = fmtUp(st.uptime_s);
  $('#ov-detail').textContent = st.detail || '';
  if (st.error) showError(st.error);
  const pick = $('#ov-pick');
  if (st.connection) pick.value = st.connection;
  $('#ov-start').disabled = st.state !== 'stopped' && st.state !== 'failed';
  $('#ov-stop').disabled = st.state === 'stopped';
  $('#ov-restart').disabled = st.state === 'stopped';
  $('#ov-reconnect').disabled = st.state === 'stopped';
}

function renderApprovals(list) {
  list = list || [];
  $('#ov-pend').textContent = String(list.length);
  const badge = $('#nav-pend');
  badge.textContent = String(list.length);
  badge.classList.toggle('hidden', !list.length);
  const key = JSON.stringify(list);
  if (key === lastApprovals) return;
  lastApprovals = key;
  const now = Date.now();
  const ids = new Set(list.map(r => r.ID));
  for (const id of [...firstSeen.keys()]) if (!ids.has(id)) firstSeen.delete(id);
  for (const host of [$('#approvals'), $('#ov-approvals')]) {
    host.replaceChildren();
    if (!list.length) {
      if (host.id === 'approvals') host.append(el('p', { class: 'hint' }, 'Không có yêu cầu nào đang chờ.'));
      continue;
    }
    for (const req of list) {
      if (!firstSeen.has(req.ID)) firstSeen.set(req.ID, now + (req.TTL || 0) / 1e6);
      const left = Math.max(0, Math.round((firstSeen.get(req.ID) - Date.now()) / 1000));
      const high = /^high/i.test(req.Risk || '');
      const box = el('div', { class: 'req' },
        el('h3', {}, req.Tool, ' ', el('span', { class: 'tag' + (high ? ' high' : '') }, req.Risk || '')),
        el('dl', {},
          el('dt', {}, 'Workspace'), el('dd', { class: 'mono' }, req.Workspace || ''),
          el('dt', {}, 'Đối tượng'), el('dd', { class: 'mono' }, req.Detail || ''),
          el('dt', {}, 'Mã'), el('dd', { class: 'mono' }, req.ID),
          el('dt', {}, 'Còn lại'), el('dd', {}, left + ' giây'),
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
  if (!approve && !confirm('Từ chối yêu cầu này?')) return;
  try {
    await api('/api/approvals/decide', { id, approve });
    lastApprovals = '';
    renderStatus(await api('/api/status'));
    renderApprovals(await api('/api/approvals'));
  } catch (e) { showError(e); lastApprovals = ''; }
}

function renderSettings(data) {
  // The server omits empty lists (omitempty), so every consumer needs the
  // shape this file assumes rather than the absence of a key.
  settings = Object.assign({ connections: [], workspaces: [], dashboard: {}, active_connection: '' }, data.settings || {});
  keys = data.keys || {};
  $('#settings-path').textContent = data.path || '';
  const addr = $('#f-settings [name=addr]');
  if (addr) addr.value = (settings.dashboard || {}).addr || '';
  const exec = $('#f-settings [name=exec]');
  if (exec) exec.checked = !!(settings.dashboard || {}).exec;
  const missing = [];
  if (!(settings.workspaces || []).length) missing.push('workspace');
  if (!(settings.connections || []).length) missing.push('kết nối');
  else if (!Object.values(keys).some(Boolean)) missing.push('Runtime API key');
  const wiz = $('#wizard');
  wiz.classList.toggle('hidden', !missing.length);
  if (missing.length) {
    wiz.querySelector('li').textContent = 'Còn thiếu: ' + missing.join(', ') + '. Làm theo thứ tự dưới đây.';
  }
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
  const formSel = $('#f-conn [name=workspace]');
  if (formSel) {
    const keep = formSel.value;
    formSel.replaceChildren();
    for (const w of settings.workspaces || []) formSel.append(el('option', { value: w.name }, w.name + ' — ' + w.path));
    if (keep) formSel.value = keep;
  }
  const wsPick = $('#ov-ws-pick');
  wsPick.replaceChildren();
  for (const w of settings.workspaces || []) wsPick.append(el('option', { value: w.name }, w.name + ' — ' + w.path));
}

function editConn(name) {
  const c = (settings.connections || []).find(x => x.name === name);
  if (!c) return;
  const f = $('#f-conn').elements;
  f.name.value = c.name;
  f.tunnel_id.value = c.tunnel_id;
  f.workspace.value = c.workspace || '';
  f.addr.value = c.addr || '127.0.0.1:8765';
  f.health.value = c.health_addr || '127.0.0.1:8790';
  f.allow_write.checked = !!c.allow_write;
  f.allow_exec.checked = !!c.allow_exec;
  f.tunnel_id.focus();
}

function renderConnectionTable() {
  const body = $('#t-conn tbody');
  body.replaceChildren();
  if (!(settings.connections || []).length) {
    body.append(el('tr', {}, el('td', { colspan: '6', class: 'hint' }, 'Chưa có kết nối nào.')));
    return;
  }
  for (const c of settings.connections) {
    const perms = [c.allow_write ? 'ghi' : '', c.allow_exec ? 'lệnh' : ''].filter(Boolean).join(', ') || 'chỉ đọc';
    body.append(el('tr', {},
      el('td', {}, c.name),
      el('td', { class: 'mono' }, c.tunnel_id),
      el('td', {}, c.workspace || '—'),
      el('td', {}, perms),
      el('td', {}, keys[c.name] ? 'đã lưu' : '—'),
      el('td', { class: 'actions' },
        el('button', { class: 'small', onclick: () => startConn(c.name) }, 'Bắt đầu'),
        el('button', { class: 'small', onclick: () => editConn(c.name) }, 'Sửa'),
        el('button', { class: 'small danger', onclick: () => delConn(c.name) }, 'Xoá')),
    ));
  }
}

function renderWorkspaceTable() {
  const body = $('#t-ws tbody');
  body.replaceChildren();
  if (!(settings.workspaces || []).length) {
    body.append(el('tr', {}, el('td', { colspan: '3', class: 'hint' }, 'Chưa có workspace nào.')));
    return;
  }
  for (const w of settings.workspaces) {
    body.append(el('tr', {},
      el('td', {}, w.name),
      el('td', { class: 'mono' }, w.path),
      el('td', { class: 'actions' },
        el('button', { class: 'small', onclick: () => { const f = $('#f-ws').elements; f.name.value = w.name; f.path.value = w.path; f.path.focus(); } }, 'Sửa'),
        el('button', { class: 'small danger', onclick: () => delWs(w.name) }, 'Xoá')),
    ));
  }
}

async function startConn(name, ws) {
  try {
    await api('/api/start', ws ? { name, workspace: ws } : { name });
    renderStatus(await api('/api/status'));
    if (!ws) go('overview');
  } catch (e) { showError(e); }
}
async function delConn(name) {
  if (!confirm('Xoá kết nối ' + name + ' và key đã lưu?')) return;
  try { await api('/api/connections/delete', { name }); await loadSettings(); } catch (e) { showError(e); }
}
async function delWs(name) {
  if (!confirm('Xoá workspace ' + name + '? Tệp dự án không bị xoá.')) return;
  try { await api('/api/workspaces/delete', { name }); await loadSettings(); } catch (e) { showError(e); }
}

async function loadSettings() {
  try { renderSettings(await api('/api/settings')); } catch (e) { showError(e); }
}

let toolList = [];
async function loadTools() {
  const tbody = $('#t-tools tbody');
  tbody.replaceChildren(el('tr', {}, el('td', { colspan: '3', class: 'hint' }, 'Đang đọc registry…')));
  try {
    toolList = await api('/api/tools');
    const readOnly = toolList.filter(t => t.ReadOnly).length;
    $('#tools-hint').textContent = toolList.length + ' tool (' + readOnly + ' chỉ đọc) — đọc từ một phiên MCP thật.';
    paintTools();
  } catch (e) {
    tbody.replaceChildren(el('tr', {}, el('td', { colspan: '3', class: 'err' }, errText(e))));
  }
}
function paintTools() {
  const q = $('#tools-filter').value.toLowerCase();
  const tbody = $('#t-tools tbody');
  tbody.replaceChildren();
  for (const t of toolList.filter(t => t.Name.toLowerCase().includes(q))) {
    tbody.append(el('tr', {},
      el('td', { class: 'mono' }, t.Name),
      el('td', {}, t.ReadOnly ? 'đọc' : 'ghi/lệnh'),
      el('td', {}, t.Description || '')));
  }
}
$('#tools-filter').addEventListener('input', paintTools);

async function loadDiagnostics() {
  try {
    const d = await api('/api/diagnostics');
    $('#diag').textContent = JSON.stringify(d, null, 2);
  } catch (e) { $('#diag').textContent = errText(e); }
}

// logs
function renderLogs() {
  const q = $('#log-q').value.toLowerCase();
  const level = $('#log-level').value;
  const match = line => {
    if (q && !line.toLowerCase().includes(q)) return false;
    if (level === 'err' && !/\b(err|error|fail|failed|denied|expired)\b/i.test(line)) return false;
    if (level === 'tunnel' && !/tunnel/i.test(line)) return false;
    if (level === 'approval' && !/approval|duyệt/i.test(line)) return false;
    if (level === 'start' && !/start|stop|connection/i.test(line)) return false;
    return true;
  };
  const pre = $('#logs');
  pre.textContent = logs.filter(match).join('\n') || 'Chưa có dòng log nào.';
  pre.scrollTop = pre.scrollHeight;
}
$('#log-q').addEventListener('input', renderLogs);
$('#log-level').addEventListener('change', renderLogs);
$('#log-copy').addEventListener('click', async () => {
  try { await navigator.clipboard.writeText($('#logs').textContent); } catch (e) { showError(e); }
});
$('#log-export').addEventListener('click', () => {
  const blob = new Blob([$('#logs').textContent + '\n'], { type: 'text/plain' });
  const a = el('a', { href: URL.createObjectURL(blob), download: 'cwl-logs.txt' });
  document.body.append(a); a.click(); a.remove();
  setTimeout(() => URL.revokeObjectURL(a.href), 5000);
});

// forms
$('#f-conn').addEventListener('submit', async ev => {
  ev.preventDefault();
  const f = new FormData(ev.target);
  try {
    await api('/api/connections', {
      name: String(f.get('name') || '').trim(),
      tunnel_id: String(f.get('tunnel_id') || '').trim(),
      workspace: f.get('workspace'),
      addr: String(f.get('addr') || '').trim(),
      health_addr: String(f.get('health') || '').trim(),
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
  const name = f.get('name');
  if (!name) return showError('Chọn một kết nối trước khi lưu key.');
  try {
    await api('/api/connections/key', { name, key: String(f.get('key') || '') });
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
    await api('/api/workspaces', {
      name: String(f.get('name') || '').trim(),
      path: String(f.get('path') || '').trim(),
      create: f.get('create') === 'on',
    });
    ev.target.reset();
    await loadSettings();
    showError('');
  } catch (e) { showError(e); }
});

$('#ws-pick').addEventListener('click', async () => {
  try {
    const r = await api('/api/workspaces/pick', {});
    const form = $('#f-ws').elements;
    form.path.value = r.path;
    if (!form.name.value) {
      const base = r.path.split(/[\\/]/).filter(Boolean).pop() || '';
      form.name.value = base.toLowerCase().replace(/[^a-z0-9_-]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 48);
    }
  } catch (e) { showError(e); }
});

$('#f-settings').addEventListener('submit', async ev => {
  ev.preventDefault();
  const f = new FormData(ev.target);
  try {
    await api('/api/settings/save', {
      addr: String(f.get('addr') || '').trim(),
      active: f.get('active') || '',
      exec: f.get('exec') === 'on',
    });
    await loadSettings();
    showError('');
  } catch (e) { showError(e); }
});

$('#ov-start').addEventListener('click', () => {
  const name = $('#ov-pick').value;
  if (!name) return showError('Chưa có kết nối nào. Tạo ở tab Kết nối.');
  startConn(name, $('#ov-ws-pick').value);
});
$('#ov-stop').addEventListener('click', async () => {
  try { await api('/api/stop', {}); renderStatus(await api('/api/status')); } catch (e) { showError(e); }
});
$('#ov-restart').addEventListener('click', async () => {
  try { await api('/api/restart', {}); renderStatus(await api('/api/status')); } catch (e) { showError(e); }
});
$('#ov-reconnect').addEventListener('click', async ev => {
  ev.target.disabled = true;
  ev.target.textContent = 'Đang kiểm tra…';
  try {
    const st = await api('/api/reconnect', {});
    renderStatus(st);
    showError(st.state === 'running' ? '' : 'Tunnel chưa sẵn sàng: ' + (st.detail || st.tunnel || 'không rõ'));
  } catch (e) { showError(e); } finally {
    ev.target.disabled = false;
    ev.target.textContent = 'Kết nối lại & kiểm tra';
  }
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
      logs = d.logs || [];
      if ($('#page-logs').classList.contains('on')) renderLogs();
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
    loadProvider();
    if (s.first_run) {
      showError('Lần chạy đầu: làm theo hướng dẫn ở tab Tổng quan — workspace, kết nối, rồi Runtime API key.');
    }
  } catch (e) {
    showError(e);
  }
})();

// ---- model provider -------------------------------------------------------
let providerState = null;

async function loadProvider() {
  try {
    const r = await api('/api/provider');
    providerState = r.provider;
    renderProvider(r);
  } catch (e) { providerErr(e); }
}

function providerErr(e) {
  const box = $('#pv-error');
  const msg = e ? (e.message || String(e)) : '';
  box.textContent = msg;
  box.classList.toggle('hidden', !msg);
}

function renderProvider(r) {
  const p = r.provider;
  const label = { stopped: 'đã dừng', running: 'sẵn sàng', failed: 'lỗi' }[p.state] || p.state;
  $('#pv-url').textContent = p.base_url || '—';
  $('#pv-state').textContent = label;
  $('#pv-backend').textContent = p.catalog.backend || 'chưa có';
  $('#pv-count').textContent = String((p.catalog.entries || []).length);
  $('#pv-token').textContent = p.token_set ? 'đã lưu (keystore)' : 'chưa có';
  $('#cx-bin').textContent = p.codex.bin || 'không tìm thấy';
  $('#cx-ver').textContent = p.codex.version || '—';
  $('#cx-state').textContent = p.codex.installed ? 'đã cài' : 'chưa cài';
  $('#cx-profile').textContent = r.profile || '';
  const err = p.error || p.catalog.error || '';
  providerErr(err ? new Error(err) : null);
  const tb = $('#t-models tbody');
  tb.replaceChildren();
  for (const m of p.catalog.entries || []) {
    tb.append(el('tr', {},
      el('td', { class: 'mono' }, m.slug),
      el('td', { class: 'mono' }, m.model),
      el('td', {}, m.backend),
      el('td', {}, String(m.context || '—')),
      el('td', {}, m.vision ? 'có' : 'không')));
  }
  const sel = $('#pv-default');
  const cur = (providerState && providerState.catalog && providerState.catalog.backend) ? sel.value : '';
  sel.replaceChildren(el('option', { value: '' }, '— model đầu tiên —'));
  for (const m of p.catalog.entries || []) sel.append(el('option', { value: m.model }, m.model));
  if (cur) sel.value = cur;
}

$('#pv-start').addEventListener('click', async () => {
  try { await api('/api/provider/start', {}); await loadProvider(); providerErr(null); } catch (e) { providerErr(e); }
});
$('#pv-stop').addEventListener('click', async () => {
  try { await api('/api/provider/stop', {}); await loadProvider(); } catch (e) { providerErr(e); }
});
$('#pv-refresh').addEventListener('click', async () => {
  try { await api('/api/provider/catalog', {}); await loadProvider(); providerErr(null); } catch (e) { providerErr(e); }
});
$('#pv-rotate').addEventListener('click', async () => {
  if (!confirm('Đổi bearer sẽ làm mọi phiên Codex đang chạy mất quyền; khởi động lại Codex sau khi đổi. Tiếp tục?')) return;
  try { await api('/api/provider/token', {}); await loadProvider(); } catch (e) { providerErr(e); }
});
$('#pv-test').addEventListener('click', async ev => {
  ev.target.disabled = true;
  try {
    const r = await api('/api/provider/test', {});
    $('#pv-test-out').textContent =
      `không bearer → HTTP ${r.unauthenticated ?? '?'} · có bearer → HTTP ${r.authenticated ?? '?'} · ${r.ok ? 'OK' : (r.error || 'chưa sẵn sàng')}`;
  } catch (e) { $('#pv-test-out').textContent = errText(e); } finally { ev.target.disabled = false; }
});
$('#f-provider').addEventListener('submit', async ev => {
  ev.preventDefault();
  const f = new FormData(ev.target);
  try {
    await api('/api/provider/save', {
      addr: String(f.get('addr') || '').trim(),
      backend: f.get('backend') || '',
      default: f.get('default') || '',
      timeout_s: Number(f.get('timeout_s') || 300),
    });
    await loadProvider();
    providerErr(null);
  } catch (e) { providerErr(e); }
});

// ---- codex integration ----------------------------------------------------
async function loadCodex() {
  try {
    const r = await api('/api/codex');
    $('#cx-bin').textContent = r.codex.bin || 'không tìm thấy';
    $('#cx-ver').textContent = r.codex.version || '—';
    $('#cx-state').textContent = r.codex.installed ? 'đã cài' : 'chưa cài';
    $('#cx-profile').textContent = r.profile_text || '';
    $('#cx-out').textContent = r.codex.error || '';
  } catch (e) { $('#cx-out').textContent = errText(e); }
}
$('#cx-install').addEventListener('click', async () => {
  $('#cx-out').textContent = 'đang cài…';
  try { const r = await api('/api/codex/install', {}); $('#cx-out').textContent = 'đã ghi ' + r.codex.profile; await loadCodex(); }
  catch (e) { $('#cx-out').textContent = errText(e); await loadCodex(); }
});
$('#cx-remove').addEventListener('click', async () => {
  if (!confirm('Xoá profile cwl khỏi Codex? Việc này không ảnh hưởng cấu hình khác.')) return;
  try { await api('/api/codex/remove', {}); $('#cx-out').textContent = 'đã xoá profile cwl'; await loadCodex(); }
  catch (e) { $('#cx-out').textContent = errText(e); await loadCodex(); }
});
$('#cx-launch').addEventListener('click', async () => {
  try {
    const ws = $('#ov-ws-pick') && $('#ov-ws-pick').value;
    const r = await api('/api/codex/launch', { workspace: ws || '' });
    $('#cx-out').textContent = 'đã chạy: ' + r.command;
  } catch (e) { $('#cx-out').textContent = errText(e); }
});
