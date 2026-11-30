'use strict';
// cwl dashboard. Talks only to this origin; the session cookie is HttpOnly, so
// no script ever holds a credential. Three pages: overview, settings, logs.

let csrf = '';
let settings = { connections: [], workspaces: [], dashboard: {}, active_connection: '' };
let lastProvider = null;
let firstRun = false;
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
for (const b of $$('#nav button[data-page]')) {
  b.addEventListener('click', () => {
    $$('#nav button').forEach(x => x.classList.toggle('on', x === b));
    $$('.page').forEach(p => p.classList.toggle('on', p.id === 'page-' + b.dataset.page));
    if (b.dataset.page === 'settings') loadSettings();
    if (b.dataset.page === 'logs') renderLogs();
    const url = new URL(location.href);
    url.searchParams.set('page', b.dataset.page);
    history.replaceState(null, '', url);
  });
}
for (const b of $$('[data-goto]')) b.addEventListener('click', () => go(b.dataset.goto));

// theme: system default, remembered choice
(function theme() {
  const saved = localStorage.getItem('cwl-theme');
  if (saved) document.documentElement.dataset.theme = saved;
  $('#theme').addEventListener('click', () => {
    const cur = document.documentElement.dataset.theme ||
      (matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light');
    const next = cur === 'dark' ? 'light' : 'dark';
    document.documentElement.dataset.theme = next;
    localStorage.setItem('cwl-theme', next);
  });
})();

function fmtUp(s) {
  if (!s) return '—';
  const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60);
  return (h ? h + ' giờ ' : '') + m + ' phút';
}
const yes = b => (b ? 'sẵn sàng' : 'chưa');
const policyLabel = p => ({
  'read-only': 'Chỉ đọc', manual: 'Duyệt từng lần', autonomous: 'Tự chạy trong thư mục tin cậy',
}[p] || 'chưa đặt');

// renderStatus paints the runtime half from the connection manager.
function renderStatus(st) {
  const label = { stopped: 'đã dừng', starting: 'đang khởi động', running: 'sẵn sàng', failed: 'lỗi' }[st.state] || st.state;
  $('#pill').textContent = label;
  $('#pill').className = 'pill ' + st.state;
  $('#ov-runtime').textContent = label;
  $('#ov-tunnel').textContent = st.tunnel ? st.tunnel : 'không dùng';
  $('#ov-detail').textContent = st.error || st.detail || '';
  $('#ov-stop').disabled = st.state === 'stopped';
}

// renderOverview is the whole truth in one place: what answers, what does not.
function renderOverview(p) {
  const running = p.running === true;
  $('#ov-provider').textContent = running ? 'đang chạy ' + p.base_url : 'chưa chạy';
  // What answers the Web half is an event when a conversation subscribed once,
  // and a paste only when nothing did. Printing "manual" over an active
  // subscription is the dashboard lying about the product's main route.
  const ev = p.events || {};
  $('#ov-web').textContent = ev.active
    ? 'MCP Events · ' + (ev.subscriptions || []).length + ' đăng ký tự động'
    : 'chưa đăng ký — bàn giao thủ công (cwl events show)';
  $('#ov-codex').textContent = p.codex && p.codex.bin
    ? (p.codex.version || 'đã cài') + (p.codex.installed ? ' · profile OK' : ' · thiếu profile')
    : 'chưa tìm thấy Codex';
  $('#ov-launcher').textContent = p.launcher && p.launcher.installed ? 'codex · ' + p.launcher.dir : 'chưa cài — mở Cài đặt';
  $('#ov-models').textContent = (p.catalog && p.catalog.entries ? p.catalog.entries.length : 0) + ' model cwl';
  $('#ov-policy').textContent = policyLabel(p.policy);
  $('#ov-provider-start').disabled = running;
  // Sessions and tasks are different numbers. The card used to print the task
  // count under a "sessions" label, which is why the overview claimed sessions
  // while the table below it was empty.
  $('#ov-sessions').textContent = String(sessionDirs(p).length);
  $('#ov-tasks').textContent = String((p.tasks || []).length);
  renderRoots(p.roots || []);
  renderSessions(p);
  renderTasks(p);
  if (firstRun) renderWizard(p);
}

// sessionDirs is the Codex session table. A provider running in this process
// reports its own sessions in `tasks`; one running in another process reports
// them in `live.sessions`. Reading only the second shape is why this process
// showed "sessions" with an empty table.
function sessionDirs(p) {
  const live = (p.live && p.live.sessions) || {};
  const ids = new Set(Object.keys(live));
  const dirs = Object.assign({}, live);
  for (const t of p.tasks || []) {
    if (t.session) { ids.add(t.session); dirs[t.session] = dirs[t.session] || t.workspace || ''; }
  }
  return [...ids].map(id => ({ id, dir: dirs[id] }));
}

function renderSessions(p) {
  const tb = $('#t-sessions tbody');
  tb.replaceChildren();
  const rows = sessionDirs(p);
  const tasks = p.tasks || [];
  if (!rows.length) {
    tb.append(el('tr', {}, el('td', { colspan: '3', class: 'hint' }, 'Chưa có phiên Codex nào kết nối. Mở dự án, gõ codex.')));
    return;
  }
  for (const { id, dir } of rows) {
    const t = tasks.find(x => x.session === id);
    tb.append(el('tr', {},
      el('td', { class: 'mono' }, id.slice(0, 8) + '…'),
      el('td', { class: 'mono' }, dir || '—'),
      el('td', {}, t ? (t.phase || t.state) : '—')));
  }
}

function renderTasks(p) {
  const tb = $('#t-tasks tbody');
  tb.replaceChildren();
  const tasks = (p.tasks || []).filter(t => t.state !== 'done' && t.state !== 'delivered' && t.state !== 'failed');
  if (!tasks.length) {
    tb.append(el('tr', {}, el('td', { colspan: '4', class: 'hint' }, 'Không có lượt nào đang chờ.')));
    return;
  }
  for (const t of tasks) {
    tb.append(el('tr', {},
      el('td', { class: 'mono', title: t.id }, t.id.slice(0, 14) + '…'),
      el('td', {}, (t.phase || t.state) + ' · ' + String(t.step)),
      el('td', { class: 'mono' }, (t.session || '').slice(0, 8)),
      el('td', {},
        el('button', { onclick: () => claimTask(t.id) }, 'Nhận'),
        ' ',
        el('button', { class: 'danger', onclick: () => cancelTask(t.id) }, 'Huỷ'))));
  }
}

async function claimTask(id) {
  try {
    const out = await api('/api/provider/task/claim', { id });
    const box = $('#pv-claim');
    box.textContent = (out && out.prompt) || JSON.stringify(out, null, 2);
    box.classList.remove('hidden');
    box.scrollIntoView({ block: 'nearest' });
    navigator.clipboard && navigator.clipboard.writeText(box.textContent).catch(() => {});
  } catch (e) { showError(e); }
}

async function cancelTask(id) {
  try { await api('/api/provider/task/cancel', { id, reason: 'huỷ từ dashboard' }); await refreshProvider(); }
  catch (e) { showError(e); }
}

async function refreshProvider() {
  try {
    const p = await api('/api/provider');
    lastProvider = p.provider || {};
    renderOverview(lastProvider);
    return lastProvider;
  } catch (e) { showError(e); return null; }
}

function renderWizard(p) {
  const steps = [];
  steps.push((p.codex && p.codex.bin && p.codex.installed ? '✓' : '•') + ' Tích hợp Codex: profile, model catalog, lệnh codex');
  steps.push((p.launcher && p.launcher.installed ? '✓' : '•') + ' Lệnh toàn cục codex trên PATH người dùng');
  steps.push((p.roots && p.roots.length ? '✓' : '•') + ' Thư mục tin cậy cho dự án (một lần, dùng cho cả cây)');
  steps.push((p.policy && p.policy !== 'read-only' ? '✓' : '•') + ' Chính sách thực thi: ' + policyLabel(p.policy));
  const ol = $('#wiz-steps');
  ol.replaceChildren(...steps.map(s => el('li', {}, s)));
  $('#wizard').classList.remove('hidden');
}

$('#wiz-install').addEventListener('click', async () => {
  const out = $('#wiz-out');
  out.textContent = 'đang cài đặt…';
  try {
    await api('/api/install', {});
    await boot();
    out.textContent = 'Xong. Mở CMD/PowerShell mới trong thư mục dự án và gõ: codex';
  } catch (e) { out.textContent = errText(e); }
});
$('#wiz-root').addEventListener('click', () => { go('settings'); $('#root-pick').click(); });

// ---- status stream ----
const es = new EventSource('/api/stream');
es.addEventListener('status', ev => {
  try { renderStatus(JSON.parse(ev.data)); } catch { /* one malformed frame */ }
});
es.addEventListener('provider', ev => {
  try { lastProvider = JSON.parse(ev.data); renderOverview(lastProvider); } catch { /* ignore */ }
});

// ---- overview buttons ----
$('#ov-provider-start').addEventListener('click', async () => {
  try { await api('/api/provider/start', {}); await refreshProvider(); } catch (e) { showError(e); }
});
$('#ov-stop-all').addEventListener('click', async () => {
  try {
    await api('/api/provider/stop', {});
    await api('/api/stop', {});
    await refreshProvider();
  } catch (e) { showError(e); }
});
$('#ov-launch').addEventListener('click', async () => {
  try {
    const r = await api('/api/codex/launch', {});
    showError(null);
    $('#ov-detail').textContent = 'Đã mở: ' + (r.command || 'codex');
  } catch (e) { showError(e); }
});
$('#ov-start').addEventListener('click', async () => {
  try { await api('/api/start', { name: settings.active_connection || firstConn(), workspace: '' }); }
  catch (e) { showError(e); }
});
$('#ov-stop').addEventListener('click', async () => {
  try { await api('/api/stop', {}); } catch (e) { showError(e); }
});
$('#ov-reconnect').addEventListener('click', async () => {
  try { await api('/api/reconnect', {}); } catch (e) { showError(e); }
});
const firstConn = () => (settings.connections[0] || {}).name || '';

// ---- settings ----
async function loadSettings() {
  try {
    const info = await api('/api/settings');
    settings = info.settings || settings;
    $('#settings-path').textContent = info.path || '';
    fillSettingsForms();
    await Promise.all([refreshProvider(), loadCodex(), loadDiagnostics(), loadConnections()]);
  } catch (e) { showError(e); }
}

function fillSettingsForms() {
  const f = $('#f-settings');
  f.addr.value = settings.dashboard.addr || '127.0.0.1:8788';
  f.exec.checked = !!settings.dashboard.allow_client_exec;
  const p = lastProvider || {};
  $('#f-provider').addr.value = p.addr || '';
  $('#f-provider').timeout_s.value = (settings.provider && settings.provider.timeout_s) || 900;
  $('#f-provider').harness.checked = !!(settings.provider && settings.provider.harness);
  const pol = document.querySelector(`#f-policy input[value="${p.policy || 'read-only'}"]`);
  if (pol) pol.checked = true;
  renderRoots(p.roots || []);
  $('#key-name').replaceChildren(...(settings.connections || []).map(c => el('option', { value: c.name }, c.name)));
}

function renderRoots(roots) {
  const tb = $('#t-roots tbody');
  tb.replaceChildren();
  if (!roots.length) {
    tb.append(el('tr', {}, el('td', { colspan: '2', class: 'hint' }, 'Chưa có thư mục tin cậy; harness sẽ không chạy tool nào.')));
    return;
  }
  for (const r of roots) {
    tb.append(el('tr', {},
      el('td', { class: 'mono' }, r),
      el('td', {}, el('button', { class: 'danger', onclick: () => removeRoot(r) }, 'Bỏ'))));
  }
}

async function loadConnections() {
  const tb = $('#t-conn tbody');
  tb.replaceChildren();
  for (const c of settings.connections || []) {
    tb.append(el('tr', {},
      el('td', { class: 'mono' }, c.name),
      el('td', { class: 'mono' }, c.tunnel_id),
      el('td', {}, c.has_key ? 'đã lưu' : '—'),
      el('td', {}, el('button', { class: 'danger', onclick: () => deleteConn(c.name) }, 'Xoá'))));
  }
}

async function deleteConn(name) {
  try { await api('/api/connections/delete', { name }); await loadSettings(); } catch (e) { showError(e); }
}

async function removeRoot(path) {
  try { await api('/api/roots/remove', { path }); await refreshProvider(); renderRoots((lastProvider && lastProvider.roots) || []); }
  catch (e) { showError(e); }
}

$('#f-policy').addEventListener('submit', async ev => {
  ev.preventDefault();
  const f = new FormData(ev.target);
  try {
    await api('/api/policy', { policy: String(f.get('policy') || 'read-only') });
    await refreshProvider();
  } catch (e) { showError(e); }
});

$('#f-provider').addEventListener('submit', async ev => {
  ev.preventDefault();
  const f = new FormData(ev.target);
  const cur = (settings.provider) || {};
  try {
    await api('/api/provider/save', {
      addr: String(f.get('addr') || '').trim(),
      timeout_s: Number(f.get('timeout_s') || 900),
      harness: f.get('harness') === 'on',
      policy: (lastProvider && lastProvider.policy) || cur.policy || 'read-only',
      roots: (lastProvider && lastProvider.roots) || cur.trusted_roots || [],
      autostart: !!cur.autostart, codex_global: !!cur.codex_global,
    });
    await loadSettings();
  } catch (e) { showError(e); }
});

$('#f-settings').addEventListener('submit', async ev => {
  ev.preventDefault();
  const f = new FormData(ev.target);
  try {
    await api('/api/settings/save', {
      addr: String(f.get('addr') || '').trim(),
      active: settings.active_connection || '',
      exec: f.get('exec') === 'on',
    });
    await loadSettings();
  } catch (e) { showError(e); }
});

$('#f-conn').addEventListener('submit', async ev => {
  ev.preventDefault();
  const f = new FormData(ev.target);
  try {
    await api('/api/connections', {
      name: String(f.get('name') || '').trim(),
      tunnel_id: String(f.get('tunnel_id') || '').trim(),
      workspace: '',
      addr: String(f.get('addr') || '').trim(),
      health: String(f.get('health') || '').trim(),
      allow_write: true, allow_exec: true,
    });
    await loadSettings();
  } catch (e) { showError(e); }
});

$('#f-key').addEventListener('submit', async ev => {
  ev.preventDefault();
  const f = new FormData(ev.target);
  try {
    await api('/api/connections/key', { name: String(f.get('name') || ''), key: String(f.get('key') || '') });
    ev.target.reset();
    await loadSettings();
  } catch (e) { showError(e); }
});
$('#key-del').addEventListener('click', async () => {
  const name = $('#key-name').value;
  try { await api('/api/connections/key', { name, key: '' }); await loadSettings(); } catch (e) { showError(e); }
});

$('#root-add').addEventListener('click', async () => {
  const path = $('#root-path').value.trim();
  if (!path) return;
  try {
    await api('/api/roots/add', { path });
    $('#root-path').value = '';
    await refreshProvider();
    renderRoots((lastProvider && lastProvider.roots) || []);
  } catch (e) { showError(e); }
});
$('#root-pick').addEventListener('click', async () => {
  try {
    const r = await api('/api/workspaces/pick', {});
    if (r && r.path) {
      await api('/api/roots/add', { path: r.path });
      await refreshProvider();
      renderRoots((lastProvider && lastProvider.roots) || []);
    }
  } catch (e) { showError(e); }
});

async function loadCodex() {
  try {
    const r = await api('/api/codex');
    const c = r.codex || {};
    $('#cx-bin').textContent = c.bin || 'chưa tìm thấy';
    $('#cx-ver').textContent = c.version || '—';
    const p = lastProvider || {};
    $('#cx-state').textContent = p.launcher && p.launcher.installed ? 'đã cài · ' + p.launcher.dir : 'chưa cài';
  } catch (e) { showError(e); }
}

$('#cx-install').addEventListener('click', async () => {
  try { await api('/api/install', {}); await loadSettings(); } catch (e) { showError(e); }
});
$('#cx-remove').addEventListener('click', async () => {
  try { await api('/api/codex/remove', {}); await loadSettings(); } catch (e) { showError(e); }
});
$('#cx-diagnose').addEventListener('click', async () => {
  const box = $('#cx-diag');
  box.textContent = 'đang hỏi Codex…';
  box.classList.remove('hidden');
  try { const r = await api('/api/codex/diagnose'); box.textContent = JSON.stringify(r, null, 2); }
  catch (e) { box.textContent = errText(e); }
});
$('#pv-rotate').addEventListener('click', async () => {
  try { await api('/api/provider/token', {}); showError(null); $('#ov-detail').textContent = 'Đã đổi bearer; khởi động lại Codex.'; }
  catch (e) { showError(e); }
});

async function loadDiagnostics() {
  try { $('#diag').textContent = JSON.stringify(await api('/api/diagnostics'), null, 2); }
  catch (e) { $('#diag').textContent = errText(e); }
}
$('#diag-run').addEventListener('click', loadDiagnostics);

// ---- logs ----
function renderLogs() {
  const q = $('#log-q').value.toLowerCase();
  const level = $('#log-level').value;
  const picked = logs.filter(l => {
    if (q && !l.toLowerCase().includes(q)) return false;
    if (!level) return true;
    if (level === 'err') return /error|fail|lỗi|refus|denied/i.test(l);
    return l.toLowerCase().includes(level);
  });
  const box = $('#logs');
  box.textContent = picked.join('\n');
  box.scrollTop = box.scrollHeight;
}
$('#log-q').addEventListener('input', renderLogs);
$('#log-level').addEventListener('change', renderLogs);
$('#log-copy').addEventListener('click', () => navigator.clipboard.writeText($('#logs').textContent));
$('#log-export').addEventListener('click', () => {
  const blob = new Blob([$('#logs').textContent], { type: 'text/plain' });
  const a = el('a', { href: URL.createObjectURL(blob), download: 'cwl-logs.txt' });
  a.click();
});
es.addEventListener('approvals', ev => {
  let list = [];
  try { list = JSON.parse(ev.data) || []; } catch { return; }
  renderApprovals(list);
});

// renderApprovals is the one place a person answers a side effect. The policy
// decides whether a question appears at all; this only shows what is pending.
function renderApprovals(list) {
  const show = list.length > 0;
  $('#ap-wrap').classList.toggle('hidden', !show);
  $('#t-ap').classList.toggle('hidden', !show);
  const manual = (lastProvider && lastProvider.policy) === 'manual';
  $('#ap-hint').classList.toggle('hidden', !show || !manual);
  const tb = $('#t-ap tbody');
  if (!show) { tb.replaceChildren(); return; }
  const now = Date.now();
  tb.replaceChildren(...list.map(a => {
    const seen = firstSeen.get(a.id) || now;
    firstSeen.set(a.id, seen);
    const ttl = a.ttl_s ? Math.max(0, a.ttl_s - Math.round((now - seen) / 1000)) : null;
    return el('tr', {},
      el('td', {}, a.tool || '—'),
      el('td', { class: 'mono' }, (a.detail || '') + (a.preview ? '\n' + a.preview : '')),
      el('td', {},
        el('button', { class: 'primary', onclick: () => answerApproval(a.id, true) }, 'Cho phép'),
        ' ',
        el('button', { class: 'danger', onclick: () => answerApproval(a.id, false) }, 'Từ chối'),
        ttl === null ? '' : el('div', { class: 'hint' }, 'còn ' + ttl + 's')));
  }));
}

async function answerApproval(id, approve) {
  try {
    await api('/api/approvals/decide', { id, approve });
    // A remembered answer arrives as the next approvals frame; nothing to do.
  } catch (e) { showError(e); }
}

es.addEventListener('logs', ev => {
  try { logs = JSON.parse(ev.data); } catch { return; }
  if ($('#page-logs').classList.contains('on')) renderLogs();
});

// ---- boot ----
async function boot() {
  const sess = await api('/api/session');
  csrf = sess.csrf;
  firstRun = !!sess.first_run;
  if (firstRun) $('#wizard').classList.remove('hidden');
  const want = new URL(location.href).searchParams.get('page') || sess.page;
  if (want) go(want);
  await refreshProvider();
  if ($('#page-settings').classList.contains('on')) await loadSettings();
}
boot().catch(showError);
