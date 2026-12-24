// JecoNAS 7.0.0 Panel SPA Application Logic (Full Suite)
let currentTab = 'inicio';
let isAuthenticated = false;
let mustChangePassword = false;
let adminPassForced = false;
let activeStorSubtab = 'disks';
let activeNetSubtab = 'ifaces';
let activeUsrSubtab = 'users';
let activeShrSubtab = 'shares';
let activeAdvSubtab = 'console';
let activeAppsSubtab = 'pkg';
let activePowerSubtab = 'power';
let currentPlatform = 'rn104';
let currentArch = 'arm';
let currentVersion = '2.1.1';
let currentHostname = 'jeconas';
function updatePageTitle(ver, host) {
  if (ver) currentVersion = ver;
  if (host) currentHostname = host;
  document.title = `JecoNAS OS ${currentVersion} | ${currentHostname}`;
}
let detectedPhysIfaces = ['eth0', 'eth1'];
let netIfaceCardsSig = '';

function applyPlatformBranding(platform, arch, version, hostname, model, fullVersion) {
  if (platform) currentPlatform = platform;
  if (arch) currentArch = arch;
  const fv = fullVersion || (version ? `${version}+${currentArch === 'amd64' ? 'amd64' : 'armhf'}` : '');
  if (version) currentVersion = version;
  if (hostname) currentHostname = hostname;
  updatePageTitle(currentVersion, currentHostname);
  const topVer = document.getElementById('top-version');
  if (topVer && fv) topVer.innerText = fv;
  const chgBadge = document.getElementById('chg-current-badge');
  if (chgBadge && fv) chgBadge.innerText = 'v' + fv;
  const archEl = document.getElementById('sys-arch');
  if (archEl) archEl.innerText = currentArch === 'amd64' ? 'x86-64 (amd64)' : 'armhf (ARMv7)';
  if (currentPlatform !== 'pc') return;

  const titleHost = hostname || model || 'x86-64';
  updatePageTitle(version || currentVersion, titleHost);
  const sub = document.getElementById('brand-sub');
  if (sub) sub.innerText = model ? `${model} (x86-64)` : 'PC x86-64 (Debian 13)';
  const cpuLbl = document.getElementById('sys-cpu-lbl');
  if (cpuLbl) cpuLbl.innerText = 'CPU:';
  const bt = document.getElementById('home-bays-title');
  if (bt) bt.innerText = 'UNIDADES Y PUERTOS EXTERNOS';
  const sdt = document.getElementById('stor-disks-title');
  if (sdt) sdt.innerText = 'UNIDADES DETECTADAS';
  const jbodOpt = document.getElementById('raid-jbod-opt');
  if (jbodOpt) jbodOpt.text = 'JBOD (sin límite de unidades, suma capacidad, Btrfs)';
  const lcdTab = document.getElementById('home-subtab-lcdbtn');
  if (lcdTab) lcdTab.style.display = 'none';

  const pkgDesc = document.getElementById('apps-pkg-desc');
  if (pkgDesc) pkgDesc.innerHTML = 'Instalación directa 1-clic online (con verificación estricta <b>SHA-256</b> y binario x86-64 ELF64) o mediante archivo <code>.japp</code>. Tus configuraciones se conservan entre actualizaciones de JecoNAS.';
  const airNot = document.getElementById('air-not-installed');
  if (airNot) airNot.innerHTML = '<b>AirDC++ no está instalado.</b> Pulsa <b>Instalar Online</b> en el Gestor de Paquetes arriba o sube <code>airdcpp-2.14.0-amd64.japp</code>. Tu configuración previa se mantiene intacta.';
  const airInfo = document.getElementById('air-info-txt');
  if (airInfo && airInfo.innerText.includes('Armada 370')) airInfo.innerText = 'Binario oficial amd64 2.14.0 verificado por SHA256.';
  const trNot = document.getElementById('tr-not-installed');
  if (trNot) trNot.innerHTML = '<b>Transmission no está instalado.</b> Pulsa <b>Instalar Online</b> en el Gestor de Paquetes arriba o sube <code>transmission-4.1.4-amd64.japp</code>. Tu configuración previa se mantiene intacta.';
  const trInfo = document.getElementById('tr-info-txt');
  if (trInfo && trInfo.innerText.includes('Armada 370')) trInfo.innerText = 'Paquete oficial Debian 13 amd64 (Transmission 4.1.4) verificado por SHA256.';
  const trMemEl = document.getElementById('tr-mem');
  if (trMemEl) trMemEl.max = '4096';
  const rdInfo = document.getElementById('rd-info-txt');
  if (rdInfo && !rdRunning && rdInfo.innerText.includes('ARMv7')) rdInfo.innerText = 'RustDesk Server 1.1.16 x86-64 (hbbs + hbbr) — pendiente de instalar desde el Gestor de Paquetes.';
  const rtcLbl = document.getElementById('rtc-manual-lbl');
  if (rtcLbl) rtcLbl.innerText = 'Fecha y Hora Manual (se guarda en el reloj RTC del sistema):';
  const pwrDesc = document.getElementById('pwr-hw-desc');
  if (pwrDesc) pwrDesc.innerText = 'Comandos directos al sistema y gestión de energía ACPI.';
  const upsUsb = document.getElementById('ups-usb-opt');
  if (upsUsb) upsUsb.innerText = 'Local USB (conectado al servidor)';

  const fwOnSub = document.getElementById('fw-online-sub');
  if (fwOnSub) fwOnSub.innerText = 'Comprueba la última Release pública oficial y descarga el paquete .jup con verificación SHA-256 + manifest.json + ELF64';
  const fwTitle = document.getElementById('fw-card-title');
  if (fwTitle) fwTitle.innerText = 'ACTUALIZACIÓN OFFLINE DE JECONAS (.JUP)';
  const fwDropT = document.getElementById('fw-drop-title');
  if (fwDropT) fwDropT.innerText = '📦 ACTUALIZACIÓN OFFLINE MANUAL (.JUP)';
  const fwDropS = document.getElementById('fw-drop-sub');
  if (fwDropS) fwDropS.innerText = 'Sube o arrastra aquí un paquete .jup: validación automática de manifest.json, arquitectura amd64, SHA-256 y binario ELF64';
  const fwManBtn = document.getElementById('btn-fw-manual-upload');
  if (fwManBtn) fwManBtn.innerText = 'Subir paquete (.jup)';
  const fwInp = document.getElementById('fw-file-input');
  if (fwInp) fwInp.accept = '.jup,.tar.gz,.tgz';

  const rstCard = document.getElementById('adv-reset-card');
  if (rstCard) rstCard.style.display = 'none';
  const rcInfo = document.getElementById('rclone-info-txt');
  if (rcInfo) rcInfo.innerHTML = 'Copia o sincroniza tus carpetas hacia la nube con cifrado extremo a extremo AES (<code>rclone crypt</code>). Se instala y gestiona automáticamente en tu volumen de datos.';
  const rcBtn = document.getElementById('btn-install-rclone');
  if (rcBtn) rcBtn.innerText = '⬇ Instalar rclone';
  const rtrDesc = document.getElementById('rtr-desc-txt');
  if (rtrDesc) rtrDesc.innerHTML = 'Convierte el servidor JecoNAS en router completo entre tu entrada Internet/PPPoE (WAN) y la boca local hacia tu PC o switch (LAN) con NAT, firewall <code>nftables</code> y servidor DHCP integrado.';
  const baddNote = document.getElementById('badd-plat-note');
  if (baddNote) baddNote.innerText = 'Si la unidad es nueva se preparará automáticamente su partición de datos Btrfs antes de añadirla al volumen.';
}

function setSubtabDot(id, state) {
  const el = document.getElementById(id);
  if (!el) return;
  el.classList.remove('on', 'warn');
  if (state === 'on' || state === true) el.classList.add('on');
  else if (state === 'warn') el.classList.add('warn');
}

function toggleSidebar() {
  const sh = document.getElementById('app-shell');
  if (!sh) return;
  sh.classList.toggle('sidebar-collapsed');
  try { localStorage.setItem('jn_sidebar_collapsed', sh.classList.contains('sidebar-collapsed') ? '1' : '0'); } catch (_) {}
}
document.addEventListener('DOMContentLoaded', () => {
  try {
    if (localStorage.getItem('jn_sidebar_collapsed') === '1') {
      document.getElementById('app-shell')?.classList.add('sidebar-collapsed');
    }
  } catch (_) {}
});
let aptPollTimer = null;
let currentFilesDir = '';
let backupsCache = [];
let groupsCache = [];
let allUsersCache = [];
let selectedWGIfaces = new Set();
let selectedWGPeers = new Set();
let activeWGSubtab = 'ifaces';
let currentClientConf = { config: '', filename: 'client.conf' };
let cpuHistory = [];
let homeRamHist = [], homeSwapHist = [], homeCpuTempHist = [], homeDiskTempHist = [];
let homeMetricsRange = 'live', homeHistCache = null, homeHistLastFetchAt = 0;
let homeNetSeries = {};
let homeDiskSeries = {};
let selectedHomeNet = 'all';
let selectedHomeDisk = 'all';
let homeNetSig = '';
let homeDiskSig = '';
let logEventSource = null;
let storageCache = { disks: [], arrays: [], volumes: [], free: [], snapshots: [] };
let sharesCache = [];
let iperfRunning = false;
let dialogResolve = null;

// ---------------------------------------------------------------- TOASTS, AVISOS & DIALOGS (No native alert/confirm/prompt)
const NOTIFS_STORAGE_KEY = 'jeconas_notifs_v1';
let notifsHistory = [];
let notifsFilter = 'all';
const activeToasts = new Map();

function loadNotifsFromStorage() {
  try {
    const raw = localStorage.getItem(NOTIFS_STORAGE_KEY);
    if (raw) {
      const arr = JSON.parse(raw);
      if (Array.isArray(arr)) notifsHistory = arr.slice(0, 100);
    }
  } catch (_) { notifsHistory = []; }
  updateNotifsBadge();
}

function saveNotifsToStorage() {
  try { localStorage.setItem(NOTIFS_STORAGE_KEY, JSON.stringify(notifsHistory.slice(0, 100))); } catch (_) {}
}

function recordNotif(msg, type) {
  const now = Date.now();
  const strMsg = String(msg || '');
  const normType = (type === 'ok' || type === 'err' || type === 'warn') ? type : 'info';
  const d = new Date(now);
  const ts = d.toTimeString().slice(0, 8);
  const top = notifsHistory[0];
  if (top && top.msg === strMsg && top.type === normType && (now - (top.ms || 0)) < 60000) {
    top.count = (top.count || 1) + 1;
    top.ts = ts;
    top.ms = now;
    top.read = false;
  } else {
    notifsHistory.unshift({ id: now + '_' + Math.random().toString(36).slice(2, 6), ts, ms: now, type: normType, msg: strMsg, count: 1, read: false });
    if (notifsHistory.length > 100) notifsHistory.length = 100;
  }
  saveNotifsToStorage();
  updateNotifsBadge();
  const mod = document.getElementById('modal-notifs');
  if (mod && mod.classList.contains('open')) renderNotifs();
}

function updateNotifsBadge() {
  const b = document.getElementById('notifs-badge');
  if (!b) return;
  const unread = notifsHistory.filter(n => !n.read);
  if (!unread.length) {
    b.style.display = 'none';
    b.className = 'badge';
    return;
  }
  b.style.display = 'inline-block';
  b.innerText = unread.length > 99 ? '99+' : String(unread.length);
  const hasErr = unread.some(n => n.type === 'err');
  const hasWarn = unread.some(n => n.type === 'warn');
  b.className = 'badge ' + (hasErr ? 'badge-err' : (hasWarn ? 'badge-warn' : 'badge-info'));
}

function toggleNotifsModal() {
  const mod = document.getElementById('modal-notifs');
  if (mod && mod.classList.contains('open')) {
    closeModal('modal-notifs');
    return;
  }
  renderNotifs();
  showModal('modal-notifs');
}

function filterNotifs(f) {
  notifsFilter = f || 'all';
  ['all', 'err', 'warn', 'ok'].forEach(k => {
    const btn = document.getElementById('notif-flt-' + k);
    if (btn) btn.className = 'wb-btn' + (notifsFilter === k ? ' primary' : '');
  });
  renderNotifs();
}

function markAllNotifsRead() {
  notifsHistory.forEach(n => { n.read = true; });
  saveNotifsToStorage();
  updateNotifsBadge();
  renderNotifs();
}

function clearNotifs() {
  notifsHistory = [];
  saveNotifsToStorage();
  updateNotifsBadge();
  renderNotifs();
}

function renderNotifs() {
  const box = document.getElementById('notifs-list');
  if (!box) return;
  const items = notifsHistory.filter(n => {
    if (notifsFilter === 'all') return true;
    if (notifsFilter === 'ok') return n.type === 'ok' || n.type === 'info';
    return n.type === notifsFilter;
  });
  if (!items.length) {
    box.innerHTML = '<div style="padding:14px; color:var(--text-dim); text-align:center;">Sin avisos para mostrar</div>';
    return;
  }
  const labelMap = { ok: 'OK', info: 'INFO', warn: 'AVISO', err: 'ERROR' };
  box.innerHTML = items.map(n => `
    <div class="notif-item ${n.read ? '' : 'unread'}">
      <span class="notif-tag ${esc(n.type)}">${labelMap[n.type] || 'INFO'}</span>
      <span style="color:var(--text-dim); font-family:var(--font-mono); white-space:nowrap;">${esc(n.ts)}</span>
      <span style="flex:1; color:var(--text-main); word-break:break-word;">${esc(n.msg)}</span>
      ${n.count > 1 ? `<span class="toast-count">×${n.count}</span>` : ''}
    </div>
  `).join('');
}

function toast(msg, type = 'info') {
  const strMsg = String(msg || '');
  const normType = (type === 'ok' || type === 'err' || type === 'warn') ? type : 'info';
  recordNotif(strMsg, normType);

  const c = document.getElementById('toast-container');
  if (c) {
    const key = normType + '|' + strMsg;
    const existing = activeToasts.get(key);
    if (existing && existing.el && existing.el.isConnected) {
      existing.count += 1;
      existing.badge.innerText = '×' + existing.count;
      existing.badge.style.display = 'inline-block';
      existing.el.style.opacity = '1';
      clearTimeout(existing.fadeTimer);
      clearTimeout(existing.rmTimer);
      existing.fadeTimer = setTimeout(() => {
        existing.el.style.opacity = '0';
        existing.rmTimer = setTimeout(() => { activeToasts.delete(key); existing.el.remove(); }, 220);
      }, 3600);
    } else {
      const el = document.createElement('div');
      el.className = 'toast ' + normType;
      const msgSpan = document.createElement('span');
      msgSpan.className = 'toast-msg';
      msgSpan.innerText = strMsg;
      const cntSpan = document.createElement('span');
      cntSpan.className = 'toast-count';
      cntSpan.style.display = 'none';
      el.appendChild(msgSpan);
      el.appendChild(cntSpan);
      c.appendChild(el);
      const entry = { el, badge: cntSpan, count: 1, fadeTimer: null, rmTimer: null };
      entry.fadeTimer = setTimeout(() => {
        el.style.opacity = '0';
        entry.rmTimer = setTimeout(() => { activeToasts.delete(key); el.remove(); }, 220);
      }, 3600);
      activeToasts.set(key, entry);
    }
  }
  if (typeof devModeActive !== 'undefined' && devModeActive) {
    devRecord(normType === 'err' ? 'ERROR' : (normType === 'warn' ? 'WARN' : 'INFO'), 'TOAST', strMsg, '', normType === 'err');
  }
}

function uiConfirm(title, message, danger = false) {
  return new Promise(res => {
    dialogResolve = res;
    document.getElementById('dialog-title').innerText = title;
    document.getElementById('dialog-message').innerText = message;
    document.getElementById('dialog-input-wrap').style.display = 'none';
    const btn = document.getElementById('dialog-ok-btn');
    btn.className = 'wb-btn ' + (danger ? 'danger' : 'primary');
    btn.innerText = 'Confirmar';
    showModal('modal-dialog');
  });
}

function uiPrompt(title, message, defaultVal = '', inputType = 'text', danger = false) {
  return new Promise(res => {
    dialogResolve = res;
    document.getElementById('dialog-title').innerText = title;
    document.getElementById('dialog-message').innerText = message;
    const wrap = document.getElementById('dialog-input-wrap');
    const inp = document.getElementById('dialog-input');
    wrap.style.display = 'block';
    inp.type = inputType;
    inp.value = defaultVal;
    const spWrap = document.getElementById('dialog-showpass-wrap');
    const spChk = document.getElementById('dialog-showpass');
    if (spWrap && spChk) {
      spChk.checked = false;
      spWrap.style.display = inputType === 'password' ? 'inline-flex' : 'none';
    }
    const btn = document.getElementById('dialog-ok-btn');
    btn.className = 'wb-btn ' + (danger ? 'danger' : 'primary');
    btn.innerText = 'Aceptar';
    showModal('modal-dialog');
    setTimeout(() => inp.focus(), 50);
  });
}

function confirmDialog() {
  const wrap = document.getElementById('dialog-input-wrap');
  const val = wrap.style.display === 'none' ? true : document.getElementById('dialog-input').value;
  resolveDialog(val);
}

function resolveDialog(val) {
  closeModal('modal-dialog');
  if (dialogResolve) {
    const fn = dialogResolve;
    dialogResolve = null;
    fn(val);
  }
}

function clearSessionState() {
  jnTasks = [];
  try { localStorage.removeItem(TASKS_STORAGE_KEY); } catch (_) {}
  updateTasksBadge();
  isAuthenticated = false;
  mustChangePassword = false;
  adminPassForced = false;
  if (typeof devStopTimer === 'function') devStopTimer();
  if (typeof stopProcPolling === 'function') stopProcPolling();
  if (aptPollTimer) {
    clearInterval(aptPollTimer);
    aptPollTimer = null;
  }
  homeNetSig = '';
  homeDiskSig = '';
  if (logEventSource) {
    try { logEventSource.close(); } catch (e) {}
    logEventSource = null;
  }
  wgData = { interfaces: [], peers: [] };
  selectedWGIfaces.clear();
  selectedWGPeers.clear();
  currentClientConf = { config: '', filename: 'client.conf' };
  storageCache = { disks: [], arrays: [], volumes: [], free: [], snapshots: [] };
  sharesCache = [];
  document.querySelectorAll('.modal-overlay.open').forEach(m => {
    if (m.id !== 'modal-login') m.classList.remove('open');
  });
  const qr = document.getElementById('wg-qr-img');
  if (qr) qr.removeAttribute('src');
  const dBox = document.getElementById('drv-new-token-box'); if (dBox) dBox.style.display = 'none';
  const dVal = document.getElementById('drv-new-token-val'); if (dVal) dVal.innerText = '';
  ['wg-conf-text', 'wg-iface-priv', 'wg-peer-psk', 'wg-peer-client-priv',
   'smtp-pass', 'pppoe-pass', 'air-pass', 'ups-pass', 'adm-old-pass', 'adm-new-pass', 'drv-peer-tok', 'tg-token', 'disc-webhook', 'rsync-pass'].forEach(id => {
    const el = document.getElementById(id);
    if (el) el.value = '';
  });
}

// ---------------------------------------------------------------- API HELPER
async function req(url, options = {}) {
  options.headers = options.headers || {};
  const method = (options.method || 'GET').toUpperCase();
  const trackId = (method !== 'GET') ? taskStart(method, url) : null;
  const t0 = (typeof performance !== 'undefined' && performance.now) ? performance.now() : Date.now();
  const skipDev = typeof devIsNoisyUrl === 'function' ? devIsNoisyUrl(url) : false;
  let devLoggedErr = false;
  if (method !== 'GET') {
    options.headers['X-JN'] = '1';
    if (!options.headers['Content-Type'] && !(options.body instanceof FormData)) {
      options.headers['Content-Type'] = 'application/json';
    }
  }
  try {
    const r = await fetch(url, options);
    const ms = Math.round(((typeof performance !== 'undefined' && performance.now) ? performance.now() : Date.now()) - t0);
    if (r.status === 401) {
      if (trackId) taskEnd(trackId, 'err', 'Sesión expirada / No autenticado');
      if (typeof devModeActive !== 'undefined' && devModeActive && !skipDev) {
        devLoggedErr = true;
        devRecord('WARN', 'HTTP', `${method} ${url} -> 401 (${ms} ms)`, 'Sesión expirada / No autenticado', true);
      }
      clearSessionState();
      showModal('modal-login');
      throw new Error('No autenticado');
    }
    let data = null;
    const rawText = await r.text();
    if (rawText) {
      try { data = JSON.parse(rawText); } catch (_) { data = null; }
    }
    if (r.status === 403 && data && data.mustChange) {
      const wm = document.getElementById('modal-setup-wizard');
      if (!wm || !wm.classList.contains('open')) openSetupWizard(true);
    }
    if (!r.ok) {
      const msg = (data && data.error) ? data.error : (rawText && rawText.length < 200 ? rawText.trim() : `Error HTTP ${r.status}`);
      if (trackId) taskEnd(trackId, 'err', msg);
      if (typeof devModeActive !== 'undefined' && devModeActive && !skipDev) {
        devLoggedErr = true;
        devRecord(r.status >= 500 ? 'ERROR' : 'WARN', 'HTTP', `${method} ${url} -> ${r.status} (${ms} ms)`, msg, true);
      }
      throw new Error(msg);
    }
    if (data === null && rawText) {
      throw new Error(`Respuesta inválida del servidor (HTTP ${r.status})`);
    }
    if (typeof devModeActive !== 'undefined' && devModeActive && !skipDev) {
      let detail = '';
      if (method !== 'GET' && typeof options.body === 'string' && options.body) {
        detail = 'body=' + devRedactJsonBody(options.body);
      }
      devRecord('INFO', 'HTTP', `${method} ${url} -> ${r.status} (${ms} ms)`, detail);
    }
    if (trackId) {
      const okDetail = (data && typeof data === 'object' && (data.message || data.mount || data.status))
        ? String(data.message || data.mount || data.status)
        : 'Completado';
      taskEnd(trackId, 'ok', okDetail);
    }
    return data;
  } catch (err) {
    const ms = Math.round(((typeof performance !== 'undefined' && performance.now) ? performance.now() : Date.now()) - t0);
    if (typeof devModeActive !== 'undefined' && devModeActive && !devLoggedErr && !skipDev) {
      devRecord('ERROR', 'HTTP', `${method} ${url} -> ERR (${ms} ms)`, err && err.message ? err.message : 'Error de red', true);
    }
    if (trackId) taskEnd(trackId, 'err', err && err.message ? err.message : 'Error de red');
    throw err;
  }
}

function esc(s) {
  return String(s == null ? '' : s)
    .replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;').replace(/'/g, '&#39;');
}

function formatBytes(b) {
  if (!b || b === 0) return '0 B';
  const k = 1024, sizes = ['B', 'KB', 'MB', 'GB', 'TB', 'PB'];
  const i = Math.floor(Math.log(b) / Math.log(k));
  return parseFloat((b / Math.pow(k, i)).toFixed(2)) + ' ' + sizes[i];
}

function formatUptime(sec) {
  const d = Math.floor(sec / 86400);
  const h = Math.floor((sec % 86400) / 3600);
  const m = Math.floor((sec % 3600) / 60);
  return (d > 0 ? d + 'd ' : '') + h + 'h ' + (m < 10 ? '0' : '') + m + 'm';
}

function notifyLoaderError(err) {
  if (err && err.message && err.message !== 'No autenticado') toast(err.message, 'err');
}

function timeAgo(unix) {
  if (!unix || unix <= 0) return 'nunca';
  const diff = Math.floor(Date.now() / 1000) - unix;
  if (diff < 5) return 'ahora mismo';
  if (diff < 60) return 'hace ' + diff + 's';
  if (diff < 3600) return 'hace ' + Math.floor(diff / 60) + 'm';
  if (diff < 86400) return 'hace ' + Math.floor(diff / 3600) + 'h';
  return 'hace ' + Math.floor(diff / 86400) + 'd';
}

// ---------------------------------------------------------------- NAVEGACIÓN
function initNav() {
  document.querySelectorAll('.tab-btn').forEach(btn => {
    btn.addEventListener('click', () => switchTab(btn.dataset.tab));
  });
}

function switchTab(tab) {
  currentTab = tab;
  if (tab !== 'inicio' && typeof stopProcPolling === 'function') stopProcPolling();
  if (typeof devModeActive !== 'undefined' && devModeActive) {
    devRecord('INFO', 'NAV', 'Pestaña -> ' + tab, '');
  }
  document.querySelectorAll('.tab-btn').forEach(b => b.classList.toggle('active', b.dataset.tab === tab));
  document.querySelectorAll('.view').forEach(v => v.classList.toggle('active', v.id === 'view-' + tab));
  loadTabData(tab);
}

function loadTabData(tab) {
  switch (tab) {
    case 'inicio':
      if (activeHomeSubtab === 'procs') { loadProcesses(); startProcPolling(); }
      else loadHome();
      break;
    case 'almacenamiento':
      if (activeStorSubtab === 'backups') loadBackups();
      else if (activeStorSubtab === 'files') loadFiles(currentFilesDir);
      else loadStorage();
      break;
    case 'red':
      if (activeNetSubtab === 'wg') loadWG();
      else loadNetwork();
      break;
    case 'usuarios':
      if (activeUsrSubtab === 'groups') loadGroups();
      else loadUsers();
      break;
    case 'compartido':
      if (activeShrSubtab === 'sessions') loadActiveSessions();
      else loadShares();
      break;
    case 'apps': loadApps(); break;
    case 'avanzado':
      if (activeAdvSubtab === 'updates') { loadUpdates(); loadFWStatus(); loadChangelog(); }
      else if (activeAdvSubtab === 'console') initLogs();
      else if (activeAdvSubtab === 'sys') { loadTimezone(); loadAlerts(); syncSessionTimeoutUI(); if (typeof refreshDevModeUI === 'function') refreshDevModeUI(); }
      else loadServices();
      break;
    case 'energia': loadPower(); break;
  }
}

function switchAdvSubtab(sub) {
  if (!['console', 'updates', 'services', 'sec', 'sys'].includes(sub)) sub = 'console';
  activeAdvSubtab = sub;
  ['console', 'updates', 'services', 'sec', 'sys'].forEach(s => {
    document.getElementById('adv-subtab-' + s)?.classList.toggle('active', sub === s);
    const p = document.getElementById('adv-panel-' + s);
    if (p) p.style.display = sub === s ? 'block' : 'none';
  });
  if (sub === 'updates') { loadUpdates(); loadFWStatus(); loadChangelog(); }
  else if (sub === 'console') initLogs();
  else if (sub === 'sec') { loadPanelPorts(); loadACME(); load2FA(); }
  else if (sub === 'sys') { loadTimezone(); loadAlerts(); loadConfigBackupSchedule(); syncSessionTimeoutUI(); if (typeof refreshDevModeUI === 'function') refreshDevModeUI(); }
  else loadServices();
}

function switchNetSubtab(sub) {
  if (!['ifaces', 'link', 'pppoe', 'router', 'wg', 'ddns', 'fw', 'pxe', 'diag'].includes(sub)) sub = 'ifaces';
  activeNetSubtab = sub;
  ['ifaces', 'link', 'pppoe', 'router', 'wg', 'ddns', 'fw', 'pxe', 'diag'].forEach(s => {
    document.getElementById('net-subtab-' + s)?.classList.toggle('active', sub === s);
    const p = document.getElementById('net-panel-' + s);
    if (p) p.style.display = sub === s ? 'block' : 'none';
  });
  if (sub === 'wg') loadWG();
  else if (sub === 'ddns') loadDDNS();
  else if (sub === 'fw') loadFirewall();
  else if (sub === 'pxe') loadPXE();
  else loadNetwork();
}

// ---------------------------------------------------------------- SESIÓN / LOGIN / CLAVE ADMIN
async function checkSession() {
  try {
    const s = await req('/api/session');
    isAuthenticated = true;
    document.getElementById('top-host').innerText = s.hostname || 'jeconas';
    if (s.version) {
      document.getElementById('top-version').innerText = s.version;
      updatePageTitle(s.version, s.hostname || 'jeconas');
    }
    applyPlatformBranding(s.platform, s.arch, s.version, s.hostname, '', s.fullVersion);
    if (typeof initDevModeFromSession === 'function') initDevModeFromSession(!!s.devMode);
    const keyBtn = document.getElementById('btn-admin-pass');
    if (s.mustChange) {
      keyBtn.classList.add('btn-warn-pulse');
      keyBtn.title = 'Recomendado: cambia la contraseña por defecto (password)';
    } else {
      keyBtn.classList.remove('btn-warn-pulse');
    }
    closeModal('modal-login');
    mustChangePassword = !!(s.mustChange && !s.mock);
    if (typeof s.idleTimeoutMin === 'number') {
      idleTimeoutMin = s.idleTimeoutMin;
      syncSessionTimeoutUI();
      idleCheck();
    }
    if (s.needsWizard && !s.mock) {
      openSetupWizard(true);
      return;
    }
    if (mustChangePassword) {
      openAdminPassModal(true);
      return;
    }
    loadHome();
  } catch (e) {
    clearSessionState();
    showModal('modal-login');
    showIdleLogoutNotice();
  }
}

// ===== Cierre de sesión por inactividad configurable (1.6.2) =====
// Por defecto 5 min; 0 = desactivado. Reloj compartido entre pestañas (localStorage).
let idleTimeoutMin = 5;
const IDLE_KEY = 'jn-last-act';
let idleLoggingOut = false;
let lastIdlePingAt = 0;

function idleMark() {
  const now = Date.now();
  try { localStorage.setItem(IDLE_KEY, String(now)); } catch (_) {}
  window.__jnLastAct = now;
  if (typeof isAuthenticated !== 'undefined' && isAuthenticated && idleTimeoutMin > 0 && now - lastIdlePingAt >= 25000) {
    lastIdlePingAt = now;
    fetch('/api/session/ping', { method: 'POST', headers: { 'X-JN': '1' } }).catch(() => {});
  }
}
function idleLast() {
  let v = window.__jnLastAct || 0;
  try { v = Math.max(v, parseInt(localStorage.getItem(IDLE_KEY) || '0', 10) || 0); } catch (_) {}
  return v;
}
async function idleExpire() {
  if (idleLoggingOut) return;
  idleLoggingOut = true;
  try { sessionStorage.setItem('jn-idle-logout', String(idleTimeoutMin || 5)); } catch (_) {}
  try { await fetch('/api/logout', { method: 'POST', headers: { 'X-JN': '1' } }); } catch (_) {}
  clearSessionState();
  location.reload();
}
function formatIdleCounter(sec) {
  if (sec >= 3600) {
    const h = Math.floor(sec / 3600);
    const m = Math.floor((sec % 3600) / 60);
    const s = sec % 60;
    return `${h}:${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`;
  }
  return `${Math.floor(sec / 60)}:${String(sec % 60).padStart(2, '0')}`;
}
function idleCheck() {
  const pill = document.getElementById('top-idle');
  if (!isAuthenticated) { if (pill) pill.style.display = 'none'; return; }
  if (idleTimeoutMin <= 0) {
    if (pill) {
      pill.style.display = '';
      pill.classList.remove('idle-warn');
      pill.title = 'Cierre por inactividad desactivado (clic para configurar)';
      const v = document.getElementById('top-idle-val');
      if (v) v.innerText = '∞';
    }
    return;
  }
  const limitMs = idleTimeoutMin * 60 * 1000;
  const left = limitMs - (Date.now() - idleLast());
  if (left <= 0) { idleExpire(); return; }
  if (pill) {
    const s = Math.ceil(left / 1000);
    pill.style.display = '';
    pill.title = 'Tiempo restante antes del cierre de sesión por inactividad (clic para configurar)';
    const v = document.getElementById('top-idle-val');
    if (v) v.innerText = formatIdleCounter(s);
    const warnSec = Math.min(60, Math.max(15, Math.floor((idleTimeoutMin * 60) / 3)));
    pill.classList.toggle('idle-warn', s <= warnSec);
  }
}
function initIdleWatchdog() {
  idleMark();
  ['pointerdown', 'keydown', 'wheel', 'touchstart'].forEach(ev => document.addEventListener(ev, idleMark, { passive: true }));
  document.addEventListener('visibilitychange', () => { if (!document.hidden) idleCheck(); });
  window.addEventListener('focus', idleCheck);
  setInterval(idleCheck, 1000);
}
function showIdleLogoutNotice() {
  let mins = '';
  try { mins = sessionStorage.getItem('jn-idle-logout') || ''; sessionStorage.removeItem('jn-idle-logout'); } catch (_) {}
  if (!mins) return;
  const errDiv = document.getElementById('login-error');
  if (errDiv) {
    errDiv.innerText = `Sesión cerrada automáticamente por inactividad (${mins} min).`;
    errDiv.style.display = 'block';
  }
}
function toggleSessionTimeoutCustom() {
  const sel = document.getElementById('sess-timeout-preset');
  const wrap = document.getElementById('sess-timeout-custom-wrap');
  if (sel && wrap) wrap.style.display = sel.value === 'custom' ? 'block' : 'none';
}
function syncSessionTimeoutUI() {
  const sel = document.getElementById('sess-timeout-preset');
  const inp = document.getElementById('sess-timeout-custom');
  const tag = document.getElementById('sess-timeout-tag');
  const presets = ['0', '1', '5', '10', '15', '30', '60', '120'];
  const valStr = String(idleTimeoutMin);
  if (sel) {
    if (presets.includes(valStr)) {
      sel.value = valStr;
    } else {
      sel.value = 'custom';
      if (inp) inp.value = valStr;
    }
    toggleSessionTimeoutCustom();
  }
  if (tag) {
    if (idleTimeoutMin <= 0) {
      tag.className = 'status-tag';
      tag.innerText = 'DESACTIVADO';
    } else {
      tag.className = 'status-tag status-green';
      tag.innerText = idleTimeoutMin + ' MIN';
    }
  }
}
async function saveSessionTimeout(e) {
  e.preventDefault();
  const sel = document.getElementById('sess-timeout-preset');
  const inp = document.getElementById('sess-timeout-custom');
  let mins = 5;
  if (sel && sel.value === 'custom') {
    mins = parseInt(inp ? inp.value : '5', 10);
    if (isNaN(mins) || mins < 1 || mins > 1440) {
      return toast('Indica un valor entre 1 y 1440 minutos', 'err');
    }
  } else if (sel) {
    mins = parseInt(sel.value, 10) || 0;
  }
  try {
    const r = await req('/api/session/timeout', { method: 'POST', body: JSON.stringify({ minutes: mins }) });
    idleTimeoutMin = typeof r.idleTimeoutMin === 'number' ? r.idleTimeoutMin : mins;
    idleMark();
    syncSessionTimeoutUI();
    idleCheck();
    toast(idleTimeoutMin <= 0 ? 'Cierre automático por inactividad desactivado' : `Tiempo de sesión configurado a ${idleTimeoutMin} min`, 'ok');
  } catch (err) { toast(err.message, 'err'); }
}

async function refreshLoginFirstBootNotice() {
  const box = document.getElementById('login-firstboot');
  const recLink = document.getElementById('login-recover-link');
  if (!box) return;
  try {
    const r = await fetch('/api/login-info', { cache: 'no-store' });
    if (!r.ok) {
      box.style.display = 'none';
      if (recLink) recLink.style.display = 'none';
      return;
    }
    const info = await r.json();
    if (info && info.hostname) {
      updatePageTitle(currentVersion, info.hostname);
    }
    if (info && info.firstBoot) {
      const du = info.defaultUser || 'admin';
      const dp = info.defaultPass || 'password';
      const uEl = document.getElementById('login-fb-user');
      const pEl = document.getElementById('login-fb-pass');
      if (uEl) uEl.innerText = du;
      if (pEl) pEl.innerText = dp;
      const inpU = document.getElementById('login-user');
      if (inpU && (!inpU.value || inpU.value === 'admin')) inpU.value = du;
      box.style.display = 'block';
    } else {
      box.style.display = 'none';
    }
    if (recLink) {
      recLink.style.display = (info && info.smtpRecovery) ? 'block' : 'none';
    }
  } catch (_) {
    box.style.display = 'none';
    if (recLink) recLink.style.display = 'none';
  }
}

function toggleLoginRecover(show) {
  const rb = document.getElementById('login-recover-box');
  const msg = document.getElementById('recover-msg');
  if (rb) rb.style.display = show ? 'block' : 'none';
  if (msg) { msg.style.display = 'none'; msg.innerText = ''; }
}

async function requestSMTPRecoverCode() {
  const btn = document.getElementById('btn-recover-send');
  const msg = document.getElementById('recover-msg');
  const step2 = document.getElementById('login-recover-step2');
  if (btn) btn.disabled = true;
  if (msg) msg.style.display = 'none';
  try {
    const r = await fetch('/api/auth/recover/request', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'X-JN': '1' },
      body: '{}'
    });
    const d = await r.json().catch(() => ({}));
    if (!r.ok) throw new Error((d && d.error) ? d.error : 'No se pudo enviar el código');
    if (step2) step2.style.display = 'block';
    if (msg) {
      msg.style.color = 'var(--success)';
      msg.innerText = 'Código enviado por correo. Revisa tu bandeja (válido 10 min).';
      msg.style.display = 'block';
    }
  } catch (e) {
    if (msg) {
      msg.style.color = 'var(--danger)';
      msg.innerText = e.message;
      msg.style.display = 'block';
    }
  } finally {
    if (btn) btn.disabled = false;
  }
}

async function confirmSMTPRecover() {
  const code = (document.getElementById('recover-code')?.value || '').trim();
  const p1 = document.getElementById('recover-new-pass')?.value || '';
  const p2 = document.getElementById('recover-new-pass2')?.value || '';
  const msg = document.getElementById('recover-msg');
  if (p1 !== p2) {
    if (msg) { msg.style.color = 'var(--danger)'; msg.innerText = 'Las contraseñas no coinciden'; msg.style.display = 'block'; }
    return;
  }
  try {
    const r = await fetch('/api/auth/recover/confirm', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'X-JN': '1' },
      body: JSON.stringify({ code, newPassword: p1 })
    });
    const d = await r.json().catch(() => ({}));
    if (!r.ok) throw new Error((d && d.error) ? d.error : 'Error validando código');
    toggleLoginRecover(false);
    const step2 = document.getElementById('login-recover-step2');
    if (step2) step2.style.display = 'none';
    ['recover-code', 'recover-new-pass', 'recover-new-pass2'].forEach(id => {
      const el = document.getElementById(id);
      if (el) el.value = '';
    });
    toast('Contraseña restablecida. Ya puedes iniciar sesión.', 'ok');
  } catch (e) {
    if (msg) {
      msg.style.color = 'var(--danger)';
      msg.innerText = e.message;
      msg.style.display = 'block';
    }
  }
}

async function submitLogin(e) {
  e.preventDefault();
  const u = document.getElementById('login-user').value;
  const p = document.getElementById('login-pass').value;
  const totpEl = document.getElementById('login-totp');
  const totpWrap = document.getElementById('login-totp-wrap');
  const totp = totpEl ? totpEl.value.trim() : '';
  const errDiv = document.getElementById('login-error');
  errDiv.style.display = 'none';
  try {
    let r = await fetch('/api/login', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'X-JN': '1' },
      body: JSON.stringify({ user: u, password: p, totp })
    });
    let data = await r.json().catch(() => ({}));
    if (r.status === 401 && data && data.totpRequired) {
      if (totpWrap) totpWrap.style.display = 'block';
      if (totpEl) setTimeout(() => totpEl.focus(), 50);
    }
    if (r.status === 409 && data && data.conflict) {
      const ok = await uiConfirm(
        'Sesión activa en otro dispositivo',
        data.error || `Ya existe una sesión activa en ${data.activeIP || 'otro equipo'}. ¿Deseas cerrarla e iniciar sesión aquí?`
      );
      if (!ok) {
        errDiv.innerText = 'Inicio de sesión cancelado para mantener la sesión activa.';
        errDiv.style.display = 'block';
        return;
      }
      r = await fetch('/api/login', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'X-JN': '1' },
        body: JSON.stringify({ user: u, password: p, totp, force: true })
      });
      data = await r.json().catch(() => ({}));
    }
    if (!r.ok) {
      throw new Error((data && data.error) ? data.error : 'Error al iniciar sesión');
    }
    errDiv.style.display = 'none';
    document.getElementById('login-pass').value = '';
    if (totpEl) totpEl.value = '';
    if (totpWrap) totpWrap.style.display = 'none';
    idleLoggingOut = false;
    lastIdlePingAt = Date.now();
    idleMark();
    checkSession();
  } catch (err) {
    errDiv.innerText = err.message;
    errDiv.style.display = 'block';
  }
}

async function logout() {
  try { await req('/api/logout', { method: 'POST' }); } catch (e) {}
  clearSessionState();
  location.reload();
}

function openAdminPassModal(forced = false) {
  adminPassForced = !!forced;
  const modal = document.getElementById('modal-admin-pass');
  if (modal && !modal.classList.contains('open')) {
    document.getElementById('adm-old-pass').value = '';
    document.getElementById('adm-new-pass').value = '';
    const p2 = document.getElementById('adm-new-pass2');
    if (p2) p2.value = '';
    const chk = document.getElementById('adm-show-pass');
    if (chk) chk.checked = false;
    toggleAdminPassVis(false);
  }
  const warn = document.getElementById('adm-must-change-msg');
  if (warn) warn.style.display = forced ? 'block' : 'none';
  const cancelBtn = document.getElementById('adm-cancel-btn');
  if (cancelBtn) cancelBtn.style.display = forced ? 'none' : 'inline-flex';
  const closeBtn = document.getElementById('adm-close-btn');
  if (closeBtn) closeBtn.style.display = forced ? 'none' : '';
  showModal('modal-admin-pass');
}

function toggleAdminPassVis(show) {
  const t = show ? 'text' : 'password';
  ['adm-old-pass', 'adm-new-pass', 'adm-new-pass2'].forEach(id => {
    const el = document.getElementById(id);
    if (el) el.type = t;
  });
  const wrap2 = document.getElementById('adm-new-pass2-wrap');
  const p2 = document.getElementById('adm-new-pass2');
  if (wrap2) wrap2.style.display = show ? 'none' : 'block';
  if (p2) p2.required = !show;
  const mm = document.getElementById('adm-pass-mismatch');
  if (show && mm) mm.style.display = 'none';
  if (!show) checkAdminPassMatch();
}

function checkAdminPassMatch() {
  const show = !!document.getElementById('adm-show-pass')?.checked;
  const mm = document.getElementById('adm-pass-mismatch');
  if (show) {
    if (mm) mm.style.display = 'none';
    return true;
  }
  const p1 = document.getElementById('adm-new-pass')?.value || '';
  const p2 = document.getElementById('adm-new-pass2')?.value || '';
  const mismatch = p2.length > 0 && p1 !== p2;
  if (mm) mm.style.display = mismatch ? 'block' : 'none';
  return p1 === p2;
}

async function submitAdminPassword(e) {
  e.preventDefault();
  const show = !!document.getElementById('adm-show-pass')?.checked;
  const oldPass = document.getElementById('adm-old-pass').value;
  const newPass = document.getElementById('adm-new-pass').value;
  const newPass2 = document.getElementById('adm-new-pass2')?.value || '';
  if (!show && newPass !== newPass2) {
    const mm = document.getElementById('adm-pass-mismatch');
    if (mm) mm.style.display = 'block';
    toast('Las contraseñas nuevas no coinciden', 'err');
    document.getElementById('adm-new-pass2')?.focus();
    return;
  }
  try {
    const r = await req('/api/auth/password', {
      method: 'POST',
      body: JSON.stringify({
        old: oldPass,
        new: newPass
      })
    });
    mustChangePassword = false;
    adminPassForced = false;
    closeModal('modal-admin-pass');
    document.getElementById('btn-admin-pass').classList.remove('btn-warn-pulse');
    if (r && r.relogin) {
      clearSessionState();
      document.getElementById('login-pass').value = '';
      showModal('modal-login');
      toast('Contraseña actualizada. Inicia sesión con tu nueva clave.', 'ok');
    } else {
      toast('Contraseña del panel actualizada', 'ok');
    }
  } catch (err) {
    toast(err.message, 'err');
  }
}

// ---------------------------------------------------------------- 1. INICIO
async function loadHome() {
  try {
    const h = await req('/api/home');
    document.getElementById('top-host').innerText = h.hostname;
    updatePageTitle(h.version || currentVersion, h.hostname);
    document.getElementById('top-cpu').innerText = h.cpu.toFixed(1) + '%';
    const ramTot = h.mem.MemTotal || (512 << 20);
    const ramAvail = h.mem.MemAvailable || 0;
    const ramUsed = ramTot - ramAvail;
    document.getElementById('top-ram').innerText = formatBytes(ramUsed) + ' / ' + formatBytes(ramTot);
    document.getElementById('top-uptime').innerText = formatUptime(h.uptime);

    document.getElementById('sys-version').innerText = h.product + ' ' + (h.fullVersion || h.version);
    document.getElementById('sys-kernel').innerText = h.kernel;
    document.getElementById('sys-cpumodel').innerText = h.cpuModel;
    document.getElementById('ram-total').innerText = formatBytes(ramTot);
    document.getElementById('ram-avail').innerText = formatBytes(ramAvail);
    document.getElementById('swap-total').innerText = formatBytes(h.mem.SwapTotal || 0);
    document.getElementById('swap-used').innerText = formatBytes((h.mem.SwapTotal || 0) - (h.mem.SwapFree || 0));

    document.getElementById('home-temps-list').innerHTML = (h.temps || []).map(t =>
      `<div class="kv-row"><span class="k">${esc(t.name)}:</span><span class="v">${Number(t.c || 0).toFixed(1)} °C</span></div>`
    ).join('') || '<div class="kv-row"><span class="k">Sin sensores</span></div>';

    document.getElementById('home-ips-list').innerHTML = (h.ifaces || []).map(i =>
      `<div class="kv-row"><span class="k">${esc(i.iface)}:</span><span class="v">${esc((i.addrs || []).join(', ') || 'Sin enlace')}</span></div>`
    ).join('');

    const mdWarn = document.getElementById('home-md-warn');
    const mdWarnTxt = document.getElementById('home-md-warn-txt');
    const espBtn = document.getElementById('home-esp-sync-btn');
    const degSys = Array.isArray(h.degradedSysArrays) ? h.degradedSysArrays : [];
    const bh = h.osBootHealth || {};
    if (mdWarn && mdWarnTxt) {
      if (degSys.length > 0) {
        mdWarnTxt.innerText = '⚠ RAID del sistema degradado (' + degSys.map(a => '/dev/' + a.name + ' [' + (a.status || a.state || 'degraded') + ']').join(', ') + '). Añade o sustituye la unidad desde Unidades y Volúmenes.';
        if (espBtn) espBtn.style.display = 'none';
        mdWarn.style.display = 'flex';
      } else if (bh.espDual && !bh.espSynced) {
        mdWarnTxt.innerText = '⚠ ESP secundaria desincronizada: ' + (bh.espDetail || 'Sincroniza el arranque EFI de respaldo.');
        if (espBtn) espBtn.style.display = '';
        mdWarn.style.display = 'flex';
      } else {
        if (espBtn) espBtn.style.display = 'none';
        mdWarn.style.display = 'none';
      }
    }
    if (typeof h.dockerSupported === 'boolean') {
      const dTab = document.getElementById('apps-subtab-docker');
      if (dTab) dTab.style.display = h.dockerSupported ? '' : 'none';
      if (h.dockerSupported && pendingAppsSubtab === 'docker') {
        pendingAppsSubtab = '';
        switchAppsSubtab('docker');
      }
    }

    renderBays(h.bays || []);
    renderExtPorts(h.extPorts || []);

    const volBox = document.getElementById('home-volumes-list');
    if (volBox) {
      volBox.innerHTML = (h.volumes || []).map(v => {
        const pct = v.size > 0 ? Math.min(100, Math.max(0, v.used / v.size * 100)).toFixed(1) : '0';
        const col = Number(pct) > 90 ? 'red' : (Number(pct) > 75 ? 'amber' : 'green');
        return `<div style="margin-bottom:8px;">
          <div style="display:flex; justify-content:space-between; font-size:11px; margin-bottom:3px;">
            <span><b>${esc(v.mount || v.label || v.dev)}</b> <span style="color:var(--text-dim);">(${esc(v.dev || '')})</span></span>
            <span>${formatBytes(v.avail)} libres / ${formatBytes(v.size)} (${pct}%)</span>
          </div>
          <div class="prog-bar"><div class="prog-fill ${col}" style="width:${pct}%;"></div></div>
        </div>`;
      }).join('') || '<div style="color:var(--text-dim);">No hay volúmenes montados</div>';
    }

    const appsBox = document.getElementById('home-apps-list');
    if (appsBox) {
      const visibleApps = (h.appsSummary || []).filter(a => a.status !== 'No instalado');
      appsBox.innerHTML = visibleApps.map(a =>
        `<div class="kv-row" style="cursor:pointer;" data-act="jump-tab" data-tab="${esc(a.tab)}" data-subtab="${esc(a.subtab || '')}">
          <span class="k">${esc(a.name)}:</span>
          <span class="v"><span class="status-tag ${a.running ? 'status-green' : ''}">${esc(a.status)}</span></span>
        </div>`
      ).join('') || '<div class="kv-row"><span class="k">Sin servicios</span></div>';
    }

    applyPlatformBranding(h.platform, h.arch, h.version, h.hostname, h.model, h.fullVersion);
    if (h.lcd) {
      const defL1 = currentPlatform === 'pc' ? 'JecoNAS OS' : 'ReadyNAS 104';
      const l1 = (h.lcd.line1 || defL1).padEnd(16, ' ');
      const l2 = (h.lcd.line2 || ('JecoNAS ' + h.version)).padEnd(16, ' ');
      const p1 = document.getElementById('lcd-cfg-preview-1');
      const p2 = document.getElementById('lcd-cfg-preview-2');
      if (p1) p1.innerText = l1;
      if (p2) p2.innerText = l2;
      const lst = document.getElementById('lcd-status');
      if (lst) lst.innerText = h.lcd.present ? 'ACTIVO (/dev/lcd)' : 'NO DETECTADO';
    }

    window.homeSampleIntervalSec = Number(h.sampleIntervalSec || 2);
    cpuHistory = h.cpuHist || [];
    homeRamHist = h.ramHist || [];
    homeSwapHist = h.swapHist || [];
    homeCpuTempHist = h.cpuTempHist || [];
    homeDiskTempHist = h.diskTempHist || [];

    homeNetSeries = h.netSeries || { all: { rx: h.netRxHist || [], tx: h.netTxHist || [] } };
    const netSel = document.getElementById('home-net-sel');
    if (netSel && h.netChoices) {
      const sig = h.netChoices.map(c => c.id + ':' + c.label).join('|');
      if (sig !== homeNetSig) {
        homeNetSig = sig;
        netSel.innerHTML = h.netChoices.map(c => `<option value="${esc(c.id)}">${esc(c.label)}</option>`).join('');
      }
      if (homeNetSeries[selectedHomeNet]) netSel.value = selectedHomeNet;
      else { selectedHomeNet = 'all'; netSel.value = 'all'; }
    }

    homeDiskSeries = h.diskSeries || { all: { read: h.diskReadHist || [], write: h.diskWriteHist || [] } };
    const diskSel = document.getElementById('home-disk-sel');
    if (diskSel && h.diskChoices) {
      const sig = h.diskChoices.map(c => c.id + ':' + c.label).join('|');
      if (sig !== homeDiskSig) {
        homeDiskSig = sig;
        diskSel.innerHTML = h.diskChoices.map(c => `<option value="${esc(c.id)}">${esc(c.label)}</option>`).join('');
      }
      if (homeDiskSeries[selectedHomeDisk]) diskSel.value = selectedHomeDisk;
      else { selectedHomeDisk = 'all'; diskSel.value = 'all'; }
    }

    if (homeMetricsRange === 'live') {
      renderHomeChartsFromLive(h);
    } else if (!homeHistCache || (Date.now() - homeHistLastFetchAt >= 30000)) {
      fetchAndRenderMetricsHistory(homeMetricsRange);
    }

    const updBadge = document.getElementById('top-updates-badge');
    if (updBadge) {
      const tot = Number(h.pendingUpdates || 0);
      const sec = Number(h.securityUpdates || 0);
      const fwNew = !!(h.fwUpdateAvailable && h.fwLatestVersion);
      if (fwNew || tot > 0) {
        updBadge.style.display = 'inline-block';
        updBadge.className = 'status-tag ' + (sec > 0 ? 'status-red' : 'status-yellow');
        if (fwNew && tot > 0) {
          updBadge.innerText = sec > 0 ? `⬆ FW ${h.fwLatestVersion} · ${sec} seg.` : `⬆ FW ${h.fwLatestVersion} · ${tot} APT`;
        } else if (fwNew) {
          updBadge.innerText = `⬆ JecoNAS ${h.fwLatestVersion}`;
        }
        if (fwNew) {
          try {
            const seenFw = localStorage.getItem('jeconas_last_fw_notif_v1') || '';
            if (seenFw !== String(h.fwLatestVersion)) {
              localStorage.setItem('jeconas_last_fw_notif_v1', String(h.fwLatestVersion));
              recordNotif(`Nueva actualización de firmware disponible: JecoNAS OS ${h.fwLatestVersion}.`, 'warn');
            }
          } catch (_) {}
        } else if (tot > 0) {
          updBadge.innerText = sec > 0 ? `⚠ ${sec} seg. / ${tot} act.` : `⬆ ${tot} act.`;
        }
      } else {
        updBadge.style.display = 'none';
      }
    }
  } catch (e) { console.error('loadHome error:', e); }
}

function onHomeNetChange() {
  if (homeMetricsRange !== 'live') return;
  const sel = document.getElementById('home-net-sel');
  if (sel) selectedHomeNet = sel.value || 'all';
  drawHomeNetChart();
}

function formatRateKB(kbs) {
  const v = Number(kbs || 0);
  if (v >= 1048576) return (v / 1048576).toFixed(2) + ' GB/s';
  if (v >= 1024) return (v / 1024).toFixed(2) + ' MB/s';
  return v.toFixed(1) + ' KB/s';
}

function formatRateAxisKB(kbs) {
  const v = Number(kbs || 0);
  if (v <= 0) return '0';
  if (v >= 1048576) return (v / 1048576).toFixed(v >= 10485760 ? 0 : 1) + ' GB/s';
  if (v >= 1024) return (v / 1024).toFixed(v >= 10240 ? 0 : 1) + ' MB/s';
  return Math.round(v) + ' KB/s';
}

function niceRateCeiling(rawMax) {
  if (!isFinite(rawMax) || rawMax < 0) rawMax = 0;
  const ceiling = Math.max(10, rawMax * 1.18);
  const unit = ceiling >= 1048576 ? 1048576 : (ceiling >= 1024 ? 1024 : 1);
  const val = ceiling / unit;
  const pow10 = Math.pow(10, Math.floor(Math.log10(val)));
  const norm = val / pow10;
  let nice = 10;
  if (norm <= 1.2) nice = 1.2;
  else if (norm <= 2) nice = 2;
  else if (norm <= 3) nice = 3;
  else if (norm <= 5) nice = 5;
  else nice = 10;
  return nice * pow10 * unit;
}

function renderExtPorts(ports) {
  const box = document.getElementById('home-ext-ports');
  if (!box) return;
  if (!ports || !ports.length) {
    if (currentPlatform === 'pc') {
      box.innerHTML = `<div class="ext-port-slot" style="grid-column:span 4;"><span class="ext-port-lbl">PUERTOS EXTERNOS (USB / eSATA)</span><span class="ext-port-val">Sin dispositivos conectados</span></div>`;
    } else {
      box.innerHTML = '';
    }
    return;
  }
  box.innerHTML = ports.map(p => {
    const conn = !!p.connected;
    const val = conn ? (p.detail ? `${p.status} · ${p.detail}` : p.status) : (p.status || 'Libre');
    return `<div class="ext-port-slot ${conn ? 'connected' : ''}" title="${esc(p.label)}: ${esc(val)}">
      <span class="ext-port-lbl">${esc(p.label)}</span>
      <span class="ext-port-val">${esc(val)}</span>
    </div>`;
  }).join('');
}

function drawHomeNetChart() {
  const s = homeNetSeries[selectedHomeNet] || homeNetSeries.all || { rx: [], tx: [] };
  const rxH = s.rx || [], txH = s.tx || [];
  const winSec = Math.max(2, (Math.max(rxH.length, txH.length) > 1 ? Math.max(rxH.length, txH.length) - 1 : 30) * (window.homeSampleIntervalSec || 2));
  drawMultiChart('net-chart', [
    { data: rxH, color: '#38bdf8', fill: 'rgba(56, 189, 248, 0.16)' },
    { data: txH, color: '#22c55e', fill: 'rgba(34, 197, 94, 0.12)' }
  ], { windowSec: winSec, niceFn: niceRateCeiling, formatY: formatRateAxisKB });
  const netLbl = document.getElementById('net-chart-lbl');
  if (netLbl) {
    const rxNow = rxH.length ? rxH[rxH.length - 1] : 0;
    const txNow = txH.length ? txH[txH.length - 1] : 0;
    netLbl.innerText = `↓ Bajada ${formatRateKB(rxNow)}  |  ↑ Subida ${formatRateKB(txNow)}`;
  }
}

function onHomeDiskChange() {
  if (homeMetricsRange !== 'live') return;
  const sel = document.getElementById('home-disk-sel');
  if (sel) selectedHomeDisk = sel.value || 'all';
  drawHomeDiskChart();
}

function drawHomeDiskChart() {
  const s = homeDiskSeries[selectedHomeDisk] || homeDiskSeries.all || { read: [], write: [], readIops: [], writeIops: [] };
  const rdH = s.read || [], wrH = s.write || [];
  const riH = s.readIops || [], wiH = s.writeIops || [];
  const winSec = Math.max(2, (Math.max(rdH.length, wrH.length) > 1 ? Math.max(rdH.length, wrH.length) - 1 : 30) * (window.homeSampleIntervalSec || 2));
  drawMultiChart('disk-chart', [
    { data: rdH, color: '#a855f7', fill: 'rgba(168, 85, 247, 0.16)' },
    { data: wrH, color: '#f59e0b', fill: 'rgba(245, 158, 11, 0.12)' }
  ], { windowSec: winSec, niceFn: niceRateCeiling, formatY: formatRateAxisKB });
  const dskLbl = document.getElementById('disk-chart-lbl');
  if (dskLbl) {
    const rdNow = rdH.length ? rdH[rdH.length - 1] : 0;
    const wrNow = wrH.length ? wrH[wrH.length - 1] : 0;
    const riNow = riH.length ? Math.round(riH[riH.length - 1]) : 0;
    const wiNow = wiH.length ? Math.round(wiH[wiH.length - 1]) : 0;
    dskLbl.innerText = `Lectura ${formatRateKB(rdNow)} (${riNow} IOPS)  |  Escritura ${formatRateKB(wrNow)} (${wiNow} IOPS)  |  Total ${riNow + wiNow} IOPS`;
  }
}

function renderBays(bays) {
  const sysCard = document.getElementById('home-sysdisks-card');
  const sysCont = document.getElementById('home-sysdisks-container');
  const dataCont = document.getElementById('home-bays-container');
  if (currentPlatform === 'pc') {
    const sysDisks = (bays || []).filter(b => b.present && b.system);
    const dataDisks = (bays || []).filter(b => b.present && !b.system);
    if (sysCard && sysCont) {
      sysCard.style.display = sysDisks.length ? '' : 'none';
      sysCont.innerHTML = sysDisks.map((b, idx) => {
        const cls = b.health === 'PASSED' ? 'healthy' : (b.health === 'STANDBY' ? '' : 'warning');
        return `<div class="bay-slot ${cls}">
          <div class="bay-num">OS ${idx + 1} [${esc(b.name)}] <span class="badge-flag">SISTEMA</span></div>
          <div class="bay-title">${esc(b.model || 'Disco')}</div>
          <div class="bay-meta">${formatBytes(b.size)} • ${Number(b.temp || 0)}°C • ${esc(b.health)}</div>
          <div class="bay-meta" style="color:var(--accent-text);">${esc((b.members || []).join(', ') || 'SO / Arranque')}</div>
        </div>`;
      }).join('');
    }
    if (dataCont) {
      dataCont.innerHTML = dataDisks.length ? dataDisks.map((b, idx) => {
        const cls = b.health === 'PASSED' ? 'healthy' : (b.health === 'STANDBY' ? '' : 'warning');
        return `<div class="bay-slot ${cls}">
          <div class="bay-num">DISCO ${idx + 1} [${esc(b.name)}]</div>
          <div class="bay-title">${esc(b.model || 'Disco')}</div>
          <div class="bay-meta">${formatBytes(b.size)} • ${Number(b.temp || 0)}°C • ${esc(b.health)}</div>
          <div class="bay-meta" style="color:var(--accent-text);">${esc((b.members || []).join(', ') || 'Libre')}</div>
        </div>`;
      }).join('') : `<div class="bay-slot empty"><div class="bay-num">DATOS</div><div class="bay-title">SIN DISCOS</div><div class="bay-meta">Sin discos de datos conectados</div></div>`;
    }
    return;
  }
  if (sysCard) sysCard.style.display = 'none';
  dataCont.innerHTML = bays.map(b => {
    if (!b.present) {
      return `<div class="bay-slot empty"><div class="bay-num">BAHÍA ${Number(b.bay)}</div><div class="bay-title">VACÍA</div><div class="bay-meta">Sin disco SATA</div></div>`;
    }
    const cls = b.health === 'PASSED' ? 'healthy' : (b.health === 'STANDBY' ? '' : 'warning');
    const sysTag = b.system ? ' <span class="badge-flag">SISTEMA</span>' : '';
    return `<div class="bay-slot ${cls}">
      <div class="bay-num">BAHÍA ${Number(b.bay)} [${esc(b.name)}]${sysTag}</div>
      <div class="bay-title">${esc(b.model || 'Disco')}</div>
      <div class="bay-meta">${formatBytes(b.size)} • ${Number(b.temp || 0)}°C • ${esc(b.health)}</div>
      <div class="bay-meta" style="color:var(--accent-text);">${esc((b.members || []).join(', ') || (b.system ? 'SO / Arranque' : 'Libre'))}</div>
    </div>`;
  }).join('');
}

function drawHomeTempChart() {
  const cpuT = homeCpuTempHist || [], dskT = homeDiskTempHist || [];
  const winSec = Math.max(2, (Math.max(cpuT.length, dskT.length) > 1 ? Math.max(cpuT.length, dskT.length) - 1 : 30) * (window.homeSampleIntervalSec || 2));
  drawMultiChart('temp-chart', [
    { data: cpuT, color: '#f97316', fill: 'rgba(249, 115, 22, 0.16)' },
    { data: dskT, color: '#38bdf8', fill: 'rgba(56, 189, 248, 0.12)' }
  ], { fixedMax: 90, windowSec: winSec, formatY: v => Math.round(v) + '°C' });
  const lbl = document.getElementById('temp-chart-lbl');
  if (lbl) {
    const cNow = cpuT.length ? cpuT[cpuT.length - 1] : 0;
    const dNow = dskT.length ? dskT[dskT.length - 1] : 0;
    lbl.innerText = `CPU ${cNow.toFixed(1)}°C  |  Máx. Disco ${dNow.toFixed(1)}°C`;
  }
}

function syncHomeChartSelectorsMode() {
  const isLive = homeMetricsRange === 'live';
  const netSel = document.getElementById('home-net-sel');
  const diskSel = document.getElementById('home-disk-sel');
  if (netSel) {
    netSel.disabled = !isLive;
    netSel.title = isLive ? '' : 'El histórico muestra el total LAN agregado';
    netSel.value = isLive ? (homeNetSeries[selectedHomeNet] ? selectedHomeNet : 'all') : 'all';
  }
  if (diskSel) {
    diskSel.disabled = !isLive;
    diskSel.title = isLive ? '' : 'El histórico muestra el total de discos agregado';
    diskSel.value = isLive ? (homeDiskSeries[selectedHomeDisk] ? selectedHomeDisk : 'all') : 'all';
  }
}

function renderHomeChartsFromLive(h) {
  syncHomeChartSelectorsMode();
  drawCpuChart();
  const cpuLbl = document.getElementById('cpu-chart-lbl');
  if (cpuLbl) {
    const cNow = h ? Number(h.cpu || 0) : (cpuHistory.length ? Number(cpuHistory[cpuHistory.length - 1]) : 0);
    cpuLbl.innerText = `Uso actual: ${cNow.toFixed(1)}%`;
  }
  const ramH = homeRamHist || [], swapH = homeSwapHist || [];
  const ramWin = Math.max(2, (ramH.length > 1 ? ramH.length - 1 : 30) * (window.homeSampleIntervalSec || 2));
  drawMultiChart('ram-chart', [
    { data: ramH, color: '#38bdf8', fill: 'rgba(56, 189, 248, 0.18)' },
    { data: swapH, color: '#f59e0b', fill: 'rgba(245, 158, 11, 0.14)' }
  ], { fixedMax: 100, windowSec: ramWin, formatY: v => Math.round(v) + '%' });
  const ramLbl = document.getElementById('ram-chart-lbl');
  if (ramLbl) {
    const ramNow = ramH.length ? ramH[ramH.length - 1] : 0;
    const swapNow = swapH.length ? swapH[swapH.length - 1] : 0;
    ramLbl.innerText = `RAM ${ramNow.toFixed(1)}%  |  Swap ${swapNow.toFixed(1)}%`;
  }
  drawHomeNetChart();
  drawHomeDiskChart();
  drawHomeTempChart();
}

function renderHomeChartsFromHistory(d) {
  if (!d) return;
  syncHomeChartSelectorsMode();
  const winSec = Number(d.windowSec || 3600);
  const pts = Number(d.pointCount || 0);
  const cpuA = d.cpu || [], ramA = d.ram || [], swapA = d.swap || [];
  const rxA = d.netRx || [], txA = d.netTx || [], rdA = d.diskRead || [], wrA = d.diskWrite || [];
  const ctA = d.cpuTemp || [], dtA = d.diskTemp || [];
  const maxOf = arr => arr.length ? Math.max(...arr) : 0;
  const avgOf = arr => arr.length ? arr.reduce((a, b) => a + b, 0) / arr.length : 0;

  drawMultiChart('cpu-chart', [{ data: cpuA, color: '#38bdf8', fill: 'rgba(2, 132, 199, 0.2)' }], {
    fixedMax: 100, windowSec: winSec, formatY: v => Math.round(v) + '%'
  });
  const cpuLbl = document.getElementById('cpu-chart-lbl');
  if (cpuLbl) {
    cpuLbl.innerText = pts < 2
      ? `Recopilando muestras históricas (${d.range}, 1/min)...`
      : `Histórico ${d.range}: media ${avgOf(cpuA).toFixed(1)}% · máx ${maxOf(cpuA).toFixed(1)}%`;
  }

  drawMultiChart('ram-chart', [
    { data: ramA, color: '#38bdf8', fill: 'rgba(56, 189, 248, 0.18)' },
    { data: swapA, color: '#f59e0b', fill: 'rgba(245, 158, 11, 0.14)' }
  ], { fixedMax: 100, windowSec: winSec, formatY: v => Math.round(v) + '%' });
  const ramLbl = document.getElementById('ram-chart-lbl');
  if (ramLbl) ramLbl.innerText = `RAM media ${avgOf(ramA).toFixed(1)}% (máx ${maxOf(ramA).toFixed(1)}%) | Swap ${avgOf(swapA).toFixed(1)}%`;

  drawMultiChart('net-chart', [
    { data: rxA, color: '#38bdf8', fill: 'rgba(56, 189, 248, 0.16)' },
    { data: txA, color: '#22c55e', fill: 'rgba(34, 197, 94, 0.12)' }
  ], { windowSec: winSec, niceFn: niceRateCeiling, formatY: formatRateAxisKB });
  const netLbl = document.getElementById('net-chart-lbl');
  if (netLbl) netLbl.innerText = `Histórico LAN (${d.range}): ↓ máx ${formatRateKB(maxOf(rxA))}  |  ↑ máx ${formatRateKB(maxOf(txA))}`;

  drawMultiChart('disk-chart', [
    { data: rdA, color: '#a855f7', fill: 'rgba(168, 85, 247, 0.16)' },
    { data: wrA, color: '#f59e0b', fill: 'rgba(245, 158, 11, 0.12)' }
  ], { windowSec: winSec, niceFn: niceRateCeiling, formatY: formatRateAxisKB });
  const dskLbl = document.getElementById('disk-chart-lbl');
  if (dskLbl) dskLbl.innerText = `Histórico E/S (${d.range}): Lectura máx ${formatRateKB(maxOf(rdA))}  |  Escritura máx ${formatRateKB(maxOf(wrA))}`;

  drawMultiChart('temp-chart', [
    { data: ctA, color: '#f97316', fill: 'rgba(249, 115, 22, 0.16)' },
    { data: dtA, color: '#38bdf8', fill: 'rgba(56, 189, 248, 0.12)' }
  ], { fixedMax: 90, windowSec: winSec, formatY: v => Math.round(v) + '°C' });
  const tempLbl = document.getElementById('temp-chart-lbl');
  if (tempLbl) tempLbl.innerText = `Histórico ${d.range}: CPU máx ${maxOf(ctA).toFixed(1)}°C  |  Disco máx ${maxOf(dtA).toFixed(1)}°C`;
}

async function fetchAndRenderMetricsHistory(rng) {
  try {
    const d = await req('/api/metrics/history?range=' + encodeURIComponent(rng));
    homeHistCache = d;
    if (homeMetricsRange === rng) renderHomeChartsFromHistory(d);
  } catch (e) {
    toast(e.message, 'err');
  } finally {
    homeHistLastFetchAt = Date.now();
  }
}

function setHomeMetricsRange(rng) {
  if (!['live', '1h', '6h', '24h'].includes(rng)) rng = 'live';
  homeMetricsRange = rng;
  document.querySelectorAll('#metrics-range-bar [data-mrange]').forEach(b => {
    b.classList.toggle('primary', b.dataset.mrange === rng);
  });
  if (rng === 'live') {
    renderHomeChartsFromLive(null);
  } else {
    fetchAndRenderMetricsHistory(rng);
  }
}

function drawCpuChart() {
  const winSec = Math.max(2, (cpuHistory.length > 1 ? cpuHistory.length - 1 : 60) * (window.homeSampleIntervalSec || 2));
  drawMultiChart('cpu-chart', [{ data: cpuHistory, color: '#38bdf8', fill: 'rgba(2, 132, 199, 0.2)' }], {
    fixedMax: 100,
    windowSec: winSec,
    formatY: v => Math.round(v) + '%'
  });
}

function drawMultiChart(id, series, opts = 0) {
  const canvas = document.getElementById(id);
  if (!canvas) return;
  const o = typeof opts === 'number' ? { fixedMax: opts } : (opts || {});
  const fixedMax = o.fixedMax || 0;
  const winSec = o.windowSec || 60;
  const fmtY = o.formatY || (v => String(Math.round(v)));

  const ctx = canvas.getContext('2d');
  const w = canvas.width, h = canvas.height;
  ctx.clearRect(0, 0, w, h);

  const padL = 62, padR = 10, padT = 8, padB = 18;
  const pw = Math.max(40, w - padL - padR);
  const ph = Math.max(30, h - padT - padB);

  let maxVal = fixedMax > 0 ? fixedMax : 10;
  if (!fixedMax) {
    let rawMax = 0;
    series.forEach(s => (s.data || []).forEach(v => { if (v > rawMax) rawMax = v; }));
    maxVal = o.niceFn ? o.niceFn(rawMax) : Math.max(10, rawMax * 1.15);
  }

  // Horizontal & vertical gridlines
  ctx.strokeStyle = '#222733';
  ctx.lineWidth = 1;
  [0, 0.5, 1].forEach(frac => {
    const yy = Math.round(padT + ph * (1 - frac)) + 0.5;
    ctx.beginPath(); ctx.moveTo(padL, yy); ctx.lineTo(padL + pw, yy); ctx.stroke();
  });
  [0, 0.5, 1].forEach(frac => {
    const xx = Math.round(padL + pw * frac) + 0.5;
    ctx.beginPath(); ctx.moveTo(xx, padT); ctx.lineTo(xx, padT + ph); ctx.stroke();
  });

  // Series curves (clipped to plot area)
  ctx.save();
  ctx.beginPath();
  ctx.rect(padL, padT, pw, ph);
  ctx.clip();
  series.forEach(s => {
    const arr = s.data || [];
    if (arr.length < 2) return;
    const step = pw / (arr.length - 1);
    const yAt = v => Math.max(padT + 1, Math.min(padT + ph - 1, padT + ph - (v / maxVal * ph)));
    ctx.beginPath();
    ctx.moveTo(padL, padT + ph);
    arr.forEach((v, i) => ctx.lineTo(padL + i * step, yAt(v)));
    ctx.lineTo(padL + pw, padT + ph);
    ctx.closePath();
    ctx.fillStyle = s.fill;
    ctx.fill();
    ctx.beginPath();
    arr.forEach((v, i) => i === 0 ? ctx.moveTo(padL, yAt(v)) : ctx.lineTo(padL + i * step, yAt(v)));
    ctx.strokeStyle = s.color;
    ctx.lineWidth = 1.6;
    ctx.stroke();
  });
  ctx.restore();

  // Y axis ticks
  ctx.font = '10px "JetBrains Mono", Consolas, monospace';
  ctx.fillStyle = '#9ca3af';
  ctx.textAlign = 'right';
  ctx.textBaseline = 'middle';
  ctx.fillText(fmtY(maxVal), padL - 6, padT + 4);
  ctx.fillText(fmtY(maxVal / 2), padL - 6, padT + ph / 2);
  ctx.fillText(fmtY(0), padL - 6, padT + ph - 2);

  // X axis time ticks
  const fmtTimeTick = sec => {
    if (sec <= 0) return '0s';
    if (sec >= 7200) {
      const hrs = sec / 3600;
      return (Number.isInteger(hrs) ? hrs : hrs.toFixed(1)) + 'h';
    }
    if (sec >= 120) return Math.round(sec / 60) + 'm';
    return Math.round(sec) + 's';
  };
  ctx.textBaseline = 'top';
  ctx.textAlign = 'left';
  ctx.fillText('-' + fmtTimeTick(winSec), padL, padT + ph + 4);
  ctx.textAlign = 'center';
  ctx.fillText('-' + fmtTimeTick(winSec / 2), padL + pw / 2, padT + ph + 4);
  ctx.textAlign = 'right';
  ctx.fillText('Ahora', padL + pw, padT + ph + 4);
}

async function submitLCD(e) {
  e.preventDefault();
  const l1 = document.getElementById('lcd-input-1').value;
  const l2 = document.getElementById('lcd-input-2').value;
  try {
    await req('/api/lcd', { method: 'POST', body: JSON.stringify({ line1: l1, line2: l2 }) });
    const p1 = document.getElementById('lcd-cfg-preview-1');
    const p2 = document.getElementById('lcd-cfg-preview-2');
    if (p1) p1.innerText = l1.padEnd(16, ' ');
    if (p2) p2.innerText = l2.padEnd(16, ' ');
    toast('Texto enviado al LCD frontal (fijado 30 s)', 'ok');
  } catch (err) { toast(err.message, 'err'); }
}

let activeHomeSubtab = 'overview';
let procPollTimer = null;
let procCache = null;

function stopProcPolling() {
  if (procPollTimer) {
    clearInterval(procPollTimer);
    procPollTimer = null;
  }
}

function startProcPolling() {
  stopProcPolling();
  const autoEl = document.getElementById('proc-auto');
  if (!autoEl || autoEl.checked) {
    procPollTimer = setInterval(() => {
      if (currentTab === 'inicio' && activeHomeSubtab === 'procs' && isAuthenticated) {
        loadProcesses();
      } else {
        stopProcPolling();
      }
    }, 3000);
  }
}

function toggleProcAuto() {
  const autoEl = document.getElementById('proc-auto');
  if (autoEl && autoEl.checked) startProcPolling();
  else stopProcPolling();
}

function switchHomeSubtab(sub) {
  if (!['overview', 'procs', 'lcdbtn'].includes(sub)) sub = 'overview';
  activeHomeSubtab = sub;
  ['overview', 'procs', 'lcdbtn'].forEach(s => {
    document.getElementById('home-subtab-' + s)?.classList.toggle('active', sub === s);
    const p = document.getElementById('home-panel-' + s);
    if (p) p.style.display = sub === s ? 'block' : 'none';
  });
  if (sub === 'procs') {
    loadProcesses();
    startProcPolling();
  } else {
    stopProcPolling();
    if (sub === 'lcdbtn') loadLCDButtonConfig();
  }
}

async function loadProcesses() {
  const sort = document.getElementById('proc-sort')?.value || 'cpu';
  try {
    procCache = await req(`/api/processes?sort=${encodeURIComponent(sort)}&limit=60`);
    renderProcesses();
  } catch (e) {
    const tb = document.querySelector('#table-procs tbody');
    if (tb && !procCache) tb.innerHTML = `<tr><td colspan="6" style="color:var(--danger);">${esc(e.message)}</td></tr>`;
  }
}

function renderProcesses() {
  const d = procCache;
  if (!d) return;
  const sCpu = document.getElementById('proc-summary-cpu');
  const sLoad = document.getElementById('proc-summary-load');
  const sRam = document.getElementById('proc-summary-ram');
  const sTot = document.getElementById('proc-summary-total');
  if (sCpu) sCpu.innerText = `${Number(d.cpuPct || 0).toFixed(1)}%`;
  if (sLoad) sLoad.innerText = d.loadAvg || '-';
  if (sRam) sRam.innerText = `${Number(d.memUsedMB || 0)} / ${Number(d.memTotalMB || 0)} MB`;
  if (sTot) sTot.innerText = `${Number(d.total || 0)} (${Number(d.running || 0)} en CPU)`;

  const q = (document.getElementById('proc-filter')?.value || '').trim().toLowerCase();
  const hideIdle = !!document.getElementById('proc-hide-idle')?.checked;
  const items = (d.items || []).filter(p => {
    if (hideIdle && Number(p.cpuPct || 0) <= 0) return false;
    if (q) {
      const hay = `${p.pid} ${p.user} ${p.comm} ${p.cmd}`.toLowerCase();
      if (!hay.includes(q)) return false;
    }
    return true;
  });

  const tb = document.querySelector('#table-procs tbody');
  if (!tb) return;
  tb.innerHTML = items.map(p => {
    const cpu = Number(p.cpuPct || 0);
    const barCol = cpu >= 60 ? 'red' : (cpu >= 25 ? 'amber' : '');
    const stCol = p.state === 'R' ? 'status-green' : (p.state === 'D' ? 'status-yellow' : '');
    const stLbl = p.state === 'R' ? 'Ejecutando (R)' : (p.state === 'D' ? 'E/S Disco (D)' : (p.state || 'S'));
    return `<tr>
      <td style="font-family:var(--font-mono);">${Number(p.pid)}</td>
      <td>${esc(p.user || '-')}</td>
      <td>
        <div style="display:flex; align-items:center; gap:6px;">
          <span style="min-width:44px; font-family:var(--font-mono); font-weight:${cpu >= 25 ? '700' : '400'}; color:${cpu >= 60 ? 'var(--danger)' : (cpu >= 25 ? '#f59e0b' : 'inherit')};">${cpu.toFixed(1)}%</span>
          <div class="prog-bar" style="flex:1; min-width:55px; height:6px;"><div class="prog-fill ${barCol}" style="width:${Math.min(100, cpu).toFixed(1)}%;"></div></div>
        </div>
      </td>
      <td style="font-family:var(--font-mono);">${Number(p.rssMB || 0).toFixed(1)} MB <span style="color:var(--text-dim);">(${Number(p.memPct || 0).toFixed(1)}%)</span></td>
      <td><span class="status-tag ${stCol}">${esc(stLbl)}</span></td>
      <td style="font-family:var(--font-mono); font-size:11px; max-width:420px; overflow:hidden; text-overflow:ellipsis; white-space:nowrap;" title="${esc(p.cmd || p.comm)}">${p.kernel ? '<span class="badge-flag" style="margin-right:4px;">KERNEL</span>' : ''}${esc(p.cmd || p.comm)}</td>
    </tr>`;
  }).join('') || '<tr><td colspan="6" style="color:var(--text-dim);">No hay procesos que coincidan con el filtro actual</td></tr>';
}

async function loadLCDButtonConfig() {
  try {
    const r = await req('/api/lcd/config');
    if (r.lcd) {
      const l1 = document.getElementById('lcd-cfg-preview-1');
      const l2 = document.getElementById('lcd-cfg-preview-2');
      if (l1) l1.innerText = (r.lcd.line1 || ('JecoNAS ' + currentVersion)).padEnd(16, ' ');
      if (l2) l2.innerText = (r.lcd.line2 || 'jeconas').padEnd(16, ' ');
    }
    if (r.carousel) {
      const c = r.carousel;
      document.getElementById('lcd-car-en').checked = !!c.carouselEnabled;
      document.getElementById('lcd-car-int').value = c.intervalSec || 5;
      document.getElementById('lcd-car-alert').checked = c.alertOverride !== false;
      document.getElementById('lcd-night-en').checked = !!c.nightMode;
      document.getElementById('lcd-night-start').value = c.nightStart || '23:00';
      document.getElementById('lcd-night-end').value = c.nightEnd || '07:00';
      const set = new Set(c.screens || []);
      document.querySelectorAll('.lcd-scr-chk').forEach(chk => { chk.checked = set.has(chk.value); });
      const c1 = document.getElementById('lcd-custom-1');
      const c2 = document.getElementById('lcd-custom-2');
      if (c1) c1.value = c.customLine1 || '';
      if (c2) c2.value = c.customLine2 || '';
      toggleLCDCustomInputs();
    }
    if (r.button) {
      const b = r.button;
      document.getElementById('btn-short-act').value = b.shortAction || 'lcd_next';
      document.getElementById('btn-long-act').value = b.longAction || 'lcd_temps';
      document.getElementById('btn-long-sec').value = b.longSec || 3;
      document.getElementById('btn-usb-dest').value = b.usbDest || '/data/usb-backup';
      document.getElementById('btn-snap-mount').value = b.snapMount || '/data';
      const wgSel = document.getElementById('btn-wg-iface');
      if (wgSel) {
        const realList = Array.isArray(r.wgIfaces) ? [...r.wgIfaces] : [];
        const list = [...realList];
        const rawSaved = (b.wgIface || '').trim();
        let selectedWg = rawSaved || (realList[0] || 'wg0');
        if (list.length === 0 && !list.includes(selectedWg)) {
          wgSel.innerHTML = `<option value="${esc(selectedWg)}">${esc(selectedWg)} (sin configurar)</option>`;
        } else {
          if (!list.includes(selectedWg)) list.unshift(selectedWg);
          wgSel.innerHTML = list.map(n => `<option value="${esc(n)}">${esc(n)}</option>`).join('');
        }
        wgSel.value = selectedWg;
      }
      document.getElementById('btn-wol-mac').value = b.wolMac || '';
      document.getElementById('btn-script').value = b.script || '';
    }
    toggleButtonParamFields();
    document.getElementById('btn-last-event').innerText = r.lastEvent ? ('Último evento: ' + r.lastEvent) : '';
  } catch (e) { toast(e.message, 'err'); }
}

function toggleButtonParamFields() {
  const s = (document.getElementById('btn-short-act') || {}).value || 'lcd_next';
  const l = (document.getElementById('btn-long-act') || {}).value || 'lcd_temps';
  const map = {
    'btn-param-usb': s === 'usb_backup' || l === 'usb_backup',
    'btn-param-snap': s === 'snapshot' || l === 'snapshot',
    'btn-param-wg': s === 'wg_toggle' || l === 'wg_toggle',
    'btn-param-wol': s === 'wol' || l === 'wol',
    'btn-param-script': s === 'script' || l === 'script',
  };
  let any = false;
  Object.entries(map).forEach(([id, show]) => {
    const el = document.getElementById(id);
    if (el) el.style.display = show ? 'block' : 'none';
    if (show) any = true;
  });
  const box = document.getElementById('btn-params-box');
  if (box) box.style.display = any ? 'block' : 'none';
}

async function saveLCDConfig(e) {
  e.preventDefault();
  const screens = Array.from(document.querySelectorAll('.lcd-scr-chk:checked')).map(c => c.value);
  const payload = {
    carouselEnabled: document.getElementById('lcd-car-en').checked,
    intervalSec: parseInt(document.getElementById('lcd-car-int').value) || 5,
    screens,
    alertOverride: document.getElementById('lcd-car-alert').checked,
    nightMode: document.getElementById('lcd-night-en').checked,
    nightStart: document.getElementById('lcd-night-start').value || '23:00',
    nightEnd: document.getElementById('lcd-night-end').value || '07:00',
    customLine1: (document.getElementById('lcd-custom-1')?.value || '').slice(0, 16),
    customLine2: (document.getElementById('lcd-custom-2')?.value || '').slice(0, 16),
  };
  try {
    await req('/api/lcd/config', { method: 'POST', body: JSON.stringify(payload) });
    toast('Configuración del carrusel LCD guardada', 'ok');
    loadLCDButtonConfig();
  } catch (err) { toast(err.message, 'err'); }
}

async function stepLCD(dir) {
  try {
    const r = await req('/api/lcd/step', { method: 'POST', body: JSON.stringify({ dir }) });
    if (r.lcd) {
      const c1 = document.getElementById('lcd-cfg-preview-1');
      const c2 = document.getElementById('lcd-cfg-preview-2');
      if (c1) c1.innerText = (r.lcd.line1 || '').padEnd(16, ' ');
      if (c2) c2.innerText = (r.lcd.line2 || '').padEnd(16, ' ');
    }
  } catch (err) { toast(err.message, 'err'); }
}

async function saveButtonConfig(e) {
  e.preventDefault();
  const payload = {
    shortAction: document.getElementById('btn-short-act').value,
    longAction: document.getElementById('btn-long-act').value,
    longSec: parseInt(document.getElementById('btn-long-sec').value) || 3,
    usbDest: document.getElementById('btn-usb-dest').value.trim(),
    snapMount: document.getElementById('btn-snap-mount').value.trim(),
    wgIface: document.getElementById('btn-wg-iface').value.trim(),
    wolMac: document.getElementById('btn-wol-mac').value.trim(),
    script: document.getElementById('btn-script').value,
  };
  try {
    await req('/api/button/config', { method: 'POST', body: JSON.stringify(payload) });
    toast('Configuración del botón frontal Backup guardada', 'ok');
    loadLCDButtonConfig();
  } catch (err) { toast(err.message, 'err'); }
}

async function testButton(press) {
  const button = {
    shortAction: document.getElementById('btn-short-act').value,
    longAction: document.getElementById('btn-long-act').value,
    longSec: parseInt(document.getElementById('btn-long-sec').value) || 3,
    usbDest: document.getElementById('btn-usb-dest').value.trim(),
    snapMount: document.getElementById('btn-snap-mount').value.trim(),
    wgIface: document.getElementById('btn-wg-iface').value.trim(),
    wolMac: document.getElementById('btn-wol-mac').value.trim(),
    script: document.getElementById('btn-script').value,
  };
  try {
    const r = await req('/api/button/test', { method: 'POST', body: JSON.stringify({ press, button }) });
    toast(r.msg || 'Acción ejecutada', 'ok');
    if (r.lcd) {
      const c1 = document.getElementById('lcd-cfg-preview-1');
      const c2 = document.getElementById('lcd-cfg-preview-2');
      if (c1) c1.innerText = (r.lcd.line1 || '').padEnd(16, ' ');
      if (c2) c2.innerText = (r.lcd.line2 || '').padEnd(16, ' ');
    }
    if (r.msg) document.getElementById('btn-last-event').innerText = 'Último evento: ' + r.msg;
  } catch (err) { toast(err.message, 'err'); }
}

// ---------------------------------------------------------------- 2. ALMACENAMIENTO
let storSecListenersInit = false;
let syncingStorSection = false;
let createVolBusy = false;

function initStorageSectionPrefs() {
  if (storSecListenersInit) return;
  storSecListenersInit = true;
  ['sec-stor-disks', 'sec-stor-arrays', 'sec-stor-volumes', 'sec-stor-quotas'].forEach(id => {
    const el = document.getElementById(id);
    if (!el) return;
    el.addEventListener('toggle', () => {
      if (syncingStorSection) return;
      try { localStorage.setItem('jn_stor_sec_' + id, el.open ? 'open' : 'closed'); } catch (_) {}
    });
  });
}

function syncStorSectionState(secId, badgeId, count) {
  initStorageSectionPrefs();
  const el = document.getElementById(secId);
  const badge = document.getElementById(badgeId);
  const n = Number(count || 0);
  if (badge) {
    badge.className = 'status-tag ' + (n > 0 ? 'status-green' : '');
    badge.innerText = n > 0 ? String(n) : '0 · vacío';
  }
  if (!el) return;
  let pref = null;
  try { pref = localStorage.getItem('jn_stor_sec_' + secId); } catch (_) {}
  syncingStorSection = true;
  if (pref === 'open') el.open = true;
  else if (pref === 'closed') el.open = false;
  else el.open = n > 0;
  setTimeout(() => { syncingStorSection = false; }, 0);
}

function formatScrubStatus(raw) {
  const txt = String(raw || '').trim();
  if (!txt || txt === '-') return '<span style="color:var(--text-dim);">-</span>';
  const uuidM = txt.match(/UUID:\s*([0-9a-f-]{8,})/i);
  const totalM = txt.match(/Total to scrub:\s*([^\n]+?)(?=\s+(?:Rate|Error|Bytes|Limit|$))/i);
  const rateM = txt.match(/Rate:\s*([^\s\n]+)/i);
  const errM = txt.match(/Error summary:\s*([^\n]+)/i);
  const durM = txt.match(/Scrub started:[\s\S]*?Status:\s*([^\n]+?)(?=\s+Duration:|$)/i);
  const lines = [];
  if (errM) {
    const errTxt = errM[1].trim();
    const okErr = /no errors/i.test(errTxt);
    lines.push(`<span class="status-tag ${okErr ? 'status-green' : 'status-red'}" style="font-size:9px;">${esc(errTxt)}</span>`);
  } else if (durM) {
    lines.push(`<b>${esc(durM[1].trim())}</b>`);
  } else if (/no stats available/i.test(txt)) {
    lines.push('<span style="color:var(--text-dim);">Sin ejecución previa</span>');
  }
  if (totalM || rateM) {
    const parts = [];
    if (totalM) parts.push('Total: ' + totalM[1].trim());
    if (rateM) parts.push('Vel: ' + rateM[1].trim());
    lines.push(`<div>${esc(parts.join(' · '))}</div>`);
  }
  if (uuidM) {
    lines.push(`<div class="scrub-uuid" title="UUID: ${esc(uuidM[1])}">UUID: ${esc(uuidM[1].slice(0, 8))}…</div>`);
  }
  if (lines.length === 0) return `<div class="scrub-cell">${esc(txt)}</div>`;
  return `<div class="scrub-cell">${lines.join('')}</div>`;
}

async function loadStorage() {
  loadMaintenance();
  try {
    const s = await req('/api/storage');
    storageCache = s;

    // Unidades físicas (HDD / SSD)
    const disksList = s.disks || [];
    document.querySelector('#table-disks tbody').innerHTML = disksList.map(d => {
      const inRaid = (d.members && d.members.length > 0);
      const dn = esc(d.name);
      const hasFreeData = !!(d.dataFree || (s.free || []).some(f => f.name === d.name || f.name === 'prep:' + d.name || (f.name && f.name.startsWith(d.name) && f.name.length > d.name.length)));
      const stateLbl = d.system
        ? (hasFreeData
          ? '<span class="badge-flag" style="border-color:var(--success);color:var(--success);" title="Contiene partición SO y espacio libre para crear/ampliar volúmenes de datos">SISTEMA · Datos libres</span>'
          : '<span class="badge-flag">SISTEMA</span>')
        : (inRaid ? esc(d.members.join(', ')) : '<span style="color:var(--success);">Libre</span>');
      const bayCol = currentPlatform === 'pc' ? (d.system ? 'OS' : 'Unidad ' + Number(d.bay)) : ('Bahía ' + Number(d.bay));
      const isSSD = !d.rota;
      const typeTags = (isSSD ? '<span class="badge-flag" style="border-color:var(--accent);color:var(--accent-text);">SSD</span>' : (d.rpm ? Number(d.rpm) + ' RPM' : 'HDD')) +
        (d.trimSupported ? ' <span class="badge-flag" title="Soporta TRIM / discard">TRIM</span>' : '');
      const lifeBadge = isSSD && typeof d.ssdLifePct === 'number' && d.ssdLifePct >= 0
        ? `<div style="margin-top:3px;"><span class="status-tag ${d.ssdLifePct > 30 ? 'status-green' : (d.ssdLifePct > 15 ? 'status-yellow' : 'status-red')}" style="font-size:9px;">Vida SSD: ${Number(d.ssdLifePct)}%</span></div>`
        : '';
      return `<tr>
        <td><b>${bayCol}</b></td>
        <td><code>${dn}</code></td>
        <td>${esc(d.model)}</td>
        <td><code>${esc(d.serial)}</code></td>
        <td>${formatBytes(d.size)}</td>
        <td>${typeTags}</td>
        <td>${d.temp ? Number(d.temp) + ' °C' : '-'}</td>
        <td><span class="status-tag ${d.health === 'PASSED' ? 'status-green' : 'status-yellow'}">${esc(d.health)}</span>${lifeBadge}</td>
        <td>${Number(d.realloc || 0)}</td>
        <td>${Number(d.powerOnHours || 0)} h</td>
        <td>${stateLbl}</td>
        <td>
          <div class="btn-group">
            <button class="wb-btn" data-act="smart" data-dev="${dn}">Ver SMART</button>
            <button class="wb-btn" data-act="smart-short" data-dev="${dn}">Test Corto</button>
            <button class="wb-btn" data-act="smart-long" data-dev="${dn}">Test Largo</button>
            ${!inRaid && !d.system ? `<button class="wb-btn danger" data-act="wipe" data-dev="${dn}">Limpiar</button>` : ''}
          </div>
        </td>
      </tr>`;
    }).join('') || '<tr><td colspan="12">No se detectaron unidades físicas</td></tr>';
    syncStorSectionState('sec-stor-disks', 'badge-stor-disks', disksList.length);

    // Arrays RAID (separar volúmenes de datos vs particiones internas del sistema md0/md1)
    const isSysArr = a => !!(a.system || a.name === 'md0' || a.name === 'md1');
    const renderArrRow = (a, isSys) => {
      const an = esc(a.name);
      const sysRole = a.name === 'md0' ? 'SO (raíz)' : (a.name === 'md1' ? 'Swap' : 'SISTEMA');
      return `<tr>
        <td><b>/dev/${an}</b>${isSys ? ` <span class="badge-flag" style="margin-left:6px;">${sysRole}</span>` : ''}</td>
        <td><span class="badge-flag flag-r">${esc((a.level || '').toUpperCase())}</span></td>
        <td>${esc(a.state)}</td>
        <td>${(a.devices || []).map(x => `${esc(x.name)}[${esc(x.role)}]${x.faulty ? '<span style="color:var(--danger);">(F)</span>' : ''}`).join(', ')}</td>
        <td>${formatBytes(a.blocks * 1024)}</td>
        <td>${esc(a.progress || a.status || 'OK Sincronizado')}</td>
        <td>
          <div class="btn-group">
            ${(a.status || '').includes('_') || (a.devices || []).some(d => d.faulty) ? `<button class="wb-btn primary" data-act="arr-replace-wiz" data-arr="${an}">Asistente reemplazo</button>` : ''}
            <button class="wb-btn" data-act="arr-members" data-arr="${an}">Miembros</button>
            <button class="wb-btn" data-act="arr-check" data-arr="${an}">Check</button>
            ${!isSys && (a.level === 'raid1' || a.level === 'raid5') ? `<button class="wb-btn" data-act="arr-migrate" data-arr="${an}">Migrar / Crecer</button>` : ''}
            ${!isSys ? `<button class="wb-btn" data-act="arr-expand" data-arr="${an}">Expandir</button>` : ''}
            ${!isSys ? `<button class="wb-btn danger" data-act="arr-del" data-arr="${an}">Eliminar</button>` : ''}
          </div>
        </td>
      </tr>`;
    };
    const allArrays = s.arrays || [];
    const dataArrays = allArrays.filter(a => !isSysArr(a));
    const sysArrays = allArrays.filter(isSysArr);

    document.querySelector('#table-arrays tbody').innerHTML = dataArrays.map(a => renderArrRow(a, false)).join('') ||
      '<tr><td colspan="7" style="color:var(--text-dim);">No hay arrays RAID mdadm de datos — JBOD y Single usan Btrfs nativo y aparecen en Volúmenes. Usa "+ Crear Array / Volumen" para crear uno.</td></tr>';
    syncStorSectionState('sec-stor-arrays', 'badge-stor-arrays', dataArrays.length);

    const sysDetails = document.getElementById('sys-arrays-details');
    const sysTbody = document.querySelector('#table-sys-arrays tbody');
    const sysBadge = document.getElementById('sys-arrays-badge');
    if (sysDetails && sysTbody) {
      if (sysArrays.length > 0) {
        sysDetails.style.display = '';
        sysTbody.innerHTML = sysArrays.map(a => renderArrRow(a, true)).join('');
        const degraded = sysArrays.some(a =>
          (a.status || '').includes('_') ||
          (a.devices || []).some(d => d.faulty) ||
          (a.progress && !/ok|sincronizado/i.test(a.progress))
        );
        if (degraded) sysDetails.open = true;
        if (sysBadge) {
          sysBadge.className = 'status-tag ' + (degraded ? 'status-yellow' : 'status-green');
          const hasMd0 = sysArrays.some(a => a.name === 'md0');
          const hasMd1 = sysArrays.some(a => a.name === 'md1');
          sysBadge.innerText = degraded
            ? `${sysArrays.length} particiones · Degradado / Sincronizando`
            : (hasMd0 && hasMd1 ? `${sysArrays.length} particiones · SO + Swap OK` : `${sysArrays.length} particiones · OK`);
        }
      } else {
        sysDetails.style.display = 'none';
        sysTbody.innerHTML = '';
      }
    }

    // Estado OS Boot Health (RAID1 / ESP dual x86-64)
    const osBanner = document.getElementById('os-boot-health-banner');
    const osTxt = document.getElementById('os-boot-health-txt');
    const osEspBtn = document.getElementById('stor-esp-sync-btn');
    if (osBanner && osTxt) {
      const bh = s.osBootHealth || {};
      if (bh.mdDegraded) {
        osTxt.innerText = '⚠ RAID del sistema (/dev/' + (bh.mdDevice || 'md0') + ') degradado [' + (bh.mdStatus || bh.mdState || '') + ']. Usa "Asistente reemplazo" para restaurar la redundancia.';
        if (osEspBtn) osEspBtn.style.display = 'none';
        osBanner.style.display = 'flex';
      } else if (bh.espDual && !bh.espSynced) {
        osTxt.innerText = '⚠ ESP secundaria desincronizada: ' + (bh.espDetail || 'Sincroniza el cargador EFI en el segundo disco.');
        if (osEspBtn) osEspBtn.style.display = '';
        osBanner.style.display = 'flex';
      } else {
        if (osEspBtn) osEspBtn.style.display = 'none';
        osBanner.style.display = 'none';
      }
    }

    // Estado global fstrim.timer
    const trimBadge = document.getElementById('stor-trim-badge');
    const volsList = s.volumes || [];
    const anyTrimVol = volsList.some(v => v.trimSupported) || disksList.some(d => d.trimSupported);
    if (trimBadge) {
      const tr = s.trim || {};
      if (anyTrimVol) {
        trimBadge.style.display = '';
        trimBadge.className = 'status-tag ' + (tr.timerEnabled ? 'status-green' : 'status-yellow');
        const lastTxt = tr.lastManualRun ? ` · Último manual: ${tr.lastManualRun}` : (tr.lastTrigger ? ` · Último timer: ${tr.lastTrigger}` : '');
        trimBadge.innerText = `TRIM semanal: ${tr.timerEnabled ? 'Activo' : 'Inactivo'}${lastTxt}`;
      } else {
        trimBadge.style.display = 'none';
      }
    }

    // Volúmenes (Btrfs + NTFS / ext4 / exFAT / FAT32)
    document.querySelector('#table-volumes tbody').innerHTML = volsList.map(v => {
      const pct = v.size > 0 ? Math.min(100, Math.max(0, v.used / v.size * 100)).toFixed(1) : '0';
      const vm = esc(v.mount);
      const vd = esc(v.dev);
      const fs = String(v.fstype || (v.isBtrfs !== false ? 'btrfs' : '')).toUpperCase();
      const isBtrfs = v.isBtrfs !== false && (!v.fstype || v.fstype === 'btrfs');
      const vlbl = esc((v.mount || v.dev || '').replace(/^\//, ''));
      const roTag = v.mounted && v.readOnly ? ' <span class="status-tag status-yellow">RO</span>' : '';
      const usbTag = v.removable ? ' <span class="badge-flag">USB</span>' : '';
      const trimTag = v.trimSupported ? ' <span class="badge-flag" title="Soporta TRIM / discard">TRIM</span>' : '';
      const raidTrimWarn = v.trimRaidWarn ? '<div style="margin-top:3px;"><span class="status-tag status-yellow" style="font-size:9px;" title="mdadm RAID 5/6 no propaga TRIM a SSD por defecto">RAID 5/6 sin pass-through TRIM</span></div>' : '';
      const devExtra = (v.devices && v.devices.length > 1) ? ` <span class="badge-flag" title="${esc(v.devices.join(', '))}">+${v.devices.length - 1} ud.</span>` : '';
      return `<tr>
        <td><code>${esc(v.source)}</code>${devExtra}${usbTag}${trimTag}${raidTrimWarn}</td>
        <td><b>${esc(v.label || '-')}</b> <span class="badge-flag ${isBtrfs ? 'flag-r' : ''}">${esc(fs || 'BTRFS')}</span></td>
        <td><b>${v.mounted ? vm + roTag : '<span style="color:var(--warning);">(Desmontado)</span>'}</b></td>
        <td>${formatBytes(v.size)}</td>
        <td>${v.mounted ? formatBytes(v.used) : '-'}</td>
        <td>${v.mounted ? formatBytes(v.avail) : '-'}</td>
        <td width="110">
          <div class="prog-bar"><div class="prog-fill green" style="width:${pct}%;"></div></div>
          <div style="font-size:9px; text-align:center;">${v.mounted ? pct + '%' : '-'}</div>
        </td>
        <td>${isBtrfs ? formatScrubStatus(v.scrub) : '-'}</td>
        <td><span style="font-size:10px;">${isBtrfs ? esc(v.balance || '-') : '-'}</span></td>
        <td>
          <div class="btn-group">
            ${v.mounted ? (
              `<button class="wb-btn primary" data-act="vol-explore" data-mount="${vm}">📂 Explorar</button>` +
              (isBtrfs ? (
                `<button class="wb-btn" data-act="vol-add-disk" data-mount="${vm}">+ Añadir unidad</button>` +
                (v.scrubRunning
                  ? `<button class="wb-btn danger" data-act="scrub-cancel" data-mount="${vm}">Parar Scrub</button>`
                  : `<button class="wb-btn" data-act="scrub-start" data-mount="${vm}">Scrub</button>`) +
                (v.balanceRunning
                  ? `<button class="wb-btn danger" data-act="bal-cancel" data-mount="${vm}">Parar Balance</button>`
                  : `<button class="wb-btn" data-act="bal-start" data-mount="${vm}">Balance</button>`)
              ) : '') +
              (v.trimSupported ? `<button class="wb-btn" data-act="vol-trim" data-mount="${vm}" title="Ejecutar fstrim -v en ${vm}">TRIM</button>` : '') +
              `<button class="wb-btn" data-act="umount" data-mount="${vm}">Desmontar</button>`
            ) : `<button class="wb-btn primary" data-act="mount" data-dev="${vd}">Montar</button>`}
            ${isBtrfs && !(v.dev || '').startsWith('md') ? `<button class="wb-btn danger" data-act="vol-del" data-uuid="${esc(v.uuid)}" data-label="${vlbl}">Eliminar</button>` : ''}
          </div>
        </td>
      </tr>`;
    }).join('') || '<tr><td colspan="10">No hay volúmenes detectados</td></tr>';
    syncStorSectionState('sec-stor-volumes', 'badge-stor-volumes', volsList.length);
    loadQuotas();

    // Snapshots Btrfs
    document.querySelector('#table-snapshots tbody').innerHTML = (s.snapshots || []).map(sn => `
      <tr>
        <td><b>${esc(sn.mount)}</b></td>
        <td><b>${esc(sn.name)}</b></td>
        <td><code>${esc(sn.path)}</code></td>
        <td>${esc(sn.created)}</td>
        <td><button class="wb-btn danger" data-act="snap-del" data-mount="${esc(sn.mount)}" data-name="${esc(sn.name)}">Borrar</button></td>
      </tr>
    `).join('') || '<tr><td colspan="5">No hay snapshots creados</td></tr>';

    // Programación automática de snapshots
    const mountedVols = (s.volumes || []).filter(v => v.mounted && v.mount !== '/');
    const schedSel = document.getElementById('snap-sched-mount');
    schedSel.innerHTML = mountedVols.map(v => `<option value="${esc(v.mount)}">${esc(v.mount)}</option>`).join('') || '<option value="">(Sin volumen)</option>';
    if (s.snapSchedule) {
      const sc = s.snapSchedule;
      document.getElementById('snap-sched-enabled').checked = !!sc.enabled;
      if (sc.mount && mountedVols.some(v => v.mount === sc.mount)) schedSel.value = sc.mount;
      document.getElementById('snap-sched-freq').value = sc.frequency || 'daily';
      document.getElementById('snap-sched-keep').value = sc.keep || 7;
      const tag = document.getElementById('snap-sched-tag');
      const freqLbl = { hourly: 'Cada hora', daily: 'Diario', weekly: 'Semanal', monthly: 'Mensual' }[sc.frequency] || sc.frequency;
      tag.className = 'status-tag ' + (sc.enabled ? 'status-green' : '');
      tag.innerText = sc.enabled ? `AUTO: ${freqLbl} (${sc.mount}, máx. ${sc.keep})` : 'AUTO: DESACTIVADO';
      setSubtabDot('dot-stor-snaps', sc.enabled ? 'on' : '');
      toggleSnapAutoInputs();
    }
  } catch (e) { toast(e.message, 'err'); }
}

function toggleSnapAutoInputs() {
  const en = !!document.getElementById('snap-sched-enabled')?.checked;
  const wrap = document.getElementById('snap-sched-wrap');
  if (wrap) wrap.style.display = en ? 'flex' : 'none';
}

function toggleMaintInputs() {
  const sm = !!document.getElementById('maint-smart-en')?.checked;
  const sc = !!document.getElementById('maint-scrub-en')?.checked;
  const w1 = document.getElementById('maint-smart-wrap'); if (w1) w1.style.display = sm ? 'flex' : 'none';
  const w2 = document.getElementById('maint-scrub-wrap'); if (w2) w2.style.display = sc ? 'flex' : 'none';
}

async function openSmartDetail(dev) {
  document.getElementById('modal-smart-title').innerText = 'Informe SMART completo: /dev/' + dev;
  document.getElementById('modal-smart-text').innerText = 'Consultando smartctl -a /dev/' + dev + '...';
  showModal('modal-smart');
  try {
    const r = await req('/api/storage/smart?dev=' + encodeURIComponent(dev));
    document.getElementById('modal-smart-text').innerText = r.text || JSON.stringify(r.json, null, 2);
  } catch (e) {
    document.getElementById('modal-smart-text').innerText = 'Error: ' + e.message;
  }
}

async function smartTest(dev, type) {
  try {
    await req('/api/storage/smarttest', { method: 'POST', body: JSON.stringify({ dev, type }) });
    toast(`Test SMART (${type}) iniciado en /dev/${dev}`, 'ok');
  } catch (e) { toast(e.message, 'err'); }
}

async function btrfsScrub(mount, action) {
  try {
    await req('/api/storage/scrub', { method: 'POST', body: JSON.stringify({ mount, action }) });
    toast(action === 'start' ? 'Scrub Btrfs iniciado' : 'Scrub Btrfs cancelado', 'ok');
    loadStorage();
  } catch (e) { toast(e.message, 'err'); }
}

async function btrfsBalance(mount, action) {
  try {
    await req('/api/storage/balance', { method: 'POST', body: JSON.stringify({ mount, action }) });
    toast(action === 'start' ? 'Balance Btrfs iniciado en ' + mount : 'Balance Btrfs cancelado en ' + mount, 'ok');
    loadStorage();
  } catch (e) { toast(e.message, 'err'); }
}

async function mountVolume(dev) {
  const v = (storageCache.volumes || []).find(x => x.dev === dev) || {};
  const isBtrfs = v.isBtrfs !== false && (!v.fstype || v.fstype === 'btrfs');
  document.getElementById('mnt-dev').value = dev;
  document.getElementById('mnt-is-btrfs').value = isBtrfs ? '1' : '0';
  document.getElementById('mnt-info').innerText = `Dispositivo /dev/${dev} (${String(v.fstype || 'btrfs').toUpperCase()})`;
  document.getElementById('mnt-name').value = isBtrfs ? 'data' : ('disco_' + dev.replace(/[^a-zA-Z0-9]/g, ''));
  document.getElementById('mnt-nonbtrfs-opts').style.display = isBtrfs ? 'none' : 'block';
  document.getElementById('mnt-ro').value = 'true';
  document.getElementById('mnt-persist').checked = false;
  showModal('modal-mount-vol');
}

async function submitMountVol(e) {
  e.preventDefault();
  const dev = document.getElementById('mnt-dev').value;
  const isBtrfs = document.getElementById('mnt-is-btrfs').value === '1';
  const name = document.getElementById('mnt-name').value.trim();
  const payload = { dev, name };
  if (!isBtrfs) {
    payload.readOnly = document.getElementById('mnt-ro').value === 'true';
    payload.persist = document.getElementById('mnt-persist').checked;
  }
  try {
    await req('/api/storage/mount', { method: 'POST', body: JSON.stringify(payload) });
    closeModal('modal-mount-vol');
    toast(`Volumen montado en /${name}`, 'ok');
    loadStorage();
  } catch (err) { toast(err.message, 'err'); }
}

async function umountVolume(mount) {
  const ok = await uiConfirm('Desmontar Volumen', `¿Desmontar ${mount}? Asegúrate de que ningún servicio lo está usando.`);
  if (!ok) return;
  try {
    await req('/api/storage/umount', { method: 'POST', body: JSON.stringify({ mount }) });
    toast(`Volumen ${mount} desmontado`, 'ok');
    await loadStorage();
    setTimeout(loadStorage, 700);
  } catch (e) { toast(e.message, 'err'); }
}

async function runVolumeTrim(mount) {
  try {
    const r = await req('/api/storage/trim', { method: 'POST', body: JSON.stringify({ mount }) });
    toast(`TRIM completado en ${mount}: ${r.output || 'OK'}`, 'ok');
    loadStorage();
  } catch (e) { toast(e.message, 'err'); }
}

function openCreateVolModal() {
  const free = storageCache.free || [];
  const box = document.getElementById('vol-free-disks');
  if (free.length === 0) {
    box.innerHTML = '<span style="color:var(--warning);">No hay unidades libres. Elimina antes un array existente o conecta unidades nuevas.</span>';
  } else {
    box.innerHTML = free.map(f => {
      const label = f.prep
        ? `<b>/dev/${esc(f.disk)} → creará /dev/${esc(f.part)}</b> — ${esc(f.model || 'SATA')} (${formatBytes(f.size)} libres en unidad de sistema)`
        : `<b>/dev/${esc(f.name)}</b> — ${esc(f.model || 'SATA')} (${formatBytes(f.size)})`;
      return `<label class="form-check" style="margin:4px 0;"><input type="checkbox" class="vol-disk-chk" value="${esc(f.name)}" checked> ${label}</label>`;
    }).join('');
  }
  const existingVols = (storageCache.volumes || []).filter(v => v.mounted && v.mount && v.mount !== '/');
  const existingBtrfs = existingVols.filter(v => v.isBtrfs !== false && (!v.fstype || v.fstype === 'btrfs'));
  const sel = document.getElementById('vol-target-mode');
  if (sel) {
    sel.innerHTML = '<option value="__new__">Crear volumen nuevo</option>' +
      existingBtrfs.map(v => `<option value="${esc(v.mount)}">Añadir a volumen existente: ${esc(v.mount)} (${esc(v.label || v.source)})</option>`).join('');
    sel.value = '__new__';
  }
  const hint = document.getElementById('vol-existing-hint');
  if (hint) {
    const usedNames = existingVols.map(v => v.mount.replace(/^\//, ''));
    hint.innerText = usedNames.length ? ('Nombres ya ocupados: ' + usedNames.join(', ')) : '';
  }
  let defName = 'data';
  const usedSet = new Set(existingVols.map(v => v.mount.replace(/^\//, '')));
  if (usedSet.has(defName)) {
    let idx = 2;
    while (usedSet.has('data' + idx)) idx++;
    defName = 'data' + idx;
  }
  document.getElementById('vol-name').value = defName;
  document.getElementById('vol-confirm').value = '';
  onVolTargetModeChange();
  showModal('modal-create-vol');
}

function onVolTargetModeChange() {
  const mode = document.getElementById('vol-target-mode')?.value || '__new__';
  const isNew = mode === '__new__';
  const newWrap = document.getElementById('vol-new-fields');
  const addWrap = document.getElementById('vol-add-profile-wrap');
  const lbl = document.getElementById('vol-confirm-label');
  const btn = document.getElementById('vol-submit-btn');
  if (newWrap) newWrap.style.display = isNew ? 'block' : 'none';
  if (addWrap) addWrap.style.display = isNew ? 'none' : 'block';
  const targetShort = mode.replace(/^\//, '');
  if (lbl) {
    lbl.innerText = isNew
      ? 'Confirmación (escribe el nombre del volumen — BORRARÁ las unidades seleccionadas):'
      : `Confirmación (escribe "${targetShort}" para confirmar — se añadirán al volumen ${mode} borrando las unidades seleccionadas):`;
  }
  if (btn) btn.innerText = isNew ? 'Crear y Formatear' : `Añadir a ${mode}`;
}

async function submitCreateVolume(e) {
  e.preventDefault();
  if (createVolBusy) return;
  const devices = Array.from(document.querySelectorAll('.vol-disk-chk:checked')).map(c => c.value);
  if (devices.length === 0) { toast('Selecciona al menos una unidad libre', 'warn'); return; }
  const mode = document.getElementById('vol-target-mode')?.value || '__new__';
  const confirmVal = document.getElementById('vol-confirm').value.trim();
  const btn = document.getElementById('vol-submit-btn');
  createVolBusy = true;
  if (btn) btn.disabled = true;
  try {
    if (mode === '__new__') {
      const volName = document.getElementById('vol-name').value.trim();
      if (!volName) { toast('Indica un nombre para el volumen', 'warn'); return; }
      const existing = (storageCache.volumes || []).some(v => v.mount === '/' + volName);
      if (existing) { toast(`Ya existe el volumen /${volName}; elígelo en el desplegable superior para ampliarlo o usa otro nombre`, 'warn'); return; }
      const payload = {
        name: volName,
        level: document.getElementById('vol-level').value,
        devices,
        confirm: confirmVal
      };
      await req('/api/storage/volume', { method: 'POST', body: JSON.stringify(payload) });
      closeModal('modal-create-vol');
      toast(`Volumen /${payload.name} (${payload.level}) creado correctamente`, 'ok');
      loadStorage();
    } else {
      const expected = mode.replace(/^\//, '');
      if (confirmVal !== expected) {
        toast(`Escribe "${expected}" para confirmar añadir las unidades a ${mode}`, 'warn');
        return;
      }
      const profile = document.getElementById('vol-add-profile')?.value || 'meta-raid1';
      for (let i = 0; i < devices.length; i++) {
        const dev = devices[i];
        await req('/api/storage/volume/add-disk', {
          method: 'POST',
          body: JSON.stringify({ mount: mode, device: dev, profile: (i === devices.length - 1 ? profile : 'none'), confirm: dev })
        });
      }
      closeModal('modal-create-vol');
      toast(`${devices.length} unidad(es) añadida(s) a ${mode}`, 'ok');
      loadStorage();
    }
  } catch (err) {
    toast(err.message, 'err');
  } finally {
    createVolBusy = false;
    if (btn) btn.disabled = false;
  }
}

async function deleteArray(name) {
  const typed = await uiPrompt('Eliminar Array RAID', `ACCIÓN DESTRUCTIVA: Se desmontará el volumen Btrfs y se borrará /dev/${name} y sus superbloques.\nEscribe "${name}" para confirmar:`, '', 'text', true);
  if (typed === null) return;
  try {
    await req('/api/storage/array/delete', { method: 'POST', body: JSON.stringify({ name, confirm: typed.trim() }) });
    currentFilesDir = '';
    toast(`Array /dev/${name} eliminado. Sus unidades están ahora libres.`, 'ok');
    await loadStorage();
    setTimeout(loadStorage, 700);
  } catch (err) { toast(err.message, 'err'); }
}

async function deleteVolume(uuid, label) {
  const typed = await uiPrompt('Eliminar Volumen Btrfs', `ACCIÓN DESTRUCTIVA: Se desmontará y borrará el volumen "${label}" y sus firmas en unidad.\nEscribe "${label}" para confirmar:`, '', 'text', true);
  if (typed === null) return;
  try {
    await req('/api/storage/volume/delete', { method: 'POST', body: JSON.stringify({ uuid, confirm: typed.trim() }) });
    currentFilesDir = '';
    toast(`Volumen '${label}' eliminado. Sus unidades están ahora libres.`, 'ok');
    await loadStorage();
    setTimeout(loadStorage, 700);
  } catch (err) { toast(err.message, 'err'); }
}

function openArrayMembers(arrName) {
  const arr = (storageCache.arrays || []).find(a => a.name === arrName);
  if (!arr) return;
  document.getElementById('modal-arr-title').innerText = `Miembros y Mantenimiento: /dev/${arrName} (${arr.level.toUpperCase()})`;
  const isSys = !!(arr.system || arr.name === 'md0' || arr.name === 'md1');
  const free = storageCache.free || [];
  const an = esc(arrName);
  let html = `<table class="wb-table" style="margin-bottom:10px;">
    <thead><tr><th>Disco</th><th>Rol</th><th>Estado</th><th>Acciones</th></tr></thead><tbody>`;
  html += (arr.devices || []).map(d => {
    const dn = esc(d.name);
    return `<tr>
      <td><code>/dev/${dn}</code></td>
      <td>${esc(d.role)}</td>
      <td>${d.faulty ? '<span class="status-tag status-red">FALLIDO</span>' : (d.spare ? '<span class="status-tag status-yellow">SPARE</span>' : '<span class="status-tag status-green">ACTIVO</span>')}</td>
      <td>
        ${isSys ? '<span style="color:var(--text-dim); font-size:11px;">Protegido (Sistema OS)</span>' : `<div class="btn-group">
          ${!d.faulty ? `<button class="wb-btn danger" data-act="arr-fail" data-arr="${an}" data-dev="${dn}">Marcar Fallido</button>` : ''}
          <button class="wb-btn" data-act="arr-remove" data-arr="${an}" data-dev="${dn}">Retirar</button>
        </div>`}
      </td>
    </tr>`;
  }).join('');
  html += `</tbody></table>`;
  if (free.length > 0) {
    html += `<div style="display:flex; gap:6px; align-items:center; margin-bottom:10px;">
      <select id="arr-add-dev" class="form-control">${free.map(f => `<option value="${esc(f.name)}">/dev/${esc(f.name)} (${formatBytes(f.size)})</option>`).join('')}</select>
      <button class="wb-btn primary" data-act="arr-add" data-arr="${an}">+ Añadir Disco / Reemplazo</button>
    </div>`;
  }
  html += `<div class="btn-group">
    <button class="wb-btn" data-act="arr-check" data-arr="${an}">Lanzar Check</button>
    <button class="wb-btn" data-act="arr-repair" data-arr="${an}">Lanzar Repair</button>
  </div>`;
  document.getElementById('modal-arr-body').innerHTML = html;
  showModal('modal-array-members');
}

async function arrayAction(array, device, action) {
  try {
    await req('/api/storage/array/member', { method: 'POST', body: JSON.stringify({ array, device, action }) });
    toast(`Acción '${action}' ejecutada en /dev/${array}`, 'ok');
    await loadStorage();
    if (document.getElementById('modal-array-members').classList.contains('open')) {
      openArrayMembers(array);
    }
  } catch (err) { toast(err.message, 'err'); }
}

async function wipeDisk(dev) {
  const typed = await uiPrompt('Limpiar Unidad (wipefs)', `Se borrarán todas las firmas de particiones/RAID de /dev/${dev}.\nEscribe "${dev}" para confirmar:`, '', 'text', true);
  if (typed === null) return;
  try {
    await req('/api/storage/disk/wipe', { method: 'POST', body: JSON.stringify({ dev, confirm: typed.trim() }) });
    toast(`Unidad /dev/${dev} limpiada`, 'ok');
    loadStorage();
  } catch (err) { toast(err.message, 'err'); }
}

function openCreateSnapModal() {
  const mounted = (storageCache.volumes || []).filter(v => v.mounted && v.mount !== '/');
  if (mounted.length === 0) { toast('No hay ningún volumen Btrfs montado', 'warn'); return; }
  document.getElementById('snap-mount').innerHTML = mounted.map(v =>
    `<option value="${esc(v.mount)}">${esc(v.mount)} (${esc(v.label || v.source)})</option>`
  ).join('');
  document.getElementById('snap-name').value = '';
  document.getElementById('snap-ro').checked = true;
  showModal('modal-create-snap');
  setTimeout(() => document.getElementById('snap-name').focus(), 50);
}

async function submitCreateSnap(e) {
  e.preventDefault();
  const mount = document.getElementById('snap-mount').value;
  const name = document.getElementById('snap-name').value.trim();
  const readOnly = document.getElementById('snap-ro').checked;
  try {
    await req('/api/storage/snapshots', {
      method: 'POST',
      body: JSON.stringify({ action: 'create', mount, name, readOnly })
    });
    closeModal('modal-create-snap');
    toast('Snapshot Btrfs creado en ' + mount, 'ok');
    loadStorage();
  } catch (err) { toast(err.message, 'err'); }
}

async function deleteSnapshot(mount, name) {
  const ok = await uiConfirm('Borrar Snapshot', `¿Eliminar el snapshot "${name}" de ${mount}?`, true);
  if (!ok) return;
  try {
    await req('/api/storage/snapshots', { method: 'POST', body: JSON.stringify({ action: 'delete', mount, name }) });
    toast('Snapshot eliminado', 'ok');
    loadStorage();
  } catch (err) { toast(err.message, 'err'); }
}

async function saveSnapSchedule(e) {
  e.preventDefault();
  const payload = {
    enabled: document.getElementById('snap-sched-enabled').checked,
    mount: document.getElementById('snap-sched-mount').value,
    frequency: document.getElementById('snap-sched-freq').value,
    keep: parseInt(document.getElementById('snap-sched-keep').value) || 7,
  };
  try {
    await req('/api/storage/snapshots/schedule', { method: 'POST', body: JSON.stringify(payload) });
    toast(payload.enabled ? `Snapshots automáticos activados (${payload.frequency}, conservar ${payload.keep})` : 'Programación de snapshots desactivada', 'ok');
    loadStorage();
  } catch (err) { toast(err.message, 'err'); }
}

function switchStorageSubtab(sub) {
  if (sub === 'vols') sub = 'disks';
  if (!['disks', 'files', 'snaps', 'maint', 'backups'].includes(sub)) sub = 'disks';
  activeStorSubtab = sub;
  ['disks', 'files', 'snaps', 'maint', 'backups'].forEach(s => {
    document.getElementById('stor-subtab-' + s)?.classList.toggle('active', sub === s);
    const p = document.getElementById('stor-panel-' + s);
    if (p) p.style.display = sub === s ? 'block' : 'none';
  });
  if (sub === 'backups') loadBackups();
  else if (sub === 'files') loadFiles(currentFilesDir);
  else loadStorage();
}

async function loadBackups() {
  loadCloudBackups();
  try {
    const r = await req('/api/backups');
    backupsCache = r.jobs || [];
    const dtLabel = { local: 'Local', usb: 'USB Externo', rsync: 'Rsync Remoto' };
    const schLabel = { manual: 'Manual', hourly: 'Cada hora', daily: 'Diario', weekly: 'Semanal' };
    document.querySelector('#table-backups tbody').innerHTML = backupsCache.map(j => {
      const stCls = j.lastStatus === 'ok' ? 'status-green' : (j.lastStatus === 'error' ? 'status-red' : (j.lastStatus === 'running' ? 'status-yellow' : ''));
      const jid = esc(j.id);
      return `<tr>
        <td><b>${esc(j.name)}</b>${j.enabled ? '' : ' <span class="status-tag">Pausada</span>'}</td>
        <td><code>${esc(j.src)}</code></td>
        <td><b>${esc(dtLabel[j.destType] || j.destType)}:</b> <code>${esc(j.dest)}</code> <span style="color:var(--text-dim);">(${esc(j.mode || 'copy')})</span></td>
        <td>${esc(schLabel[j.schedule] || j.schedule)}${j.schedule === 'daily' || j.schedule === 'weekly' ? ' ' + esc(j.time || '03:00') : ''}</td>
        <td>${esc(j.lastRun || '-')}</td>
        <td><span class="status-tag ${stCls}" title="${esc(j.lastMsg || '')}">${esc(j.lastStatus || 'idle')}</span></td>
        <td>
          <div class="btn-group">
            <button class="wb-btn success" data-act="bk-run" data-id="${jid}">Ejecutar ahora</button>
            <button class="wb-btn" data-act="bk-edit" data-id="${jid}">Editar</button>
            <button class="wb-btn danger" data-act="bk-del" data-id="${jid}">Eliminar</button>
          </div>
        </td>
      </tr>`;
    }).join('') || '<tr><td colspan="7">Sin tareas de copia configuradas — usa "+ Nueva Tarea"</td></tr>';
  } catch (e) { toast(e.message, 'err'); }
}

function openBackupJobModal(id = '') {
  const j = id ? backupsCache.find(x => x.id === id) : null;
  document.getElementById('modal-bk-title').innerText = j ? 'Editar Tarea: ' + j.name : 'Nueva Tarea de Copia de Seguridad';
  document.getElementById('bk-id').value = j ? j.id : '';
  document.getElementById('bk-name').value = j ? j.name : '';
  document.getElementById('bk-desttype').value = j ? j.destType : 'local';
  document.getElementById('bk-src').value = j ? j.src : '/data';
  document.getElementById('bk-dest').value = j ? j.dest : '/data/backups';
  document.getElementById('bk-mode').value = j ? (j.mode || 'copy') : 'copy';
  document.getElementById('bk-schedule').value = j ? (j.schedule || 'manual') : 'daily';
  document.getElementById('bk-time').value = j ? (j.time || '03:00') : '03:00';
  document.getElementById('bk-enabled').checked = j ? !!j.enabled : true;
  showModal('modal-backup-job');
}

async function submitBackupJob(e) {
  e.preventDefault();
  const payload = {
    id: document.getElementById('bk-id').value,
    name: document.getElementById('bk-name').value.trim(),
    destType: document.getElementById('bk-desttype').value,
    src: document.getElementById('bk-src').value.trim(),
    dest: document.getElementById('bk-dest').value.trim(),
    mode: document.getElementById('bk-mode').value,
    schedule: document.getElementById('bk-schedule').value,
    time: document.getElementById('bk-time').value || '03:00',
    enabled: document.getElementById('bk-enabled').checked,
  };
  try {
    await req('/api/backups/save', { method: 'POST', body: JSON.stringify(payload) });
    closeModal('modal-backup-job');
    toast('Tarea de copia guardada', 'ok');
    loadBackups();
  } catch (err) { toast(err.message, 'err'); }
}

async function runBackupJob(id) {
  try {
    await req('/api/backups/run', { method: 'POST', body: JSON.stringify({ id }) });
    toast('Copia de seguridad iniciada en segundo plano', 'ok');
    loadBackups();
  } catch (e) { toast(e.message, 'err'); }
}

async function deleteBackupJob(id) {
  const ok = await uiConfirm('Eliminar Tarea', '¿Eliminar esta tarea de copia de seguridad?', true);
  if (!ok) return;
  try {
    await req('/api/backups/delete', { method: 'POST', body: JSON.stringify({ id }) });
    toast('Tarea eliminada', 'ok');
    loadBackups();
  } catch (e) { toast(e.message, 'err'); }
}

// ---------------------------------------------------------------- 3. RED
function renderNetIfaceCards(phys) {
  const sig = phys.join(',');
  const grid = document.getElementById('net-ifaces-grid');
  if (!grid || sig === netIfaceCardsSig) return;
  netIfaceCardsSig = sig;
  grid.style.gridTemplateColumns = phys.length === 1 ? '1fr' : '';
  grid.innerHTML = phys.map((name, idx) => {
    const n = esc(name);
    const fbDef = idx === 0 ? '192.168.168.168/24' : `192.168.168.${168 + idx}/24`;
    const ipPh = idx === 0 ? '192.168.1.150' : `192.168.${idx + 1}.150`;
    return `<div class="wb-card" id="card-${n}">
      <div class="wb-card-header">
        <span>INTERFAZ ${n} (Gigabit LAN ${idx + 1})</span>
        <div style="display:flex; gap:6px; align-items:center;">
          <span class="status-tag status-yellow" id="${n}-ipv6-rescue" style="display:none;">RESCATE IPv6</span>
          <span class="status-tag" id="${n}-carrier">Cargando...</span>
        </div>
      </div>
      <div class="wb-card-body">
        <div class="kv-list" style="margin-bottom: 10px;">
          <div class="kv-row"><span class="k">MAC Hardware:</span><span class="v" id="${n}-mac">-</span></div>
          <div class="kv-row"><span class="k">Velocidad / Enlace:</span><span class="v" id="${n}-speed">-</span></div>
          <div class="kv-row"><span class="k">Tráfico Rx / Tx:</span><span class="v" id="${n}-traffic">-</span></div>
        </div>
        <form onsubmit="saveIface(event, '${n}')">
          <div class="form-group">
            <label>Modo de Asignación:</label>
            <select class="form-control" id="${n}-mode" onchange="toggleIfaceInputs('${n}')">
              <option value="dhcp">DHCP Automático</option>
              <option value="static">Estático Manual</option>
            </select>
          </div>
          <div id="${n}-dhcp-group">
            <div class="form-group">
              <label>IP de Fallback (si no responde DHCP en 20s):</label>
              <input type="text" class="form-control" id="${n}-fallback" placeholder="${fbDef}">
              <div style="font-size:10px; color:var(--text-dim); margin-top:3px;">Se asigna automáticamente si hay cable pero no hay servidor DHCP, y se retira sola al recibir IP real. Dejar vacío para desactivar.</div>
            </div>
          </div>
          <div id="${n}-static-group" style="display:none;">
            <div class="form-row">
              <div class="form-group"><label>Dirección IP:</label><input type="text" class="form-control" id="${n}-ip" placeholder="${ipPh}"></div>
              <div class="form-group"><label>Máscara:</label><input type="text" class="form-control" id="${n}-mask" placeholder="255.255.255.0"></div>
            </div>
            <div class="form-group"><label>Puerta de Enlace (Gateway):</label><input type="text" class="form-control" id="${n}-gw" placeholder="192.168.1.1"></div>
            <div class="form-group"><label>Servidores DNS (separados por espacio):</label><input type="text" class="form-control" id="${n}-dns" placeholder="1.1.1.1 8.8.8.8"></div>
          </div>
          <div class="form-group"><label>MTU (1500 estándar o 9000 Jumbo):</label><input type="number" class="form-control" id="${n}-mtu" placeholder="1500"></div>
          <div class="form-group"><label class="form-check"><input type="checkbox" id="${n}-ipv6"> Habilitar IPv6 (Auto / SLAAC)</label></div>
          <button type="submit" class="wb-btn primary">Guardar Configuración ${n}</button>
        </form>
      </div>
    </div>`;
  }).join('');
}

function setSelectOpts(id, opts) {
  const el = document.getElementById(id);
  if (!el) return;
  const prev = el.value;
  el.innerHTML = opts.map(o => `<option value="${esc(o.value)}">${esc(o.label)}</option>`).join('');
  if (opts.some(o => o.value === prev)) el.value = prev;
  else if (opts.length) el.value = opts[0].value;
}

function syncNetSelects(phys) {
  setSelectOpts('pppoe-iface', phys.map(n => ({ value: n, label: n })));
  const wanOpts = [{ value: 'ppp0', label: 'ppp0 (Cliente PPPoE)' }].concat(phys.map(n => ({ value: n, label: `${n} (Router/ONT DHCP)` })));
  setSelectOpts('rtr-wan', wanOpts);
  setSelectOpts('rtr-lan', phys.slice().reverse().map(n => ({ value: n, label: n })));
  const rtOpts = [{ value: '', label: 'auto' }].concat(phys.map(n => ({ value: n, label: n })));
  if (phys.length >= 2) rtOpts.push({ value: 'bond0', label: 'bond0' });
  rtOpts.push({ value: 'wg0', label: 'wg0' });
  setSelectOpts('rt-iface', rtOpts);

  const wgNatOpts = phys.map(n => ({ value: n, label: n }));
  if (phys.length >= 2) wgNatOpts.push({ value: 'bond0', label: 'bond0' }, { value: 'br0', label: 'br0' });
  wgNatOpts.push({ value: 'ppp0', label: 'ppp0 (PPPoE)' });
  setSelectOpts('wg-iface-nat-if', wgNatOpts);

  const linkDesc = document.getElementById('net-link-desc');
  if (linkDesc && phys.length >= 2) {
    linkDesc.innerHTML = `Elige un modo de combinación de <code>${esc(phys[0])}</code> y <code>${esc(phys[1])}</code> (mutuamente excluyentes entre sí y con el Modo Router): <b>Bonding (LACP/Failover)</b> o <b>Modo Bridge (Switch L2 transparente)</b>.`;
  }
  const agg = document.getElementById('link-agg-mode');
  if (agg && phys.length >= 2) {
    agg.options[0].text = `Desactivado (Interfaces ${phys.join(' / ')} independientes)`;
    agg.options[1].text = `Bonding / Agregación LACP (bond0: ${phys.join(' + ')})`;
    agg.options[2].text = `Modo Bridge / Switch L2 (br0: ${phys[0]} ↔ ${phys[1]})`;
  }
}

let netPrevIPs = {};

async function loadNetwork() {
  try {
    const net = await req('/api/network');
    document.getElementById('net-hostname-input').value = net.hostname || 'jeconas';

    let phys = (net.physIfaces && net.physIfaces.length)
      ? net.physIfaces
      : (net.ifaces || []).map(i => i.name).filter(n => !/^bond|^br/.test(n));
    if (!phys.length) phys = ['eth0', 'eth1'];
    detectedPhysIfaces = phys;

    const multi = phys.length >= 2;
    const ifBtn = document.getElementById('net-subtab-ifaces');
    if (ifBtn) ifBtn.innerText = multi ? `Interfaces (${phys.join('/')})` : `Interfaz (${phys[0]})`;
    const linkBtn = document.getElementById('net-subtab-link');
    if (linkBtn) linkBtn.style.display = multi ? '' : 'none';
    const rtrBtn = document.getElementById('net-subtab-router');
    if (rtrBtn) rtrBtn.style.display = multi ? '' : 'none';
    if (!multi && (activeNetSubtab === 'link' || activeNetSubtab === 'router')) {
      switchNetSubtab('ifaces');
    }

    renderNetIfaceCards(phys);
    syncNetSelects(phys);

    (net.ifaces || []).forEach(ifc => {
      const v4 = (ifc.addrs || []).map(a => String(a).split('/')[0]).find(a => a && !a.includes(':') && !a.startsWith('169.254.')) || '';
      if (v4) netPrevIPs[ifc.name] = v4;
      if (!document.getElementById('card-' + ifc.name)) return;
      const tag = document.getElementById(ifc.name + '-carrier');
      tag.className = 'status-tag ' + (ifc.carrier ? 'status-green' : 'status-red');
      tag.innerText = ifc.carrier ? `CONECTADO (${ifc.speed} Mbps Full)` : 'DESCONECTADO';
      document.getElementById(ifc.name + '-mac').innerText = ifc.mac || '-';
      document.getElementById(ifc.name + '-speed').innerText = ifc.carrier ? (ifc.speed + ' Mb/s ' + ifc.duplex) : 'Sin portadora';
      document.getElementById(ifc.name + '-traffic').innerText = formatBytes(ifc.rx) + ' Rx / ' + formatBytes(ifc.tx) + ' Tx';
      document.getElementById(ifc.name + '-mode').value = ifc.config.mode || 'dhcp';
      const fbEl = document.getElementById(ifc.name + '-fallback');
      if (fbEl) fbEl.value = ifc.config.fallbackIP || '';
      toggleIfaceInputs(ifc.name);
      if (ifc.config.mode === 'static') {
        document.getElementById(ifc.name + '-ip').value = ifc.config.address || '';
        document.getElementById(ifc.name + '-mask').value = ifc.config.netmask || '';
        document.getElementById(ifc.name + '-gw').value = ifc.config.gateway || '';
        document.getElementById(ifc.name + '-dns').value = (ifc.config.dns || []).join(' ');
      }
      if (ifc.config.mtu) document.getElementById(ifc.name + '-mtu').value = ifc.config.mtu;
      const ipv6Chk = document.getElementById(ifc.name + '-ipv6');
      if (ipv6Chk) ipv6Chk.checked = !!ifc.config.ipv6;
      const rBadge = document.getElementById(ifc.name + '-ipv6-rescue');
      if (rBadge) rBadge.style.display = ifc.ipv6Rescue ? 'inline-block' : 'none';
    });

    // Bonding + Bridge unificados
    renderLinkMode(net.bond || {}, net.bridge || {});

    // iperf3
    if (net.iperf) {
      iperfRunning = !!net.iperf.running;
      updateIperfUI();
    }

    // Cliente PPPoE
    if (net.pppoe) renderPPPoE(net.pppoe.config, net.pppoe.status, net.pppoe.hasPassword);

    // Modo Router (NAT + Firewall + DHCP Server)
    if (net.router) renderRouter(net.router, net.routerClients || []);

    // DNS globales
    if (net.dnsConfig) {
      document.getElementById('net-dns-servers').value = (net.dnsConfig.servers || []).join(' ');
      document.getElementById('net-dns-fallback').value = (net.dnsConfig.fallback || []).join(' ');
    }

    // Tabla de rutas (DHCP + estáticas manuales)
    let rows = (net.routes || []).map(r => `<tr>
      <td><b>${esc(r.dst || 'default')}</b></td>
      <td>${esc(r.gateway || '-')}</td>
      <td><code>${esc(r.dev || '-')}</code></td>
      <td>${esc(r.metric || '-')}</td>
      <td><span class="status-tag status-green">DHCP / Sistema</span></td>
      <td>-</td>
    </tr>`);
    rows = rows.concat((net.staticRoutes || []).map(rt => `<tr>
      <td><b>${esc(rt.dst)}</b></td>
      <td>${esc(rt.gateway || '-')}</td>
      <td><code>${esc(rt.iface || 'auto')}</code></td>
      <td>${esc(rt.metric || '-')}</td>
      <td><span class="status-tag status-yellow">Manual</span></td>
      <td><button class="wb-btn danger" data-act="rt-del" data-id="${esc(rt.id)}">Eliminar</button></td>
    </tr>`));
    document.querySelector('#table-routes tbody').innerHTML = rows.join('') || '<tr><td colspan="6">Sin rutas</td></tr>';
  } catch (e) { toast(e.message, 'err'); }
}

function toggleIfaceInputs(iface) {
  const mode = document.getElementById(iface + '-mode').value;
  document.getElementById(iface + '-static-group').style.display = mode === 'static' ? 'block' : 'none';
  const dhcpGrp = document.getElementById(iface + '-dhcp-group');
  if (dhcpGrp) dhcpGrp.style.display = mode === 'dhcp' ? 'block' : 'none';
}

function toggleLinkModeInputs() {
  const mode = (document.getElementById('link-agg-mode') || {}).value || 'none';
  const bw = document.getElementById('bond-panel-wrap');
  const brw = document.getElementById('bridge-panel-wrap');
  if (bw) bw.style.display = mode === 'bond' ? 'block' : 'none';
  if (brw) brw.style.display = mode === 'bridge' ? 'block' : 'none';
  const bDhcp = !!document.getElementById('bond-dhcp')?.checked;
  const brDhcp = !!document.getElementById('br-dhcp')?.checked;
  const bs = document.getElementById('bond-static-group');
  if (bs) bs.style.display = (mode === 'bond' && !bDhcp) ? 'block' : 'none';
  const brs = document.getElementById('br-static-group');
  if (brs) brs.style.display = (mode === 'bridge' && !brDhcp) ? 'block' : 'none';
}

let currentLinkMode = 'none';

function renderLinkMode(bond, br) {
  let active = 'none';
  if (br && br.enabled) active = 'bridge';
  else if (bond && bond.enabled) active = 'bond';
  currentLinkMode = active;
  const sel = document.getElementById('link-agg-mode');
  if (sel) sel.value = active;

  document.getElementById('bond-mode').value = (bond && bond.mode) || '802.3ad';
  document.getElementById('bond-dhcp').checked = !bond || bond.dhcp !== false;
  document.getElementById('bond-ipv6').checked = !!(bond && bond.ipv6);
  document.getElementById('bond-ip').value = (bond && bond.address) || '';
  document.getElementById('bond-mask').value = (bond && bond.netmask) || '255.255.255.0';
  document.getElementById('bond-gw').value = (bond && bond.gateway) || '';

  document.getElementById('br-stp').checked = !!(br && br.stp);
  document.getElementById('br-dhcp').checked = !br || br.dhcp !== false;
  document.getElementById('br-ipv6').checked = !!(br && br.ipv6);
  document.getElementById('br-ip').value = (br && br.address) || '';
  document.getElementById('br-mask').value = (br && br.netmask) || '255.255.255.0';
  document.getElementById('br-gw').value = (br && br.gateway) || '';
  document.getElementById('br-dns').value = ((br && br.dns) || []).join(' ');

  const tag = document.getElementById('link-status-tag');
  if (tag) {
    tag.className = 'status-tag ' + (active !== 'none' ? 'status-green' : '');
    if (active === 'bridge') tag.innerText = 'BRIDGE ACTIVO (br0' + (br.stp ? ' STP' : '') + ')';
    else if (active === 'bond') tag.innerText = `BONDING ACTIVO (${bond.mode || '802.3ad'})`;
    else tag.innerText = 'DESACTIVADO';
  }
  setSubtabDot('dot-net-link', active !== 'none' ? 'on' : '');
  toggleLinkModeInputs();
}

function maybeRedirectOnNewIP(newIP, prevIP) {
  const curHost = (location.hostname || '').trim();
  if (!newIP || newIP === curHost) return false;
  if (prevIP && prevIP !== curHost) return false;
  const port = location.port ? ':' + location.port : '';
  const target = `${location.protocol}//${newIP}${port}/`;
  toast(`IP cambiada a ${newIP}. Redirigiendo a ${target}...`, 'ok');
  setTimeout(() => { location.href = target; }, 2200);
  return true;
}

async function saveIface(e, iface) {
  e.preventDefault();
  const mode = document.getElementById(iface + '-mode').value;
  const ipv6El = document.getElementById(iface + '-ipv6');
  const payload = {
    iface,
    mode,
    mtu: parseInt(document.getElementById(iface + '-mtu').value) || 0,
    ipv6: ipv6El ? ipv6El.checked : false,
  };
  if (mode === 'static') {
    payload.address = document.getElementById(iface + '-ip').value.trim();
    payload.netmask = document.getElementById(iface + '-mask').value.trim();
    payload.gateway = document.getElementById(iface + '-gw').value.trim();
    const d = document.getElementById(iface + '-dns').value.trim();
    payload.dns = d ? d.split(/\s+/) : [];
  } else {
    const fbEl = document.getElementById(iface + '-fallback');
    payload.fallbackIP = fbEl ? fbEl.value.trim() : '';
  }
  const prevIP = netPrevIPs[iface] || '';
  const changingActiveIP = mode === 'static' && payload.address && prevIP === location.hostname && payload.address !== prevIP;
  try {
    const r = await req('/api/network/iface', { method: 'POST', body: JSON.stringify(payload) });
    const srvPrev = (r && r.prevIP) || prevIP;
    const srvNew = (r && r.newIP) || payload.address;
    if (mode === 'static' && maybeRedirectOnNewIP(srvNew, srvPrev)) return;
    toast('Configuración guardada para ' + iface, 'ok');
    loadNetwork();
  } catch (err) {
    if (changingActiveIP && /fetch|network|aborted|load failed/i.test(String(err.message || err))) {
      maybeRedirectOnNewIP(payload.address, prevIP);
      return;
    }
    toast(err.message, 'err');
  }
}

async function saveLinkMode(e) {
  e.preventDefault();
  const mode = document.getElementById('link-agg-mode').value;
  try {
    if (mode === 'bond') {
      const payload = {
        enabled: true,
        mode: document.getElementById('bond-mode').value,
        dhcp: document.getElementById('bond-dhcp').checked,
        ipv6: document.getElementById('bond-ipv6').checked,
        address: document.getElementById('bond-ip').value.trim(),
        netmask: document.getElementById('bond-mask').value.trim(),
        gateway: document.getElementById('bond-gw').value.trim(),
      };
      await req('/api/network/bond', { method: 'POST', body: JSON.stringify(payload) });
      if (!payload.dhcp && maybeRedirectOnNewIP(payload.address, location.hostname)) return;
      toast(`Bonding ${payload.mode} configurado en bond0`, 'ok');
    } else if (mode === 'bridge') {
      const dnsVal = document.getElementById('br-dns').value.trim();
      const payload = {
        enabled: true,
        stp: document.getElementById('br-stp').checked,
        dhcp: document.getElementById('br-dhcp').checked,
        ipv6: document.getElementById('br-ipv6').checked,
        address: document.getElementById('br-ip').value.trim(),
        netmask: document.getElementById('br-mask').value.trim(),
        gateway: document.getElementById('br-gw').value.trim(),
        dns: dnsVal ? dnsVal.split(/\s+/) : [],
      };
      await req('/api/network/bridge', { method: 'POST', body: JSON.stringify(payload) });
      if (!payload.dhcp && maybeRedirectOnNewIP(payload.address, location.hostname)) return;
      toast('Modo Bridge (br0) activado', 'ok');
    } else {
      if (currentLinkMode === 'bridge') {
        await req('/api/network/bridge', { method: 'POST', body: JSON.stringify({ enabled: false }) });
        toast('Modo Bridge desactivado (interfaces independientes)', 'ok');
      } else if (currentLinkMode === 'bond') {
        await req('/api/network/bond', { method: 'POST', body: JSON.stringify({ enabled: false }) });
        toast('Bonding desactivado (interfaces independientes)', 'ok');
      } else {
        toast('La agregación/bridge ya estaba desactivada', 'info');
        return;
      }
    }
    loadNetwork();
  } catch (err) { toast(err.message, 'err'); }
}

async function runPing(e) {
  e.preventDefault();
  const target = document.getElementById('ping-target').value.trim();
  const out = document.getElementById('ping-output');
  out.innerText = `Ejecutando ping -c 4 ${target}...`;
  try {
    const r = await req('/api/network/ping', { method: 'POST', body: JSON.stringify({ target }) });
    out.innerText = r.output || 'Sin respuesta';
  } catch (err) { out.innerText = 'Error: ' + err.message; }
}

function updateIperfUI() {
  const tag = document.getElementById('iperf-status-tag');
  const btn = document.getElementById('btn-iperf-toggle');
  tag.className = 'status-tag ' + (iperfRunning ? 'status-green' : '');
  tag.innerText = iperfRunning ? 'IPERF3 ACTIVO (:5201)' : 'IPERF3 PARADO';
  btn.className = 'wb-btn ' + (iperfRunning ? 'danger' : 'success');
  btn.innerText = iperfRunning ? 'Detener iperf3' : 'Iniciar iperf3 -s (:5201)';
}

async function toggleIperf() {
  try {
    const r = await req('/api/network/iperf', { method: 'POST', body: JSON.stringify({ enable: !iperfRunning }) });
    iperfRunning = !!r.running;
    updateIperfUI();
    toast(iperfRunning ? 'Servidor iperf3 escuchando en el puerto 5201' : 'Servidor iperf3 detenido', 'ok');
  } catch (err) { toast(err.message, 'err'); }
}

async function saveHostname(e) {
  e.preventDefault();
  const h = document.getElementById('net-hostname-input').value.trim();
  try {
    await req('/api/network/hostname', { method: 'POST', body: JSON.stringify({ hostname: h }) });
    document.getElementById('top-host').innerText = h;
    toast('Hostname del NAS actualizado a ' + h, 'ok');
  } catch (err) { toast(err.message, 'err'); }
}

async function saveGlobalDNS(e) {
  e.preventDefault();
  const s = document.getElementById('net-dns-servers').value.trim();
  const f = document.getElementById('net-dns-fallback').value.trim();
  try {
    await req('/api/network/dns', {
      method: 'POST',
      body: JSON.stringify({
        servers: s ? s.split(/\s+/) : [],
        fallback: f ? f.split(/\s+/) : []
      })
    });
    toast('Servidores DNS globales actualizados', 'ok');
    loadNetwork();
  } catch (err) { toast(err.message, 'err'); }
}

async function addStaticRoute(e) {
  e.preventDefault();
  const payload = {
    action: 'add',
    dst: document.getElementById('rt-dst').value.trim(),
    gateway: document.getElementById('rt-gw').value.trim(),
    iface: document.getElementById('rt-iface').value,
    metric: parseInt(document.getElementById('rt-metric').value) || 0,
  };
  try {
    await req('/api/network/route', { method: 'POST', body: JSON.stringify(payload) });
    document.getElementById('rt-dst').value = '';
    document.getElementById('rt-gw').value = '';
    toast(`Ruta estática hacia ${payload.dst} añadida`, 'ok');
    loadNetwork();
  } catch (err) { toast(err.message, 'err'); }
}

async function deleteStaticRoute(id) {
  const ok = await uiConfirm('Eliminar Ruta Estática', '¿Eliminar esta ruta estática de la tabla de enrutamiento?', true);
  if (!ok) return;
  try {
    await req('/api/network/route', { method: 'POST', body: JSON.stringify({ action: 'delete', id }) });
    toast('Ruta estática eliminada', 'ok');
    loadNetwork();
  } catch (err) { toast(err.message, 'err'); }
}

function togglePPPoEInputs() {
  const en = !!document.getElementById('pppoe-enabled')?.checked;
  const wrap = document.getElementById('pppoe-cfg-wrap');
  if (wrap) wrap.style.display = en ? 'block' : 'none';
}

function renderPPPoE(c, st, hasPass) {
  if (c) {
    document.getElementById('pppoe-enabled').checked = !!c.enabled;
    document.getElementById('pppoe-iface').value = c.iface || detectedPhysIfaces[0] || 'eth0';
    document.getElementById('pppoe-vlan').value = c.vlanId || 0;
    document.getElementById('pppoe-mtu').value = c.mtu || 1492;
    document.getElementById('pppoe-user').value = c.user || '';
    const passEl = document.getElementById('pppoe-pass');
    passEl.value = '';
    passEl.placeholder = hasPass ? '•••••••• (guardada)' : 'Contraseña del operador';
    document.getElementById('pppoe-service').value = c.serviceName || '';
    document.getElementById('pppoe-defroute').checked = c.defaultRoute !== false;
    document.getElementById('pppoe-peerdns').checked = c.usePeerDNS !== false;
    document.getElementById('pppoe-mss').checked = c.mssClamp !== false;
    togglePPPoEInputs();
    setSubtabDot('dot-net-pppoe', (st && st.connected) ? 'on' : (c.enabled ? 'warn' : ''));
  }
  if (st) {
    const tag = document.getElementById('pppoe-status-tag');
    tag.className = 'status-tag ' + (st.connected ? 'status-green' : (st.state === 'connecting' ? 'status-yellow' : ''));
    tag.innerText = st.connected ? `CONECTADO (${st.ip})` : (st.state === 'connecting' ? 'CONECTANDO...' : 'DESACTIVADO');
    document.getElementById('pppoe-iface-lbl').innerText = st.connected ? `${st.iface} vía ${st.parentDev}` : `${st.parentDev || detectedPhysIfaces[0] || 'eth0'} (${st.state || 'disabled'})`;
    document.getElementById('pppoe-ip').innerText = st.ip || '-';
    document.getElementById('pppoe-peer').innerText = st.peerIp || '-';
    document.getElementById('pppoe-traffic').innerText = st.connected ? `${formatBytes(st.rxBytes)} Rx / ${formatBytes(st.txBytes)} Tx` : '-';
  }
}

async function savePPPoE(e) {
  e.preventDefault();
  const payload = {
    enabled: document.getElementById('pppoe-enabled').checked,
    iface: document.getElementById('pppoe-iface').value,
    vlanId: parseInt(document.getElementById('pppoe-vlan').value) || 0,
    mtu: parseInt(document.getElementById('pppoe-mtu').value) || 1492,
    user: document.getElementById('pppoe-user').value.trim(),
    password: document.getElementById('pppoe-pass').value,
    serviceName: document.getElementById('pppoe-service').value.trim(),
    defaultRoute: document.getElementById('pppoe-defroute').checked,
    usePeerDNS: document.getElementById('pppoe-peerdns').checked,
    mssClamp: document.getElementById('pppoe-mss').checked,
  };
  if (payload.enabled && !payload.user) return toast('Introduce el usuario PPPoE del operador', 'err');
  try {
    await req('/api/network/pppoe', { method: 'POST', body: JSON.stringify(payload) });
    toast(payload.enabled ? 'Cliente PPPoE guardado y activado' : 'Cliente PPPoE desactivado', 'ok');
    loadNetwork();
  } catch (err) { toast(err.message, 'err'); }
}

function toggleRouterInputs() {
  const en = !!document.getElementById('rtr-enabled')?.checked;
  const dhcp = !!document.getElementById('rtr-dhcp-enabled')?.checked;
  const cfg = document.getElementById('rtr-cfg-group');
  if (cfg) cfg.style.display = en ? 'block' : 'none';
  const dgrp = document.getElementById('rtr-dhcp-group');
  if (dgrp) dgrp.style.display = (en && dhcp) ? 'flex' : 'none';
  const extra = document.getElementById('rtr-extra-wrap');
  if (extra) extra.style.display = en ? 'block' : 'none';
}

function syncRouterLanIface() {
  const wan = document.getElementById('rtr-wan').value;
  const lanEl = document.getElementById('rtr-lan');
  if (detectedPhysIfaces.length >= 2) {
    if (wan === detectedPhysIfaces[0]) lanEl.value = detectedPhysIfaces[1];
    else if (wan === detectedPhysIfaces[1]) lanEl.value = detectedPhysIfaces[0];
  }
}

function renderRouter(rt, clients) {
  document.getElementById('rtr-enabled').checked = !!rt.enabled;
  document.getElementById('rtr-wan').value = rt.wanIface || 'ppp0';
  const defLan = detectedPhysIfaces.length >= 2
    ? (rt.wanIface === detectedPhysIfaces[1] ? detectedPhysIfaces[0] : detectedPhysIfaces[1])
    : (detectedPhysIfaces[0] || 'eth0');
  document.getElementById('rtr-lan').value = rt.lanIface || defLan;
  document.getElementById('rtr-lan-ip').value = rt.lanIp || '192.168.50.1';
  document.getElementById('rtr-lan-mask').value = rt.lanMask || '255.255.255.0';
  document.getElementById('rtr-dns').value = (rt.dns || ['1.1.1.1', '8.8.8.8']).join(' ');
  document.getElementById('rtr-dhcp-enabled').checked = rt.dhcpEnabled !== false;
  document.getElementById('rtr-dhcp-start').value = rt.dhcpStart || 100;
  document.getElementById('rtr-dhcp-size').value = rt.dhcpSize || 100;
  document.getElementById('rtr-block-wan').checked = rt.blockWanInput !== false;
  document.getElementById('rtr-allow-wg').checked = rt.allowWgWan !== false;
  const tag = document.getElementById('rtr-status-tag');
  tag.className = 'status-tag ' + (rt.enabled ? 'status-green' : '');
  tag.innerText = rt.enabled ? `ACTIVO (${rt.wanIface} → ${rt.lanIface})` : 'DESACTIVADO';
  setSubtabDot('dot-net-router', rt.enabled ? 'on' : '');
  toggleRouterInputs();
  renderRouterForwards(rt.portForwards || []);
  renderRouterClients(clients || [], !!rt.enabled);
}

function renderRouterForwards(list) {
  const tb = document.querySelector('#table-rtr-forwards tbody');
  if (!tb) return;
  if (!list || !list.length) {
    tb.innerHTML = '<tr><td colspan="5">Sin reglas de reenvío de puertos</td></tr>';
    return;
  }
  tb.innerHTML = list.map(pf => `<tr>
    <td><b>${esc(pf.name || 'Regla')}</b></td>
    <td><code>${esc(String(pf.proto || 'tcp').toUpperCase())}</code></td>
    <td><code>${esc(pf.extPort)}</code></td>
    <td><code>${esc(pf.intIp)}:${esc(pf.intPort)}</code></td>
    <td><button type="button" class="wb-btn danger" data-act="rtr-fwd-del" data-id="${esc(pf.id)}">Eliminar</button></td>
  </tr>`).join('');
}

function renderRouterClients(clients, enabled) {
  const tb = document.querySelector('#table-rtr-clients tbody');
  if (!tb) return;
  if (!clients || !clients.length) {
    tb.innerHTML = `<tr><td colspan="4">${enabled ? 'Sin clientes detectados aún' : 'Activa el Modo Router para ver clientes LAN/DHCP'}</td></tr>`;
    return;
  }
  tb.innerHTML = clients.map(c => `<tr>
    <td><b>${esc(c.ip)}</b></td>
    <td><code>${esc(c.mac || '-')}</code></td>
    <td><span class="status-tag ${c.source === 'DHCP' ? 'status-green' : 'status-yellow'}">${esc(c.source || 'ARP')}</span></td>
    <td>${esc(c.state || '-')}</td>
  </tr>`).join('');
}

async function saveRouter(e) {
  e.preventDefault();
  const dnsVal = document.getElementById('rtr-dns').value.trim();
  const payload = {
    enabled: document.getElementById('rtr-enabled').checked,
    wanIface: document.getElementById('rtr-wan').value,
    lanIface: document.getElementById('rtr-lan').value,
    lanIp: document.getElementById('rtr-lan-ip').value.trim(),
    lanMask: document.getElementById('rtr-lan-mask').value.trim(),
    dhcpEnabled: document.getElementById('rtr-dhcp-enabled').checked,
    dhcpStart: parseInt(document.getElementById('rtr-dhcp-start').value, 10) || 100,
    dhcpSize: parseInt(document.getElementById('rtr-dhcp-size').value, 10) || 100,
    dns: dnsVal ? dnsVal.split(/\s+/) : [],
    blockWanInput: document.getElementById('rtr-block-wan').checked,
    allowWgWan: document.getElementById('rtr-allow-wg').checked,
  };
  try {
    await req('/api/network/router', { method: 'POST', body: JSON.stringify(payload) });
    toast(payload.enabled ? `Modo Router activo (${payload.wanIface} → ${payload.lanIface})` : 'Modo Router desactivado', 'ok');
    loadNetwork();
  } catch (err) { toast(err.message, 'err'); }
}

async function addRouterForward(e) {
  e.preventDefault();
  const extPort = parseInt(document.getElementById('rtr-fwd-ext').value, 10) || 0;
  const intPort = parseInt(document.getElementById('rtr-fwd-int').value, 10) || extPort;
  const payload = {
    name: document.getElementById('rtr-fwd-name').value.trim(),
    proto: document.getElementById('rtr-fwd-proto').value,
    extPort,
    intIp: document.getElementById('rtr-fwd-ip').value.trim(),
    intPort,
  };
  try {
    const r = await req('/api/network/router/forward/add', { method: 'POST', body: JSON.stringify(payload) });
    document.getElementById('rtr-fwd-name').value = '';
    document.getElementById('rtr-fwd-ext').value = '';
    document.getElementById('rtr-fwd-int').value = '';
    renderRouterForwards(r.portForwards || []);
    toast('Regla de reenvío añadida', 'ok');
  } catch (err) { toast(err.message, 'err'); }
}

async function delRouterForward(id) {
  const ok = await uiConfirm('Eliminar Reenvío de Puerto', '¿Eliminar esta regla de reenvío de puertos del router?', true);
  if (!ok) return;
  try {
    const r = await req('/api/network/router/forward/delete', { method: 'POST', body: JSON.stringify({ id }) });
    renderRouterForwards(r.portForwards || []);
    toast('Regla de reenvío eliminada', 'ok');
  } catch (err) { toast(err.message, 'err'); }
}

async function refreshRouterClients() {
  try {
    const r = await req('/api/network/router/clients');
    const en = document.getElementById('rtr-enabled').checked;
    renderRouterClients(r.clients || [], en);
  } catch (err) { toast(err.message, 'err'); }
}

// ---------------------------------------------------------------- 4. WIREGUARD (WinBox / RouterOS v7)
let wgData = { interfaces: [], peers: [] };

function switchWGSubtab(sub) {
  activeWGSubtab = sub;
  document.getElementById('wg-subtab-ifaces').classList.toggle('active', sub === 'ifaces');
  document.getElementById('wg-subtab-peers').classList.toggle('active', sub === 'peers');
  document.getElementById('wg-panel-ifaces').style.display = sub === 'ifaces' ? 'block' : 'none';
  document.getElementById('wg-panel-peers').style.display = sub === 'peers' ? 'block' : 'none';
  updateWGSelCount();
}

function updateWGSelCount() {
  const n = activeWGSubtab === 'ifaces' ? selectedWGIfaces.size : selectedWGPeers.size;
  document.getElementById('wg-sel-count').innerText = n > 0 ? `${n} seleccionado(s)` : '';
}

async function loadWG() {
  try {
    if (!netIfaceCardsSig) {
      try {
        const net = await req('/api/network');
        const phys = (net.physIfaces && net.physIfaces.length) ? net.physIfaces : (net.ifaces || []).map(i => i.name).filter(n => !/^bond|^br/.test(n));
        if (phys.length) { detectedPhysIfaces = phys; syncNetSelects(phys); }
      } catch (_) {}
    }
    wgData = await req('/api/wg');
    renderWGIfaces(wgData.interfaces || []);
    renderWGPeers(wgData.peers || []);
    updateWGLive();
  } catch (e) { toast(e.message, 'err'); }
}

function renderWGIfaces(ifaces) {
  setSubtabDot('dot-net-wg', (ifaces || []).some(i => !i.disabled) ? 'on' : '');
  document.querySelector('#table-wg-ifaces tbody').innerHTML = ifaces.map(i => {
    const sel = selectedWGIfaces.has(i.name);
    const flags = (!i.disabled ? '<span class="badge-flag flag-r">R</span>' : '<span class="badge-flag flag-x">X</span>');
    const nm = esc(i.name);
    return `<tr class="${sel ? 'selected' : ''}" data-wg-iface-row="${nm}" style="cursor:pointer;">
      <td><input type="checkbox" ${sel ? 'checked' : ''} data-act="wg-iface-chk" data-name="${nm}"></td>
      <td>${flags}</td>
      <td><b>${nm}</b></td>
      <td>${Number(i.listenPort || 0)}</td>
      <td>${i.mtu ? Number(i.mtu) : 'auto'}</td>
      <td>${esc(i.address || '-')}</td>
      <td>${i.nat ? '<span class="status-tag status-green">NAT → ' + esc(i.natIface || 'eth0') + '</span>' : '-'}</td>
      <td><code>${esc(i.publicKey)}</code></td>
      <td style="color:var(--text-dim);">${esc(i.comment || '')}</td>
      <td><button class="wb-btn" data-act="wg-iface-edit" data-name="${nm}">Editar</button></td>
    </tr>`;
  }).join('') || '<tr><td colspan="10">No hay interfaces WireGuard configuradas</td></tr>';
  updateWGSelCount();
}

function renderWGPeers(peers) {
  document.querySelector('#table-wg-peers tbody').innerHTML = peers.map(p => {
    const sel = selectedWGPeers.has(p.id);
    const flagX = p.disabled ? '<span class="badge-flag flag-x">X</span>' : '';
    const epConf = p.endpointAddress ? p.endpointAddress + ':' + p.endpointPort : '(dinámico)';
    const pid = esc(p.id);
    const pk = String(p.publicKey || '');
    return `<tr id="peer-row-${pid}" class="${sel ? 'selected' : ''}" data-wg-peer-row="${pid}" style="cursor:pointer;">
      <td><input type="checkbox" ${sel ? 'checked' : ''} data-act="wg-peer-chk" data-id="${pid}"></td>
      <td>${flagX}</td>
      <td><b>${esc(p.interface)}</b></td>
      <td><b>${esc(p.name || p.id)}</b></td>
      <td title="${esc(pk)}"><code>${esc(pk.substring(0, 16))}...</code></td>
      <td>${esc(epConf)}</td>
      <td id="peer-cur-ep-${pid}">-</td>
      <td><code>${esc(p.allowedAddress)}</code></td>
      <td id="peer-rx-${pid}">0 B</td>
      <td id="peer-tx-${pid}">0 B</td>
      <td id="peer-hs-${pid}">nunca</td>
      <td>
        <div class="btn-group">
          <button class="wb-btn success" data-act="wg-peer-qr" data-id="${pid}">Config / QR</button>
          <button class="wb-btn" data-act="wg-peer-edit" data-id="${pid}">Editar</button>
        </div>
      </td>
    </tr>`;
  }).join('') || '<tr><td colspan="12">No hay peers registrados</td></tr>';
  updateWGSelCount();
}

function toggleWGIface(name) {
  if (selectedWGIfaces.has(name)) selectedWGIfaces.delete(name); else selectedWGIfaces.add(name);
  renderWGIfaces(wgData.interfaces || []);
}

function toggleWGPeer(id) {
  if (selectedWGPeers.has(id)) selectedWGPeers.delete(id); else selectedWGPeers.add(id);
  renderWGPeers(wgData.peers || []);
}

function toggleAllWG(kind, checked) {
  if (kind === 'ifaces') {
    selectedWGIfaces.clear();
    if (checked) (wgData.interfaces || []).forEach(i => selectedWGIfaces.add(i.name));
    renderWGIfaces(wgData.interfaces || []);
  } else {
    selectedWGPeers.clear();
    if (checked) (wgData.peers || []).forEach(p => selectedWGPeers.add(p.id));
    renderWGPeers(wgData.peers || []);
  }
}

async function updateWGLive() {
  if (currentTab !== 'red' || activeNetSubtab !== 'wg') return;
  try {
    const live = await req('/api/wg/live');
    for (const [id, lp] of Object.entries(live.peers || {})) {
      const epEl = document.getElementById('peer-cur-ep-' + id);
      const rxEl = document.getElementById('peer-rx-' + id);
      const txEl = document.getElementById('peer-tx-' + id);
      const hsEl = document.getElementById('peer-hs-' + id);
      if (epEl) epEl.innerText = lp.endpoint || '-';
      if (rxEl) rxEl.innerText = formatBytes(lp.rx);
      if (txEl) txEl.innerText = formatBytes(lp.tx);
      if (hsEl) hsEl.innerText = timeAgo(lp.handshake);
    }
  } catch (e) {}
}

async function wgToolbarAction(act) {
  if (act === 'add') {
    if (activeWGSubtab === 'ifaces') openAddWGIface(); else openAddWGPeer();
    return;
  }
  const kind = activeWGSubtab === 'ifaces' ? 'iface' : 'peer';
  const ids = Array.from(activeWGSubtab === 'ifaces' ? selectedWGIfaces : selectedWGPeers);
  if (ids.length === 0) { toast('Selecciona una o más filas primero', 'warn'); return; }
  let comment = '';
  if (act === 'comment') {
    comment = await uiPrompt('Comentario WireGuard', `Nuevo comentario para ${ids.length} elemento(s):`, '');
    if (comment === null) return;
  }
  if (act === 'remove') {
    const ok = await uiConfirm('Eliminar WireGuard', `¿Eliminar ${ids.length} elemento(s) seleccionado(s)?`, true);
    if (!ok) return;
  }
  try {
    await req('/api/wg/action', { method: 'POST', body: JSON.stringify({ kind, action: act, ids, comment }) });
    if (act === 'remove') { selectedWGIfaces.clear(); selectedWGPeers.clear(); }
    toast(`Acción '${act}' aplicada a ${ids.length} elemento(s)`, 'ok');
    loadWG();
  } catch (err) { toast(err.message, 'err'); }
}

function openAddWGIface() {
  document.getElementById('modal-wg-iface-title').innerText = 'Nueva Interfaz WireGuard';
  document.getElementById('wg-iface-orig').value = '';
  document.getElementById('wg-iface-name').value = 'wg0';
  document.getElementById('wg-iface-port').value = 13231;
  document.getElementById('wg-iface-mtu').value = 1420;
  document.getElementById('wg-iface-addr').value = '10.10.0.1/24';
  document.getElementById('wg-iface-nat').checked = true;
  document.getElementById('wg-iface-nat-if').value = detectedPhysIfaces[0] || 'eth0';
  const privEl = document.getElementById('wg-iface-priv');
  privEl.value = '';
  privEl.placeholder = 'Clave privada base64...';
  privEl.required = true;
  document.getElementById('wg-iface-comment').value = '';
  generateWGKeys();
  showModal('modal-wg-iface');
}

function openEditWGIface(name) {
  const i = (wgData.interfaces || []).find(x => x.name === name);
  if (!i) return;
  document.getElementById('modal-wg-iface-title').innerText = 'Editar Interfaz WireGuard: ' + name;
  document.getElementById('wg-iface-orig').value = name;
  document.getElementById('wg-iface-name').value = i.name;
  document.getElementById('wg-iface-port').value = i.listenPort;
  document.getElementById('wg-iface-mtu').value = i.mtu || '';
  document.getElementById('wg-iface-addr').value = i.address || '';
  document.getElementById('wg-iface-nat').checked = !!i.nat;
  document.getElementById('wg-iface-nat-if').value = i.natIface || detectedPhysIfaces[0] || 'eth0';
  const privEl = document.getElementById('wg-iface-priv');
  privEl.value = '';
  privEl.placeholder = i.hasPrivateKey ? '•••••••• (guardada — vacío para conservar)' : 'Clave privada base64...';
  privEl.required = !i.hasPrivateKey;
  document.getElementById('wg-iface-pub').value = i.publicKey || '';
  document.getElementById('wg-iface-comment').value = i.comment || '';
  showModal('modal-wg-iface');
}

async function generateWGKeys() {
  try {
    const k = await req('/api/wg/genkey', { method: 'POST', body: '{}' });
    document.getElementById('wg-iface-priv').value = k.privateKey;
    document.getElementById('wg-iface-pub').value = k.publicKey;
  } catch (e) { toast(e.message, 'err'); }
}

let pubKeyTimer = null;
function recalcWGPubKey() {
  clearTimeout(pubKeyTimer);
  pubKeyTimer = setTimeout(async () => {
    const priv = document.getElementById('wg-iface-priv').value.trim();
    if (priv.length < 40) return;
    try {
      const r = await req('/api/wg/pubkey', { method: 'POST', body: JSON.stringify({ privateKey: priv }) });
      document.getElementById('wg-iface-pub').value = r.publicKey || '';
    } catch (e) {
      document.getElementById('wg-iface-pub').value = '(clave privada inválida)';
    }
  }, 250);
}

async function submitWGIface(e) {
  e.preventDefault();
  const payload = {
    orig: document.getElementById('wg-iface-orig').value,
    name: document.getElementById('wg-iface-name').value.trim(),
    listenPort: parseInt(document.getElementById('wg-iface-port').value) || 13231,
    mtu: parseInt(document.getElementById('wg-iface-mtu').value) || 0,
    address: document.getElementById('wg-iface-addr').value.trim(),
    nat: document.getElementById('wg-iface-nat').checked,
    natIface: document.getElementById('wg-iface-nat-if').value,
    privateKey: document.getElementById('wg-iface-priv').value.trim(),
    comment: document.getElementById('wg-iface-comment').value.trim(),
  };
  try {
    await req('/api/wg/iface', { method: 'POST', body: JSON.stringify(payload) });
    closeModal('modal-wg-iface');
    toast('Interfaz WireGuard guardada', 'ok');
    loadWG();
  } catch (err) { toast(err.message, 'err'); }
}

function openAddWGPeer() {
  if (!wgData.interfaces || wgData.interfaces.length === 0) {
    toast('Crea primero una interfaz WireGuard en la pestaña "WireGuard"', 'warn');
    return;
  }
  document.getElementById('modal-wg-peer-title').innerText = 'Nuevo Peer WireGuard';
  document.getElementById('wg-peer-id').value = '';
  document.getElementById('wg-peer-name').value = '';
  document.getElementById('wg-peer-pub').value = '';
  document.getElementById('wg-peer-psk').value = '';
  document.getElementById('wg-peer-psk').placeholder = 'Opcional';
  document.getElementById('wg-peer-allowed').value = '10.10.0.2/32';
  document.getElementById('wg-peer-ep-addr').value = '';
  document.getElementById('wg-peer-ep-port').value = '';
  document.getElementById('wg-peer-ka').value = 25;
  document.getElementById('wg-peer-client-addr').value = '10.10.0.2/32';
  document.getElementById('wg-peer-client-dns').value = '1.1.1.1';
  document.getElementById('wg-peer-client-ep').value = (wgData.hostIPs && wgData.hostIPs[0]) || '';
  document.getElementById('wg-peer-client-priv').value = '';
  document.getElementById('wg-peer-comment').value = '';
  document.getElementById('wg-peer-iface').innerHTML = (wgData.interfaces || []).map(i => `<option value="${esc(i.name)}">${esc(i.name)} (Puerto ${Number(i.listenPort || 0)})</option>`).join('');
  showModal('modal-wg-peer');
}

function openEditWGPeer(id) {
  const p = (wgData.peers || []).find(x => x.id === id);
  if (!p) return;
  document.getElementById('modal-wg-peer-title').innerText = 'Editar Peer: ' + (p.name || id);
  document.getElementById('wg-peer-id').value = p.id;
  document.getElementById('wg-peer-name').value = p.name || '';
  document.getElementById('wg-peer-pub').value = p.publicKey;
  const pskEl = document.getElementById('wg-peer-psk');
  pskEl.value = '';
  pskEl.placeholder = p.hasPsk ? '•••••••• (guardada — vacío para conservar)' : 'Opcional';
  document.getElementById('wg-peer-allowed').value = p.allowedAddress;
  document.getElementById('wg-peer-ep-addr').value = p.endpointAddress || '';
  document.getElementById('wg-peer-ep-port').value = p.endpointPort || '';
  document.getElementById('wg-peer-ka').value = p.persistentKeepalive || 25;
  document.getElementById('wg-peer-client-addr').value = p.clientAddress || '';
  document.getElementById('wg-peer-client-dns').value = p.clientDNS || '';
  document.getElementById('wg-peer-client-ep').value = p.clientEndpoint || '';
  document.getElementById('wg-peer-client-priv').value = '';
  document.getElementById('wg-peer-comment').value = p.comment || '';
  document.getElementById('wg-peer-iface').innerHTML = (wgData.interfaces || []).map(i => `<option value="${esc(i.name)}" ${i.name === p.interface ? 'selected' : ''}>${esc(i.name)}</option>`).join('');
  showModal('modal-wg-peer');
}

async function autoGenClientKeys() {
  try {
    const k = await req('/api/wg/genkey', { method: 'POST', body: '{}' });
    document.getElementById('wg-peer-pub').value = k.publicKey;
    document.getElementById('wg-peer-client-priv').value = k.privateKey;
    document.getElementById('wg-peer-psk').value = k.presharedKey;
    toast('Claves de cliente + PSK generadas', 'ok');
  } catch (e) { toast(e.message, 'err'); }
}

async function submitWGPeer(e) {
  e.preventDefault();
  const payload = {
    id: document.getElementById('wg-peer-id').value,
    interface: document.getElementById('wg-peer-iface').value,
    name: document.getElementById('wg-peer-name').value.trim(),
    publicKey: document.getElementById('wg-peer-pub').value.trim(),
    presharedKey: document.getElementById('wg-peer-psk').value.trim(),
    allowedAddress: document.getElementById('wg-peer-allowed').value.trim(),
    endpointAddress: document.getElementById('wg-peer-ep-addr').value.trim(),
    endpointPort: parseInt(document.getElementById('wg-peer-ep-port').value) || 0,
    persistentKeepalive: parseInt(document.getElementById('wg-peer-ka').value) || 0,
    clientAddress: document.getElementById('wg-peer-client-addr').value.trim(),
    clientDNS: document.getElementById('wg-peer-client-dns').value.trim(),
    clientEndpoint: document.getElementById('wg-peer-client-ep').value.trim(),
    clientPrivateKey: document.getElementById('wg-peer-client-priv').value.trim(),
    comment: document.getElementById('wg-peer-comment').value.trim(),
  };
  try {
    await req('/api/wg/peer', { method: 'POST', body: JSON.stringify(payload) });
    closeModal('modal-wg-peer');
    toast('Peer guardado y aplicado en caliente', 'ok');
    loadWG();
  } catch (err) { toast(err.message, 'err'); }
}

async function openWGQR(id) {
  try {
    const res = await req('/api/wg/client?id=' + encodeURIComponent(id));
    document.getElementById('wg-qr-img').src = res.qr;
    document.getElementById('wg-conf-text').value = res.config;
    currentClientConf = res;
    showModal('modal-wg-qr');
  } catch (err) { toast(err.message, 'err'); }
}

function downloadWGConf() {
  const blob = new Blob([currentClientConf.config], { type: 'text/plain' });
  const a = document.createElement('a');
  a.href = URL.createObjectURL(blob);
  a.download = currentClientConf.filename || 'wireguard-client.conf';
  a.click();
}

// ---------------------------------------------------------------- 4. USUARIOS
function switchUsersSubtab(sub) {
  activeUsrSubtab = sub;
  document.getElementById('usr-subtab-users').classList.toggle('active', sub === 'users');
  document.getElementById('usr-subtab-groups').classList.toggle('active', sub === 'groups');
  document.getElementById('usr-panel-users').style.display = sub === 'users' ? 'block' : 'none';
  document.getElementById('usr-panel-groups').style.display = sub === 'groups' ? 'block' : 'none';
  if (sub === 'groups') loadGroups();
  else loadUsers();
}

async function loadUsers() {
  const tb = document.querySelector('#table-users tbody');
  if (tb && !tb.children.length) tb.innerHTML = '<tr><td colspan="8" style="color:var(--text-dim);">Cargando usuarios...</td></tr>';
  try {
    const res = await req('/api/users');
    allUsersCache = res.users || [];
    document.querySelector('#table-users tbody').innerHTML = allUsersCache.map(u => {
      const un = esc(u.username);
      return `<tr>
        <td><b>${un}</b></td>
        <td>${Number(u.uid)}</td>
        <td>${Number(u.gid)}</td>
        <td><code>${esc(u.home)}</code></td>
        <td><code>${esc(u.shell)}</code></td>
        <td><span class="status-tag ${u.smbUser ? 'status-green' : ''}">${u.smbUser ? 'Habilitado' : 'Desactivado'}</span></td>
        <td><span class="status-tag ${u.admin ? 'status-yellow' : ''}">${u.admin ? 'Sudo Admin' : 'Estándar'}</span></td>
        <td>
          <div class="btn-group">
            ${u.username !== 'root' && u.username !== 'admin' ? `<button class="wb-btn" data-act="user-pass" data-user="${un}">Cambiar Clave</button>` : ''}
            ${u.username !== 'root' ? `<button class="wb-btn ${u.smbUser ? '' : 'success'}" data-act="user-smb" data-user="${un}" data-enable="${!u.smbUser}">${u.smbUser ? 'Quitar SMB' : 'Activar SMB'}</button>` : ''}
            ${u.username !== 'root' && u.username !== 'admin' ? `<button class="wb-btn danger" data-act="user-del" data-user="${un}">Eliminar</button>` : ''}
          </div>
        </td>
      </tr>`;
    }).join('');
  } catch (e) { toast(e.message, 'err'); }
}

function openAddUserModal() {
  document.getElementById('user-name').value = '';
  document.getElementById('user-pass').value = '';
  document.getElementById('user-smb').checked = true;
  document.getElementById('user-admin').checked = false;
  showModal('modal-user');
}

async function submitAddUser(e) {
  e.preventDefault();
  const payload = {
    username: document.getElementById('user-name').value.trim(),
    password: document.getElementById('user-pass').value,
    smb: document.getElementById('user-smb').checked,
    admin: document.getElementById('user-admin').checked,
  };
  try {
    await req('/api/users/add', { method: 'POST', body: JSON.stringify(payload) });
    closeModal('modal-user');
    toast(`Usuario '${payload.username}' creado`, 'ok');
    loadUsers();
  } catch (err) { toast(err.message, 'err'); }
}

async function changeUserPass(uname) {
  const p = await uiPrompt('Cambiar Contraseña', `Nueva contraseña para ${uname} (se sincronizará con Samba):`, '', 'password');
  if (!p) return;
  try {
    await req('/api/users/passwd', { method: 'POST', body: JSON.stringify({ username: uname, password: p, syncSmb: true }) });
    toast('Contraseña actualizada para ' + uname, 'ok');
    loadUsers();
  } catch (e) { toast(e.message, 'err'); }
}

async function toggleUserSmb(uname, enable) {
  let password = '';
  if (enable) {
    password = await uiPrompt('Habilitar Samba (SMB)', `Introduce la contraseña SMB para ${uname}:`, '', 'password');
    if (!password) return;
  }
  try {
    await req('/api/users/smb', { method: 'POST', body: JSON.stringify({ username: uname, enable, password }) });
    toast(`Samba ${enable ? 'habilitado' : 'desactivado'} para ${uname}`, 'ok');
    loadUsers();
  } catch (e) { toast(e.message, 'err'); }
}

async function deleteUser(uname) {
  const ok = await uiConfirm('Eliminar Usuario', `¿Eliminar al usuario '${uname}' del sistema y de Samba?`, true);
  if (!ok) return;
  try {
    await req('/api/users/delete', { method: 'POST', body: JSON.stringify({ username: uname, delHome: false }) });
    toast(`Usuario '${uname}' eliminado`, 'ok');
    loadUsers();
  } catch (e) { toast(e.message, 'err'); }
}

async function loadGroups() {
  const tb = document.querySelector('#table-groups tbody');
  if (tb && !tb.children.length) tb.innerHTML = '<tr><td colspan="4" style="color:var(--text-dim);">Cargando grupos...</td></tr>';
  try {
    const [gres, ures] = await Promise.all([req('/api/groups'), req('/api/users')]);
    groupsCache = gres.groups || [];
    allUsersCache = ures.users || [];
    document.querySelector('#table-groups tbody').innerHTML = groupsCache.map(g => {
      const gn = esc(g.name);
      return `<tr>
        <td><b>${gn}</b></td>
        <td>${Number(g.gid)}</td>
        <td>${(g.members || []).length ? (g.members || []).map(m => `<code>${esc(m)}</code>`).join(', ') : '<span style="color:var(--text-dim);">Sin miembros</span>'}</td>
        <td><span class="status-tag ${g.system ? 'status-yellow' : 'status-green'}">${g.system ? 'Sistema' : 'Personalizado'}</span></td>
        <td>
          <div class="btn-group">
            ${(!g.system || g.name === 'users') ? `<button class="wb-btn" data-act="grp-members" data-name="${gn}">Miembros</button>` : ''}
            ${!g.system ? `<button class="wb-btn danger" data-act="grp-del" data-name="${gn}">Eliminar</button>` : ''}
          </div>
        </td>
      </tr>`;
    }).join('') || '<tr><td colspan="5">No hay grupos disponibles</td></tr>';
  } catch (e) { toast(e.message, 'err'); }
}

function openAddGroupModal() {
  document.getElementById('grp-name').value = '';
  showModal('modal-group');
}

async function submitAddGroup(e) {
  e.preventDefault();
  const name = document.getElementById('grp-name').value.trim();
  try {
    await req('/api/groups/add', { method: 'POST', body: JSON.stringify({ name }) });
    closeModal('modal-group');
    toast(`Grupo '${name}' creado`, 'ok');
    loadGroups();
  } catch (err) { toast(err.message, 'err'); }
}

function openGroupMembersModal(name) {
  const g = groupsCache.find(x => x.name === name);
  if (!g) return;
  document.getElementById('grpm-title').innerText = 'Miembros del grupo: ' + name;
  document.getElementById('grpm-name').value = name;
  const cur = new Set(g.members || []);
  const names = Array.from(new Set([
    ...allUsersCache.filter(u => u.username !== 'root' && u.username !== 'nobody').map(u => u.username),
    ...cur
  ])).sort();
  document.getElementById('grpm-list').innerHTML = names.map(un =>
    `<label class="form-check"><input type="checkbox" class="grpm-chk" value="${esc(un)}" ${cur.has(un) ? 'checked' : ''}> ${esc(un)}</label>`
  ).join('') || '<div style="color:var(--text-dim);">Sin usuarios configurables</div>';
  showModal('modal-group-members');
}

async function submitGroupMembers(e) {
  e.preventDefault();
  const name = document.getElementById('grpm-name').value;
  const members = Array.from(document.querySelectorAll('.grpm-chk:checked')).map(c => c.value);
  try {
    await req('/api/groups/members', { method: 'POST', body: JSON.stringify({ name, members }) });
    closeModal('modal-group-members');
    toast(`Miembros actualizados para '${name}'`, 'ok');
    await loadGroups();
  } catch (err) { toast(err.message, 'err'); }
}

async function deleteGroup(name) {
  const ok = await uiConfirm('Eliminar Grupo', `¿Eliminar el grupo '${name}'?`, true);
  if (!ok) return;
  try {
    await req('/api/groups/delete', { method: 'POST', body: JSON.stringify({ name }) });
    toast(`Grupo '${name}' eliminado`, 'ok');
    loadGroups();
  } catch (e) { toast(e.message, 'err'); }
}

// ---------------------------------------------------------------- 5. COMPARTIDO
function switchSharesSubtab(sub) {
  if (!['shares', 'ftprsync', 'webdav', 'sessions'].includes(sub)) sub = 'shares';
  activeShrSubtab = sub;
  ['shares', 'ftprsync', 'webdav', 'sessions'].forEach(s => {
    document.getElementById('shr-subtab-' + s)?.classList.toggle('active', sub === s);
    const p = document.getElementById('shr-panel-' + s);
    if (p) p.style.display = sub === s ? 'block' : 'none';
  });
  if (sub === 'sessions') loadActiveSessions();
  else if (sub === 'webdav') { loadWebDAV(); loadSFTP(); }
  else loadShares();
}

async function loadShares() {
  loadRsyncConfig();
  loadActiveSessions();
  loadRecyclePolicy();
  try {
    const res = await req('/api/shares');
    sharesCache = res.shares || [];
    window._jnShareMounts = res.mounts || [];

    const svcs = res.services || [];
    const ftpSvc = svcs.find(s => (s.name || '').toLowerCase() === 'vsftpd' || (s.name || '').toLowerCase() === 'ftp');
    const rsnSvc = svcs.find(s => (s.name || '').toLowerCase() === 'rsync');
    const ftpOn = !!(ftpSvc && ftpSvc.running);
    const rsnOn = !!(rsnSvc && rsnSvc.running);
    const ftpWrap = document.getElementById('ftp-cfg-wrap'); if (ftpWrap) ftpWrap.style.display = ftpOn ? 'block' : 'none';
    const ftpHint = document.getElementById('ftp-inactive-hint'); if (ftpHint) ftpHint.style.display = ftpOn ? 'none' : 'block';
    const ftpTag = document.getElementById('ftp-panel-status');
    if (ftpTag) { ftpTag.className = 'status-tag ' + (ftpOn ? 'status-green' : ''); ftpTag.innerText = ftpOn ? 'ACTIVO' : 'INACTIVO'; }
    const rsnWrap = document.getElementById('rsync-cfg-wrap'); if (rsnWrap) rsnWrap.style.display = rsnOn ? 'block' : 'none';
    const rsnHint = document.getElementById('rsync-inactive-hint'); if (rsnHint) rsnHint.style.display = rsnOn ? 'none' : 'block';
    const rsnTag = document.getElementById('rsync-panel-status');
    if (rsnTag) { rsnTag.className = 'status-tag ' + (rsnOn ? 'status-green' : ''); rsnTag.innerText = rsnOn ? 'ACTIVO' : 'INACTIVO'; }
    setSubtabDot('dot-shr-ftprsync', (ftpOn || rsnOn) ? 'on' : '');

    document.getElementById('shares-services-grid').innerHTML = svcs.map(s => {
      const sn = esc(s.name);
      return `<div class="wb-card" style="margin-bottom:0;">
        <div class="wb-card-header">
          <span>${esc((s.name || '').toUpperCase())} (:${Number(s.port || 0)})</span>
          <span class="status-tag ${s.running ? 'status-green' : 'status-red'}">${s.running ? 'ACTIVO' : 'INACTIVO'}</span>
        </div>
        <div class="wb-card-body" style="text-align:center;">
          <button class="wb-btn ${s.running ? 'danger' : 'success'}" style="width:100%;" data-act="share-svc" data-svc="${sn}" data-enable="${!s.running}">
            ${s.running ? 'Detener Servicio' : 'Activar Servicio'}
          </button>
        </div>
      </div>`;
    }).join('');

    document.querySelector('#table-shares tbody').innerHTML = sharesCache.map(s => {
      const sn = esc(s.name);
      const smbUsers = s.smb.users ? ' (' + esc(s.smb.users) + ')' : '';
      const smbTags = [];
      if (s.smb.recycle) smbTags.push('<span class="badge-flag">Papelera</span>');
      if (s.smb.timeMachine) smbTags.push('<span class="badge-flag flag-r">🍎 Time Machine' + (s.smb.timeMachineMaxSizeGB ? ' (' + s.smb.timeMachineMaxSizeGB + ' GB)' : '') + '</span>');
      if (s.quotaGB > 0) smbTags.push(`<span class="badge-flag">${Number(s.quotaGB)} GB máx.</span>`);
      return `<tr>
        <td><b>${sn}</b></td>
        <td><code>${esc(s.path)}</code></td>
        <td style="color:var(--text-dim);">${esc(s.comment || '')}</td>
        <td><span class="status-tag ${s.smb.enabled ? 'status-green' : ''}">${s.smb.enabled ? (s.smb.readOnly ? 'RO' : 'RW') + smbUsers : 'No'}</span> ${smbTags.join(' ')}</td>
        <td><span class="status-tag ${s.nfs.enabled ? 'status-green' : ''}">${s.nfs.enabled ? esc(s.nfs.allowed || '*') : 'No'}</span></td>
        <td><span class="status-tag ${s.ftp.enabled ? 'status-green' : ''}">${s.ftp.enabled ? 'Sí' : 'No'}</span></td>
        <td><span class="status-tag ${s.rsync.enabled ? 'status-green' : ''}">${s.rsync.enabled ? 'Sí' : 'No'}</span></td>
        <td>
          <div class="btn-group">
            ${s.smb.enabled && s.smb.recycle ? `<button class="wb-btn" data-act="share-recycle-empty" data-name="${sn}">Vaciar Papelera</button>` : ''}
            <button class="wb-btn" data-act="share-edit" data-name="${sn}">Editar</button>
            <button class="wb-btn danger" data-act="share-del" data-name="${sn}">Eliminar</button>
          </div>
        </td>
      </tr>`;
    }).join('') || '<tr><td colspan="8">No hay carpetas compartidas</td></tr>';

    if (res.discovery) {
      document.getElementById('disc-wsdd').checked = !!res.discovery.wsdd;
      document.getElementById('disc-mdns').checked = !!res.discovery.mdns;
      const silEl = document.getElementById('disc-silent');
      if (silEl) silEl.checked = !!res.discovery.silentMode;
    }

    if (res.ftp) {
      document.getElementById('ftp-root').value = res.ftp.localRoot || '/data';
      document.getElementById('ftp-write').checked = !!res.ftp.writeEnable;
      document.getElementById('ftp-chroot').checked = !!res.ftp.chrootLocal;
      document.getElementById('ftp-anon').checked = !!res.ftp.anonymousEnable;
    }
  } catch (e) { toast(e.message, 'err'); }
}

async function saveDiscovery(e) {
  e.preventDefault();
  const payload = {
    wsdd: document.getElementById('disc-wsdd').checked,
    mdns: document.getElementById('disc-mdns').checked,
    silentMode: !!document.getElementById('disc-silent')?.checked,
  };
  try {
    await req('/api/shares/discovery', { method: 'POST', body: JSON.stringify(payload) });
    toast('Preferencias de descubrimiento de red guardadas', 'ok');
  } catch (err) { toast(err.message, 'err'); }
}

async function emptyShareRecycle(name) {
  const ok = await uiConfirm('Vaciar Papelera SMB', `¿Eliminar permanentemente los archivos de .recycle en "${name}"?`, true);
  if (!ok) return;
  try {
    await req('/api/shares/recycle/empty', { method: 'POST', body: JSON.stringify({ name }) });
    toast(`Papelera de '${name}' vaciada`, 'ok');
  } catch (e) { toast(e.message, 'err'); }
}

async function loadFiles(dirPath = '') {
  loadPublicLinks();
  try {
    const q = dirPath ? '?path=' + encodeURIComponent(dirPath) + '&fallback=1' : '';
    const res = await req('/api/files/list' + q);
    currentFilesDir = res.current || '';
    const isRO = !!res.readOnly;
    const roBadge = document.getElementById('files-ro-badge'); if (roBadge) roBadge.style.display = isRO ? 'inline-block' : 'none';
    const btnMk = document.getElementById('files-btn-mkdir'); if (btnMk) btnMk.style.display = isRO ? 'none' : '';
    const btnUp = document.getElementById('files-btn-upload'); if (btnUp) btnUp.style.display = isRO ? 'none' : '';
    const mounts = res.mounts || [];
    const volSel = document.getElementById('files-vol-sel');
    volSel.innerHTML = mounts.map(m => `<option value="${esc(m)}">${esc(m)}</option>`).join('') || '<option value="">(Sin volúmenes)</option>';
    const curMount = mounts.find(m => currentFilesDir === m || currentFilesDir.startsWith(m + '/')) || mounts[0] || '';
    if (curMount) volSel.value = curMount;

    // Breadcrumb
    const bc = document.getElementById('files-breadcrumb');
    if (currentFilesDir && curMount) {
      const rel = currentFilesDir.slice(curMount.length).replace(/^\/+/, '');
      const parts = rel ? rel.split('/') : [];
      let accum = curMount;
      let html = `<button type="button" class="wb-btn" style="padding:2px 6px;" data-act="file-cd" data-path="${esc(curMount)}">${esc(curMount)}</button>`;
      parts.forEach(p => {
        accum += '/' + p;
        html += ` <span style="color:var(--text-dim);">/</span> <button type="button" class="wb-btn" style="padding:2px 6px;" data-act="file-cd" data-path="${esc(accum)}">${esc(p)}</button>`;
      });
      bc.innerHTML = html;
    } else {
      bc.innerHTML = '<span style="color:var(--text-dim);">Sin volumen montado</span>';
    }

    const showHidden = !!(document.getElementById('files-show-hidden') && document.getElementById('files-show-hidden').checked);
    const entries = (res.entries || []).filter(en => showHidden || !String(en.name || '').startsWith('.'));
    document.querySelector('#table-files tbody').innerHTML = entries.map(en => {
      const ep = esc(en.path);
      const nm = esc(en.name);
      return `<tr>
        <td>${en.isDir
          ? `<a href="#" style="color:var(--accent-text); font-weight:600; text-decoration:none;" data-act="file-cd" data-path="${ep}">📁 ${nm}</a>`
          : `<span>📄 ${nm}</span>`}</td>
        <td>${en.isDir ? 'Carpeta' : esc(en.ext ? en.ext.toUpperCase() : 'Archivo')}</td>
        <td>${en.isDir ? '-' : formatBytes(en.size)}</td>
        <td>${esc(en.modTime || '-')}</td>
        <td>
          <div class="btn-group">
            ${!en.isDir ? `<button class="wb-btn" data-act="file-dl" data-path="${ep}">Descargar</button>` : ''}
            <button class="wb-btn" data-act="file-share" data-path="${ep}" title="Crear enlace temporal de descarga">🔗</button>
            ${!isRO ? `<button class="wb-btn" data-act="file-ren" data-path="${ep}" data-name="${nm}">Renombrar</button>
            <button class="wb-btn danger" data-act="file-del" data-path="${ep}" data-name="${nm}">Borrar</button>` : ''}
          </div>
        </td>
      </tr>`;
    }).join('') || '<tr><td colspan="5">Carpeta vacía</td></tr>';
  } catch (e) { toast(e.message, 'err'); }
}

async function createFolderPrompt() {
  if (!currentFilesDir) return toast('No hay ningún volumen montado', 'err');
  const name = await uiPrompt('Nueva Carpeta', `Crear carpeta dentro de ${currentFilesDir}:`, '');
  if (!name) return;
  try {
    await req('/api/files/mkdir', { method: 'POST', body: JSON.stringify({ parent: currentFilesDir, name: name.trim() }) });
    toast('Carpeta creada', 'ok');
    loadFiles(currentFilesDir);
  } catch (e) { toast(e.message, 'err'); }
}

function uploadSelectedFiles(fileList) {
  const input = document.getElementById('files-upload-input');
  if (!fileList || !fileList.length) return;
  if (!currentFilesDir) {
    if (input) input.value = '';
    return toast('No hay ningún volumen montado', 'err');
  }
  const files = Array.from(fileList);
  const fd = new FormData();
  fd.append('dir', currentFilesDir);
  files.forEach(f => fd.append('file', f));

  const prog = document.getElementById('files-upload-prog');
  prog.style.display = 'block';
  prog.innerText = `Subiendo ${files.length} archivo(s)... 0%`;

  const xhr = new XMLHttpRequest();
  xhr.open('POST', '/api/files/upload?dir=' + encodeURIComponent(currentFilesDir), true);
  xhr.setRequestHeader('X-JN', '1');
  xhr.upload.onprogress = ev => {
    if (ev.lengthComputable) {
      const pct = Math.round((ev.loaded / ev.total) * 100);
      prog.innerText = `Subiendo (${formatBytes(ev.loaded)} / ${formatBytes(ev.total)}) — ${pct}%`;
    }
  };
  xhr.onload = () => {
    prog.style.display = 'none';
    if (input) input.value = '';
    if (xhr.status >= 200 && xhr.status < 300) {
      toast('Archivo(s) subidos correctamente', 'ok');
      loadFiles(currentFilesDir);
    } else {
      let msg = 'Error al subir archivo';
      try { msg = JSON.parse(xhr.responseText).error || msg; } catch (e) {}
      toast(msg, 'err');
    }
  };
  xhr.onerror = () => {
    prog.style.display = 'none';
    if (input) input.value = '';
    toast('Error de conexión durante la subida', 'err');
  };
  xhr.send(fd);
}

function downloadFile(p) {
  window.location.assign('/api/files/download?path=' + encodeURIComponent(p));
}

async function renameFilePrompt(p, curName) {
  const newName = await uiPrompt('Renombrar', `Nuevo nombre para "${curName}":`, curName);
  if (!newName || newName.trim() === curName) return;
  try {
    await req('/api/files/rename', { method: 'POST', body: JSON.stringify({ path: p, newName: newName.trim() }) });
    toast('Renombrado correctamente', 'ok');
    loadFiles(currentFilesDir);
  } catch (e) { toast(e.message, 'err'); }
}

async function deleteFileConfirm(p, curName) {
  const ok = await uiConfirm('Borrar elemento', `¿Eliminar permanentemente "${curName}" (${p})?`, true);
  if (!ok) return;
  try {
    await req('/api/files/delete', { method: 'POST', body: JSON.stringify({ path: p }) });
    toast('Elemento eliminado', 'ok');
    loadFiles(currentFilesDir);
  } catch (e) { toast(e.message, 'err'); }
}

// ---------------------------------------------------------------- 6. APPS (AirDC++ 2.14.0)
let airRunning = false;
let airPort = 5600;
let airTLSPort = 0;

let pendingAppsSubtab = '';

function switchAppsSubtab(sub) {
  if (!['pkg', 'rustdesk', 'airdcpp', 'transmission', 'drive', 'dlna', 'docker'].includes(sub)) sub = 'pkg';
  const targetBtn = document.getElementById('apps-subtab-' + sub);
  if (targetBtn && targetBtn.style.display === 'none') {
    pendingAppsSubtab = sub;
    sub = 'pkg';
  } else {
    pendingAppsSubtab = '';
  }
  activeAppsSubtab = sub;
  ['pkg', 'rustdesk', 'airdcpp', 'transmission', 'drive', 'dlna', 'docker'].forEach(s => {
    document.getElementById('apps-subtab-' + s)?.classList.toggle('active', sub === s);
    const p = document.getElementById('apps-panel-' + s);
    if (p) p.style.display = sub === s ? 'block' : 'none';
  });
  if (sub === 'docker') loadDocker();
}

async function loadApps() {
  loadPackages();
  loadRustDesk();
  loadDrive();
  loadDLNA();
  try {
    const res = await req('/api/apps/airdcpp');
    renderAirDCPP(res.config, res.status, res.hasPassword);
  } catch (e) { toast(e.message, 'err'); }
  try {
    const res = await req('/api/apps/transmission');
    renderTransmission(res.config, res.status, res.hasPassword, res.maxMemMB);
  } catch (e) { toast(e.message, 'err'); }
}

async function loadPackages() {
  try {
    const r = await req('/api/apps/packages');
    const sel = document.getElementById('pkg-volume');
    if (sel) {
      const prev = sel.value;
      const vols = r.volumes || [];
      sel.innerHTML = vols.length
        ? vols.map(v => `<option value="${esc(v)}">${esc(v)}</option>`).join('')
        : '<option value="">(Monta primero un volumen en Almacenamiento)</option>';
      if (prev && vols.includes(prev)) sel.value = prev;
    }
    const tb = document.querySelector('#table-app-packages tbody');
    if (!tb) return;
    const pkgs = r.packages || [];
    tb.innerHTML = pkgs.map(pk => {
      const badge = pk.installed
        ? `<span class="status-tag status-green">INSTALADO</span> <code style="font-size:10px;">${esc(pk.installDir || '')}</code>`
        : '<span class="status-tag">NO INSTALADO</span>';
      const acts = pk.installed
        ? `<button type="button" class="wb-btn" data-act="pkg-install" data-id="${esc(pk.id)}">Reinstalar</button> <button type="button" class="wb-btn danger" data-act="pkg-uninstall" data-id="${esc(pk.id)}">Desinstalar</button>`
        : `<button type="button" class="wb-btn success" data-act="pkg-install" data-id="${esc(pk.id)}">Instalar Online (SHA-256)</button>`;
      return `<tr>
        <td><b>${esc(pk.name)}</b><div style="font-size:10px; color:var(--text-dim);">${esc(pk.description)}</div></td>
        <td><code>${esc(pk.installedVersion || pk.version)}</code><div style="font-size:10px; color:var(--text-dim);">${esc(pk.arch)}</div></td>
        <td>${badge}</td>
        <td><div style="font-size:10px;">RAM: <b>${esc(pk.ramEst)}</b><br>Disco: <b>${esc(pk.diskEst)}</b><br>Puertos: <code>${esc(pk.ports)}</code></div></td>
        <td style="white-space:nowrap;">${acts}</td>
      </tr>`;
    }).join('') || '<tr><td colspan="5">Sin paquetes en catálogo</td></tr>';
  } catch (e) { toast(e.message, 'err'); }
}

async function installCatalogApp(id) {
  const vol = (document.getElementById('pkg-volume') || {}).value || '';
  if (!vol) return toast('Selecciona o monta primero un volumen de datos', 'err');
  const wrap = document.getElementById('pkg-progress-wrap');
  const bar = document.getElementById('pkg-progress-bar');
  const txt = document.getElementById('pkg-progress-txt');
  const pct = document.getElementById('pkg-progress-pct');
  if (wrap) {
    wrap.style.display = 'block';
    bar.style.width = '35%';
    txt.innerText = `Descargando, verificando SHA-256 e instalando ${id} en ${vol}...`;
    pct.innerText = '...';
  }
  try {
    await req('/api/apps/packages/install', { method: 'POST', body: JSON.stringify({ id, volume: vol }) });
    if (wrap) { bar.style.width = '100%'; pct.innerText = '100%'; }
    toast(`Aplicación '${id}' instalada en ${vol}/.jeconas-apps/${id}`, 'ok');
    loadApps();
  } catch (e) {
    toast(e.message, 'err');
  } finally {
    if (wrap) setTimeout(() => { wrap.style.display = 'none'; bar.style.width = '0%'; }, 900);
  }
}

async function uninstallCatalogApp(id) {
  const ok = await uiConfirm('Desinstalar aplicación', `¿Desinstalar el paquete "${id}"? Se eliminarán los binarios del disco de datos; tu configuración y bases de datos previas se conservarán.`);
  if (!ok) return;
  try {
    await req('/api/apps/packages/uninstall', { method: 'POST', body: JSON.stringify({ id, purgeData: false }) });
    toast(`Paquete '${id}' desinstalado`, 'ok');
    loadApps();
  } catch (e) { toast(e.message, 'err'); }
}

function uploadJappPackage() {
  const vol = (document.getElementById('pkg-volume') || {}).value || '';
  const inp = document.getElementById('pkg-upload-file');
  const file = inp && inp.files && inp.files[0];
  if (!vol) return toast('Selecciona primero un volumen de datos montado', 'err');
  if (!file) return toast('Selecciona un archivo .japp para instalar', 'err');

  const wrap = document.getElementById('pkg-progress-wrap');
  const bar = document.getElementById('pkg-progress-bar');
  const txt = document.getElementById('pkg-progress-txt');
  const pct = document.getElementById('pkg-progress-pct');
  if (wrap) {
    wrap.style.display = 'block';
    bar.style.width = '0%';
    txt.innerText = `Subiendo ${file.name} hacia ${vol}...`;
    pct.innerText = '0%';
  }

  const fd = new FormData();
  fd.append('volume', vol);
  fd.append('package', file);

  const tid = typeof taskStart === 'function' ? taskStart('POST', '/api/apps/packages/upload') : 0;
  const xhr = new XMLHttpRequest();
  xhr.open('POST', '/api/apps/packages/upload', true);
  xhr.withCredentials = true;
  xhr.setRequestHeader('X-JN', '1');
  xhr.upload.onprogress = ev => {
    if (!ev.lengthComputable) return;
    const p = Math.min(99, Math.round((ev.loaded * 100) / ev.total));
    if (wrap) {
      bar.style.width = p + '%';
      pct.innerText = p + '%';
      if (ev.loaded >= ev.total) txt.innerText = 'Verificando manifest.json, ELF ARM y SHA-256 en disco...';
    }
    if (tid) taskUpdate(tid, Math.min(60, Math.round(p * 0.6)), ev.loaded >= ev.total ? 'Verificando e instalando .japp...' : 'Subiendo paquete .japp...', true);
  };
  xhr.onload = () => {
    if (wrap) setTimeout(() => { wrap.style.display = 'none'; bar.style.width = '0%'; }, 900);
    if (xhr.status === 401) {
      if (tid) taskEnd(tid, 'err', 'Sesión expirada / No autenticado');
      clearSessionState();
      showModal('modal-login');
      return;
    }
    let data = {};
    try { data = JSON.parse(xhr.responseText || '{}'); } catch (_) {}
    if (xhr.status === 403 && data && data.mustChange) {
      openAdminPassModal(true);
    }
    if (xhr.status >= 200 && xhr.status < 300) {
      if (tid) taskEnd(tid, 'ok', `${file.name} instalado`);
      inp.value = '';
      toast(`Paquete instalado en ${(data.app && data.app.installDir) || vol}`, 'ok');
      loadApps();
    } else {
      const msg = (data && data.error) ? data.error : ('Error HTTP ' + xhr.status);
      if (tid) taskEnd(tid, 'err', msg);
      toast(msg, 'err');
    }
  };
  xhr.onerror = () => {
    if (wrap) wrap.style.display = 'none';
    if (tid) taskEnd(tid, 'err', 'Error de red subiendo .japp');
    toast('Error de red subiendo .japp', 'err');
  };
  xhr.send(fd);
}

let rdRunning = false;

let rdDDNSDefaultHost = '';
let rdWGDefaultIP = '';
let rdAccessMode = 'lan';

function isPrivateHostJS(h) {
  h = (h || '').trim().replace(/^\[|\]$/g, '').split(':')[0].toLowerCase();
  if (!h || h === 'localhost' || h.endsWith('.local') || h.endsWith('.lan') || h.endsWith('.home') || h.endsWith('.internal')) return true;
  if (/^(10\.|127\.|192\.168\.|169\.254\.)/.test(h)) return true;
  if (/^172\.(1[6-9]|2\d|3[01])\./.test(h)) return true;
  if (/^100\.(6[4-9]|[7-9]\d|1[01]\d|12[0-7])\./.test(h)) return true;
  return false;
}

function setRustDeskAccessMode(mode) {
  if (!['internet', 'vpn', 'lan'].includes(mode)) mode = 'lan';
  rdAccessMode = mode;
  ['internet', 'vpn', 'lan'].forEach(m => {
    document.getElementById('rd-mode-' + m)?.classList.toggle('active', mode === m);
  });
  const chEl = document.getElementById('rd-client-host');
  if (chEl) {
    if (mode === 'internet') {
      const rh = (document.getElementById('rd-relay-host')?.value || '').trim();
      if (rh && !isPrivateHostJS(rh)) chEl.value = rh;
      else if (rdDDNSDefaultHost) chEl.value = rdDDNSDefaultHost;
      else if (isPrivateHostJS(chEl.value)) chEl.value = '';
    } else if (mode === 'vpn') {
      if (rdWGDefaultIP) chEl.value = rdWGDefaultIP;
      else chEl.value = '10.10.0.1';
    } else if (mode === 'lan') {
      if (typeof location !== 'undefined' && location.hostname) chEl.value = location.hostname;
    }
  }
  checkRustDeskPrivateIPWarning();
}

function checkRustDeskPrivateIPWarning() {
  const warn = document.getElementById('rd-private-ip-warn');
  if (!warn) return;
  const host = (document.getElementById('rd-client-host')?.value || '').trim();
  warn.style.display = (rdAccessMode === 'internet' && host && isPrivateHostJS(host)) ? 'block' : 'none';
}

async function runRustDeskExternalCheck() {
  const box = document.getElementById('rd-check-results');
  const host = (document.getElementById('rd-client-host')?.value || '').trim();
  if (box) {
    box.style.display = 'block';
    box.innerHTML = '<span style="color:var(--text-dim);">Comprobando DNS, puertos locales y conectividad TCP...</span>';
  }
  try {
    const r = await req('/api/apps/rustdesk/check', { method: 'POST', body: JSON.stringify({ host, mode: rdAccessMode }) });
    if (!box) return;
    const rows = (r.checks || []).map(c => {
      const ico = c.ok ? '<span style="color:var(--success);">✔</span>' : (c.warn ? '<span style="color:var(--warning);">⚠</span>' : '<span style="color:var(--danger);">✖</span>');
      return `<div class="rd-check-row">${ico}<div><b>${esc(c.name)}:</b> ${esc(c.detail)}</div></div>`;
    }).join('');
    box.innerHTML = `<div style="font-weight:700; margin-bottom:4px; color:${r.ok ? 'var(--success)' : 'var(--warning)'};">${r.ok ? '✔ Acceso verificable listo' : '⚠ Revisa los avisos detectados'} (${esc(r.host || '-')})</div>${rows}`;
    box.style.display = 'block';
  } catch (e) {
    if (box) box.innerHTML = `<span style="color:var(--danger);">✖ ${esc(e.message)}</span>`;
    toast(e.message, 'err');
  }
}

async function loadRustDesk() {
  try {
    const r = await req('/api/apps/rustdesk');
    rdDDNSDefaultHost = r.ddnsHostname || '';
    rdWGDefaultIP = r.wgTunnelIP || '';
    renderRustDesk(r.config, r.status);
  } catch (e) { toast(e.message, 'err'); }
}

function renderRustDesk(c, st) {
  if (c) {
    document.getElementById('rd-enabled').checked = !!c.enabled;
    document.getElementById('rd-id-port').value = c.idPort || 21116;
    document.getElementById('rd-relay-port').value = c.relayPort || 21117;
    document.getElementById('rd-mem').value = c.memMaxMB || 96;
    document.getElementById('rd-require-key').checked = c.requireKey !== false;
    document.getElementById('rd-datadir').value = c.dataDir || '/data/rustdesk';
    document.getElementById('rd-relay-host').value = c.relayHost || '';
    const chEl = document.getElementById('rd-client-host');
    if (chEl && !chEl.value) {
      chEl.value = c.relayHost || rdDDNSDefaultHost || (typeof location !== 'undefined' ? location.hostname : '');
      if (chEl.value && !isPrivateHostJS(chEl.value)) {
        rdAccessMode = 'internet';
        ['internet', 'vpn', 'lan'].forEach(m => document.getElementById('rd-mode-' + m)?.classList.toggle('active', m === 'internet'));
      }
    }
    checkRustDeskPrivateIPWarning();
  }
  if (st) {
    const installed = !!st.installed;
    rdRunning = !!(st.hbbsRunning && st.hbbrRunning);
    const partial = !rdRunning && (st.hbbsRunning || st.hbbrRunning);
    const banner = document.getElementById('rd-not-installed');
    if (banner) banner.style.display = installed ? 'none' : 'block';
    const tag = document.getElementById('rd-status-tag');
    tag.className = 'status-tag ' + (rdRunning ? 'status-green' : (partial ? 'status-yellow' : ''));
    tag.innerText = !installed
      ? 'NO INSTALADO'
      : (rdRunning ? `ACTIVO hbbs+hbbr` + (st.memMB ? ` (${st.memMB} MB)` : '') : (partial ? 'PARCIAL' : 'DETENIDO'));
    const subBtn = document.getElementById('apps-subtab-rustdesk');
    if (subBtn) subBtn.style.display = installed ? 'inline-flex' : 'none';
    const uBtn = document.getElementById('btn-rd-uninstall');
    if (uBtn) uBtn.style.display = installed ? 'inline-flex' : 'none';
    if (!installed && activeAppsSubtab === 'rustdesk') switchAppsSubtab('pkg');
    else if (installed && pendingAppsSubtab === 'rustdesk') { pendingAppsSubtab = ''; switchAppsSubtab('rustdesk'); }
    setSubtabDot('dot-app-rustdesk', rdRunning ? 'on' : (partial ? 'warn' : ''));

    const btn = document.getElementById('btn-rd-toggle');
    btn.disabled = !installed;
    btn.className = 'wb-btn ' + (rdRunning ? 'danger' : 'success');
    btn.innerText = rdRunning ? 'Detener RustDesk' : 'Iniciar RustDesk';
    const pk = document.getElementById('rd-pubkey');
    if (pk) pk.value = st.publicKey || '';
    const info = document.getElementById('rd-info-txt');
    if (info) {
      info.innerText = installed
        ? `${st.version} instalado en ${st.installDir}`
        : (currentPlatform === 'pc' ? 'RustDesk Server 1.1.16 x86-64 (hbbs + hbbr) — pendiente de instalar desde el Gestor de Paquetes.' : 'RustDesk Server 1.1.16 ARMv7 (hbbs + hbbr) — pendiente de instalar desde el Gestor de Paquetes.');
    }
  }
}

async function toggleRustDesk() {
  const action = rdRunning ? 'stop' : 'start';
  try {
    await req('/api/apps/rustdesk/action', { method: 'POST', body: JSON.stringify({ action }) });
    toast(action === 'start' ? 'RustDesk Server iniciado (hbbs + hbbr)' : 'RustDesk Server detenido', 'ok');
    loadApps();
  } catch (e) { toast(e.message, 'err'); }
}

async function saveRustDesk(e) {
  e.preventDefault();
  const payload = {
    enabled: document.getElementById('rd-enabled').checked,
    idPort: parseInt(document.getElementById('rd-id-port').value, 10) || 21116,
    relayPort: parseInt(document.getElementById('rd-relay-port').value, 10) || 21117,
    memMaxMB: parseInt(document.getElementById('rd-mem').value, 10) || 96,
    requireKey: document.getElementById('rd-require-key').checked,
    dataDir: document.getElementById('rd-datadir').value.trim(),
    relayHost: document.getElementById('rd-relay-host').value.trim(),
  };
  try {
    await req('/api/apps/rustdesk', { method: 'POST', body: JSON.stringify(payload) });
    toast(payload.enabled ? 'RustDesk guardado y en ejecución' : 'Configuración de RustDesk guardada', 'ok');
    loadApps();
  } catch (e) { toast(e.message, 'err'); }
}

function copyRustDeskKey() {
  const inp = document.getElementById('rd-pubkey');
  if (!inp || !inp.value) return toast('Aún no se ha generado la clave pública (inicia RustDesk una vez)', 'err');
  if (navigator.clipboard && navigator.clipboard.writeText) {
    navigator.clipboard.writeText(inp.value).then(() => toast('Clave pública copiada al portapapeles', 'ok')).catch(() => {
      inp.select();
      document.execCommand('copy');
      toast('Clave pública copiada', 'ok');
    });
  } else {
    inp.select();
    document.execCommand('copy');
    toast('Clave pública copiada', 'ok');
  }
}

async function regenRustDeskKey() {
  const ok = await uiConfirm('Rotar claves Ed25519 de RustDesk', 'Se generará una nueva pareja de claves. Los clientes antiguos tendrán que actualizar su Key.');
  if (!ok) return;
  try {
    await req('/api/apps/rustdesk/action', { method: 'POST', body: JSON.stringify({ action: 'regen_key' }) });
    toast('Claves Ed25519 regeneradas', 'ok');
    loadRustDesk();
  } catch (e) { toast(e.message, 'err'); }
}
function rustDeskClientHostParam() {
  const el = document.getElementById('rd-client-host');
  const h = el ? el.value.trim() : '';
  return h ? ('?host=' + encodeURIComponent(h)) : '';
}

function downloadRustDeskSetup() {
  const pk = (document.getElementById('rd-pubkey')?.value || '').trim();
  const reqK = document.getElementById('rd-require-key')?.checked !== false;
  if (reqK && !pk) {
    toast('Inicia RustDesk Server una vez para generar la clave pública primero', 'warn');
    return;
  }
  window.location.href = '/api/apps/rustdesk/client-setup.exe' + rustDeskClientHostParam();
  toast('Descargando JecoNAS-RustDesk-Setup.exe personalizado...', 'info');
}

async function copyRustDeskConfigString() {
  try {
    const r = await req('/api/apps/rustdesk/client-config' + rustDeskClientHostParam());
    if (!r.configString) return toast('No se pudo generar la cadena de configuración', 'err');
    if (navigator.clipboard && navigator.clipboard.writeText) {
      await navigator.clipboard.writeText(r.configString);
    }
    toast(`Cadena RustDesk copiada (${r.idServer})`, 'ok');
  } catch (e) { toast(e.message, 'err'); }
}

async function toggleRustDeskQR() {
  const box = document.getElementById('rd-qr-box');
  const img = document.getElementById('rd-qr-img');
  if (!box || !img) return;
  if (box.style.display === 'flex' && box.dataset.lastHost === (document.getElementById('rd-client-host')?.value.trim() || '')) {
    box.style.display = 'none';
    return;
  }
  try {
    const r = await req('/api/apps/rustdesk/client-config' + rustDeskClientHostParam());
    if (!r.qr) return toast('No se pudo generar el código QR', 'err');
    img.src = r.qr;
    box.dataset.lastHost = document.getElementById('rd-client-host')?.value.trim() || '';
    box.style.display = 'flex';
  } catch (e) { toast(e.message, 'err'); }
}


function renderAirDCPP(c, st, hasPass) {
  if (c) {
    document.getElementById('air-enabled').checked = !!c.enabled;
    document.getElementById('air-port').value = c.port || 5600;
    document.getElementById('air-tls-port').value = c.tlsPort || 0;
    document.getElementById('air-mem').value = c.memMaxMB || 280;
    document.getElementById('air-user').value = c.user || 'admin';
    const passEl = document.getElementById('air-pass');
    passEl.value = '';
    passEl.placeholder = hasPass ? '•••••••• (guardada)' : 'Clave inicial obligatoria (mín. 8)';
    document.getElementById('air-cfgdir').value = c.configDir || '/data/airdcpp/config';
    document.getElementById('air-dldir').value = c.downloadDir || '/data/airdcpp/downloads';
    airPort = c.port || 5600;
    airTLSPort = c.tlsPort || 0;
  }
  if (st) {
    airRunning = !!st.running;
    const aban = document.getElementById('air-not-installed');
    if (aban) aban.style.display = st.installed ? 'none' : 'block';
    const tag = document.getElementById('air-status-tag');
    tag.className = 'status-tag ' + (airRunning ? 'status-green' : '');
    tag.innerText = airRunning ? `ACTIVO :${airPort}` + (st.memMB ? ` (${st.memMB} MB)` : '') : (st.installed ? 'DETENIDO' : 'NO INSTALADO');
    const subBtn = document.getElementById('apps-subtab-airdcpp');
    if (subBtn) subBtn.style.display = st.installed ? 'inline-flex' : 'none';
    const uBtn = document.getElementById('btn-air-uninstall');
    if (uBtn) uBtn.style.display = st.installed ? 'inline-flex' : 'none';
    if (!st.installed && activeAppsSubtab === 'airdcpp') switchAppsSubtab('pkg');
    else if (st.installed && pendingAppsSubtab === 'airdcpp') { pendingAppsSubtab = ''; switchAppsSubtab('airdcpp'); }
    setSubtabDot('dot-app-airdcpp', airRunning ? 'on' : '');

    const btn = document.getElementById('btn-air-toggle');
    btn.disabled = !st.installed;
    btn.className = 'wb-btn ' + (airRunning ? 'danger' : 'success');
    btn.innerText = airRunning ? 'Detener AirDC++' : 'Iniciar AirDC++';
    const openBtn = document.getElementById('btn-air-open');
    openBtn.style.display = airRunning ? 'inline-flex' : 'none';
    openBtn.innerText = (window.location.protocol === 'https:' && airTLSPort > 0)
      ? `↗ Abrir AirDC++ (HTTPS :${airTLSPort})`
      : `↗ Abrir AirDC++ (HTTP :${airPort})`;
  }
}

function openAirDCPPUI() {
  const useTLS = window.location.protocol === 'https:' && airTLSPort > 0;
  const proto = useTLS ? 'https:' : 'http:';
  const port = useTLS ? airTLSPort : airPort;
  window.open(`${proto}//${window.location.hostname}:${port}/`, '_blank', 'noopener');
}

async function toggleAirDCPP() {
  const action = airRunning ? 'stop' : 'start';
  try {
    await req('/api/apps/airdcpp/action', { method: 'POST', body: JSON.stringify({ action }) });
    toast(action === 'start' ? `AirDC++ iniciado en el puerto ${airPort}` : 'AirDC++ detenido', 'ok');
    loadApps();
  } catch (err) { toast(err.message, 'err'); }
}

async function saveAirDCPP(e) {
  e.preventDefault();
  const payload = {
    enabled: document.getElementById('air-enabled').checked,
    port: parseInt(document.getElementById('air-port').value) || 5600,
    tlsPort: parseInt(document.getElementById('air-tls-port').value) || 0,
    memMaxMB: parseInt(document.getElementById('air-mem').value) || 280,
    user: document.getElementById('air-user').value.trim() || 'admin',
    password: document.getElementById('air-pass').value,
    configDir: document.getElementById('air-cfgdir').value.trim(),
    downloadDir: document.getElementById('air-dldir').value.trim(),
  };
  try {
    await req('/api/apps/airdcpp', { method: 'POST', body: JSON.stringify(payload) });
    toast(payload.enabled ? `AirDC++ guardado y activo en :${payload.port}` : 'Configuración de AirDC++ guardada (detenido)', 'ok');
    loadApps();
  } catch (err) { toast(err.message, 'err'); }
}

let trRunning = false;
let trPort = 9091;

function renderTransmission(c, st, hasPass, maxMem) {
  if (maxMem && maxMem >= 64) {
    const memInput = document.getElementById('tr-mem');
    if (memInput) memInput.max = String(maxMem);
  }
  if (c) {
    document.getElementById('tr-enabled').checked = !!c.enabled;
    document.getElementById('tr-port').value = c.port || 9091;
    document.getElementById('tr-peer-port').value = c.peerPort || 51413;
    document.getElementById('tr-upnp').checked = c.upnp !== false;
    document.getElementById('tr-mem').value = c.memMaxMB || (currentArch === 'amd64' ? 256 : 160);
    document.getElementById('tr-user').value = c.user || 'admin';
    const passEl = document.getElementById('tr-pass');
    passEl.value = '';
    passEl.placeholder = hasPass ? '•••••••• (guardada)' : 'Clave inicial obligatoria (mín. 8)';
    document.getElementById('tr-cfgdir').value = c.configDir || '/data/transmission/config';
    document.getElementById('tr-dldir').value = c.downloadDir || '/data/transmission/downloads';
    document.getElementById('tr-incdir').value = c.incompleteDir || '';
    document.getElementById('tr-watchdir').value = c.watchDir || '';
    trPort = c.port || 9091;
  }
  if (st) {
    trRunning = !!st.running;
    const tban = document.getElementById('tr-not-installed');
    if (tban) tban.style.display = st.installed ? 'none' : 'block';
    const tag = document.getElementById('tr-status-tag');
    tag.className = 'status-tag ' + (trRunning ? 'status-green' : '');
    tag.innerText = trRunning ? `ACTIVO :${trPort}` + (st.memMB ? ` (${st.memMB} MB)` : '') : (st.installed ? 'DETENIDO' : 'NO INSTALADO');
    const subBtn = document.getElementById('apps-subtab-transmission');
    if (subBtn) subBtn.style.display = st.installed ? 'inline-flex' : 'none';
    const uBtn = document.getElementById('btn-tr-uninstall');
    if (uBtn) uBtn.style.display = st.installed ? 'inline-flex' : 'none';
    if (!st.installed && activeAppsSubtab === 'transmission') switchAppsSubtab('pkg');
    else if (st.installed && pendingAppsSubtab === 'transmission') { pendingAppsSubtab = ''; switchAppsSubtab('transmission'); }
    setSubtabDot('dot-app-transmission', trRunning ? 'on' : '');

    const btn = document.getElementById('btn-tr-toggle');
    btn.disabled = !st.installed;
    btn.className = 'wb-btn ' + (trRunning ? 'danger' : 'success');
    btn.innerText = trRunning ? 'Detener Transmission' : 'Iniciar Transmission';
    const openBtn = document.getElementById('btn-tr-open');
    openBtn.style.display = trRunning ? 'inline-flex' : 'none';
    openBtn.innerText = `↗ Abrir Transmission (HTTP :${trPort})`;
  }
}

function openTransmissionUI() {
  window.open(`http://${window.location.hostname}:${trPort}/transmission/web/`, '_blank', 'noopener');
}

async function toggleTransmission() {
  const action = trRunning ? 'stop' : 'start';
  try {
    await req('/api/apps/transmission/action', { method: 'POST', body: JSON.stringify({ action }) });
    toast(action === 'start' ? `Transmission iniciado en el puerto ${trPort}` : 'Transmission detenido', 'ok');
    loadApps();
  } catch (err) { toast(err.message, 'err'); }
}

async function saveTransmission(e) {
  e.preventDefault();
  const payload = {
    enabled: document.getElementById('tr-enabled').checked,
    port: parseInt(document.getElementById('tr-port').value) || 9091,
    peerPort: parseInt(document.getElementById('tr-peer-port').value) || 51413,
    upnp: document.getElementById('tr-upnp').checked,
    memMaxMB: parseInt(document.getElementById('tr-mem').value) || (currentArch === 'amd64' ? 256 : 160),
    user: document.getElementById('tr-user').value.trim() || 'admin',
    password: document.getElementById('tr-pass').value,
    configDir: document.getElementById('tr-cfgdir').value.trim(),
    downloadDir: document.getElementById('tr-dldir').value.trim(),
    incompleteDir: document.getElementById('tr-incdir').value.trim(),
    watchDir: document.getElementById('tr-watchdir').value.trim(),
  };
  try {
    await req('/api/apps/transmission', { method: 'POST', body: JSON.stringify(payload) });
    toast(payload.enabled ? `Transmission guardado y activo en :${payload.port}` : 'Configuración de Transmission guardada (detenido)', 'ok');
    loadApps();
  } catch (err) { toast(err.message, 'err'); }
}

async function toggleShareService(svc, enable) {
  try {
    await req('/api/shares/service', { method: 'POST', body: JSON.stringify({ service: svc, enable }) });
    toast(`Servicio ${svc} ${enable ? 'activado' : 'detenido'}`, 'ok');
    loadShares();
  } catch (e) { toast(e.message, 'err'); }
}

function openAddShareModal() {
  document.getElementById('modal-share-title').innerText = 'Nueva Carpeta Compartida';
  const nameEl = document.getElementById('share-name');
  nameEl.value = '';
  nameEl.readOnly = false;
  const firstVol = (window._jnShareMounts && window._jnShareMounts[0]) ? window._jnShareMounts[0].replace(/\/+$/, '') + '/' : '/data/';
  document.getElementById('share-path').value = firstVol;
  document.getElementById('share-comment').value = '';
  document.getElementById('share-smb-en').checked = true;
  document.getElementById('share-smb-guest').checked = false;
  document.getElementById('share-smb-ro').checked = false;
  document.getElementById('share-smb-recycle').checked = false;
  document.getElementById('share-smb-tm').checked = false;
  document.getElementById('share-quota-gb').value = 0;
  document.getElementById('share-tm-maxgb').value = 0;
  document.getElementById('share-tm-maxgb-wrap').style.display = 'none';
  document.getElementById('share-smb-users').value = '';
  document.getElementById('share-nfs-en').checked = false;
  document.getElementById('share-nfs-ro').checked = false;
  document.getElementById('share-nfs-allowed').value = '192.168.0.0/16';
  document.getElementById('share-ftp-en').checked = false;
  document.getElementById('share-rsync-en').checked = false;
  showModal('modal-share');
}

function openEditShareModal(name) {
  const s = sharesCache.find(x => x.name === name);
  if (!s) return;
  document.getElementById('modal-share-title').innerText = 'Editar Carpeta: ' + name;
  const nameEl = document.getElementById('share-name');
  nameEl.value = s.name;
  nameEl.readOnly = true;
  document.getElementById('share-path').value = s.path;
  document.getElementById('share-comment').value = s.comment || '';
  document.getElementById('share-smb-en').checked = !!s.smb.enabled;
  document.getElementById('share-smb-guest').checked = !!s.smb.guestOk;
  document.getElementById('share-smb-ro').checked = !!s.smb.readOnly;
  document.getElementById('share-smb-recycle').checked = !!s.smb.recycle;
  document.getElementById('share-smb-tm').checked = !!s.smb.timeMachine;
  document.getElementById('share-quota-gb').value = s.quotaGB || 0;
  document.getElementById('share-tm-maxgb').value = s.smb.timeMachineMaxSizeGB || 0;
  document.getElementById('share-tm-maxgb-wrap').style.display = s.smb.timeMachine ? 'block' : 'none';
  document.getElementById('share-smb-users').value = s.smb.users || '';
  document.getElementById('share-nfs-en').checked = !!s.nfs.enabled;
  document.getElementById('share-nfs-ro').checked = !!s.nfs.readOnly;
  document.getElementById('share-nfs-allowed').value = s.nfs.allowed || '*';
  document.getElementById('share-ftp-en').checked = !!s.ftp.enabled;
  document.getElementById('share-rsync-en').checked = !!s.rsync.enabled;
  showModal('modal-share');
}

async function submitShare(e) {
  e.preventDefault();
  const payload = {
    name: document.getElementById('share-name').value.trim(),
    path: document.getElementById('share-path').value.trim(),
    comment: document.getElementById('share-comment').value.trim(),
    quotaGB: parseInt(document.getElementById('share-quota-gb').value, 10) || 0,
    smb: {
      enabled: document.getElementById('share-smb-en').checked,
      guestOk: document.getElementById('share-smb-guest').checked,
      readOnly: document.getElementById('share-smb-ro').checked,
      recycle: document.getElementById('share-smb-recycle').checked,
      timeMachine: document.getElementById('share-smb-tm').checked,
      timeMachineMaxSizeGB: parseInt(document.getElementById('share-tm-maxgb').value, 10) || 0,
      users: document.getElementById('share-smb-users').value.trim(),
    },
    nfs: {
      enabled: document.getElementById('share-nfs-en').checked,
      readOnly: document.getElementById('share-nfs-ro').checked,
      allowed: document.getElementById('share-nfs-allowed').value.trim() || '*',
    },
    ftp: { enabled: document.getElementById('share-ftp-en').checked },
    rsync: { enabled: document.getElementById('share-rsync-en').checked },
  };
  try {
    await req('/api/shares/save', { method: 'POST', body: JSON.stringify(payload) });
    closeModal('modal-share');
    toast(`Recurso '${payload.name}' guardado`, 'ok');
    loadShares();
  } catch (err) { toast(err.message, 'err'); }
}

async function deleteShare(name) {
  const ok = await uiConfirm('Eliminar Recurso', `¿Eliminar el recurso compartido "${name}"? (Los archivos físicos en disco NO se borrarán)`, true);
  if (!ok) return;
  try {
    await req('/api/shares/delete', { method: 'POST', body: JSON.stringify({ name, delData: false }) });
    toast(`Recurso '${name}' eliminado`, 'ok');
    loadShares();
  } catch (e) { toast(e.message, 'err'); }
}

async function saveFTPConfig(e) {
  e.preventDefault();
  const payload = {
    localRoot: document.getElementById('ftp-root').value.trim(),
    writeEnable: document.getElementById('ftp-write').checked,
    chrootLocal: document.getElementById('ftp-chroot').checked,
    anonymousEnable: document.getElementById('ftp-anon').checked,
  };
  try {
    await req('/api/shares/ftp', { method: 'POST', body: JSON.stringify(payload) });
    toast('Configuración de vsftpd.conf guardada', 'ok');
  } catch (err) { toast(err.message, 'err'); }
}

// ---------------------------------------------------------------- 7. AVANZADO
async function loadServices() {
  const tb = document.querySelector('#table-services tbody');
  if (tb && !tb.children.length) tb.innerHTML = '<tr><td colspan="5" style="color:var(--text-dim);">Cargando servicios...</td></tr>';
  try {
    const res = await req('/api/services');
    document.querySelector('#table-services tbody').innerHTML = (res.services || []).map(s => {
      const isAct = s.activeState === 'active';
      const sn = esc(s.name);
      return `<tr>
        <td><b>${sn}</b></td>
        <td><span class="status-tag ${isAct ? 'status-green' : 'status-red'}">${esc((s.activeState || '').toUpperCase())}</span></td>
        <td><span class="status-tag ${s.enabled ? 'status-green' : ''}">${s.enabled ? 'Habilitado' : 'Deshabilitado'}</span></td>
        <td style="color:var(--text-dim);">${esc(s.description || '-')}</td>
        <td>
          <div class="btn-group">
            ${isAct
              ? `<button class="wb-btn" data-act="svc-act" data-svc="${sn}" data-op="restart">Reiniciar</button>
                 <button class="wb-btn danger" data-act="svc-act" data-svc="${sn}" data-op="stop">Detener</button>`
              : `<button class="wb-btn success" data-act="svc-act" data-svc="${sn}" data-op="start">Iniciar</button>`}
            <button class="wb-btn" data-act="svc-act" data-svc="${sn}" data-op="${s.enabled ? 'disable' : 'enable'}">${s.enabled ? 'Deshabilitar' : 'Habilitar'}</button>
          </div>
        </td>
      </tr>`;
    }).join('');
  } catch (e) { toast(e.message, 'err'); }
}

async function serviceAction(name, action) {
  if (action === 'stop' || action === 'disable') {
    const title = action === 'stop' ? 'Detener Servicio' : 'Deshabilitar Servicio';
    const msg = action === 'stop'
      ? `¿Seguro que deseas detener el servicio "${name}"?`
      : `¿Seguro que deseas deshabilitar "${name}" en el arranque del sistema?`;
    const ok = await uiConfirm(title, msg, true);
    if (!ok) return;
  }
  try {
    await req('/api/services', { method: 'POST', body: JSON.stringify({ name, action }) });
    toast(`Servicio ${name}: ${action}`, 'ok');
    loadServices();
  } catch (e) { toast(e.message, 'err'); }
}

let consoleMode = 'logs';
let logsPaused = false;
let termCwd = '/root';
let termHistory = [];
let termHistIdx = -1;

function initLogs() {
  if (logEventSource) return;
  const el = document.getElementById('log-console');
  logEventSource = new EventSource('/api/logs/stream');
  logEventSource.onmessage = e => {
    if (logsPaused) return;
    if (el.innerText === 'Esperando eventos del sistema...') el.innerText = '';
    el.innerText += e.data + '\n';
    el.scrollTop = el.scrollHeight;
  };
}

function switchConsoleMode(mode) {
  consoleMode = mode;
  document.getElementById('btn-con-logs').className = 'wb-btn ' + (mode === 'logs' ? 'primary' : '');
  document.getElementById('btn-con-term').className = 'wb-btn ' + (mode === 'term' ? 'primary' : '');
  document.getElementById('log-console').style.display = mode === 'logs' ? 'block' : 'none';
  document.getElementById('term-console').style.display = mode === 'term' ? 'block' : 'none';
  document.getElementById('term-quickbar').style.display = mode === 'term' ? 'flex' : 'none';
  document.getElementById('btn-con-pause').style.display = mode === 'logs' ? 'inline-flex' : 'none';
  if (mode === 'term') document.getElementById('term-input').focus();
}

function toggleLogPause() {
  logsPaused = !logsPaused;
  const btn = document.getElementById('btn-con-pause');
  btn.innerText = logsPaused ? 'Reanudar Logs' : 'Pausar Logs';
  btn.className = 'wb-btn ' + (logsPaused ? 'success' : '');
}

function clearLogs() {
  if (consoleMode === 'term') {
    document.getElementById('term-console').innerText = '';
  } else {
    document.getElementById('log-console').innerText = '';
  }
}

function runQuickCmd(cmd) {
  document.getElementById('term-input').value = cmd;
  execConsoleCmd(cmd);
}

function handleTermKey(e) {
  if (e.key === 'ArrowUp') {
    e.preventDefault();
    if (termHistory.length === 0) return;
    if (termHistIdx < termHistory.length - 1) termHistIdx++;
    document.getElementById('term-input').value = termHistory[termHistory.length - 1 - termHistIdx];
  } else if (e.key === 'ArrowDown') {
    e.preventDefault();
    if (termHistIdx > 0) {
      termHistIdx--;
      document.getElementById('term-input').value = termHistory[termHistory.length - 1 - termHistIdx];
    } else {
      termHistIdx = -1;
      document.getElementById('term-input').value = '';
    }
  }
}

function submitConsoleCmd(e) {
  e.preventDefault();
  const inp = document.getElementById('term-input');
  const cmd = inp.value.trim();
  if (!cmd) return;
  inp.value = '';
  execConsoleCmd(cmd);
}

async function execConsoleCmd(cmd) {
  if (consoleMode !== 'term') switchConsoleMode('term');
  if (cmd === 'clear') {
    document.getElementById('term-console').innerText = '';
    return;
  }
  termHistory.push(cmd);
  if (termHistory.length > 50) termHistory.shift();
  termHistIdx = -1;

  const outEl = document.getElementById('term-console');
  const host = document.getElementById('top-host').innerText || 'jeconas';
  outEl.innerText += `\nroot@${host}:${termCwd}# ${cmd}\n`;
  outEl.scrollTop = outEl.scrollHeight;

  try {
    const r = await req('/api/console/exec', {
      method: 'POST',
      body: JSON.stringify({ cmd, cwd: termCwd })
    });
    if (r.cwd) {
      termCwd = r.cwd;
      document.getElementById('term-prompt').innerText = `root@${host}:${termCwd}#`;
    }
    if (r.output) outEl.innerText += r.output;
  } catch (err) {
    outEl.innerText += `Error: ${err.message}\n`;
  }
  outEl.scrollTop = outEl.scrollHeight;
}

async function loadFWStatus() {
  loadFWOnlineStatus();
  try {
    const r = await req('/api/firmware/status');
    if (r.staged && r.staged.ready) renderStagedFW(r.staged);
  } catch (e) { notifyLoaderError(e); }
}

async function loadFWOnlineStatus() {
  try {
    const r = await req('/api/firmware/online');
    if (r && r.config) renderFWCheckConfig(r.config, r.nextCheck);
    if (r && r.release) renderFWOnline(r.release);
  } catch (e) { notifyLoaderError(e); }
}

function toggleFWCheckInputs() {
  const freq = (document.getElementById('fw-chk-freq') || {}).value || 'weekly';
  const wd = document.getElementById('fw-chk-weekday');
  const md = document.getElementById('fw-chk-monthday');
  const tm = document.getElementById('fw-chk-time');
  const nt = document.getElementById('fw-chk-notify');
  if (wd) wd.style.display = freq === 'weekly' ? 'inline-block' : 'none';
  if (md) md.style.display = freq === 'monthly' ? 'inline-block' : 'none';
  const dis = freq === 'disabled';
  if (tm) tm.disabled = dis;
  if (nt) nt.disabled = dis;
}

function renderFWCheckConfig(cfg, nextCheck) {
  if (!cfg) return;
  const f = document.getElementById('fw-chk-freq');
  const wd = document.getElementById('fw-chk-weekday');
  const md = document.getElementById('fw-chk-monthday');
  const tm = document.getElementById('fw-chk-time');
  const nt = document.getElementById('fw-chk-notify');
  const nxt = document.getElementById('fw-chk-next');
  const act = document.activeElement;
  if (act !== f && act !== wd && act !== md && act !== tm && act !== nt) {
    if (f) f.value = cfg.frequency || 'weekly';
    if (wd) wd.value = String(cfg.weekday !== undefined ? cfg.weekday : 1);
    if (md) md.value = String(cfg.monthDay || 1);
    if (tm) tm.value = cfg.time || '00:00';
    if (nt) nt.checked = cfg.notifyAlerts !== false;
    toggleFWCheckInputs();
  }
  if (nxt) {
    nxt.innerText = 'Próxima comprobación automática: ' + (nextCheck || '-');
  }
}

async function saveFWCheckConfig() {
  const btn = document.getElementById('btn-fw-chk-save');
  if (btn) btn.disabled = true;
  const payload = {
    frequency: (document.getElementById('fw-chk-freq') || {}).value || 'weekly',
    weekday: parseInt((document.getElementById('fw-chk-weekday') || {}).value || '1', 10),
    monthDay: parseInt((document.getElementById('fw-chk-monthday') || {}).value || '1', 10) || 1,
    time: (document.getElementById('fw-chk-time') || {}).value || '00:00',
    notifyAlerts: !!document.getElementById('fw-chk-notify')?.checked,
  };
  try {
    const r = await req('/api/firmware/online/config', { method: 'POST', body: JSON.stringify(payload) });
    if (r && r.config) renderFWCheckConfig(r.config, r.nextCheck);
    toast(payload.frequency === 'disabled' ? 'Comprobación automática de firmware desactivada' : `Programación de firmware guardada (${r.nextCheck || ''})`, 'ok');
  } catch (e) {
    toast(e.message, 'err');
  } finally {
    if (btn) btn.disabled = false;
  }
}

function renderFWOnline(rel) {
  const badge = document.getElementById('fw-online-badge');
  const box = document.getElementById('fw-online-info');
  if (!rel || !box) return;
  const archTag = currentArch === 'amd64' ? 'amd64' : 'armhf';
  const latestDisp = (rel.latestVersion && rel.assetName && !String(rel.latestVersion).includes('+'))
    ? `${rel.latestVersion}+${archTag}`
    : (rel.latestVersion || '');
  if (badge) {
    badge.style.display = 'inline-block';
    if (rel.updateAvailable) {
      badge.className = 'status-tag status-yellow';
      badge.innerText = 'NUEVA v' + latestDisp;
    } else {
      badge.className = 'status-tag status-green';
      badge.innerText = 'AL DÍA (v' + latestDisp + ')';
    }
  }
  const pubDate = rel.publishedAt ? String(rel.publishedAt).slice(0, 10) : '-';
  const shaLbl = rel.hasSha256 ? '<span style="color:var(--success);">SHA256SUMS.txt disponible</span>' : '<span style="color:var(--text-dim);">sin SHA256SUMS.txt</span>';
  const btnLbl = rel.updateAvailable ? `⬇ Descargar y Validar v${esc(latestDisp)}` : `↻ Re-descargar v${esc(latestDisp)}`;
  const btnCls = rel.updateAvailable ? 'wb-btn success' : 'wb-btn';
  const assetRow = rel.assetName
    ? `<div class="kv-row"><span class="k">Paquete compatible:</span><span class="v"><code>${esc(rel.assetName)}</code> (${formatBytes(rel.assetSize || 0)}) · ${shaLbl}</span></div>`
    : `<div class="kv-row"><span class="k">Paquete compatible:</span><span class="v" style="color:var(--danger);">No disponible en esta release</span></div>`;
  const notesHtml = rel.notes
    ? `<pre class="log-console" style="max-height:110px; margin-top:6px; font-size:10px; white-space:pre-wrap; user-select:text;">${esc(rel.notes)}</pre>`
    : '';
  const safeReleaseUrl = String(rel.releaseUrl || '').startsWith('https://') ? rel.releaseUrl : '';
  const releaseLinkHtml = safeReleaseUrl
    ? ` · <a href="${esc(safeReleaseUrl)}" target="_blank" rel="noopener" style="color:var(--accent-text);">Ver en GitHub ↗</a>`
    : '';
  box.style.display = 'block';
  box.innerHTML = `
    <div class="kv-list">
      <div class="kv-row"><span class="k">Última Release:</span><span class="v"><b>${esc(rel.title || rel.tag)}</b> (<code>${esc(rel.tag)}</code> · ${esc(pubDate)})${releaseLinkHtml}</span></div>
      <div class="kv-row"><span class="k">Instalada / Última:</span><span class="v"><code>${esc(rel.currentVersion || '')}</code> → <code>${esc(latestDisp)}</code> (comprobado ${esc(rel.checkedAt || '-')})</span></div>
      ${assetRow}
    </div>
    ${notesHtml}
    ${rel.assetName ? `<div style="margin-top:8px; display:flex; gap:8px; align-items:center;"><button type="button" class="${btnCls}" id="btn-fw-online-dl" onclick="downloadOnlineFirmware()">${btnLbl}</button></div>` : ''}`;
}

async function checkOnlineFirmware() {
  const btn = document.getElementById('btn-fw-online-check');
  if (btn) btn.disabled = true;
  try {
    const r = await req('/api/firmware/online/check', { method: 'POST', body: '{}' });
    if (r && r.release) {
      renderFWOnline(r.release);
      toast(r.release.updateAvailable ? `Nueva versión disponible: ${r.release.tag}` : `Ya tienes la última versión (${r.release.tag})`, r.release.updateAvailable ? 'ok' : 'ok');
    }
  } catch (e) { toast(e.message, 'err'); }
  finally { if (btn) btn.disabled = false; }
}

async function downloadOnlineFirmware() {
  const btn = document.getElementById('btn-fw-online-dl');
  const wrap = document.getElementById('fw-online-prog-wrap');
  const bar = document.getElementById('fw-online-prog-bar');
  const pct = document.getElementById('fw-online-prog-pct');
  const txt = document.getElementById('fw-online-prog-txt');
  if (btn) btn.disabled = true;
  if (wrap) {
    wrap.style.display = 'block';
    if (bar) bar.style.width = '5%';
    if (pct) pct.innerText = '5%';
    if (txt) txt.innerText = 'Iniciando descarga desde GitHub Releases...';
  }
  try {
    const r = await req('/api/firmware/online/download', { method: 'POST', body: '{}' });
    if (bar) bar.style.width = '100%';
    if (pct) pct.innerText = '100%';
    if (txt) txt.innerText = 'Descarga y validación completadas.';
    if (r && r.staged) renderStagedFW(r.staged);
    const okMsg = currentPlatform === 'pc'
      ? (r && r.sha256Verified ? 'Paquete .jup descargado y verificado (SHA-256 + ELF64 OK)' : 'Paquete .jup descargado y validado correctamente')
      : (r && r.sha256Verified ? 'Firmware descargado y verificado (SHA-256 + MD5 OK)' : 'Firmware descargado y validado correctamente');
    toast(okMsg, 'ok');
  } catch (e) {
    toast(e.message, 'err');
  } finally {
    if (btn) btn.disabled = false;
    if (wrap) setTimeout(() => { wrap.style.display = 'none'; if (bar) bar.style.width = '0%'; }, 1400);
  }
}

function renderStagedFW(s) {
  const isPC = (s.header && s.header.arch === 'amd64') || currentPlatform === 'pc';
  const infoDiv = document.getElementById('fw-staging-info');
  infoDiv.style.display = 'block';
  infoDiv.innerHTML = `
    <div style="font-weight:600; color:var(--success); margin-bottom:6px;">${isPC ? '✓ Paquete de Actualización Válido (listo para aplicar)' : '✓ Imagen de Firmware Válida (lista para flashear)'}</div>
    <div class="kv-list">
      <div class="kv-row"><span class="k">Producto:</span><span class="v">${esc(s.header.name)} (${esc(s.header.descr)})</span></div>
      <div class="kv-row"><span class="k">Versión:</span><span class="v">${esc(s.header.version)}</span></div>
      <div class="kv-row"><span class="k">Arquitectura:</span><span class="v">${esc(s.header.arch)}</span></div>
      <div class="kv-row"><span class="k">Tamaño Total:</span><span class="v">${formatBytes(s.totalSize)}</span></div>
      <div class="kv-row"><span class="k">${isPC ? 'SHA-256 Panel:' : 'MD5 Payload:'}</span><span class="v"><code>${esc(s.calculatedMd5)}</code> (OK)</span></div>
      <div class="kv-row"><span class="k">Archivos:</span><span class="v">${esc((s.tarFiles || []).join(', '))}</span></div>
    </div>
    <div style="margin-top:10px; display:flex; gap:8px;">
      <button class="wb-btn primary" data-act="fw-apply">${isPC ? '⚡ Aplicar Actualización (~5 s)' : '⚡ Instalar Firmware y Reiniciar'}</button>
      <button class="wb-btn danger" data-act="fw-discard">Descartar</button>
    </div>`;
}

const dropzone = document.getElementById('fw-dropzone');
if (dropzone) {
  dropzone.ondragover = e => { e.preventDefault(); dropzone.style.borderColor = 'var(--accent)'; };
  dropzone.ondragleave = () => { dropzone.style.borderColor = 'var(--border)'; };
  dropzone.ondrop = e => { e.preventDefault(); dropzone.style.borderColor = 'var(--border)'; if (e.dataTransfer.files.length) uploadFirmwareFile(e.dataTransfer.files[0]); };
}

function handleFWFileSelect(input) { if (input.files.length) uploadFirmwareFile(input.files[0]); }

function showFWUploadModal(file) {
  let ov = document.getElementById('jn-fw-upload-overlay');
  if (!ov) {
    ov = document.createElement('div');
    ov.id = 'jn-fw-upload-overlay';
    ov.style.cssText = 'position:fixed;inset:0;z-index:99998;background:rgba(10,14,20,0.88);display:flex;align-items:center;justify-content:center;padding:20px;backdrop-filter:blur(4px);';
    document.body.appendChild(ov);
  }
  ov.innerHTML = `<div style="max-width:460px;width:100%;background:var(--bg-panel,#161b22);border:1px solid var(--border,#30363d);border-radius:8px;padding:22px;box-shadow:0 12px 40px rgba(0,0,0,.6);">
    <div style="font-size:15px;font-weight:700;color:var(--accent-text,#58a6ff);margin-bottom:6px;">⬆ Subiendo Firmware al NAS</div>
    <div style="font-size:12px;color:var(--text-dim,#8b949e);margin-bottom:12px;word-break:break-all;">${esc(file.name)} (${formatBytes(file.size)})</div>
    <div id="jn-fw-up-phase" style="font-size:12px;color:var(--text,#c9d1d9);margin-bottom:8px;">Iniciando transferencia...</div>
    <div style="height:8px;background:var(--bg-subpanel,#0d1117);border-radius:4px;overflow:hidden;margin-bottom:8px;">
      <div id="jn-fw-up-bar" style="height:100%;width:0%;background:var(--accent,#1f6feb);transition:width .2s ease;"></div>
    </div>
    <div style="display:flex;justify-content:space-between;font-family:var(--font-mono,monospace);font-size:11px;color:var(--text-dim,#8b949e);">
      <span id="jn-fw-up-bytes">0 B / ${formatBytes(file.size)}</span>
      <span id="jn-fw-up-pct">0%</span>
    </div>
  </div>`;
  ov.style.display = 'flex';
}

function hideFWUploadModal() {
  const ov = document.getElementById('jn-fw-upload-overlay');
  if (ov) ov.style.display = 'none';
}

function uploadFirmwareFile(file) {
  const fd = new FormData();
  fd.append('firmware', file);
  const infoDiv = document.getElementById('fw-staging-info');
  infoDiv.style.display = 'block';
  infoDiv.innerHTML = '<div style="color:var(--accent-text);">Subiendo firmware al NAS...</div>';
  showFWUploadModal(file);

  const trackId = taskStart('POST', '/api/firmware/upload');
  const t0 = Date.now();
  const xhr = new XMLHttpRequest();
  xhr.open('POST', '/api/firmware/upload', true);
  xhr.setRequestHeader('X-JN', '1');

  xhr.upload.onprogress = e => {
    if (!e.lengthComputable) return;
    const pct = Math.min(100, Math.round((e.loaded / e.total) * 100));
    const sec = Math.max(0.1, (Date.now() - t0) / 1000);
    const speed = formatBytes(e.loaded / sec) + '/s';
    const bar = document.getElementById('jn-fw-up-bar');
    const ph = document.getElementById('jn-fw-up-phase');
    const by = document.getElementById('jn-fw-up-bytes');
    const pc = document.getElementById('jn-fw-up-pct');
    if (bar) bar.style.width = pct + '%';
    if (by) by.innerText = formatBytes(e.loaded) + ' / ' + formatBytes(e.total) + ' (' + speed + ')';
    if (pc) pc.innerText = pct + '%';
    if (ph) {
      ph.innerText = pct < 100
        ? (currentPlatform === 'pc' ? 'Subiendo paquete .jup al servidor...' : 'Transfiriendo imagen al ReadyNAS...')
        : (currentPlatform === 'pc' ? 'Archivo recibido (100%). Validando manifest.json, SHA-256 y binario ELF64...' : 'Archivo recibido (100%). Validando cabecera de 16 KB y MD5 en el NAS...');
    }
    if (trackId) taskUpdate(trackId, Math.min(85, Math.round(pct * 0.85)), pct < 100 ? 'Subiendo actualización...' : 'Validando integridad...', true);
  };

  xhr.upload.onload = () => {
    const ph = document.getElementById('jn-fw-up-phase');
    const bar = document.getElementById('jn-fw-up-bar');
    const pc = document.getElementById('jn-fw-up-pct');
    if (ph) ph.innerText = currentPlatform === 'pc' ? 'Archivo recibido (100%). Validando manifest.json, SHA-256 y binario ELF64...' : 'Archivo recibido (100%). Validando cabecera de 16 KB y MD5 en el NAS...';
    if (bar) bar.style.width = '100%';
    if (pc) pc.innerText = 'Verificando...';
    if (trackId) taskUpdate(trackId, 92, 'Validando cabecera de 16 KB, MD5 y csums.md5...', true);
  };

  const finishInput = () => {
    const inp = document.getElementById('fw-file-input');
    if (inp) inp.value = '';
  };

  xhr.onload = () => {
    hideFWUploadModal();
    finishInput();
    if (xhr.status === 401) {
      if (trackId) taskEnd(trackId, 'err', 'Sesión expirada / No autenticado');
      clearSessionState();
      showModal('modal-login');
      return;
    }
    let data = {};
    try { data = JSON.parse(xhr.responseText || '{}'); } catch (_) {}
    if (xhr.status === 403 && data && data.mustChange) {
      openAdminPassModal(true);
    }
    if (xhr.status >= 200 && xhr.status < 300 && data.staged) {
      if (trackId) taskEnd(trackId, 'ok', 'Firmware ' + ((data.staged.header && data.staged.header.version) || data.staged.version || '') + ' validado');
      renderStagedFW(data.staged);
      toast('Firmware validado correctamente', 'ok');
    } else {
      const msg = (data && data.error) ? data.error : ('Error HTTP ' + xhr.status);
      if (trackId) taskEnd(trackId, 'err', msg);
      infoDiv.innerHTML = `<div style="color:var(--danger); font-weight:600;">✗ Error: ${esc(msg)}</div>`;
      toast(msg, 'err');
    }
  };

  xhr.onerror = () => {
    hideFWUploadModal();
    finishInput();
    const msg = 'Error de red durante la subida del firmware';
    if (trackId) taskEnd(trackId, 'err', msg);
    infoDiv.innerHTML = `<div style="color:var(--danger); font-weight:600;">✗ Error: ${esc(msg)}</div>`;
    toast(msg, 'err');
  };

  xhr.send(fd);
}


function formatOverlayElapsed(sec) {
  if (sec < 60) return sec + 's';
  const m = Math.floor(sec / 60);
  const s = sec % 60;
  return `${m}m ${String(s).padStart(2, '0')}s`;
}

function showRebootOverlay(title, subtitle, estSec = 240) {
  let ov = document.getElementById('jn-reboot-overlay');
  if (!ov) {
    ov = document.createElement('div');
    ov.id = 'jn-reboot-overlay';
    ov.style.cssText = 'position:fixed;inset:0;z-index:99999;background:rgba(10,14,20,0.92);display:flex;align-items:center;justify-content:center;padding:20px;backdrop-filter:blur(4px);';
    document.body.appendChild(ov);
  }
  const t0 = Date.now();
  ov.innerHTML = `<div style="max-width:480px;width:100%;background:var(--bg-panel,#161b22);border:1px solid var(--border,#30363d);border-radius:8px;padding:24px;text-align:center;box-shadow:0 12px 40px rgba(0,0,0,.6);">
    <div style="font-size:17px;font-weight:700;color:var(--accent-text,#58a6ff);margin-bottom:8px;">${esc(title)}</div>
    <div style="font-size:13px;color:var(--text,#c9d1d9);margin-bottom:14px;line-height:1.5;">${esc(subtitle)}</div>
    <div id="jn-reboot-status" style="font-family:var(--font-mono,monospace);font-size:12px;color:var(--text-dim,#8b949e);margin-bottom:10px;">Sincronizando discos y reiniciando... 0s</div>
    <div style="height:6px;background:var(--bg-subpanel,#0d1117);border-radius:4px;overflow:hidden;"><div id="jn-reboot-bar" style="height:100%;width:4%;background:var(--accent,#1f6feb);transition:width .6s ease;"></div></div>
  </div>`;
  ov.style.display = 'flex';
  let sawDown = false;
  const tick = setInterval(() => {
    const el = Math.floor((Date.now() - t0) / 1000);
    const st = document.getElementById('jn-reboot-status');
    const bar = document.getElementById('jn-reboot-bar');
    let phase = 'Sincronizando discos y reiniciando (corte de red ~14s)...';
    if (el >= 320) phase = 'Tardando más de lo habitual (revisa el LCD o posible nueva IP)...';
    else if (el >= 200) phase = 'Arrancando systemd y levantando red y servicios...';
    else if (el >= 50) phase = 'Extrayendo root.tlz en NAND (ver progreso en pantalla LCD)...';
    else if (el >= 16) phase = 'Arrancando initrd de actualización en U-Boot...';
    if (st) st.innerText = `${phase} ${formatOverlayElapsed(el)}`;
    if (bar) bar.style.width = Math.min(96, Math.max(4, Math.round((el / estSec) * 100))) + '%';
  }, 1000);
  const poll = setInterval(async () => {
    const el = Math.floor((Date.now() - t0) / 1000);
    if (el < 20) return;
    try {
      const ac = new AbortController();
      const tm = setTimeout(() => ac.abort(), 3500);
      const r = await fetch('/api/session?t=' + Date.now(), { cache: 'no-store', signal: ac.signal });
      clearTimeout(tm);
      if (r.status === 200 || r.status === 401) {
        if (sawDown || el >= 200) {
          clearInterval(tick);
          clearInterval(poll);
          const st = document.getElementById('jn-reboot-status');
          const bar = document.getElementById('jn-reboot-bar');
          if (st) st.innerText = '¡JecoNAS listo! Recargando página...';
          if (bar) bar.style.width = '100%';
          setTimeout(() => location.reload(), 1200);
        }
      }
    } catch (_) {
      sawDown = true;
    }
  }, 4000);
}

function showPanelRestartOverlay(title, subtitle) {
  let ov = document.getElementById('jn-reboot-overlay');
  if (!ov) {
    ov = document.createElement('div');
    ov.id = 'jn-reboot-overlay';
    ov.style.cssText = 'position:fixed;inset:0;z-index:99999;background:rgba(10,14,20,0.92);display:flex;align-items:center;justify-content:center;padding:20px;backdrop-filter:blur(4px);';
    document.body.appendChild(ov);
  }
  const t0 = Date.now();
  ov.innerHTML = `<div style="max-width:460px;width:100%;background:var(--bg-panel,#161b22);border:1px solid var(--border,#30363d);border-radius:8px;padding:24px;text-align:center;box-shadow:0 12px 40px rgba(0,0,0,.6);">
    <div style="font-size:17px;font-weight:700;color:var(--accent-text,#58a6ff);margin-bottom:8px;">${esc(title)}</div>
    <div style="font-size:13px;color:var(--text,#c9d1d9);margin-bottom:14px;line-height:1.5;">${esc(subtitle)}</div>
    <div id="jn-reboot-status" style="font-family:var(--font-mono,monospace);font-size:12px;color:var(--text-dim,#8b949e);margin-bottom:10px;">Reiniciando servicio del panel...</div>
    <div style="height:6px;background:var(--bg-subpanel,#0d1117);border-radius:4px;overflow:hidden;"><div id="jn-reboot-bar" style="height:100%;width:15%;background:var(--accent,#1f6feb);transition:width .4s ease;"></div></div>
  </div>`;
  ov.style.display = 'flex';
  const poll = setInterval(async () => {
    const el = Math.floor((Date.now() - t0) / 1000);
    const bar = document.getElementById('jn-reboot-bar');
    if (bar) bar.style.width = Math.min(95, 15 + el * 12) + '%';
    if (el < 2) return;
    try {
      const ac = new AbortController();
      const tm = setTimeout(() => ac.abort(), 2500);
      const r = await fetch('/api/session?t=' + Date.now(), { cache: 'no-store', signal: ac.signal });
      clearTimeout(tm);
      if (r.status === 200 || r.status === 401) {
        clearInterval(poll);
        const st = document.getElementById('jn-reboot-status');
        if (st) st.innerText = '¡Panel actualizado! Recargando página...';
        if (bar) bar.style.width = '100%';
        setTimeout(() => location.reload(), 800);
      }
    } catch (_) {}
  }, 2000);
}

async function applyFirmware() {
  const isPC = currentPlatform === 'pc';
  const title = isPC ? 'Aplicar Actualización' : 'Flashear Firmware';
  const msg = isPC ? '¿Instalar este paquete de actualización JecoNAS y reiniciar el panel web ahora (~5 s)?' : '¿Instalar este firmware y reiniciar el ReadyNAS RN104 ahora?';
  const ok = await uiConfirm(title, msg, true);
  if (!ok) return;
  await maybeDownloadDevLogBeforeAction(isPC ? 'reiniciar el panel por actualización' : 'flashear y reiniciar el NAS');
  try {
    const res = await req('/api/firmware/apply', { method: 'POST', body: '{}' });
    toast(res.msg, 'ok');
    if (res.mode === 'panel_restart' || isPC) {
      showPanelRestartOverlay('Aplicando actualización de JecoNAS...', 'Sustituyendo el binario verificado y reiniciando el servicio del panel (~5 s). Esta página se recargará sola en cuanto vuelva.');
    } else {
      showRebootOverlay('Actualizando y reiniciando JecoNAS...', 'No apagues el NAS. Pierde red a los ~14–15 s al reiniciar y vuelve a estar accesible en unos 4 min (240 s). Progreso visible en el LCD frontal. Esta página se recargará sola cuando termine.', 240);
    }
  } catch (e) { toast(e.message, 'err'); }
}

async function discardFirmware() {
  const ok = await uiConfirm('Descartar Firmware Preparado', '¿Descartar la imagen de actualización preparada en staging?', true);
  if (!ok) return;
  try {
    await req('/api/firmware/discard', { method: 'POST', body: '{}' });
    document.getElementById('fw-staging-info').style.display = 'none';
    toast('Imagen descartada', 'info');
  } catch (e) { toast(e.message, 'err'); }
}

async function uploadConfigRestore(input) {
  if (!input.files.length) return;
  const ok = await uiConfirm('Restaurar Configuración', 'Se sobrescribirán las configuraciones de JecoNAS, WireGuard, Samba y Red. ¿Continuar?', true);
  if (!ok) { input.value = ''; return; }
  const fd = new FormData();
  fd.append('backup', input.files[0]);
  try {
    const r = await req('/api/config/restore', { method: 'POST', body: fd });
    toast(`Configuración restaurada (${r.restored} archivos)`, 'ok');
  } catch (err) { toast(err.message, 'err'); }
  input.value = '';
}

function toggleDateTimeInputs() {
  const ntp = document.getElementById('tz-ntp').checked;
  document.getElementById('tz-ntp-servers-wrap').style.display = ntp ? 'block' : 'none';
  document.getElementById('tz-manual-dt-wrap').style.display = ntp ? 'none' : 'block';
}

async function loadTimezone() {
  try {
    const tz = await req('/api/system/timezone');
    document.getElementById('tz-current-time').innerText = tz.time || '-';
    document.getElementById('tz-ntp').checked = !!tz.ntp;
    document.getElementById('tz-ntp-servers').value = tz.ntpServers || '0.es.pool.ntp.org 1.es.pool.ntp.org';
    if (tz.isoTime) document.getElementById('tz-manual-dt').value = tz.isoTime;
    const sel = document.getElementById('tz-select');
    const list = tz.timezones || ['UTC', 'Europe/Madrid'];
    if (tz.timezone && !list.includes(tz.timezone)) list.unshift(tz.timezone);
    sel.innerHTML = list.map(z => `<option value="${esc(z)}" ${z === tz.timezone ? 'selected' : ''}>${esc(z)}</option>`).join('');
    toggleDateTimeInputs();
  } catch (e) { notifyLoaderError(e); }
}

async function syncTimeWithPC() {
  try {
    const tz = (Intl && Intl.DateTimeFormat) ? (Intl.DateTimeFormat().resolvedOptions().timeZone || '') : '';
    const res = await req('/api/system/time/sync-browser', {
      method: 'POST',
      body: JSON.stringify({ epochMs: Date.now(), timezone: tz })
    });
    toast('Hora y RTC sincronizados con este PC (' + (res.time || 'OK') + ')', 'ok');
    loadTimezone();
  } catch (err) { toast(err.message, 'err'); }
}

async function saveTimezone(e) {
  e.preventDefault();
  const ntp = document.getElementById('tz-ntp').checked;
  try {
    await req('/api/system/timezone', {
      method: 'POST',
      body: JSON.stringify({
        timezone: document.getElementById('tz-select').value,
        ntp,
        ntpServers: document.getElementById('tz-ntp-servers').value.trim(),
        dateTime: ntp ? '' : document.getElementById('tz-manual-dt').value
      })
    });
    toast(ntp ? 'Zona horaria y NTP actualizados' : 'Fecha, hora y zona horaria aplicadas al RTC', 'ok');
    loadTimezone();
  } catch (err) { toast(err.message, 'err'); }
}

// Alertas SMTP
async function loadAlerts() {
  try {
    const r = await req('/api/alerts');
    const c = r.config || {};
    document.getElementById('smtp-enabled').checked = !!c.enabled;
    document.getElementById('smtp-host').value = c.host || '';
    document.getElementById('smtp-port').value = c.port || 587;
    document.getElementById('smtp-sec').value = c.security || 'starttls';
    document.getElementById('smtp-user').value = c.user || '';
    document.getElementById('smtp-pass').value = '';
    document.getElementById('smtp-pass').placeholder = r.hasPassword ? '•••••••• (guardada)' : 'Contraseña / App Password';
    document.getElementById('smtp-from').value = c.from || '';
    document.getElementById('smtp-to').value = c.to || '';
    document.getElementById('smtp-smart').checked = c.onSmart !== false;
    document.getElementById('smtp-raid').checked = c.onRaid !== false;
    document.getElementById('smtp-ups').checked = c.onUps !== false;
    document.getElementById('smtp-temp').value = c.maxTempC || 55;
    const tgEn = document.getElementById('tg-enabled'); if (tgEn) tgEn.checked = !!c.tgEnabled;
    const tgTk = document.getElementById('tg-token'); if (tgTk) { tgTk.value = ''; tgTk.placeholder = r.hasTgToken ? '•••••••• (guardado)' : 'Token de @BotFather'; }
    const tgCh = document.getElementById('tg-chat'); if (tgCh) tgCh.value = c.tgChatId || '';
    const dEn = document.getElementById('disc-enabled'); if (dEn) dEn.checked = !!c.discordEnabled;
    const dWh = document.getElementById('disc-webhook'); if (dWh) { dWh.value = ''; dWh.placeholder = r.hasDiscordWebhook ? '•••••••• (guardado)' : 'https://discord.com/api/webhooks/...'; }
    const nEn = document.getElementById('ntfy-enabled'); if (nEn) nEn.checked = !!c.ntfyEnabled;
    const nUrl = document.getElementById('ntfy-url'); if (nUrl) nUrl.value = c.ntfyUrl || '';
    const wEn = document.getElementById('wh-enabled'); if (wEn) wEn.checked = !!c.webhookEnabled;
    const wUrl = document.getElementById('wh-url'); if (wUrl) wUrl.value = c.webhookUrl || '';
    const wSec = document.getElementById('wh-secret'); if (wSec) { wSec.value = ''; wSec.placeholder = r.hasWebhookSecret ? '•••••••• (guardado)' : '(sin cambios si vacío)'; }
    const tag = document.getElementById('smtp-status-tag');
    const chans = [];
    if (c.host && c.to) chans.push('SMTP');
    if (c.tgEnabled) chans.push('Telegram');
    if (c.discordEnabled) chans.push('Discord');
    if (c.ntfyEnabled) chans.push('ntfy');
    if (c.webhookEnabled) chans.push('Webhook');
    tag.className = 'status-tag ' + (c.enabled ? 'status-green' : '');
    tag.innerText = c.enabled ? ('ACTIVO (' + (chans.join(' + ') || 'Sin canal') + ')') : 'DESACTIVADO';
    document.getElementById('smtp-last-info').innerText = c.lastAlertTime ? `Último: ${c.lastAlertTime} (${c.lastAlertMsg})` : '';
    toggleAlertInputs();
  } catch (e) { notifyLoaderError(e); }
}

function toggleAlertInputs() {
  const s = !!document.getElementById('smtp-enabled')?.checked;
  const t = !!document.getElementById('tg-enabled')?.checked;
  const d = !!document.getElementById('disc-enabled')?.checked;
  const n = !!document.getElementById('ntfy-enabled')?.checked;
  const w = !!document.getElementById('wh-enabled')?.checked;
  const sw = document.getElementById('smtp-cfg-wrap'); if (sw) sw.style.display = s ? 'block' : 'none';
  const tw = document.getElementById('tg-cfg-wrap'); if (tw) tw.style.display = t ? 'flex' : 'none';
  const dw = document.getElementById('disc-cfg-wrap'); if (dw) dw.style.display = d ? 'flex' : 'none';
  const nw = document.getElementById('ntfy-cfg-wrap'); if (nw) nw.style.display = n ? 'flex' : 'none';
  const ww = document.getElementById('wh-cfg-wrap'); if (ww) ww.style.display = w ? 'flex' : 'none';
}

async function saveAlerts(e) {
  e.preventDefault();
  const payload = {
    enabled: document.getElementById('smtp-enabled').checked,
    host: document.getElementById('smtp-host').value.trim(),
    port: parseInt(document.getElementById('smtp-port').value) || 587,
    security: document.getElementById('smtp-sec').value,
    user: document.getElementById('smtp-user').value.trim(),
    password: document.getElementById('smtp-pass').value,
    from: document.getElementById('smtp-from').value.trim(),
    to: document.getElementById('smtp-to').value.trim(),
    onSmart: document.getElementById('smtp-smart').checked,
    onRaid: document.getElementById('smtp-raid').checked,
    onUps: document.getElementById('smtp-ups').checked,
    maxTempC: parseInt(document.getElementById('smtp-temp').value) || 55,
    tgEnabled: !!document.getElementById('tg-enabled')?.checked,
    tgBotToken: document.getElementById('tg-token')?.value.trim() || '',
    tgChatId: document.getElementById('tg-chat')?.value.trim() || '',
    discordEnabled: !!document.getElementById('disc-enabled')?.checked,
    discordWebhook: document.getElementById('disc-webhook')?.value.trim() || '',
    ntfyEnabled: !!document.getElementById('ntfy-enabled')?.checked,
    ntfyUrl: document.getElementById('ntfy-url')?.value.trim() || '',
    webhookEnabled: !!document.getElementById('wh-enabled')?.checked,
    webhookUrl: document.getElementById('wh-url')?.value.trim() || '',
    webhookSecret: document.getElementById('wh-secret')?.value.trim() || '',
  };
  try {
    await req('/api/alerts', { method: 'POST', body: JSON.stringify(payload) });
    toast('Configuración de alertas guardada', 'ok');
    loadAlerts();
  } catch (err) { toast(err.message, 'err'); }
}

async function sendTestAlert() {
  const payload = {
    host: document.getElementById('smtp-host').value.trim(),
    port: parseInt(document.getElementById('smtp-port').value) || 587,
    security: document.getElementById('smtp-sec').value,
    user: document.getElementById('smtp-user').value.trim(),
    password: document.getElementById('smtp-pass').value,
    from: document.getElementById('smtp-from').value.trim(),
    to: document.getElementById('smtp-to').value.trim(),
    tgEnabled: !!document.getElementById('tg-enabled')?.checked,
    tgBotToken: document.getElementById('tg-token')?.value.trim() || '',
    tgChatId: document.getElementById('tg-chat')?.value.trim() || '',
    discordEnabled: !!document.getElementById('disc-enabled')?.checked,
    discordWebhook: document.getElementById('disc-webhook')?.value.trim() || '',
    ntfyEnabled: !!document.getElementById('ntfy-enabled')?.checked,
    ntfyUrl: document.getElementById('ntfy-url')?.value.trim() || '',
    webhookEnabled: !!document.getElementById('wh-enabled')?.checked,
    webhookUrl: document.getElementById('wh-url')?.value.trim() || '',
    webhookSecret: document.getElementById('wh-secret')?.value.trim() || '',
  };
  try {
    const r = await req('/api/alerts/test', { method: 'POST', body: JSON.stringify(payload) });
    toast(r.msg || 'Correo de prueba enviado', 'ok');
    document.getElementById('smtp-last-info').innerText = 'Prueba OK: ' + (r.msg || '');
  } catch (err) { toast(err.message, 'err'); }
}

// Actualizaciones Debian (apt)
async function loadUpdates() {
  try {
    const u = await req('/api/updates/status');
    renderUpdates(u);
    if (u.running) {
      if (!aptPollTimer) {
        aptPollTimer = setInterval(loadUpdates, 1000);
      }
    } else if (aptPollTimer) {
      clearInterval(aptPollTimer);
      aptPollTimer = null;
      if (u.lastStatus === 'ok') loadHome();
    }
  } catch (e) { toast(e.message, 'err'); }
}

function renderUpdates(u) {
  const tag = document.getElementById('apt-status-tag');
  if (tag) {
    if (u.running) {
      tag.className = 'status-tag status-yellow';
      tag.innerText = 'Ejecutando ' + (u.action || 'apt') + '...';
    } else if (u.lastStatus === 'error') {
      tag.className = 'status-tag status-red';
      tag.innerText = 'Error en apt';
    } else if (u.totalCount > 0) {
      tag.className = 'status-tag ' + (u.securityCount > 0 ? 'status-red' : 'status-yellow');
      tag.innerText = `${u.totalCount} pendiente(s) (${u.securityCount} seg.)`;
    } else {
      tag.className = 'status-tag status-green';
      tag.innerText = 'Al día';
    }
  }
  const reb = document.getElementById('apt-reboot-tag');
  if (reb) reb.style.display = u.rebootRequired ? 'inline-block' : 'none';
  const rebBanner = document.getElementById('apt-reboot-banner');
  if (rebBanner) rebBanner.style.display = u.rebootRequired ? 'flex' : 'none';

  const modeEl = document.getElementById('apt-mode');
  const timeEl = document.getElementById('apt-time');
  const mailEl = document.getElementById('apt-notify-email');
  const actEl = document.activeElement;
  if (!aptPollTimer && actEl !== modeEl && actEl !== timeEl && actEl !== mailEl) {
    if (modeEl) modeEl.value = u.mode || 'auto-security';
    if (timeEl) timeEl.value = u.time || '04:00';
    if (mailEl) mailEl.checked = !!u.notifyEmail;
    toggleAptTimeInput();
  }

  ['btn-apt-check', 'btn-apt-sec', 'btn-apt-all', 'btn-apt-clean', 'btn-apt-reboot'].forEach(id => {
    const b = document.getElementById(id);
    if (b) b.disabled = !!u.running;
  });

  const meta = document.getElementById('apt-meta-info');
  if (meta) {
    meta.innerText = `Última comprobación: ${u.lastCheck || 'Nunca'} | Última instalación: ${u.lastUpgrade || '-'} | Libre en /: ${formatBytes(u.rootFreeBytes || 0)} | Kernel protegido: linux-image-* bloqueado (99-jeconas-no-kernel)`;
  }

  const tbody = document.querySelector('#table-apt-pkgs tbody');
  if (tbody) {
    const pkgs = u.packages || [];
    tbody.innerHTML = pkgs.map(p => `<tr>
      <td><code>${esc(p.name)}</code></td>
      <td>${esc(p.current || '-')}</td>
      <td><b>${esc(p.candidate || '-')}</b></td>
      <td><span class="status-tag ${p.security ? 'status-red' : 'status-yellow'}">${p.security ? 'Seguridad' : 'Actualización'}</span> <span style="font-size:10px; color:var(--text-dim);">${esc(p.origin || '')}</span></td>
    </tr>`).join('') || '<tr><td colspan="4">No hay actualizaciones de paquetes Debian pendientes</td></tr>';
  }

  const out = document.getElementById('apt-output');
  if (out) {
    if (u.output) {
      out.textContent = u.output;
      out.scrollTop = out.scrollHeight;
    } else if (u.running) {
      out.textContent = 'Iniciando operación...';
    }
  }
}

function toggleAptTimeInput() {
  const mode = (document.getElementById('apt-mode') || {}).value || 'auto-security';
  const t = document.getElementById('apt-time');
  if (t) t.disabled = mode === 'manual';
}

async function runAptAction(action) {
  if (action === 'upgrade-security' || action === 'upgrade-all' || action === 'safe-reboot') {
    const title = action === 'safe-reboot' ? 'Reinicio Seguro del NAS' : 'Actualizaciones Debian APT';
    const msg = action === 'safe-reboot'
      ? 'Se esperará a que finalicen backups/scrub/balance activos, se detendrán ordenadamente AirDC++, Samba, NFS, FTP y Rsync, se sincronizarán discos (sync) y se reiniciará el NAS. ¿Continuar?'
      : (action === 'upgrade-security'
        ? '¿Instalar los parches de seguridad de Debian pendientes? (No se sobrescribirán configuraciones actuales ni se tocará el kernel).'
        : '¿Actualizar todos los paquetes de Debian listados? (No se sobrescribirán configuraciones actuales ni se tocará el kernel).');
    const ok = await uiConfirm(title, msg, action !== 'upgrade-security');
    if (!ok) return;
  }
  try {
    await req('/api/updates/action', { method: 'POST', body: JSON.stringify({ action }) });
    toast(action === 'safe-reboot' ? 'Parada segura y reinicio en curso...' : 'Operación apt iniciada', 'ok');
    loadUpdates();
  } catch (e) { toast(e.message, 'err'); }
}

async function saveAptConfig() {
  const payload = {
    mode: document.getElementById('apt-mode').value,
    time: document.getElementById('apt-time').value || '04:00',
    notifyEmail: document.getElementById('apt-notify-email').checked,
  };
  try {
    await req('/api/updates/config', {
      method: 'POST',
      body: JSON.stringify(payload)
    });
    toast(`Política guardada: ${payload.mode}` + (payload.mode !== 'manual' ? ` (${payload.time})` : ''), 'ok');
  } catch (e) { toast(e.message, 'err'); }
}

async function triggerSystemReset(mode) {
  const isFactory = mode === 'factory_reset';
  const expected = isFactory ? 'BORRAR TODO' : 'REINSTALAR';
  const title = isFactory ? '⚠ Restablecimiento de Fábrica (Factory Reset)' : 'Reinstalar Sistema (OS Reinstall)';
  const promptMsg = isFactory
    ? 'ATENCIÓN: Se borrarán TODAS las particiones, arrays RAID y volúmenes de todos los discos insertados al reiniciar. Escribe exactamente BORRAR TODO para confirmar:'
    : 'Se reinstalará JecoNAS limpio en /dev/md0 restableciendo eth0 a DHCP y clave admin a password (tus volúmenes de datos se conservan). Escribe exactamente REINSTALAR para confirmar:';
  const val = await uiPrompt(title, promptMsg, '');
  if (val === null) return;
  if (val.trim() !== expected) {
    toast(`Confirmación incorrecta. Debes escribir exactamente "${expected}".`, 'err');
    return;
  }
  await maybeDownloadDevLogBeforeAction(isFactory ? 'ejecutar Factory Reset y reiniciar el NAS' : 'reinstalar el sistema y reiniciar el NAS');
  try {
    const r = await req('/api/system/reset', { method: 'POST', body: JSON.stringify({ mode, confirm: val.trim() }) });
    toast(r.msg || 'Restablecimiento programado. Reiniciando...', 'ok');
    showRebootOverlay('Restableciendo y reiniciando JecoNAS...', 'No apagues el NAS. Esta página se recargará automáticamente cuando vuelva a estar disponible.', 240);
  } catch (e) { toast(e.message, 'err'); }
}

// ---------------------------------------------------------------- 8. ENERGIA
async function loadPower() {
  try {
    const p = await req('/api/power');
    document.getElementById('fan-rpm').innerText = p.fan.rpm + ' RPM';
    document.getElementById('fan-pwm').innerText = p.fan.pwm + ' / 255';
    document.getElementById('fan-mode-lbl').innerText = p.fan.mode === 'auto' ? 'Automático (curva térmica)' : 'Manual';
    document.getElementById('fan-hwmon').innerText = p.fan.hwmon || 'g762';
    document.getElementById('fan-mode-select').value = p.fan.mode;
    document.getElementById('fan-slider').value = p.fan.pwm;
    document.getElementById('fan-slider-val').innerText = p.fan.pwm;
    toggleFanSlider();

    document.getElementById('wol-status-list').innerHTML = (p.wol || []).map(w => {
      const wn = esc(w.iface);
      return `<div class="kv-row">
        <span class="k">${wn} Wake-on-LAN:</span>
        <span class="v">
          <span class="status-tag ${w.enabled ? 'status-green' : ''}">${w.enabled ? 'Habilitado' : 'Desactivado'}</span>
          <button class="wb-btn" style="padding:1px 5px; margin-left:6px;" data-act="wol-toggle" data-iface="${wn}" data-enable="${!w.enabled}">${w.enabled ? 'Desactivar' : 'Activar'}</button>
        </span>
      </div>`;
    }).join('');

    // LEDs
    document.querySelector('#table-leds tbody').innerHTML = (p.leds || []).map(l => {
      const ln = esc(l.name);
      return `<tr>
        <td><b>${esc(l.label)}</b></td>
        <td><span class="status-tag ${l.brightness > 0 || l.trigger !== 'none' ? 'status-green' : ''}">${l.trigger !== 'none' ? esc(l.trigger) : (l.brightness > 0 ? 'ON' : 'OFF')}</span></td>
        <td>
          <div class="btn-group">
            <button class="wb-btn" data-act="led-set" data-name="${ln}" data-br="1" data-trig="none">ON</button>
            <button class="wb-btn" data-act="led-set" data-name="${ln}" data-br="0" data-trig="none">OFF</button>
            <button class="wb-btn" data-act="led-set" data-name="${ln}" data-br="1" data-trig="timer">Parpadear</button>
            ${String(l.name || '').startsWith('rn104:blue:sata') ? `<button class="wb-btn ${l.trigger === 'auto' ? 'primary' : ''}" data-act="led-set" data-name="${ln}" data-br="1" data-trig="auto">Auto</button>` : ''}
          </div>
        </td>
      </tr>`;
    }).join('') || '<tr><td colspan="3">Sin LEDs detectados en /sys/class/leds</td></tr>';

    if (p.spindown && p.spindown.sda !== undefined) {
      document.getElementById('global-spindown').value = String(p.spindown.sda);
    }

    // Programación RTC
    if (p.schedule) {
      const sc = p.schedule;
      document.getElementById('ps-enabled').checked = !!sc.enabled;
      const actEl = document.getElementById('ps-action');
      if (actEl) actEl.value = sc.action === 'reboot' ? 'reboot' : 'poweroff';
      togglePowerSchedAction();
      const daySet = new Set((sc.days || []).map(Number));
      document.querySelectorAll('.ps-day-chk').forEach(chk => { chk.checked = daySet.has(Number(chk.value)); });
      document.getElementById('ps-shut-time').value = sc.shutdownTime || '00:00';
      document.getElementById('ps-wake-en').checked = !!sc.wakeEnabled;
      document.getElementById('ps-wake-time').value = sc.wakeTime || '08:00';
      const psTag = document.getElementById('ps-next-info');
      psTag.className = 'status-tag ' + (sc.enabled ? 'status-green' : '');
      psTag.innerText = p.scheduleNext || (sc.enabled ? 'Activo' : 'Desactivado');
      setSubtabDot('dot-pwr-rtc', sc.enabled ? 'on' : '');
      togglePowerSchedInputs();
    }

    // SAI / UPS (NUT)
    if (p.ups) renderUPS(p.ups.config, p.ups.status, p.ups.hasPassword, p.ups.installed);
  } catch (e) { toast(e.message, 'err'); }
}

async function savePowerSchedule(e) {
  e.preventDefault();
  const days = Array.from(document.querySelectorAll('.ps-day-chk:checked')).map(c => parseInt(c.value, 10));
  const action = document.getElementById('ps-action')?.value || 'poweroff';
  const payload = {
    enabled: document.getElementById('ps-enabled').checked,
    action,
    days,
    shutdownTime: document.getElementById('ps-shut-time').value || '00:00',
    wakeEnabled: action === 'poweroff' ? document.getElementById('ps-wake-en').checked : false,
    wakeTime: document.getElementById('ps-wake-time').value || '08:00',
  };
  try {
    const r = await req('/api/power/schedule', { method: 'POST', body: JSON.stringify(payload) });
    const psTag = document.getElementById('ps-next-info');
    if (psTag) {
      psTag.className = 'status-tag ' + (payload.enabled ? 'status-green' : '');
      psTag.innerText = r.scheduleNext || (payload.enabled ? 'Activo' : 'Desactivado');
    }
    toast(payload.enabled ? 'Programación RTC guardada' : 'Programación RTC desactivada', 'ok');
  } catch (err) { toast(err.message, 'err'); }
}

function renderUPS(c, st, hasPass, installed) {
  if (c) {
    document.getElementById('ups-mode').value = c.mode || 'disabled';
    document.getElementById('ups-driver').value = c.driver || 'usbhid-ups';
    document.getElementById('ups-host').value = c.host || '';
    document.getElementById('ups-netport').value = c.netPort || 3493;
    document.getElementById('ups-name').value = c.upsName || 'ups';
    document.getElementById('ups-user').value = c.user || 'monuser';
    const passEl = document.getElementById('ups-pass');
    passEl.value = '';
    passEl.placeholder = hasPass ? '•••••••• (guardada)' : 'Clave NUT (autogenerada si vacío)';
    document.getElementById('ups-autooff').checked = c.autoOff !== false;
    document.getElementById('ups-minbat').value = c.minBattery || 20;
    const expEl = document.getElementById('ups-expose-lan');
    if (expEl) expEl.checked = !!c.exposeLan;
    toggleUPSInputs();
  }
  const msgEl = document.getElementById('ups-detect-msg');
  if (msgEl && installed === false) {
    msgEl.style.display = 'block';
    msgEl.style.color = 'var(--danger)';
    msgEl.innerText = '⚠ Paquetes NUT (nut-client / nut-server) no detectados en el sistema.';
  }
  if (st) {
    const tag = document.getElementById('ups-status-tag');
    const isErr = st.status === 'ERR' || (st.status || '').includes('LB');
    const isOB = (st.status || '').includes('OB');
    tag.className = 'status-tag ' + (st.connected ? (isErr ? 'status-red' : (isOB ? 'status-yellow' : 'status-green')) : '');
    tag.innerText = st.connected ? `${st.status} (${st.batteryCharge}%)` : (st.statusText || 'DESACTIVADO');
    document.getElementById('ups-model').innerText = st.model || '-';
    document.getElementById('ups-state').innerText = st.statusText || '-';
    document.getElementById('ups-bat-txt').innerText = st.connected ? st.batteryCharge + '%' : '-';
    document.getElementById('ups-runtime').innerText = st.connected && st.runtimeSec ? Math.round(st.runtimeSec / 60) + ' min' : '-';
    document.getElementById('ups-load-v').innerText = st.connected ? `${st.loadPct}% carga • ${st.inputVoltage ? st.inputVoltage.toFixed(1) + ' V' : '-'}` : '-';
    const bar = document.getElementById('ups-bat-bar');
    bar.style.width = (st.connected ? st.batteryCharge : 0) + '%';
    bar.className = 'prog-fill ' + (st.batteryCharge > 40 ? 'green' : (st.batteryCharge > 20 ? 'amber' : 'red'));
    const errRow = document.getElementById('ups-error-row');
    if (errRow) {
      if (!st.connected && st.error) {
        errRow.style.display = 'block';
        errRow.innerText = 'Detalle: ' + st.error;
      } else {
        errRow.style.display = 'none';
        errRow.innerText = '';
      }
    }
  }
}

function switchPowerSubtab(sub) {
  if (!['power', 'rtc', 'ups', 'hw'].includes(sub)) sub = 'power';
  activePowerSubtab = sub;
  ['power', 'rtc', 'ups', 'hw'].forEach(s => {
    document.getElementById('pwr-subtab-' + s)?.classList.toggle('active', sub === s);
    const p = document.getElementById('pwr-panel-' + s);
    if (p) p.style.display = sub === s ? 'block' : 'none';
  });
}

function togglePowerSchedInputs() {
  const en = !!document.getElementById('ps-enabled')?.checked;
  const wrap = document.getElementById('ps-cfg-wrap');
  if (wrap) wrap.style.display = en ? 'block' : 'none';
}

function toggleUPSInputs() {
  const mode = document.getElementById('ups-mode').value;
  const active = mode !== 'disabled';
  document.getElementById('ups-driver-wrap').style.display = mode === 'usb' ? 'block' : 'none';
  document.getElementById('ups-net-wrap').style.display = mode === 'netclient' ? 'flex' : 'none';
  document.getElementById('ups-auth-wrap').style.display = active ? 'flex' : 'none';
  const expWrap = document.getElementById('ups-expose-wrap');
  if (expWrap) expWrap.style.display = mode === 'usb' ? 'flex' : 'none';
  const sc = document.getElementById('ups-status-col');
  if (sc) sc.style.display = active ? 'block' : 'none';
  const grid = document.getElementById('ups-grid');
  if (grid) grid.className = active ? 'grid-2' : '';
  setSubtabDot('dot-pwr-ups', active ? 'on' : '');
}

async function detectUSBUPS() {
  const msgEl = document.getElementById('ups-detect-msg');
  try {
    const r = await req('/api/power/ups/detect', { method: 'POST', body: '{}' });
    const devs = (r && r.devices) || [];
    if (r && r.installed === false) {
      if (msgEl) {
        msgEl.style.display = 'block';
        msgEl.style.color = 'var(--danger)';
        msgEl.innerText = '⚠ Paquetes NUT (nut-client / nut-server) no instalados en el sistema.';
      }
      toast('Faltan paquetes NUT en el sistema', 'err');
      return;
    }
    if (!devs.length) {
      if (msgEl) {
        msgEl.style.display = 'block';
        msgEl.style.color = 'var(--text-dim)';
        msgEl.innerText = 'No se detectó ningún SAI USB compatible conectado.';
      }
      toast('Sin SAI USB detectado', 'warn');
      return;
    }
    const d = devs[0];
    const modeEl = document.getElementById('ups-mode');
    const drvEl = document.getElementById('ups-driver');
    if (drvEl && d.suggestedDriver) drvEl.value = d.suggestedDriver;
    if (modeEl && modeEl.value !== 'usb') {
      modeEl.value = 'usb';
      toggleUPSInputs();
    }
    const label = `${d.manufacturer || 'USB'} ${d.product || d.vendorId + ':' + d.productId} (${d.vendorId}:${d.productId}) → driver ${d.suggestedDriver}`;
    if (msgEl) {
      msgEl.style.display = 'block';
      msgEl.style.color = 'var(--accent-text)';
      msgEl.innerText = 'Detectado: ' + label + ' — Pulsa "Guardar SAI / NUT" para aplicar.';
    }
    toast('SAI USB detectado: ' + (d.product || d.vendorId), 'ok');
  } catch (e) { toast(e.message, 'err'); }
}

async function saveUPS(e) {
  e.preventDefault();
  const payload = {
    mode: document.getElementById('ups-mode').value,
    driver: document.getElementById('ups-driver').value,
    host: document.getElementById('ups-host').value.trim(),
    netPort: parseInt(document.getElementById('ups-netport').value) || 3493,
    upsName: document.getElementById('ups-name').value.trim() || 'ups',
    user: document.getElementById('ups-user').value.trim() || 'monuser',
    password: document.getElementById('ups-pass').value,
    autoOff: document.getElementById('ups-autooff').checked,
    minBattery: parseInt(document.getElementById('ups-minbat').value) || 20,
    exposeLan: !!document.getElementById('ups-expose-lan')?.checked,
  };
  try {
    await req('/api/power/ups', { method: 'POST', body: JSON.stringify(payload) });
    toast('Configuración de SAI / NUT guardada', 'ok');
    loadPower();
  } catch (err) { toast(err.message, 'err'); }
}

function toggleFanSlider() {
  document.getElementById('fan-slider-group').style.display = document.getElementById('fan-mode-select').value === 'manual' ? 'block' : 'none';
}

async function saveFan(e) {
  e.preventDefault();
  try {
    await req('/api/power/fan', {
      method: 'POST',
      body: JSON.stringify({ mode: document.getElementById('fan-mode-select').value, pwm: parseInt(document.getElementById('fan-slider').value) || 128 })
    });
    toast('Control de ventilador actualizado', 'ok');
    loadPower();
  } catch (err) { toast(err.message, 'err'); }
}

async function toggleWOL(iface, enable) {
  try {
    await req('/api/power/wol', { method: 'POST', body: JSON.stringify({ iface, enable }) });
    toast(`Wake-on-LAN ${enable ? 'habilitado' : 'desactivado'} en ${iface}`, 'ok');
    loadPower();
  } catch (e) { toast(e.message, 'err'); }
}

async function sendWakePacket(e) {
  e.preventDefault();
  const mac = document.getElementById('wake-mac-input').value.trim();
  try {
    await req('/api/power/wake', { method: 'POST', body: JSON.stringify({ mac }) });
    toast('Paquete mágico Wake-on-LAN enviado a ' + mac, 'ok');
  } catch (err) { toast(err.message, 'err'); }
}

async function saveGlobalSpindown(e) {
  e.preventDefault();
  const value = parseInt(document.getElementById('global-spindown').value) || 0;
  try {
    const res = await req('/api/storage/disk/spindown', { method: 'POST', body: JSON.stringify({ dev: 'all', value }) });
    if (res && Array.isArray(res.warnings) && res.warnings.length) {
      toast('Reposo aplicado con avisos: ' + res.warnings.join('; '), 'warn');
    } else {
      toast('Política de reposo de discos (hdparm) aplicada', 'ok');
    }
  } catch (err) { toast(err.message, 'err'); }
}

async function setLED(name, brightness, trigger) {
  try {
    await req('/api/power/led', { method: 'POST', body: JSON.stringify({ name, brightness, trigger }) });
    loadPower();
  } catch (err) { toast(err.message, 'err'); }
}

let powerLockState = null;

function startPowerLockOverlay(act) {
  powerLockState = { mode: act, startedAt: Date.now(), sawDown: false };
  syncTaskLockOverlay();
  if (act === 'reboot') {
    const tick = setInterval(() => {
      if (!powerLockState || powerLockState.mode !== 'reboot') {
        clearInterval(tick);
        return;
      }
      syncTaskLockOverlay();
    }, 1000);
    setTimeout(() => {
      const probe = setInterval(async () => {
        if (!powerLockState || powerLockState.mode !== 'reboot') {
          clearInterval(probe);
          clearInterval(tick);
          return;
        }
        const ac = typeof AbortController !== 'undefined' ? new AbortController() : null;
        const to = ac ? setTimeout(() => ac.abort(), 2500) : null;
        try {
          const r = await fetch('/api/login-info?t=' + Date.now(), { cache: 'no-store', signal: ac ? ac.signal : undefined });
          if (r.ok && (powerLockState.sawDown || (Date.now() - powerLockState.startedAt) >= 90000)) {
            clearInterval(probe);
            clearInterval(tick);
            powerLockState = null;
            location.reload();
          } else if (!r.ok && r.status >= 500) {
            powerLockState.sawDown = true;
          }
        } catch (_) {
          if (powerLockState) powerLockState.sawDown = true;
        } finally {
          if (to) clearTimeout(to);
        }
      }, 3000);
    }, 8000);
  }
}

async function confirmPower(act) {
  const devName = currentPlatform === 'pc' ? 'el servidor JecoNAS' : 'el ReadyNAS RN104';
  const msg = act === 'reboot' ? `¿Deseas reiniciar ${devName} ahora?` : `¿Deseas apagar completamente ${devName}?`;
  const ok = await uiConfirm(act === 'reboot' ? 'Reiniciar NAS' : 'Apagar NAS', msg, true);
  if (!ok) return;
  await maybeDownloadDevLogBeforeAction(act === 'reboot' ? 'reiniciar el NAS' : 'apagar el NAS');
  try {
    const r = await req('/api/power/action', { method: 'POST', body: JSON.stringify({ action: act }) });
    toast(r.msg || 'Orden enviada', 'ok');
    startPowerLockOverlay(act);
  } catch (e) { toast(e.message, 'err'); }
}

// ---------------------------------------------------------------- MODALS & DELEGATED ACTIONS
function showModal(id) {
  const m = document.getElementById(id);
  if (m) m.classList.add('open');
  if (id === 'modal-login') refreshLoginFirstBootNotice();
}
function closeModal(id) {
  if (id === 'modal-admin-pass' && (mustChangePassword || adminPassForced)) return;
  if (id === 'modal-setup-wizard' && (wizFirstBootMode || mustChangePassword) && (!wizStateData || !wizStateData.mock)) return;
  const m = document.getElementById(id);
  if (m) m.classList.remove('open');
}

document.addEventListener('keydown', e => {
  if (e.key !== 'Escape') return;
  const taskLock = document.getElementById('modal-task-lock');
  if (taskLock && taskLock.classList.contains('open')) return;
  const rebOv = document.getElementById('jn-reboot-overlay');
  if (rebOv && rebOv.style.display !== 'none') return;
  const dlg = document.getElementById('modal-dialog');
  if (dlg && dlg.classList.contains('open')) {
    resolveDialog(null);
    return;
  }
  const dev = document.getElementById('modal-devlog');
  if (dev && dev.classList.contains('open')) {
    closeModal('modal-devlog');
    return;
  }
  const fp = document.getElementById('modal-folder-picker');
  if (fp && fp.classList.contains('open')) {
    closeModal('modal-folder-picker');
    return;
  }
  const loginM = document.getElementById('modal-login');
  if (loginM && loginM.classList.contains('open')) return;
  const wizM = document.getElementById('modal-setup-wizard');
  if (wizM && wizM.classList.contains('open')) {
    if (!wizFirstBootMode && !mustChangePassword) closeSetupWizard();
    return;
  }
  const admM = document.getElementById('modal-admin-pass');
  if (admM && admM.classList.contains('open')) {
    if (!mustChangePassword && !adminPassForced) closeModal('modal-admin-pass');
    return;
  }
  const closable = [
    'modal-tasks', 'modal-notifs', 'modal-smart', 'modal-user', 'modal-group',
    'modal-group-members', 'modal-array-members', 'modal-mount-vol', 'modal-create-snap',
    'modal-create-vol', 'modal-btrfs-add-disk', 'modal-raid-grow', 'modal-backup-job',
    'modal-cloud-remote', 'modal-cloud-job', 'modal-share', 'modal-share-link',
    'modal-drv-versions', 'modal-wg-iface', 'modal-wg-peer', 'modal-wg-qr', 'modal-fw-rule'
  ];
  for (const id of closable) {
    const el = document.getElementById(id);
    if (el && el.classList.contains('open')) {
      closeModal(id);
      return;
    }
  }
});

function initDelegatedActions() {
  document.addEventListener('click', e => {
    const actEl = e.target.closest('[data-act]');
    if (actEl) {
      const act = actEl.dataset.act;
      if (act === 'wg-iface-chk' || act === 'wg-iface-edit' || act === 'wg-peer-chk' || act === 'wg-peer-qr' || act === 'wg-peer-edit') {
        e.stopPropagation();
      }
      switch (act) {
        case 'smart': openSmartDetail(actEl.dataset.dev); break;
        case 'smart-short': smartTest(actEl.dataset.dev, 'short'); break;
        case 'smart-long': smartTest(actEl.dataset.dev, 'long'); break;
        case 'wipe': wipeDisk(actEl.dataset.dev); break;
        case 'arr-members': openArrayMembers(actEl.dataset.arr); break;
        case 'arr-replace-wiz': openRaidReplaceWizard(actEl.dataset.arr); break;
        case 'arr-check': arrayAction(actEl.dataset.arr, '', 'check'); break;
        case 'arr-repair': arrayAction(actEl.dataset.arr, '', 'repair'); break;
        case 'arr-del': deleteArray(actEl.dataset.arr); break;
        case 'arr-migrate': openArrayGrowModal(actEl.dataset.arr, 'migrate'); break;
        case 'arr-expand': openArrayGrowModal(actEl.dataset.arr, 'expand'); break;
        case 'arr-fail':
          uiConfirm('Marcar disco fallido', `¿Marcar /dev/${actEl.dataset.dev} como fallido en /dev/${actEl.dataset.arr}?`, 'Marcar Fallido', true).then(ok => {
            if (ok) arrayAction(actEl.dataset.arr, actEl.dataset.dev, 'fail');
          });
          break;
        case 'arr-remove':
          uiConfirm('Retirar disco del array', `¿Retirar /dev/${actEl.dataset.dev} de /dev/${actEl.dataset.arr}?`, 'Retirar', true).then(ok => {
            if (ok) arrayAction(actEl.dataset.arr, actEl.dataset.dev, 'remove');
          });
          break;
        case 'arr-add': {
          const sel = document.getElementById('arr-add-dev');
          if (sel) arrayAction(actEl.dataset.arr, sel.value, 'add');
          break;
        }
        case 'jump-tab': {
          const tb = actEl.dataset.tab;
          const st = actEl.dataset.subtab;
          if (st) {
            if (tb === 'red') activeNetSubtab = st;
            else if (tb === 'almacenamiento') activeStorSubtab = st;
            else if (tb === 'compartido') activeShrSubtab = st;
            else if (tb === 'usuarios') activeUsrSubtab = st;
            else if (tb === 'avanzado') activeAdvSubtab = st;
            else if (tb === 'apps') activeAppsSubtab = st;
            else if (tb === 'energia') activePowerSubtab = st;
          }
          switchTab(tb);
          if (tb === 'red' && st) switchNetSubtab(st);
          else if (tb === 'almacenamiento' && st) switchStorageSubtab(st);
          else if (tb === 'compartido' && st) switchSharesSubtab(st);
          else if (tb === 'usuarios' && st) switchUsersSubtab(st);
          else if (tb === 'avanzado' && st) switchAdvSubtab(st);
          else if (tb === 'apps' && st) switchAppsSubtab(st);
          else if (tb === 'energia' && st) switchPowerSubtab(st);
          break;
        }
        case 'scrub-start': btrfsScrub(actEl.dataset.mount, 'start'); break;
        case 'scrub-cancel': btrfsScrub(actEl.dataset.mount, 'cancel'); break;
        case 'bal-start': btrfsBalance(actEl.dataset.mount, 'start'); break;
        case 'bal-cancel': btrfsBalance(actEl.dataset.mount, 'cancel'); break;
        case 'umount': umountVolume(actEl.dataset.mount); break;
        case 'mount': mountVolume(actEl.dataset.dev); break;
        case 'vol-explore': currentFilesDir = actEl.dataset.mount; switchStorageSubtab('files'); break;
        case 'vol-add-disk': openBtrfsAddDiskModal(actEl.dataset.mount); break;
        case 'vol-trim': runVolumeTrim(actEl.dataset.mount); break;
        case 'vol-del': deleteVolume(actEl.dataset.uuid, actEl.dataset.label); break;
        case 'snap-del': deleteSnapshot(actEl.dataset.mount, actEl.dataset.name); break;
        case 'bk-run': runBackupJob(actEl.dataset.id); break;
        case 'bk-edit': openBackupJobModal(actEl.dataset.id); break;
        case 'bk-del': deleteBackupJob(actEl.dataset.id); break;
        case 'rt-del': deleteStaticRoute(actEl.dataset.id); break;
        case 'rtr-fwd-del': delRouterForward(actEl.dataset.id); break;
        case 'pkg-install': installCatalogApp(actEl.dataset.id); break;
        case 'pkg-uninstall': uninstallCatalogApp(actEl.dataset.id); break;
        case 'wg-iface-chk': toggleWGIface(actEl.dataset.name); break;
        case 'wg-iface-edit': openEditWGIface(actEl.dataset.name); break;
        case 'wg-peer-chk': toggleWGPeer(actEl.dataset.id); break;
        case 'wg-peer-qr': openWGQR(actEl.dataset.id); break;
        case 'wg-peer-edit': openEditWGPeer(actEl.dataset.id); break;
        case 'user-pass': changeUserPass(actEl.dataset.user); break;
        case 'user-smb': toggleUserSmb(actEl.dataset.user, actEl.dataset.enable === 'true'); break;
        case 'user-del': deleteUser(actEl.dataset.user); break;
        case 'grp-members': openGroupMembersModal(actEl.dataset.name); break;
        case 'grp-del': deleteGroup(actEl.dataset.name); break;
        case 'share-svc': toggleShareService(actEl.dataset.svc, actEl.dataset.enable === 'true'); break;
        case 'share-recycle-empty': emptyShareRecycle(actEl.dataset.name); break;
        case 'share-edit': openEditShareModal(actEl.dataset.name); break;
        case 'share-del': deleteShare(actEl.dataset.name); break;
        case 'file-cd': e.preventDefault(); loadFiles(actEl.dataset.path); break;
        case 'file-dl': downloadFile(actEl.dataset.path); break;
        case 'file-share': openShareLinkModal(actEl.dataset.path); break;
        case 'file-ren': renameFilePrompt(actEl.dataset.path, actEl.dataset.name); break;
        case 'file-del': deleteFileConfirm(actEl.dataset.path, actEl.dataset.name); break;
        case 'qgroup-toggle': toggleBtrfsQuota(actEl.dataset.mount, actEl.dataset.enable === 'true'); break;
        case 'quota-set': setShareQuotaPrompt(actEl.dataset.name, actEl.dataset.q); break;
        case 'clrem-test': testCloudRemote(actEl.dataset.id); break;
        case 'clrem-edit': openCloudRemoteModal(actEl.dataset.id); break;
        case 'clrem-del': deleteCloudRemote(actEl.dataset.id); break;
        case 'cljob-run': runCloudJob(actEl.dataset.id); break;
        case 'cljob-edit': openCloudJobModal(actEl.dataset.id); break;
        case 'cljob-del': deleteCloudJob(actEl.dataset.id); break;
        case 'fw-rule-edit': openFWRuleModal(actEl.dataset.id); break;
        case 'fw-rule-del': deleteFWRule(actEl.dataset.id); break;
        case 'fw-unblock': unblockIP(actEl.dataset.ip); break;
        case 'plink-copy': copyPublicLinkById(actEl.dataset.id); break;
        case 'plink-del': deletePublicLink(actEl.dataset.id); break;
        case 'svc-act': serviceAction(actEl.dataset.svc, actEl.dataset.op); break;
        case 'wol-toggle': toggleWOL(actEl.dataset.iface, actEl.dataset.enable === 'true'); break;
        case 'led-set': setLED(actEl.dataset.name, parseInt(actEl.dataset.br, 10) || 0, actEl.dataset.trig); break;
        case 'fw-apply': applyFirmware(); break;
        case 'fw-discard': discardFirmware(); break;
        case 'pxe-del': deletePXEISO(actEl.dataset.name); break;
      }
      return;
    }
    const wgIfaceRow = e.target.closest('tr[data-wg-iface-row]');
    if (wgIfaceRow) {
      toggleWGIface(wgIfaceRow.dataset.wgIfaceRow);
      return;
    }
    const wgPeerRow = e.target.closest('tr[data-wg-peer-row]');
    if (wgPeerRow) {
      toggleWGPeer(wgPeerRow.dataset.wgPeerRow);
    }
  });
}

document.addEventListener('DOMContentLoaded', () => {
  initNav();
  initDelegatedActions();
  loadTasksFromStorage();
  updateTasksBadge();
  loadNotifsFromStorage();
  checkSession();
  let topbarTick = 0;
  initIdleWatchdog();
  setInterval(() => {
    if (!isAuthenticated || mustChangePassword) return;
    if (document.hidden) return;
    if (currentTab === 'inicio') {
      if (activeHomeSubtab === 'procs') refreshTopbar();
      else loadHome();
    } else {
      if (currentTab === 'red' && activeNetSubtab === 'wg') updateWGLive();
      topbarTick++;
      if (topbarTick % 2 === 1) refreshTopbar();
    }
  }, 2000);
});

// ---------------------------------------------------------------- TOPBAR EN VIVO
async function refreshTopbar() {
  try {
    const t = await req('/api/topbar');
    const hEl = document.getElementById('top-host');
    const cEl = document.getElementById('top-cpu');
    const rEl = document.getElementById('top-ram');
    const uEl = document.getElementById('top-uptime');
    if (hEl && t.hostname) hEl.innerText = t.hostname;
    if (cEl && typeof t.cpu === 'number') cEl.innerText = t.cpu.toFixed(1) + '%';
    if (rEl && t.mem) {
      const ramTot = t.mem.MemTotal || (512 << 20);
      const ramAvail = t.mem.MemAvailable || 0;
      rEl.innerText = formatBytes(ramTot - ramAvail) + ' / ' + formatBytes(ramTot);
    }
    if (uEl && typeof t.uptime === 'number') uEl.innerText = formatUptime(t.uptime);
  } catch (_) {}
}

// ---------------------------------------------------------------- CENTRO DE TAREAS
const TASKS_STORAGE_KEY = 'jeconas_tasks_v1';
const TASKS_IGNORE = new Set(['/api/login', '/api/logout', '/api/auth/password', '/api/lcd/step', '/api/session/ping']);
const TASK_LABELS = {
  '/api/storage/mount': 'Montar volumen Btrfs',
  '/api/storage/umount': 'Desmontar volumen Btrfs',
  '/api/storage/volume': 'Crear volumen / RAID',
  '/api/storage/volume/add-disk': 'Añadir disco a volumen Btrfs',
  '/api/storage/volume/delete': 'Eliminar volumen Btrfs',
  '/api/storage/array/delete': 'Eliminar array RAID',
  '/api/storage/array/member': 'Modificar miembro RAID',
  '/api/storage/array/grow': 'Migrar o expandir array RAID',
  '/api/storage/quotas/toggle': 'Activar/desactivar cuotas Btrfs',
  '/api/storage/quotas/set': 'Guardar cuota de carpeta',
  '/api/backups/cloud/install-rclone': 'Instalar rclone para copias nube',
  '/api/backups/cloud/remote/save': 'Guardar destino nube rclone',
  '/api/backups/cloud/remote/test': 'Probar conexión nube',
  '/api/backups/cloud/job/save': 'Guardar tarea nube',
  '/api/backups/cloud/job/run': 'Ejecutar backup a la nube',
  '/api/network/firewall/config': 'Configurar Firewall nftables',
  '/api/network/firewall/rule/save': 'Guardar regla de Firewall',
  '/api/network/firewall/block': 'Bloquear IP en Firewall',
  '/api/network/firewall/unblock': 'Desbloquear IP',
  '/api/shares/recycle/policy': 'Guardar purga automática papelera',
  '/api/shares/recycle/purge': 'Purgar papelera SMB',
  '/api/shares/webdav': 'Configurar servidor WebDAV',
  '/api/shares/sftp': 'Configurar servidor SFTP',
  '/api/files/links/create': 'Crear enlace temporal público',
  '/api/system/ports': 'Cambiar puertos HTTP/HTTPS',
  '/api/system/acme/issue': 'Emitir certificado Let\'s Encrypt',
  '/api/auth/2fa/enable': 'Activar autenticación 2FA',
  '/api/auth/2fa/disable': 'Desactivar autenticación 2FA',
  '/api/storage/scrub': 'Btrfs Scrub',
  '/api/storage/trim': 'Ejecutar TRIM (SSD)',
  '/api/storage/balance': 'Btrfs Balance',
  '/api/storage/smarttest': 'Test SMART unidad',
  '/api/storage/disk/wipe': 'Limpiar unidad',
  '/api/storage/disk/spindown': 'Configurar suspensión HDD',
  '/api/storage/snapshots': 'Gestionar snapshot Btrfs',
  '/api/storage/snapshots/schedule': 'Programar snapshots Btrfs',
  '/api/backups/save': 'Guardar tarea de copia',
  '/api/backups/delete': 'Eliminar tarea de copia',
  '/api/backups/run': 'Ejecutar copia de seguridad',
  '/api/network/iface': 'Guardar configuración de red',
  '/api/network/hostname': 'Cambiar nombre de equipo',
  '/api/network/dns': 'Guardar servidores DNS',
  '/api/network/route': 'Modificar ruta estática',
  '/api/network/bond': 'Configurar Bonding LAN',
  '/api/network/ping': 'Test Ping / Red',
  '/api/network/iperf': 'Servicio iperf3',
  '/api/network/pppoe': 'Configurar PPPoE',
  '/api/network/bridge': 'Configurar Modo Bridge (br0)',
  '/api/network/router': 'Configurar Modo Router',
  '/api/network/router/forward/add': 'Añadir reenvío de puerto',
  '/api/network/router/forward/delete': 'Eliminar reenvío de puerto',
  '/api/shares/save': 'Guardar carpeta compartida',
  '/api/shares/delete': 'Eliminar carpeta compartida',
  '/api/shares/service': 'Cambiar estado de servicio de red',
  '/api/shares/ftp': 'Guardar configuración FTP',
  '/api/shares/recycle/empty': 'Vaciar papelera de red',
  '/api/shares/discovery': 'Guardar descubrimiento de red',
  '/api/users/add': 'Crear usuario',
  '/api/users/passwd': 'Cambiar contraseña de usuario',
  '/api/users/delete': 'Eliminar usuario',
  '/api/users/smb': 'Cambiar acceso SMB de usuario',
  '/api/groups/add': 'Crear grupo',
  '/api/groups/members': 'Actualizar miembros de grupo',
  '/api/groups/delete': 'Eliminar grupo',
  '/api/services': 'Control de servicio del sistema',
  '/api/firmware/upload': 'Subir y validar firmware',
  '/api/firmware/apply': 'Aplicar actualización de firmware',
  '/api/firmware/discard': 'Descartar firmware preparado',
  '/api/system/timezone': 'Cambiar zona horaria',
  '/api/system/time/sync-browser': 'Sincronizar fecha y hora',
  '/api/system/reset': 'Restablecer sistema',
  '/api/updates/action': 'Actualización de paquetes APT',
  '/api/updates/config': 'Configurar actualizaciones APT',
  '/api/alerts': 'Guardar alertas / SMTP',
  '/api/alerts/test': 'Enviar alerta de prueba',
  '/api/power/action': 'Acción de energía (reiniciar/apagar)',
  '/api/power/fan': 'Control de ventilador',
  '/api/power/led': 'Control de LEDs',
  '/api/power/ups': 'Configurar SAI / UPS',
  '/api/power/schedule': 'Programación de energía',
  '/api/lcd': 'Enviar texto a pantalla LCD',
  '/api/lcd/config': 'Guardar configuración LCD',
  '/api/button/config': 'Guardar configuración botón frontal',
  '/api/apps/packages/install': 'Instalar paquete de app online',
  '/api/apps/packages/upload': 'Instalar paquete .japp offline',
  '/api/apps/packages/uninstall': 'Desinstalar paquete de app',
  '/api/apps/rustdesk': 'Guardar configuración RustDesk',
  '/api/apps/rustdesk/action': 'Control de RustDesk Server',
  '/api/apps/airdcpp': 'Guardar configuración AirDC++',
  '/api/apps/airdcpp/action': 'Control de AirDC++',
  '/api/apps/transmission': 'Guardar configuración Transmission',
  '/api/apps/transmission/action': 'Control de Transmission',
  '/api/apps/drive/toggle': 'Activar/Desactivar JecoNAS Sync',
  '/api/apps/drive/folder/save': 'Guardar carpeta JecoNAS Sync',
  '/api/apps/drive/folder/delete': 'Quitar carpeta JecoNAS Sync',
  '/api/apps/drive/device/create': 'Vincular PC a JecoNAS Sync',
  '/api/apps/drive/device/revoke': 'Revocar PC de JecoNAS Sync',
  '/api/apps/drive/versions/restore': 'Restaurar versión en JecoNAS Sync',
  '/api/apps/drive/versions/delete': 'Eliminar versión en JecoNAS Sync',
  '/api/apps/dlna': 'Guardar configuración JecoNAS DLNA',
  '/api/storage/maintenance': 'Guardar mantenimiento SMART/Scrub',
  '/api/storage/maintenance/run': 'Ejecutar mantenimiento SMART/Scrub',
  '/api/shares/rsync': 'Guardar configuración servidor Rsync',
  '/api/system/cert/regen': 'Regenerar certificado HTTPS local',
  '/api/session/timeout': 'Configurar tiempo de sesión',
  '/api/firmware/online/check': 'Buscar actualización en GitHub',
  '/api/firmware/online/config': 'Guardar programación de firmware',
  '/api/firmware/online/download': 'Descargar firmware desde GitHub',
  '/api/pxe/install': 'Instalar componentes PXE / iPXE',
  '/api/pxe/config': 'Configurar servidor PXE / iPXE',
  '/api/pxe/upload': 'Subir imagen .iso para PXE',
  '/api/pxe/delete': 'Eliminar imagen .iso de PXE',
  '/api/pxe/wimboot/upload': 'Subir binario wimboot iPXE',
  '/api/power/ups/detect': 'Detectar SAI/UPS USB',
};

const TASKS_BLOCKING = new Set([
  '/api/storage/volume',
  '/api/storage/volume/add-disk',
  '/api/storage/volume/delete',
  '/api/storage/array/delete',
  '/api/storage/array/member',
  '/api/storage/array/grow',
  '/api/storage/disk/wipe',
  '/api/storage/mount',
  '/api/storage/umount',
  '/api/firmware/upload',
  '/api/firmware/online/download',
  '/api/firmware/apply',
  '/api/system/reset',
  '/api/power/action',
  '/api/system/ports',
  '/api/system/cert/regen',
  '/api/network/iface',
  '/api/network/bond',
  '/api/network/bridge',
  '/api/network/router',
  '/api/network/pppoe',
  '/api/apps/packages/install',
  '/api/apps/packages/upload',
  '/api/apps/packages/uninstall',
  '/api/backups/cloud/install-rclone',
  '/api/updates/action',
  '/api/pxe/install',
]);

function syncTaskLockOverlay() {
  const box = document.getElementById('modal-task-lock');
  if (!box) return;
  const titleEl = document.getElementById('task-lock-title');
  const phaseEl = document.getElementById('task-lock-phase');
  const pctEl = document.getElementById('task-lock-pct');
  const barEl = document.getElementById('task-lock-bar');
  const elEl = document.getElementById('task-lock-elapsed');
  if (powerLockState) {
    const sec = Math.max(0, Math.round((Date.now() - powerLockState.startedAt) / 1000));
    if (powerLockState.mode === 'reboot') {
      if (titleEl) titleEl.innerText = 'Reiniciando el NAS...';
      if (phaseEl) phaseEl.innerText = powerLockState.sawDown
        ? 'El NAS está arrancando; esta página se recargará automáticamente en cuanto vuelva.'
        : 'Esperando desconexión y reinicio del NAS; esta página se recargará automáticamente.';
      if (pctEl) pctEl.innerText = '...';
      if (barEl) barEl.style.width = Math.min(95, 10 + sec) + '%';
    } else {
      if (titleEl) titleEl.innerText = 'Apagando el NAS...';
      if (phaseEl) phaseEl.innerText = 'Puedes cerrar esta pestaña cuando se apaguen los LEDs frontales.';
      if (pctEl) pctEl.innerText = 'OFF';
      if (barEl) barEl.style.width = '100%';
    }
    if (elEl) elEl.innerText = sec + ' s';
    box.classList.add('open');
    return;
  }
  const active = jnTasks.find(t => t.status === 'running' && TASKS_BLOCKING.has(t.url));
  if (!active) {
    box.classList.remove('open');
    return;
  }
  const pct = Math.max(5, Math.min(99, Math.round(active.progress || 5)));
  const sec = Math.max(0, (Date.now() - (active.startedAt || Date.now())) / 1000).toFixed(1);
  if (titleEl) titleEl.innerText = active.label || 'Operación crítica';
  if (phaseEl) phaseEl.innerText = (active.phase || 'Ejecutando...') + ' No cierres ni recargues la página.';
  if (pctEl) pctEl.innerText = pct + '%';
  if (barEl) barEl.style.width = pct + '%';
  if (elEl) elEl.innerText = sec + ' s';
  box.classList.add('open');
}

let jnTasks = [];
let jnTaskSeq = 0;

function loadTasksFromStorage() {
  try {
    const raw = localStorage.getItem(TASKS_STORAGE_KEY);
    if (!raw) return;
    const arr = JSON.parse(raw);
    if (Array.isArray(arr)) {
      jnTasks = arr.slice(0, 50).map(t => ({
        id: String(t.id || ''),
        label: String(t.label || ''),
        status: t.status === 'running' ? 'err' : (t.status === 'ok' ? 'ok' : 'err'),
        startedAt: Number(t.startedAt || 0),
        endedAt: Number(t.endedAt || 0),
        detail: t.status === 'running' ? 'Interrumpida al recargar página' : String(t.detail || ''),
      }));
    }
  } catch (_) { jnTasks = []; }
}

function saveTasksToStorage() {
  try {
    localStorage.setItem(TASKS_STORAGE_KEY, JSON.stringify(jnTasks.slice(0, 50)));
  } catch (_) {}
}

function taskLabelFor(method, url) {
  const clean = String(url || '').split('?')[0];
  if (TASK_LABELS[clean]) return TASK_LABELS[clean];
  return method + ' ' + clean;
}

let tasksLiveTimer = null;

function stopTasksLiveTimerIfIdle() {
  if (!jnTasks.some(t => t.status === 'running') && tasksLiveTimer) {
    clearInterval(tasksLiveTimer);
    tasksLiveTimer = null;
  }
}

async function pollTasksLiveProgress() {
  const running = jnTasks.filter(t => t.status === 'running');
  if (running.length === 0) {
    stopTasksLiveTimerIfIdle();
    return;
  }
  let serverTasks = {};
  if (typeof isAuthenticated !== 'undefined' && isAuthenticated) {
    try {
      const r = await fetch('/api/tasks/progress', { cache: 'no-store' });
      if (r.ok) {
        const d = await r.json();
        serverTasks = (d && d.tasks) || {};
      }
    } catch (_) {}
  }
  const now = Date.now();
  running.forEach(t => {
    const tp = t.url ? serverTasks[t.url] : null;
    if (tp && tp.running) {
      t.realProgress = true;
      t.progress = Math.max(t.progress || 0, Math.min(99, Number(tp.percent) || 0));
      if (tp.stage) t.phase = tp.stage;
      if (t.url === '/api/apps/packages/install') {
        const wrap = document.getElementById('pkg-progress-wrap');
        const bar = document.getElementById('pkg-progress-bar');
        const pct = document.getElementById('pkg-progress-pct');
        const txt = document.getElementById('pkg-progress-txt');
        if (wrap && wrap.style.display !== 'none') {
          if (bar) bar.style.width = t.progress + '%';
          if (pct) pct.innerText = t.progress + '%';
          if (txt && tp.stage) txt.innerText = tp.stage;
        }
      } else if (t.url === '/api/firmware/online/download') {
        const wrap = document.getElementById('fw-online-prog-wrap');
        const bar = document.getElementById('fw-online-prog-bar');
        const pct = document.getElementById('fw-online-prog-pct');
        const txt = document.getElementById('fw-online-prog-txt');
        if (wrap && wrap.style.display !== 'none') {
          if (bar) bar.style.width = t.progress + '%';
          if (pct) pct.innerText = t.progress + '%';
          if (txt && tp.stage) txt.innerText = tp.stage;
        }
      }
    } else if (!t.realProgress) {
      const sec = Math.max(0, (now - (t.startedAt || now)) / 1000);
      t.progress = Math.min(92, Math.max(5, Math.round(92 * (1 - Math.exp(-sec / 5)))));
    }
  });
  updateTasksBadge();
  renderTasksModalIfOpen();
  syncTaskLockOverlay();
}

function ensureTasksLiveTimer() {
  if (tasksLiveTimer) return;
  tasksLiveTimer = setInterval(pollTasksLiveProgress, 700);
}

function taskUpdate(id, pct, phase, isReal = true) {
  const t = jnTasks.find(x => x.id === id);
  if (!t || t.status !== 'running') return;
  if (typeof pct === 'number' && !isNaN(pct)) {
    t.progress = Math.max(t.progress || 0, Math.min(99, Math.round(pct)));
  }
  if (phase) t.phase = String(phase);
  if (isReal) t.realProgress = true;
  updateTasksBadge();
  renderTasksModalIfOpen();
  syncTaskLockOverlay();
}

function taskStart(method, url) {
  const clean = String(url || '').split('?')[0];
  if (TASKS_IGNORE.has(clean)) return null;
  const id = 't_' + Date.now() + '_' + (++jnTaskSeq);
  jnTasks.unshift({
    id,
    url: clean,
    label: taskLabelFor(method, clean),
    status: 'running',
    startedAt: Date.now(),
    endedAt: 0,
    progress: 5,
    realProgress: false,
    phase: 'Ejecutando...',
    detail: 'Ejecutando...',
  });
  if (jnTasks.length > 50) jnTasks.length = 50;
  saveTasksToStorage();
  ensureTasksLiveTimer();
  updateTasksBadge();
  renderTasksModalIfOpen();
  syncTaskLockOverlay();
  return id;
}

function taskEnd(id, status, detail) {
  const t = jnTasks.find(x => x.id === id);
  if (!t || t.status !== 'running') return;
  t.status = status === 'ok' ? 'ok' : 'err';
  t.endedAt = Date.now();
  if (t.status === 'ok') t.progress = 100;
  t.detail = String(detail || (t.status === 'ok' ? 'Completado' : 'Error')).slice(0, 240);
  saveTasksToStorage();
  stopTasksLiveTimerIfIdle();
  updateTasksBadge();
  renderTasksModalIfOpen();
  syncTaskLockOverlay();
}

// ---------------------------------------------------------------- PXE / IPXE
async function loadPXE() {
  try {
    const r = await req('/api/pxe');
    const c = (r && r.config) || {};
    const en = document.getElementById('pxe-enabled');
    const idir = document.getElementById('pxe-iso-dir');
    const ifc = document.getElementById('pxe-iface');
    const smb = document.getElementById('pxe-win-smb');
    const tag = document.getElementById('pxe-status-tag');
    const ibtn = document.getElementById('btn-pxe-install');
    const burl = document.getElementById('pxe-boot-url');
    const wbtn = document.getElementById('btn-pxe-wimboot');
    const wstat = document.getElementById('pxe-win-status');
    if (en) en.checked = !!c.enabled;
    if (idir) idir.value = c.isoDir || '/data';
    if (ifc) {
      const ifaces = ((r && r.ifaces) || []).filter(i => i && i.iface && i.iface !== 'lo');
      const opts = ['<option value="">Todas (auto)</option>'];
      const seen = new Set(['']);
      ifaces.forEach(i => {
        seen.add(i.iface);
        const ips = (i.addrs || []).map(a => String(a).split('/')[0]).filter(a => a && !a.includes(':')).join(', ');
        opts.push(`<option value="${esc(i.iface)}">${esc(i.iface)}${ips ? ' (' + esc(ips) + ')' : ''}</option>`);
      });
      if (c.iface && !seen.has(c.iface)) {
        opts.push(`<option value="${esc(c.iface)}">${esc(c.iface)}</option>`);
      }
      ifc.innerHTML = opts.join('');
      ifc.value = c.iface || '';
    }
    if (smb) smb.value = c.winSmbShare || '';
    if (tag) {
      tag.className = 'status-tag ' + (r.active ? 'status-green' : (c.enabled ? 'status-yellow' : ''));
      tag.innerText = r.active ? 'ACTIVO (PROXY-DHCP)' : (r.installed ? 'DETENIDO' : 'SIN INSTALAR');
    }
    if (ibtn) ibtn.style.display = r.installed ? 'none' : 'inline-flex';
    if (burl) burl.innerText = r.bootURL ? ('Menú iPXE: ' + r.bootURL) : '';
    if (wbtn) wbtn.innerText = r.wimbootInstalled ? '✓ Actualizar wimboot' : '⬆ Subir wimboot';
    if (wstat) {
      if (c.winSmbShare) {
        wstat.style.display = 'inline-block';
        if (r.wimbootInstalled && r.winFilesReady) {
          wstat.className = 'status-tag status-green';
          wstat.innerText = 'Windows wimboot listo';
        } else {
          wstat.className = 'status-tag status-yellow';
          const lacks = [];
          if (!r.wimbootInstalled) lacks.push('binario wimboot');
          if (!r.winFilesReady && Array.isArray(r.winFilesMissing) && r.winFilesMissing.length) {
            lacks.push(r.winFilesMissing.join(', '));
          }
          wstat.innerText = 'Falta: ' + (lacks.join(' + ') || 'archivos Windows');
        }
      } else if (r.wimbootInstalled) {
        wstat.style.display = 'inline-block';
        wstat.className = 'status-tag status-green';
        wstat.innerText = 'wimboot listo';
      } else {
        wstat.style.display = 'none';
      }
    }
    setSubtabDot('dot-net-pxe', r.active ? 'on' : '');

    const isos = (r && r.isos) || [];
    const pxeBase = String(r.bootURL || '').replace(/\/pxe\/boot\.ipxe$/, '') || (r.lanIP ? ('http://' + String(r.lanIP)) : '');
    const tb = document.querySelector('#table-pxe-isos tbody');
    if (tb) {
      tb.innerHTML = isos.length
        ? isos.map(x => `<tr>
            <td><b>${esc(x.name)}</b></td>
            <td>${formatBytes(Number(x.sizeBytes || 0))}</td>
            <td><code>${esc(pxeBase)}${esc(x.urlPath || '')}</code></td>
            <td><button type="button" class="wb-btn danger" style="padding:2px 8px; font-size:11px;" data-act="pxe-del" data-name="${esc(x.name)}">Eliminar</button></td>
          </tr>`).join('')
        : '<tr><td colspan="4" style="color:var(--text-dim);">No hay archivos .iso en la carpeta configurada</td></tr>';
    }
  } catch (e) { toast(e.message, 'err'); }
}

let pxeUploading = false;

function uploadPXEISO(inp) {
  const file = inp && inp.files && inp.files[0];
  if (!file) return;
  if (pxeUploading) {
    inp.value = '';
    toast('Ya hay una subida PXE en curso', 'warn');
    return;
  }
  if (!file.name.toLowerCase().endsWith('.iso')) {
    inp.value = '';
    toast('Solo se permiten archivos con extensión .iso', 'err');
    return;
  }
  pxeUploading = true;
  const isoDir = (document.getElementById('pxe-iso-dir')?.value || '').trim();
  const wrap = document.getElementById('pxe-upload-wrap');
  const txt = document.getElementById('pxe-upload-txt');
  const bar = document.getElementById('pxe-upload-bar');
  if (wrap) wrap.style.display = 'block';
  if (txt) txt.innerText = `Subiendo ${file.name} (0%)...`;
  if (bar) bar.style.width = '0%';

  const fd = new FormData();
  if (isoDir) fd.append('dir', isoDir);
  fd.append('file', file);

  const tid = typeof taskStart === 'function' ? taskStart('POST', '/api/pxe/upload') : 0;
  const xhr = new XMLHttpRequest();
  xhr.open('POST', '/api/pxe/upload', true);
  xhr.withCredentials = true;
  xhr.setRequestHeader('X-JN', '1');
  xhr.upload.onprogress = ev => {
    if (!ev.lengthComputable) return;
    const pct = Math.min(99, Math.round((ev.loaded * 100) / ev.total));
    if (bar) bar.style.width = pct + '%';
    if (txt) txt.innerText = `Subiendo ${file.name} (${formatBytes(ev.loaded)} / ${formatBytes(ev.total)}) — ${pct}%`;
    if (tid) taskUpdate(tid, pct, `${formatBytes(ev.loaded)} / ${formatBytes(ev.total)}`);
  };
  const cleanup = () => {
    pxeUploading = false;
    inp.value = '';
    if (wrap) wrap.style.display = 'none';
  };
  xhr.onload = async () => {
    cleanup();
    let resp = {};
    try { resp = JSON.parse(xhr.responseText || '{}'); } catch (_) {}
    if (xhr.status === 401) {
      if (tid) taskEnd(tid, 'err', 'Sesión expirada');
      clearSessionState();
      showModal('modal-login');
      return;
    }
    if (xhr.status >= 200 && xhr.status < 300) {
      if (tid) taskEnd(tid, 'ok', file.name);
      toast('Imagen ISO subida: ' + file.name, 'ok');
      await loadPXE();
      if (isoDir) {
        const idir = document.getElementById('pxe-iso-dir');
        if (idir && idir.value !== isoDir) {
          idir.value = isoDir;
          toast('Carpeta modificada: pulsa "Guardar y aplicar PXE" para actualizar el menú iPXE', 'warn');
        }
      }
    } else {
      const msg = resp.error || ('Error HTTP ' + xhr.status);
      if (tid) taskEnd(tid, 'err', msg);
      toast(msg, 'err');
    }
  };
  xhr.onerror = () => {
    cleanup();
    if (tid) taskEnd(tid, 'err', 'Error de red');
    toast('Error de red subiendo ISO', 'err');
  };
  xhr.onabort = () => {
    cleanup();
    if (tid) taskEnd(tid, 'err', 'Subida cancelada');
  };
  xhr.ontimeout = () => {
    cleanup();
    if (tid) taskEnd(tid, 'err', 'Tiempo de espera agotado');
    toast('Tiempo de espera agotado subiendo ISO', 'err');
  };
  xhr.send(fd);
}

async function uploadPXEWimboot(inp) {
  const file = inp && inp.files && inp.files[0];
  if (!file) return;
  if (file.size > 4 * 1024 * 1024) {
    inp.value = '';
    toast('El binario wimboot no puede superar los 4 MiB', 'err');
    return;
  }
  const btn = document.getElementById('btn-pxe-wimboot');
  if (btn) btn.disabled = true;
  const fd = new FormData();
  fd.append('file', file);
  try {
    await req('/api/pxe/wimboot/upload', { method: 'POST', body: fd });
    toast('Binario wimboot instalado correctamente', 'ok');
    loadPXE();
  } catch (e) {
    toast(e.message, 'err');
  } finally {
    if (btn) btn.disabled = false;
    inp.value = '';
  }
}

async function deletePXEISO(name) {
  if (!name) return;
  const ok = await uiConfirm('Eliminar ISO PXE', `¿Eliminar permanentemente "${name}" de la carpeta de ISOs?`, true);
  if (!ok) return;
  try {
    await req('/api/pxe/delete', { method: 'POST', body: JSON.stringify({ name }) });
    toast('ISO eliminada: ' + name, 'ok');
    loadPXE();
  } catch (e) { toast(e.message, 'err'); }
}

async function installPXE() {
  try {
    await req('/api/pxe/install', { method: 'POST', body: '{}' });
    toast('Componentes PXE (dnsmasq + iPXE) instalados', 'ok');
    loadPXE();
  } catch (e) { toast(e.message, 'err'); }
}

async function savePXE(e) {
  e.preventDefault();
  try {
    await req('/api/pxe/config', {
      method: 'POST',
      body: JSON.stringify({
        enabled: !!document.getElementById('pxe-enabled')?.checked,
        isoDir: (document.getElementById('pxe-iso-dir')?.value || '').trim(),
        iface: (document.getElementById('pxe-iface')?.value || '').trim(),
        winSmbShare: (document.getElementById('pxe-win-smb')?.value || '').trim(),
      }),
    });
    toast('Configuración PXE / iPXE aplicada', 'ok');
    loadPXE();
  } catch (e) { toast(e.message, 'err'); }
}

function updateTasksBadge() {
  const badge = document.getElementById('tasks-badge');
  if (!badge) return;
  const running = jnTasks.filter(t => t.status === 'running');
  if (running.length > 0) {
    badge.style.display = 'inline-block';
    badge.style.background = 'var(--accent)';
    badge.style.color = '#fff';
    badge.innerText = running.length === 1 && (running[0].progress || 0) > 0
      ? (Math.round(running[0].progress) + '%')
      : String(running.length);
  } else {
    badge.style.display = 'none';
  }
}

function formatTaskTime(ts) {
  if (!ts) return '-';
  const d = new Date(ts);
  return d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' });
}

function formatTaskDur(t) {
  const ms = (t.endedAt || Date.now()) - (t.startedAt || Date.now());
  if (ms < 1000) return Math.max(1, ms) + ' ms';
  return (ms / 1000).toFixed(1) + ' s';
}

function renderTasksModal() {
  const runBox = document.getElementById('tasks-running-list');
  const tbody = document.querySelector('#table-tasks-history tbody');
  if (!runBox || !tbody) return;
  const running = jnTasks.filter(t => t.status === 'running');
  const done = jnTasks.filter(t => t.status !== 'running');
  if (running.length === 0) {
    runBox.innerHTML = '<div style="color:var(--text-dim);">Sin tareas en ejecución</div>';
  } else {
    runBox.innerHTML = running.map(t => {
      const pct = Math.max(0, Math.min(100, Math.round(t.progress || 0)));
      return `<div class="task-running-card">
        <div class="task-running-top">
          <span><b>${esc(t.label)}</b> <span style="color:var(--text-dim); font-size:11px;">(${esc(formatTaskTime(t.startedAt))} · ${esc(formatTaskDur(t))})</span></span>
          <div style="display:flex; align-items:center; gap:8px;">
            <span class="task-pct">${pct}%</span>
            <span class="status-tag status-yellow">EN CURSO</span>
          </div>
        </div>
        <div class="task-running-meta"><span>${esc(t.phase || 'Ejecutando...')}</span></div>
        <div class="task-pbar"><div class="task-pbar-fill" style="width:${pct}%"></div></div>
      </div>`;
    }).join('');
  }
  if (done.length === 0) {
    tbody.innerHTML = '<tr><td colspan="5" style="color:var(--text-dim);">Sin historial de tareas</td></tr>';
  } else {
    tbody.innerHTML = done.map(t => {
      const cls = t.status === 'ok' ? 'status-green' : 'status-red';
      const lbl = t.status === 'ok' ? 'COMPLETADA' : 'FALLIDA';
      return `<tr>
        <td>${esc(formatTaskTime(t.startedAt))}</td>
        <td><b>${esc(t.label)}</b></td>
        <td><span class="status-tag ${cls}">${lbl}</span></td>
        <td>${esc(formatTaskDur(t))}</td>
        <td style="max-width:260px; word-break:break-word;">${esc(t.detail)}</td>
      </tr>`;
    }).join('');
  }
}

function renderTasksModalIfOpen() {
  const m = document.getElementById('modal-tasks');
  if (m && m.classList.contains('open')) renderTasksModal();
}

function openTasksModal() {
  renderTasksModal();
  showModal('modal-tasks');
}

function clearTaskHistory() {
  jnTasks = jnTasks.filter(t => t.status === 'running');
  saveTasksToStorage();
  updateTasksBadge();
  renderTasksModal();
}


function toggleLCDCustomInputs() {
  const chk = document.getElementById('lcd-scr-custom');
  const grp = document.getElementById('lcd-custom-group');
  if (grp) grp.style.display = (chk && chk.checked) ? 'block' : 'none';
}


async function showLCDScreen(screen) {
  try {
    const payload = { screen };
    if (screen === 'custom') {
      payload.customLine1 = (document.getElementById('lcd-custom-1')?.value || '').slice(0, 16);
      payload.customLine2 = (document.getElementById('lcd-custom-2')?.value || '').slice(0, 16);
    }
    const r = await req('/api/lcd/show', { method: 'POST', body: JSON.stringify(payload) });
    if (r && r.lcd) {
      const c1 = document.getElementById('lcd-cfg-preview-1');
      const c2 = document.getElementById('lcd-cfg-preview-2');
      if (c1) c1.innerText = (r.lcd.line1 || '').padEnd(16, ' ');
      if (c2) c2.innerText = (r.lcd.line2 || '').padEnd(16, ' ');
    }
    toast('Pantalla mostrada en el LCD', 'ok');
  } catch (err) { toast(err.message, 'err'); }
}


function togglePowerSchedAction() {
  const act = document.getElementById('ps-action')?.value || 'poweroff';
  const isReboot = act === 'reboot';
  const lbl = document.getElementById('ps-shut-label');
  if (lbl) lbl.innerText = isReboot ? 'Hora de Reinicio:' : 'Hora de Apagado:';
  const wChk = document.getElementById('ps-wake-chk-grp');
  const wTim = document.getElementById('ps-wake-time-grp');
  if (wChk) wChk.style.display = isReboot ? 'none' : '';
  if (wTim) wTim.style.display = isReboot ? 'none' : '';
}


// ---------------------------------------------------------------- JECONAS SYNC
let driveEnabledState = false;

function downloadDriveWinClient() { window.location.href = '/api/apps/drive/client/windows'; }

async function loadDrive() {
  try {
    const d = await req('/api/apps/drive');
    driveEnabledState = !!d.enabled;
    const tag = document.getElementById('drv-status-tag');
    const btn = document.getElementById('btn-drv-toggle');
    if (tag) {
      tag.className = 'status-tag ' + (driveEnabledState ? 'status-green' : '');
      tag.innerText = driveEnabledState ? 'ACTIVO' : 'DESACTIVADO';
    }
    if (btn) {
      btn.innerText = driveEnabledState ? 'Desactivar JecoNAS Sync' : 'Activar JecoNAS Sync';
      btn.className = driveEnabledState ? 'wb-btn danger' : 'wb-btn primary';
    }
    const drvBody = document.getElementById('drv-body-wrap');
    if (drvBody) drvBody.style.display = driveEnabledState ? 'block' : 'none';
    const drvNote = document.getElementById('drv-disabled-note');
    if (drvNote) drvNote.style.display = driveEnabledState ? 'none' : 'block';
    setSubtabDot('dot-app-drive', driveEnabledState ? 'on' : '');
    const dlBtn = document.getElementById('btn-drv-win-dl');
    if (dlBtn) {
      const wc = d.winClient || {};
      dlBtn.style.display = wc.available ? 'inline-flex' : 'none';
      if (wc.available) {
        dlBtn.title = `${wc.filename || 'JecoNAS-Sync-Setup.exe'} (${formatBytes(wc.size || 0)}) · SHA-256: ${wc.sha256 || ''}`;
      }
    }
    const fp = document.getElementById('drv-fingerprint');
    if (fp) fp.innerText = d.fingerprint || 'No disponible';

    const flds = d.folders || [];
    const fBody = document.querySelector('#table-drv-folders tbody');
    if (fBody) {
      fBody.innerHTML = flds.length ? flds.map(f => `<tr>
        <td><b>${esc(f.name)}</b></td>
        <td><code>${esc(f.path)}</code></td>
        <td><span class="status-tag ${f.readOnly ? 'status-yellow' : 'status-green'}">${f.readOnly ? 'Solo lectura' : 'RW'}</span></td>
        <td>${Number(f.maxVersions || 0) > 0 ? (Number(f.maxVersions) + ' vers.') : 'Off'}</td>
        <td style="font-size:10px; color:var(--text-dim);">${esc((f.excludes || []).join(', ') || '-')}</td>
        <td><button type="button" class="wb-btn" data-act="drv-fld-ver" data-id="${esc(f.id)}">Versiones</button> <button type="button" class="wb-btn danger" data-act="drv-fld-del" data-id="${esc(f.id)}">Quitar</button></td>
      </tr>`).join('') : '<tr><td colspan="6" style="color:var(--text-dim);">Sin carpetas configuradas</td></tr>';
    }
    const locSel = document.getElementById('drv-peer-loc');
    if (locSel) {
      const prev = locSel.value;
      locSel.innerHTML = flds.length ? flds.map(f => `<option value="${esc(f.id)}">${esc(f.name)} (${esc(f.path)})</option>`).join('') : '<option value="">(Añade una carpeta arriba)</option>';
      if (prev) locSel.value = prev;
    }
    const pBody = document.querySelector('#table-drv-peers tbody');
    if (pBody) {
      const peers = d.peers || [];
      pBody.innerHTML = peers.length ? peers.map(p => `<tr>
        <td><b>${esc(p.name)}</b></td>
        <td><code>${esc(p.remoteURL)}</code> (${esc(p.remoteFolderName || p.remoteFolderID)})</td>
        <td>${esc(p.mode)} / ${Number(p.intervalMin || 15)}m</td>
        <td>${esc(p.lastRun || 'Nunca')}</td>
        <td>${esc(p.lastStatus || 'Pendiente')}</td>
        <td>
          <button type="button" class="wb-btn" data-act="drv-peer-run" data-id="${esc(p.id)}">Sincronizar</button>
          <button type="button" class="wb-btn danger" data-act="drv-peer-del" data-id="${esc(p.id)}">Quitar</button>
        </td>
      </tr>`).join('') : '<tr><td colspan="6" style="color:var(--text-dim);">Sin tareas JecoNAS Mirror NAS ↔ NAS</td></tr>';
    }

    const dBody = document.querySelector('#table-drv-devices tbody');
    if (dBody) {
      const devs = d.devices || [];
      dBody.innerHTML = devs.length ? devs.map(v => `<tr>
        <td><b>${esc(v.name)}</b></td>
        <td><code>${esc(v.lastIP || '-')}</code></td>
        <td>${esc(v.lastSeen || 'Nunca')}</td>
        <td>${esc(v.createdAt || '-')}</td>
        <td><button type="button" class="wb-btn danger" data-act="drv-dev-rev" data-id="${esc(v.id)}">Revocar</button></td>
      </tr>`).join('') : '<tr><td colspan="5" style="color:var(--text-dim);">Sin dispositivos vinculados</td></tr>';
    }

    const eBody = document.querySelector('#table-drv-events tbody');
    if (eBody) {
      const evs = (d.events || []).slice(0, 30);
      eBody.innerHTML = evs.length ? evs.map(ev => {
        const cls = ev.action === 'upload' ? 'status-green' : (ev.action === 'delete' ? 'status-red' : 'status-yellow');
        return `<tr>
          <td>${esc(ev.time)}</td>
          <td>${esc(ev.device)}</td>
          <td>${esc(ev.folder)}</td>
          <td><span class="status-tag ${cls}">${esc(ev.action)}</span></td>
          <td style="word-break:break-all;"><code>${esc(ev.path)}</code></td>
          <td>${ev.size ? formatBytes(ev.size) : '-'}</td>
        </tr>`;
      }).join('') : '<tr><td colspan="6" style="color:var(--text-dim);">Sin actividad todavía</td></tr>';
    }
  } catch (e) { notifyLoaderError(e); }
}

async function toggleDrive() {
  try {
    await req('/api/apps/drive/toggle', { method: 'POST', body: JSON.stringify({ enabled: !driveEnabledState }) });
    toast(driveEnabledState ? 'JecoNAS Sync desactivado' : 'JecoNAS Sync activado', 'ok');
    loadDrive();
  } catch (e) { toast(e.message, 'err'); }
}

function addExcludePreset(inputId, items) {
  const el = document.getElementById(inputId);
  if (!el) return;
  const cur = el.value.split(/[,;\n]+/).map(s => s.trim()).filter(Boolean);
  items.split(',').map(s => s.trim()).forEach(it => { if (it && !cur.includes(it)) cur.push(it); });
  el.value = cur.join(', ');
}

async function saveDriveFolder(e) {
  e.preventDefault();
  const name = document.getElementById('drv-fld-name').value.trim();
  const path = document.getElementById('drv-fld-path').value.trim();
  const readOnly = document.getElementById('drv-fld-ro').checked;
  const maxVersions = parseInt(document.getElementById('drv-fld-ver')?.value || '0', 10) || 0;
  const exclRaw = document.getElementById('drv-fld-excl')?.value || '';
  const excludes = exclRaw.split(/[,;\n]+/).map(s => s.trim()).filter(Boolean);
  try {
    await req('/api/apps/drive/folder/save', { method: 'POST', body: JSON.stringify({ name, path, readOnly, maxVersions, excludes }) });
    document.getElementById('drv-fld-name').value = '';
    document.getElementById('drv-fld-path').value = '';
    document.getElementById('drv-fld-ro').checked = false;
    if (document.getElementById('drv-fld-excl')) document.getElementById('drv-fld-excl').value = '';
    toast('Carpeta añadida a JecoNAS Sync', 'ok');
    loadDrive();
  } catch (err) { toast(err.message, 'err'); }
}

let driveRemotePeerFolders = [];
async function testDrivePeer() {
  try {
    const r = await req('/api/apps/drive/peer/test', { method: 'POST', body: JSON.stringify({
      remoteURL: document.getElementById('drv-peer-url').value.trim(),
      token: document.getElementById('drv-peer-tok').value.trim(),
      fingerprint: document.getElementById('drv-peer-fp').value.trim(),
    })});
    if (r.fingerprint) {
      document.getElementById('drv-peer-fp').value = r.fingerprint;
    }
    if (r.fingerprintOnly) {
      toast('Huella TLS SHA-256 detectada. Verifica que coincide con el NAS remoto y pulsa "Probar" de nuevo para conectar.', 'warn');
      return;
    }
    driveRemotePeerFolders = r.folders || [];
    const sel = document.getElementById('drv-peer-rem');
    if (sel) {
      sel.innerHTML = driveRemotePeerFolders.length
        ? driveRemotePeerFolders.map(f => `<option value="${esc(f.id)}">${esc(f.name)} (${esc(f.path)})</option>`).join('')
        : '<option value="">(Sin carpetas en el NAS remoto)</option>';
    }
    toast('Conectado a ' + (r.hostname || 'NAS remoto') + ' (' + driveRemotePeerFolders.length + ' carpetas)', 'ok');
  } catch (err) { toast(err.message, 'err'); }
}

async function saveDrivePeer(e) {
  e.preventDefault();
  const remID = document.getElementById('drv-peer-rem').value;
  const rf = driveRemotePeerFolders.find(x => x.id === remID);
  const excludes = (document.getElementById('drv-peer-excl')?.value || '').split(/[,;\n]+/).map(s => s.trim()).filter(Boolean);
  try {
    await req('/api/apps/drive/peer/save', { method: 'POST', body: JSON.stringify({
      name: document.getElementById('drv-peer-name').value.trim(),
      remoteURL: document.getElementById('drv-peer-url').value.trim(),
      token: document.getElementById('drv-peer-tok').value.trim(),
      fingerprint: document.getElementById('drv-peer-fp').value.trim(),
      localFolderID: document.getElementById('drv-peer-loc').value,
      remoteFolderID: remID,
      remoteFolderName: rf ? rf.name : remID,
      mode: document.getElementById('drv-peer-mode').value,
      intervalMin: parseInt(document.getElementById('drv-peer-int').value, 10) || 15,
      excludes,
    })});
    document.getElementById('drv-peer-name').value = '';
    document.getElementById('drv-peer-tok').value = '';
    toast('Tarea JecoNAS Mirror NAS ↔ NAS guardada', 'ok');
    loadDrive();
  } catch (err) { toast(err.message, 'err'); }
}

async function runDrivePeer(id) {
  try {
    await req('/api/apps/drive/peer/run', { method: 'POST', body: JSON.stringify({ id }) });
    toast('Sincronización NAS ↔ NAS iniciada', 'ok');
    setTimeout(loadDrive, 2000);
  } catch (err) { toast(err.message, 'err'); }
}

async function deleteDrivePeer(id) {
  const ok = await uiConfirm('Eliminar JecoNAS Mirror', '¿Eliminar esta tarea de sincronización NAS ↔ NAS?', true);
  if (!ok) return;
  try {
    await req('/api/apps/drive/peer/delete', { method: 'POST', body: JSON.stringify({ id }) });
    toast('Tarea JecoNAS Mirror eliminada', 'ok');
    loadDrive();
  } catch (err) { toast(err.message, 'err'); }
}

async function deleteDriveFolder(id) {
  const ok = await uiConfirm('Quitar carpeta', '¿Dejar de sincronizar esta carpeta? (No se borrará ningún archivo del NAS)', false);
  if (!ok) return;
  try {
    await req('/api/apps/drive/folder/delete', { method: 'POST', body: JSON.stringify({ id }) });
    toast('Carpeta quitada de JecoNAS Sync', 'ok');
    loadDrive();
  } catch (err) { toast(err.message, 'err'); }
}

async function createDriveDevice(e) {
  e.preventDefault();
  const name = document.getElementById('drv-dev-name').value.trim();
  try {
    const r = await req('/api/apps/drive/device/create', { method: 'POST', body: JSON.stringify({ name }) });
    document.getElementById('drv-dev-name').value = '';
    const box = document.getElementById('drv-new-token-box');
    const val = document.getElementById('drv-new-token-val');
    if (box && val && r.token) {
      val.innerText = r.token;
      box.style.display = 'block';
    }
    toast('Dispositivo vinculado. Copia el token ahora.', 'ok');
    loadDrive();
  } catch (err) { toast(err.message, 'err'); }
}

function copyDriveToken() {
  const val = document.getElementById('drv-new-token-val')?.innerText || '';
  if (val && navigator.clipboard) {
    navigator.clipboard.writeText(val).then(() => toast('Token copiado al portapapeles', 'ok'));
  }
}

async function revokeDriveDevice(id) {
  const ok = await uiConfirm('Revocar dispositivo', '¿Revocar el acceso de este PC a JecoNAS Sync?', true);
  if (!ok) return;
  try {
    await req('/api/apps/drive/device/revoke', { method: 'POST', body: JSON.stringify({ id }) });
    toast('Acceso revocado', 'ok');
    loadDrive();
  } catch (err) { toast(err.message, 'err'); }
}


document.addEventListener('click', e => {
  const b = e.target.closest('button[data-act^="drv-"]');
  if (!b) return;
  const act = b.dataset.act, id = b.dataset.id || '';
  if (act === 'drv-fld-del') deleteDriveFolder(id);
  else if (act === 'drv-fld-ver') openDriveVersions(id);
  else if (act === 'drv-ver-rest') restoreDriveVersion(b.dataset.fid || '', b.dataset.ver || '');
  else if (act === 'drv-ver-del') deleteDriveVersion(b.dataset.fid || '', b.dataset.ver || '');
  else if (act === 'drv-peer-run') runDrivePeer(id);
  else if (act === 'drv-peer-del') deleteDrivePeer(id);
  else if (act === 'drv-dev-rev') revokeDriveDevice(id);
});


// ---------------------------------------------------------------- MANTENIMIENTO SMART / SCRUB
async function loadMaintenance() {
  try {
    const r = await req('/api/storage/maintenance');
    const c = r.config || {};
    const se = document.getElementById('maint-smart-en'); if (se) se.checked = !!c.smartEnabled;
    const sd = document.getElementById('maint-smart-day'); if (sd) sd.value = String(c.smartDay ?? 0);
    const sh = document.getElementById('maint-smart-hour'); if (sh) sh.value = c.smartHour || '03:00';
    const sm = document.getElementById('maint-smart-mode'); if (sm) sm.value = c.smartMode || 'short';
    const ss = document.getElementById('maint-smart-standby'); if (ss) ss.checked = c.smartSkipStandby !== false;
    const sl = document.getElementById('maint-smart-last');
    if (sl) sl.innerText = c.lastSmartRun ? ('Último SMART: ' + c.lastSmartRun + ' — ' + (c.lastSmartSummary || '')) : 'Último SMART: Nunca';

    const ce = document.getElementById('maint-scrub-en'); if (ce) ce.checked = !!c.scrubEnabled;
    const cd = document.getElementById('maint-scrub-day'); if (cd) cd.value = String(c.scrubDayOfMonth || 1);
    const ch = document.getElementById('maint-scrub-hour'); if (ch) ch.value = c.scrubHour || '04:00';
    const cm = document.getElementById('maint-scrub-mount'); if (cm) cm.value = c.scrubMount || '';
    const cl = document.getElementById('maint-scrub-last');
    if (cl) cl.innerText = c.lastScrubRun ? ('Último Scrub: ' + c.lastScrubRun + ' — ' + (c.lastScrubSummary || '')) : 'Último Scrub: Nunca';
    setSubtabDot('dot-stor-maint', (c.smartEnabled || c.scrubEnabled) ? 'on' : '');
    toggleMaintInputs();
  } catch (e) { notifyLoaderError(e); }
}

async function saveMaintenance(e) {
  e.preventDefault();
  try {
    await req('/api/storage/maintenance', { method: 'POST', body: JSON.stringify({
      smartEnabled: !!document.getElementById('maint-smart-en')?.checked,
      smartDay: parseInt(document.getElementById('maint-smart-day')?.value || '0', 10),
      smartHour: document.getElementById('maint-smart-hour')?.value || '03:00',
      smartMode: document.getElementById('maint-smart-mode')?.value || 'short',
      smartSkipStandby: !!document.getElementById('maint-smart-standby')?.checked,
      scrubEnabled: !!document.getElementById('maint-scrub-en')?.checked,
      scrubDayOfMonth: parseInt(document.getElementById('maint-scrub-day')?.value || '1', 10),
      scrubHour: document.getElementById('maint-scrub-hour')?.value || '04:00',
      scrubMount: document.getElementById('maint-scrub-mount')?.value.trim() || '',
    })});
    toast('Programación de mantenimiento guardada', 'ok');
    loadMaintenance();
  } catch (err) { toast(err.message, 'err'); }
}

async function runMaintenanceNow(task) {
  try {
    const r = await req('/api/storage/maintenance/run', { method: 'POST', body: JSON.stringify({ task }) });
    toast(r.message || 'Mantenimiento iniciado', 'ok');
    setTimeout(loadMaintenance, 3000);
  } catch (err) { toast(err.message, 'err'); }
}

// ---------------------------------------------------------------- RSYNC CONFIG + SESIONES ACTIVAS
async function loadRsyncConfig() {
  try {
    const r = await req('/api/shares/rsync');
    const c = r.config || {};
    const u = document.getElementById('rsync-user'); if (u) u.value = c.user || 'jeconas';
    const p = document.getElementById('rsync-pass'); if (p) { p.value = ''; p.placeholder = r.hasPassword ? '•••••••• (guardada)' : 'Nueva contraseña'; }
    const ra = document.getElementById('rsync-runas'); if (ra) ra.value = c.runAs || 'admin';
    const al = document.getElementById('rsync-allow'); if (al) al.value = c.allowHosts || '10.0.0.0/8 172.16.0.0/12 192.168.0.0/16 127.0.0.1';
  } catch (e) { notifyLoaderError(e); }
}

async function saveRsyncConfig(e) {
  e.preventDefault();
  try {
    await req('/api/shares/rsync', { method: 'POST', body: JSON.stringify({
      user: document.getElementById('rsync-user')?.value.trim() || 'jeconas',
      password: document.getElementById('rsync-pass')?.value || '',
      runAs: document.getElementById('rsync-runas')?.value || 'admin',
      allowHosts: document.getElementById('rsync-allow')?.value.trim() || '',
    })});
    toast('Configuración del servidor Rsync guardada', 'ok');
    loadRsyncConfig();
  } catch (err) { toast(err.message, 'err'); }
}

async function loadActiveSessions() {
  try {
    const r = await req('/api/sessions/active');
    const list = r.sessions || [];
    const tb = document.querySelector('#table-active-sessions tbody');
    if (!tb) return;
    tb.innerHTML = list.length ? list.map(s => `<tr>
      <td><span class="status-tag status-green">${esc(s.proto)}</span></td>
      <td><b>${esc(s.user)}</b></td>
      <td><code>${esc(s.client)}</code></td>
      <td>${esc(s.detail)}</td>
      <td>${esc(s.since)}</td>
    </tr>`).join('') : '<tr><td colspan="5" style="color:var(--text-dim);">Sin conexiones activas</td></tr>';
  } catch (e) { notifyLoaderError(e); }
}

// ---------------------------------------------------------------- JECO DLNA
function toggleDLNAInputs() {
  const en = !!document.getElementById('dlna-enabled')?.checked;
  const wrap = document.getElementById('dlna-cfg-wrap');
  if (wrap) wrap.style.display = en ? 'block' : 'none';
}

async function loadDLNA() {
  try {
    const r = await req('/api/apps/dlna');
    const c = r.config || {};
    const en = document.getElementById('dlna-enabled'); if (en) en.checked = !!c.enabled;
    const nm = document.getElementById('dlna-name'); if (nm) nm.value = c.friendlyName || 'JecoNAS Media';
    const pt = document.getElementById('dlna-port'); if (pt) pt.value = c.port || 8200;
    const fl = document.getElementById('dlna-folders'); if (fl) fl.value = (c.folders || []).join(', ');
    const tag = document.getElementById('dlna-status-tag');
    if (tag) {
      tag.className = 'status-tag ' + (r.running ? 'status-green' : '');
      tag.innerText = r.running ? ('ACTIVO (:' + (c.port || 8200) + ')') : 'DESACTIVADO';
    }
    setSubtabDot('dot-app-dlna', r.running ? 'on' : (c.enabled ? 'warn' : ''));
    toggleDLNAInputs();
  } catch (e) { notifyLoaderError(e); }
}

async function saveDLNA(e) {
  e.preventDefault();
  const enabled = !!document.getElementById('dlna-enabled')?.checked;
  const friendlyName = (document.getElementById('dlna-name')?.value || '').trim() || 'JecoNAS Media';
  const port = parseInt(document.getElementById('dlna-port')?.value || '8200', 10);
  if (enabled && (!friendlyName || isNaN(port) || port < 1024 || port > 65535)) {
    return toast('Revisa el nombre visible y puerto HTTP (1024–65535) de JecoNAS DLNA', 'err');
  }
  const folders = (document.getElementById('dlna-folders')?.value || '').split(/[,;\n]+/).map(s => s.trim()).filter(Boolean);
  try {
    await req('/api/apps/dlna', { method: 'POST', body: JSON.stringify({ enabled, friendlyName, port, folders }) });
    toast('Configuración JecoNAS DLNA guardada', 'ok');
    loadDLNA();
  } catch (err) { toast(err.message, 'err'); }
}

// ---------------------------------------------------------------- VERSIONES JECONAS SYNC
let activeDriveVerFolder = '';
async function openDriveVersions(folderID) {
  activeDriveVerFolder = folderID;
  showModal('modal-drv-versions');
  const tb = document.querySelector('#table-drv-versions tbody');
  if (tb) tb.innerHTML = '<tr><td colspan="5" style="color:var(--text-dim);">Cargando versiones...</td></tr>';
  try {
    const r = await req('/api/apps/drive/versions?folder=' + encodeURIComponent(folderID));
    const title = document.getElementById('drv-ver-title');
    if (title && r.folder) title.innerText = '🗂️ Versiones anteriores — ' + r.folder.name;
    const vers = r.versions || [];
    if (tb) {
      tb.innerHTML = vers.length ? vers.map(v => `<tr>
        <td><code>${esc(v.origRel)}</code></td>
        <td>${esc(v.version)}</td>
        <td>${esc(v.modTime)}</td>
        <td>${formatBytes(v.size)}</td>
        <td>
          <button type="button" class="wb-btn primary" data-act="drv-ver-rest" data-fid="${esc(folderID)}" data-ver="${esc(v.verRel)}">Restaurar</button>
          <button type="button" class="wb-btn danger" data-act="drv-ver-del" data-fid="${esc(folderID)}" data-ver="${esc(v.verRel)}">Borrar</button>
        </td>
      </tr>`).join('') : '<tr><td colspan="5" style="color:var(--text-dim);">No hay versiones archivadas</td></tr>';
    }
  } catch (err) { toast(err.message, 'err'); }
}

async function restoreDriveVersion(folderID, verRel) {
  const ok = await uiConfirm('Restaurar versión', '¿Restaurar esta versión anterior del archivo? (La versión actual también se archivará antes)', false);
  if (!ok) return;
  try {
    const r = await req('/api/apps/drive/versions/restore', { method: 'POST', body: JSON.stringify({ folderID, verRel }) });
    toast('Archivo restaurado: ' + (r.restored || ''), 'ok');
    openDriveVersions(folderID);
  } catch (err) { toast(err.message, 'err'); }
}

async function deleteDriveVersion(folderID, verRel) {
  const ok = await uiConfirm('Eliminar versión', '¿Eliminar permanentemente esta copia archivada?', true);
  if (!ok) return;
  try {
    await req('/api/apps/drive/versions/delete', { method: 'POST', body: JSON.stringify({ folderID, verRel }) });
    toast('Versión eliminada', 'ok');
    openDriveVersions(folderID);
  } catch (err) { toast(err.message, 'err'); }
}

// ---------------------------------------------------------------- CERTIFICADO CA LOCAL HTTPS
function downloadCACert() {
  window.location.href = '/api/system/ca.crt';
}

async function regenLocalCert() {
  const ok = await uiConfirm('Regenerar certificado HTTPS', '¿Regenerar el certificado del servidor firmado por la CA local con las IPs actuales del NAS?', false);
  if (!ok) return;
  try {
    await req('/api/system/cert/regen', { method: 'POST', body: '{}' });
    toast('Certificado HTTPS regenerado y activo al instante', 'ok');
  } catch (err) { toast(err.message, 'err'); }
}

async function loadChangelog() {
  const box = document.getElementById('changelog-list');
  const badge = document.getElementById('chg-current-badge');
  try {
    const r = await req('/api/changelog');
    if (badge && r.current) badge.innerText = 'v' + r.current + (currentArch === 'amd64' ? '+amd64' : '+armhf');
    const rels = r.releases || [];
    if (!box) return;
    if (!rels.length) {
      box.innerHTML = '<div style="color:var(--text-dim); font-size:11px;">Sin entradas en el changelog</div>';
      return;
    }
    const typeStyle = {
      major: 'background:rgba(56,189,248,0.16); color:var(--accent-text); border-color:var(--accent);',
      minor: 'status-green',
      patch: 'status-yellow',
    };
    const renderRel = (rel, open) => {
      const tp = (rel.type || 'patch').toLowerCase();
      const cls = tp === 'minor' ? 'status-green' : (tp === 'patch' ? 'status-yellow' : '');
      const st = tp === 'major' ? `style="${typeStyle.major}"` : '';
      const plats = Array.isArray(rel.platforms) && rel.platforms.length ? rel.platforms : ['rn104'];
      const platTags = plats.map(p => p === 'amd64'
        ? '<span class="status-tag" style="background:rgba(16,185,129,0.14); color:#34d399; border-color:rgba(52,211,153,0.4);">x86-64</span>'
        : '<span class="status-tag" style="background:rgba(148,163,184,0.14); color:#cbd5e1; border-color:rgba(148,163,184,0.35);">RN104</span>'
      ).join('');
      const eq = (rel.legacyVersion && rel.legacyVersion !== rel.version)
        ? `<span style="color:var(--text-dim); font-size:10px; font-weight:normal;">(antes ${esc(rel.legacyVersion)})</span>` : '';
      const items = (rel.changes || []).map(c => `<li style="margin:3px 0;">${esc(c)}</li>`).join('');
      const head = `<div style="display:flex; gap:8px; align-items:center; flex-wrap:wrap; flex:1;">
        <b style="font-family:var(--font-mono); color:var(--text-bright);">v${esc(rel.version)}</b>
        <span class="status-tag ${cls}" ${st}>${esc(tp.toUpperCase())}</span>
        ${platTags}
        ${eq}
        <span style="color:var(--text-main);">${esc(rel.title)}</span>
        <span style="margin-left:auto; color:var(--text-dim); font-family:var(--font-mono); font-size:10px;">${esc(rel.date)}</span>
      </div>`;
      return `<details ${open ? 'open' : ''} style="background:var(--bg-subpanel); border:1px solid var(--border); border-radius:4px; padding:8px 10px;">
        <summary style="cursor:pointer; display:flex; align-items:center; gap:8px; list-style:none;">${head}</summary>
        <ul style="margin:8px 0 2px 18px; font-size:11px; color:var(--text-dim); line-height:1.5;">${items}</ul>
      </details>`;
    };
    const prevHtml = rels.length > 1
      ? `<details style="background:var(--bg-panel); border:1px dashed var(--border); border-radius:4px; padding:8px 10px;">
          <summary style="cursor:pointer; color:var(--text-dim); font-size:11px; font-weight:600; user-select:none;">Ver versiones anteriores (${rels.length - 1})</summary>
          <div style="display:flex; flex-direction:column; gap:8px; margin-top:8px;">${rels.slice(1).map(rel => renderRel(rel, false)).join('')}</div>
        </details>`
      : '';
    box.innerHTML = renderRel(rels[0], true) + prevHtml;
  } catch (e) {
    if (box) box.innerHTML = `<div style="color:var(--danger); font-size:11px;">Error cargando changelog: ${esc(e.message)}</div>`;
  }
}


// ---------------------------------------------------------------- ASISTENTE DE CONFIGURACIÓN INICIAL
let wizStateData = null;
let wizCurrentStep = 1;
let wizFirstBootMode = false;
let wizCompletedRedirectUrl = '';

async function openSetupWizard(firstBoot = false) {
  wizFirstBootMode = !!firstBoot;
  wizCompletedRedirectUrl = '';
  try {
    wizStateData = await req('/api/wizard/state');
  } catch (err) {
    toast('No se pudo cargar el asistente: ' + err.message, 'err');
    if (firstBoot) openAdminPassModal(true);
    return;
  }
  const s = wizStateData || {};
  const sys = s.system || {};
  const net = s.network || {};
  const stor = s.storage || {};
  const al = (s.alerts && s.alerts.config) ? s.alerts.config : {};

  // Estado inicial Paso 1
  const fbBanner = document.getElementById('wiz-firstboot-banner');
  if (fbBanner) fbBanner.style.display = wizFirstBootMode ? 'block' : 'none';
  const passReq = !!(s.mustChange && !s.mock);
  const passHdr = document.getElementById('wiz-pass-hdr');
  const passHint = document.getElementById('wiz-pass-hint');
  const curAdmUser = s.user || 'admin';
  const wizUserEl = document.getElementById('wiz-admin-user');
  if (wizUserEl) wizUserEl.value = curAdmUser;
  if (passHdr) passHdr.innerText = passReq ? `SEGURIDAD — CAMBIO OBLIGATORIO DE CONTRASEÑA (${curAdmUser})` : `SEGURIDAD — USUARIO Y CONTRASEÑA DE ADMINISTRADOR (${curAdmUser})`;
  if (passHint) passHint.innerHTML = passReq
    ? 'La clave por defecto es <code>password</code>. Puedes cambiar el usuario administrador y debes definir una contraseña nueva (mín. 8 caracteres; también aplica a SSH/Samba).'
    : 'Puedes cambiar el nombre de usuario o dejar la contraseña vacía para conservar tu clave actual.';
  ['wiz-old-pass', 'wiz-new-pass', 'wiz-new-pass2'].forEach(id => {
    const el = document.getElementById(id);
    if (el) el.value = '';
  });
  const showChk = document.getElementById('wiz-show-pass');
  if (showChk) showChk.checked = false;
  wizTogglePass(false);

  const hostEl = document.getElementById('wiz-hostname');
  if (hostEl) hostEl.value = s.hostname || 'jeconas';

  const tzSel = document.getElementById('wiz-timezone');
  if (tzSel) {
    const tzs = Array.isArray(sys.timezones) && sys.timezones.length ? sys.timezones : ['UTC', 'Europe/Madrid'];
    tzSel.innerHTML = tzs.map(z => `<option value="${esc(z)}">${esc(z)}</option>`).join('');
    let chosenTZ = sys.timezone || 'Europe/Madrid';
    if (wizFirstBootMode) {
      try {
        const brTZ = Intl.DateTimeFormat().resolvedOptions().timeZone;
        if (brTZ && tzs.includes(brTZ)) chosenTZ = brTZ;
      } catch (_) {}
    }
    tzSel.value = tzs.includes(chosenTZ) ? chosenTZ : tzs[0];
  }
  const ntpEl = document.getElementById('wiz-ntp');
  if (ntpEl) ntpEl.checked = sys.ntp !== false;
  const ntpSrv = document.getElementById('wiz-ntp-servers');
  if (ntpSrv) ntpSrv.value = sys.ntpServers || '0.es.pool.ntp.org 1.es.pool.ntp.org';
  const ntpWrap = document.getElementById('wiz-ntp-servers-wrap');
  if (ntpWrap) ntpWrap.style.display = (ntpEl && ntpEl.checked) ? 'block' : 'none';

  // Estado inicial Paso 2 (Red)
  const lockedBanner = document.getElementById('wiz-net-locked-banner');
  if (lockedBanner) lockedBanner.style.display = net.lockedByAdvancedNet ? 'block' : 'none';
  const netInfo = document.getElementById('wiz-net-info');
  if (netInfo) {
    netInfo.innerText = `Interfaz detectada: ${net.defaultIface || '-'}  ·  IP actual: ${net.currentIP || 'sin IPv4'}  ·  Gateway: ${net.currentGateway || '-'}`;
  }
  const ifSel = document.getElementById('wiz-net-iface');
  if (ifSel) {
    const phys = Array.isArray(net.physIfaces) && net.physIfaces.length ? net.physIfaces : (net.defaultIface ? [net.defaultIface] : ['eth0']);
    ifSel.innerHTML = phys.map(n => `<option value="${esc(n)}">${esc(n)}</option>`).join('');
    if (net.defaultIface) ifSel.value = net.defaultIface;
  }
  document.getElementById('wiz-net-ip').value = net.currentIP || '';
  document.getElementById('wiz-net-mask').value = net.currentNetmask || '255.255.255.0';
  document.getElementById('wiz-net-gw').value = net.currentGateway || '';
  const dnsList = Array.isArray(net.dns) ? net.dns : [];
  document.getElementById('wiz-net-dns1').value = dnsList[0] || net.currentGateway || '1.1.1.1';
  document.getElementById('wiz-net-dns2').value = dnsList[1] || '8.8.8.8';
  wizSelectNetMode('keep');

  // Estado inicial Paso 3 (Almacenamiento)
  const vols = Array.isArray(stor.volumes) ? stor.volumes : [];
  const free = Array.isArray(stor.free) ? stor.free : [];
  const unmounted = vols.filter(v => !v.mounted);
  const exBanner = document.getElementById('wiz-stor-existing-banner');
  if (exBanner) {
    if (vols.length > 0) {
      const desc = vols.map(v => `${v.mount || v.label || v.dev} (${formatBytes(v.size)})${v.mounted ? ' [montado]' : ' [sin montar]'}`).join(' · ');
      exBanner.innerHTML = `✅ Detectado almacenamiento previo: <b>${esc(desc)}</b>. No se borrará ningún dato.`;
      exBanner.style.display = 'block';
    } else {
      exBanner.style.display = 'none';
    }
  }
  const mountCard = document.getElementById('wiz-stor-card-mount');
  const mountSel = document.getElementById('wiz-stor-mount-sel');
  if (mountCard && mountSel) {
    if (unmounted.length > 0) {
      mountCard.style.display = 'flex';
      mountSel.innerHTML = unmounted.map(v => `<option value="${esc(v.uuid || v.dev)}">${esc(v.label || v.dev)} (${formatBytes(v.size)})</option>`).join('');
    } else {
      mountCard.style.display = 'none';
      mountSel.innerHTML = '';
    }
  }
  const diskBox = document.getElementById('wiz-stor-disks');
  if (diskBox) {
    if (free.length === 0) {
      diskBox.innerHTML = '<div style="color:var(--warning); font-size:11px;">No hay discos ni espacio libre disponible en este momento. Conserva la opción superior y añádelos luego desde Almacenamiento.</div>';
    } else {
      diskBox.innerHTML = free.map(f => {
        const lbl = f.prep
          ? `<b>/dev/${esc(f.disk)} → partición /dev/${esc(f.part)}</b> — ${esc(f.model || 'SATA')} (${formatBytes(f.size)} libres en disco de sistema)`
          : `<b>/dev/${esc(f.name)}</b> — ${esc(f.model || 'SATA')} (${formatBytes(f.size)})`;
        return `<label class="form-check" style="margin:4px 0;"><input type="checkbox" class="wiz-disk-chk" value="${esc(f.name)}" checked onchange="wizUpdateRaidOptions()"> ${lbl}</label>`;
      }).join('');
    }
  }
  document.getElementById('wiz-stor-name').value = 'data';
  document.getElementById('wiz-stor-confirm').value = '';
  document.getElementById('wiz-stor-mount-name').value = 'data';
  wizSelectStorMode('skip');
  wizUpdateRaidOptions();

  // Estado inicial Paso 4 (Alertas)
  document.getElementById('wiz-alerts-skip').checked = false;
  document.getElementById('wiz-al-smart').checked = al.onSmart !== false;
  document.getElementById('wiz-al-raid').checked = al.onRaid !== false;
  document.getElementById('wiz-al-ups').checked = al.onUps !== false;
  document.getElementById('wiz-al-temp').value = al.maxTempC || 55;
  document.getElementById('wiz-al-smtp-en').checked = !!al.enabled;
  document.getElementById('wiz-al-host').value = al.host || '';
  document.getElementById('wiz-al-port').value = al.port || 587;
  document.getElementById('wiz-al-sec').value = al.security || 'starttls';
  document.getElementById('wiz-al-user').value = al.user || '';
  document.getElementById('wiz-al-pass').value = '';
  document.getElementById('wiz-al-from').value = al.from || '';
  document.getElementById('wiz-al-to').value = al.to || '';
  document.getElementById('wiz-al-tg-en').checked = !!al.tgEnabled;
  document.getElementById('wiz-al-tg-token').value = '';
  document.getElementById('wiz-al-tg-chat').value = al.tgChatId || '';
  document.getElementById('wiz-al-disc-en').checked = !!al.discordEnabled;
  document.getElementById('wiz-al-disc-url').value = '';
  document.getElementById('wiz-al-ntfy-en').checked = !!al.ntfyEnabled;
  document.getElementById('wiz-al-ntfy-url').value = al.ntfyUrl || '';
  wizRenderAlerts();

  // Botones cierre / resultado limpio
  const closeBtn = document.getElementById('wiz-close-btn');
  const cancelBtn = document.getElementById('wiz-btn-cancel');
  if (closeBtn) closeBtn.style.display = wizFirstBootMode ? 'none' : '';
  if (cancelBtn) cancelBtn.style.display = wizFirstBootMode ? 'none' : 'inline-flex';
  const errBox = document.getElementById('wiz-error-box');
  const resBox = document.getElementById('wiz-result-box');
  if (errBox) errBox.style.display = 'none';
  if (resBox) { resBox.style.display = 'none'; resBox.innerHTML = ''; }
  document.getElementById('wiz-btn-finish').style.display = 'none';

  wizGoStep(1);
  showModal('modal-setup-wizard');
}

function closeSetupWizard() {
  if ((wizFirstBootMode || mustChangePassword) && (!wizStateData || !wizStateData.mock)) return;
  closeModal('modal-setup-wizard');
}

function wizTogglePass(show) {
  const t = show ? 'text' : 'password';
  ['wiz-old-pass', 'wiz-new-pass', 'wiz-new-pass2'].forEach(id => {
    const el = document.getElementById(id);
    if (el) el.type = t;
  });
  const w2 = document.getElementById('wiz-new-pass2-wrap');
  if (w2) w2.style.display = show ? 'none' : 'block';
  wizCheckPassMatch();
}

function wizCheckPassMatch() {
  const show = !!document.getElementById('wiz-show-pass')?.checked;
  const mm = document.getElementById('wiz-pass-mismatch');
  if (show) { if (mm) mm.style.display = 'none'; return true; }
  const p1 = document.getElementById('wiz-new-pass')?.value || '';
  const p2 = document.getElementById('wiz-new-pass2')?.value || '';
  const bad = p2.length > 0 && p1 !== p2;
  if (mm) mm.style.display = bad ? 'block' : 'none';
  return p1 === p2;
}

function wizSelectNetMode(mode) {
  document.querySelectorAll('input[name="wiz-net-mode"]').forEach(r => { r.checked = (r.value === mode); });
  wizRenderNetwork();
}

function wizRenderNetwork() {
  const mode = document.querySelector('input[name="wiz-net-mode"]:checked')?.value || 'keep';
  ['keep', 'dhcp', 'static'].forEach(m => {
    document.getElementById('wiz-net-card-' + m)?.classList.toggle('selected', m === mode);
  });
  document.getElementById('wiz-net-iface-wrap').style.display = mode === 'keep' ? 'none' : 'block';
  document.getElementById('wiz-net-static-fields').style.display = mode === 'static' ? 'block' : 'none';
}

function wizSelectStorMode(mode) {
  document.querySelectorAll('input[name="wiz-stor-mode"]').forEach(r => { r.checked = (r.value === mode); });
  wizRenderStorage();
}

function wizRenderStorage() {
  const mode = document.querySelector('input[name="wiz-stor-mode"]:checked')?.value || 'skip';
  ['skip', 'mount', 'create'].forEach(m => {
    document.getElementById('wiz-stor-card-' + m)?.classList.toggle('selected', m === mode);
  });
  document.getElementById('wiz-stor-mount-wrap').style.display = mode === 'mount' ? 'block' : 'none';
  document.getElementById('wiz-stor-create-wrap').style.display = mode === 'create' ? 'block' : 'none';
}

function wizUpdateRaidOptions() {
  const n = document.querySelectorAll('.wiz-disk-chk:checked').length;
  const sel = document.getElementById('wiz-stor-level');
  if (!sel) return;
  const prev = sel.value;
  const opts = [];
  if (n <= 1) {
    opts.push({ v: 'single', l: 'Single (1 disco, Btrfs directo sin RAID)' });
    opts.push({ v: 'jbod', l: 'JBOD (suma capacidad, Btrfs)' });
  } else {
    opts.push({ v: 'jbod', l: 'JBOD (suma capacidad total de los ' + n + ' discos)' });
    if (n >= 2) {
      opts.push({ v: 'raid1', l: 'RAID 1 (espejo tolerante a 1 fallo)' });
      opts.push({ v: 'raid0', l: 'RAID 0 (máximo rendimiento y suma, sin tolerancia)' });
    }
    if (n >= 3) opts.push({ v: 'raid5', l: 'RAID 5 (paridad distribuida, tolera 1 fallo)' });
    if (n >= 4) {
      opts.push({ v: 'raid6', l: 'RAID 6 (doble paridad, tolera 2 fallos)' });
      opts.push({ v: 'raid10', l: 'RAID 10 (espejos + striping, alta velocidad)' });
    }
  }
  sel.innerHTML = opts.map(o => `<option value="${esc(o.v)}">${esc(o.l)}</option>`).join('');
  if (opts.some(o => o.v === prev)) sel.value = prev;
  else if (n >= 2) sel.value = 'raid1';

  const helpMap = {
    single: 'Usa exactamente 1 disco o partición libre en Btrfs sin redundancia.',
    jbod: 'Suma toda la capacidad de todos los discos elegidos, aunque sean de distinto tamaño (sin tolerancia a fallos de disco).',
    raid1: 'Duplica los datos entre discos: si falla 1 disco, tus archivos siguen a salvo.',
    raid0: 'Combina velocidad y capacidad total; si falla 1 disco se pierde el volumen.',
    raid5: 'Equilibrio entre capacidad y seguridad (n-1 discos útiles, tolera 1 fallo).',
    raid6: 'Máxima seguridad con 4+ discos (n-2 discos útiles, tolera 2 fallos simultáneos).',
    raid10: 'Alto rendimiento y seguridad combinados con 4+ discos.'
  };
  const hEl = document.getElementById('wiz-stor-level-help');
  if (hEl) hEl.innerText = helpMap[sel.value] || '';
}

function wizRenderAlerts() {
  const skip = !!document.getElementById('wiz-alerts-skip')?.checked;
  const wrap = document.getElementById('wiz-alerts-cfg-wrap');
  if (wrap) wrap.style.display = skip ? 'none' : 'block';
  document.getElementById('wiz-al-smtp-wrap').style.display = document.getElementById('wiz-al-smtp-en')?.checked ? 'block' : 'none';
  document.getElementById('wiz-al-tg-wrap').style.display = document.getElementById('wiz-al-tg-en')?.checked ? 'flex' : 'none';
  document.getElementById('wiz-al-disc-wrap').style.display = document.getElementById('wiz-al-disc-en')?.checked ? 'block' : 'none';
  document.getElementById('wiz-al-ntfy-wrap').style.display = document.getElementById('wiz-al-ntfy-en')?.checked ? 'block' : 'none';
}

function wizSkipAlerts() {
  const chk = document.getElementById('wiz-alerts-skip');
  if (chk) chk.checked = true;
  wizRenderAlerts();
  wizGoStep(5);
}

function wizGoStep(step) {
  wizCurrentStep = step;
  for (let i = 1; i <= 5; i++) {
    const pan = document.getElementById('wiz-step-' + i);
    const pill = document.getElementById('wiz-pill-' + i);
    if (pan) pan.style.display = i === step ? 'block' : 'none';
    if (pill) {
      pill.classList.remove('active', 'done');
      if (i < step) pill.classList.add('done');
      else if (i === step) pill.classList.add('active');
    }
  }
  const doneMode = document.getElementById('wiz-btn-finish')?.style.display !== 'none';
  document.getElementById('wiz-btn-prev').style.display = (!doneMode && step > 1) ? 'inline-flex' : 'none';
  document.getElementById('wiz-btn-skip-alerts').style.display = (!doneMode && step === 4) ? 'inline-flex' : 'none';
  document.getElementById('wiz-btn-next').style.display = (!doneMode && step < 5) ? 'inline-flex' : 'none';
  document.getElementById('wiz-btn-apply').style.display = (!doneMode && step === 5) ? 'inline-flex' : 'none';
  if (step === 5) wizRenderSummary();
}

function wizValidateStep(step) {
  if (step === 1) {
    const passReq = !!(wizStateData && wizStateData.mustChange && !wizStateData.mock);
    const curUser = (wizStateData && wizStateData.user) ? wizStateData.user : 'admin';
    const targetUser = (document.getElementById('wiz-admin-user')?.value || curUser).trim();
    const userChanged = targetUser !== curUser;
    if (!/^[a-z][a-z0-9_-]{1,31}$/.test(targetUser) || targetUser === 'root') {
      toast('Usuario inválido (2-32 minúsculas, números, _ o -, empezando por letra; distinto de root)', 'warn');
      return false;
    }
    const oldP = document.getElementById('wiz-old-pass').value;
    const newP = document.getElementById('wiz-new-pass').value;
    const newP2 = document.getElementById('wiz-new-pass2').value;
    const show = !!document.getElementById('wiz-show-pass')?.checked;
    if (passReq && !newP) { toast('Debes introducir una nueva contraseña (mínimo 8 caracteres)', 'warn'); return false; }
    if (newP || userChanged) {
      if (!oldP) { toast('Introduce la contraseña actual para autorizar el cambio de credenciales', 'warn'); return false; }
    }
    if (newP) {
      if (newP.length < 8) { toast('La nueva contraseña debe tener al menos 8 caracteres', 'warn'); return false; }
      if (newP === 'password') { toast('No puedes reutilizar la contraseña por defecto "password"', 'warn'); return false; }
      if (!show && newP !== newP2) { document.getElementById('wiz-pass-mismatch').style.display = 'block'; toast('Las contraseñas nuevas no coinciden', 'err'); return false; }
    }
    const hn = document.getElementById('wiz-hostname').value.trim();
    if (!/^[a-zA-Z0-9][a-zA-Z0-9-]{0,31}$/.test(hn)) {
      toast('Hostname inválido (solo letras, números y guiones)', 'warn');
      return false;
    }
  } else if (step === 2) {
    const mode = document.querySelector('input[name="wiz-net-mode"]:checked')?.value || 'keep';
    if (mode === 'static') {
      const ip = document.getElementById('wiz-net-ip').value.trim();
      const mask = document.getElementById('wiz-net-mask').value.trim();
      if (!/^\d{1,3}(\.\d{1,3}){3}$/.test(ip) || !/^\d{1,3}(\.\d{1,3}){3}$/.test(mask)) {
        toast('Indica una IPv4 y máscara válidas (ej. 192.168.1.50 / 255.255.255.0)', 'warn');
        return false;
      }
    }
  } else if (step === 3) {
    const mode = document.querySelector('input[name="wiz-stor-mode"]:checked')?.value || 'skip';
    if (mode === 'create') {
      const devs = Array.from(document.querySelectorAll('.wiz-disk-chk:checked'));
      if (devs.length === 0) { toast('Selecciona al menos un disco libre o elige "Conservar / Configurar más tarde"', 'warn'); return false; }
      const vname = document.getElementById('wiz-stor-name').value.trim();
      const vconf = document.getElementById('wiz-stor-confirm').value.trim();
      if (!/^[a-zA-Z][a-zA-Z0-9_-]{0,23}$/.test(vname)) { toast('Nombre de volumen inválido (usa letras/números, ej: data)', 'warn'); return false; }
      if (vconf !== vname) { toast('Escribe "' + vname + '" en Confirmación para autorizar el formateo', 'warn'); return false; }
    } else if (mode === 'mount') {
      const mn = document.getElementById('wiz-stor-mount-name').value.trim();
      if (!/^[a-zA-Z][a-zA-Z0-9_-]{0,23}$/.test(mn)) { toast('Nombre de punto de montaje inválido', 'warn'); return false; }
    }
  }
  return true;
}

function wizNextStep() {
  if (!wizValidateStep(wizCurrentStep)) return;
  if (wizCurrentStep < 5) wizGoStep(wizCurrentStep + 1);
}

function wizPrevStep() {
  if (wizCurrentStep > 1) wizGoStep(wizCurrentStep - 1);
}

function wizCollectPayload() {
  const newP = document.getElementById('wiz-new-pass').value;
  const oldP = document.getElementById('wiz-old-pass').value;
  const netMode = document.querySelector('input[name="wiz-net-mode"]:checked')?.value || 'keep';
  const dns = [document.getElementById('wiz-net-dns1').value.trim(), document.getElementById('wiz-net-dns2').value.trim()].filter(Boolean);
  const storMode = document.querySelector('input[name="wiz-stor-mode"]:checked')?.value || 'skip';
  const devs = Array.from(document.querySelectorAll('.wiz-disk-chk:checked')).map(c => c.value);
  const alSkip = !!document.getElementById('wiz-alerts-skip').checked;

  const payload = {
    system: {
      hostname: document.getElementById('wiz-hostname').value.trim(),
      timezone: document.getElementById('wiz-timezone').value,
      ntp: !!document.getElementById('wiz-ntp').checked,
      ntpServers: document.getElementById('wiz-ntp-servers').value.trim()
    },
    network: {
      mode: netMode,
      iface: document.getElementById('wiz-net-iface').value,
      address: document.getElementById('wiz-net-ip').value.trim(),
      netmask: document.getElementById('wiz-net-mask').value.trim(),
      gateway: document.getElementById('wiz-net-gw').value.trim(),
      dns
    },
    storage: {
      mode: storMode,
      name: storMode === 'mount' ? document.getElementById('wiz-stor-mount-name').value.trim() : document.getElementById('wiz-stor-name').value.trim(),
      level: document.getElementById('wiz-stor-level').value,
      devices: devs,
      confirm: document.getElementById('wiz-stor-confirm').value.trim(),
      existingDev: document.getElementById('wiz-stor-mount-sel').value
    },
    alerts: {
      skip: alSkip,
      config: {
        enabled: !!document.getElementById('wiz-al-smtp-en').checked,
        host: document.getElementById('wiz-al-host').value.trim(),
        port: Number(document.getElementById('wiz-al-port').value || 587),
        security: document.getElementById('wiz-al-sec').value,
        user: document.getElementById('wiz-al-user').value.trim(),
        password: document.getElementById('wiz-al-pass').value,
        from: document.getElementById('wiz-al-from').value.trim(),
        to: document.getElementById('wiz-al-to').value.trim(),
        onSmart: !!document.getElementById('wiz-al-smart').checked,
        onRaid: !!document.getElementById('wiz-al-raid').checked,
        onUps: !!document.getElementById('wiz-al-ups').checked,
        maxTempC: Number(document.getElementById('wiz-al-temp').value || 55),
        tgEnabled: !!document.getElementById('wiz-al-tg-en').checked,
        tgBotToken: document.getElementById('wiz-al-tg-token').value.trim(),
        tgChatId: document.getElementById('wiz-al-tg-chat').value.trim(),
        discordEnabled: !!document.getElementById('wiz-al-disc-en').checked,
        discordWebhook: document.getElementById('wiz-al-disc-url').value.trim(),
        ntfyEnabled: !!document.getElementById('wiz-al-ntfy-en').checked,
        ntfyUrl: document.getElementById('wiz-al-ntfy-url').value.trim()
      }
    }
  };
  const curUser = (wizStateData && wizStateData.user) ? wizStateData.user : 'admin';
  const targetUser = (document.getElementById('wiz-admin-user')?.value || curUser).trim();
  if (newP || (targetUser && targetUser !== curUser)) {
    payload.password = { user: targetUser, old: oldP, new: newP };
  }
  return payload;
}

function wizRenderSummary() {
  const p = wizCollectPayload();
  const netTxt = p.network.mode === 'keep'
    ? 'Conservar configuración de red actual'
    : (p.network.mode === 'dhcp' ? `DHCP automático en ${p.network.iface}` : `IP fija ${p.network.address}/${p.network.netmask} (${p.network.iface})`);
  const storTxt = p.storage.mode === 'skip'
    ? 'Conservar estado actual sin formatear discos'
    : (p.storage.mode === 'mount' ? `Montar volumen existente en /${p.storage.name}` : `Crear volumen /${p.storage.name} (${p.storage.level.toUpperCase()}) en: ${p.storage.devices.join(', ')}`);
  const alChannels = [];
  if (!p.alerts.skip) {
    if (p.alerts.config.enabled) alChannels.push('SMTP');
    if (p.alerts.config.tgEnabled) alChannels.push('Telegram');
    if (p.alerts.config.discordEnabled) alChannels.push('Discord');
    if (p.alerts.config.ntfyEnabled) alChannels.push('ntfy');
  }
  const alTxt = p.alerts.skip ? 'Omitidas (configurable más tarde)' : (alChannels.length ? 'Activas: ' + alChannels.join(', ') : 'Solo umbrales SMART/RAID/SAI guardados');

  document.getElementById('wiz-summary-box').innerHTML = `
    <div class="wizard-summary-item"><h4>1. Seguridad y Sistema</h4><div>Usuario admin: <code>${esc((p.password && p.password.user) || (wizStateData && wizStateData.user) || 'admin')}</code> · Clave: <b>${(p.password && p.password.new) ? 'Se actualizará ahora' : 'Sin cambios'}</b><br>Hostname: <code>${esc(p.system.hostname)}</code> · Zona: <code>${esc(p.system.timezone)}</code></div></div>
    <div class="wizard-summary-item"><h4>2. Red</h4><div>${esc(netTxt)}</div></div>
    <div class="wizard-summary-item"><h4>3. Almacenamiento</h4><div>${esc(storTxt)}</div></div>
    <div class="wizard-summary-item"><h4>4. Alertas</h4><div>${esc(alTxt)}</div></div>
  `;
}

async function wizApply() {
  const btn = document.getElementById('wiz-btn-apply');
  const errBox = document.getElementById('wiz-error-box');
  const resBox = document.getElementById('wiz-result-box');
  errBox.style.display = 'none';
  btn.disabled = true;
  btn.innerText = 'Aplicando...';
  try {
    const payload = wizCollectPayload();
    const res = await req('/api/wizard/apply', { method: 'POST', body: JSON.stringify(payload) });
    wizCompletedRedirectUrl = res.newUrl || '';
    const items = (res.steps || []).map(s => `<li>${esc(s)}</li>`).join('');
    let redirHTML = '';
    if (wizCompletedRedirectUrl && /^https?:\/\//i.test(wizCompletedRedirectUrl)) {
      redirHTML = `<div style="margin-top:8px; padding:8px; background:rgba(56,189,248,0.12); border:1px solid var(--accent); border-radius:4px;">🌐 La dirección IP está cambiando a <a href="${esc(wizCompletedRedirectUrl)}" style="color:var(--accent-text); font-weight:700;">${esc(wizCompletedRedirectUrl)}</a>. Pulsa <b>Entrar al panel</b> para abrir la nueva dirección.</div>`;
    }
    resBox.innerHTML = `<b style="color:var(--success);">✅ Configuración inicial aplicada correctamente</b><ul>${items}</ul>${redirHTML}`;
    resBox.style.display = 'block';
    document.getElementById('wiz-btn-prev').style.display = 'none';
    document.getElementById('wiz-btn-cancel').style.display = 'none';
    btn.style.display = 'none';
    const fin = document.getElementById('wiz-btn-finish');
    fin.style.display = 'inline-flex';
    const closeBtn = document.getElementById('wiz-close-btn');
    if (closeBtn) closeBtn.style.display = '';
    wizFirstBootMode = false;
    mustChangePassword = false;
  } catch (err) {
    errBox.innerText = '❌ ' + (err.message || 'Error aplicando configuración');
    errBox.style.display = 'block';
  } finally {
    btn.disabled = false;
    btn.innerText = 'Aplicar configuración';
  }
}

function wizFinishEnterPanel() {
  if (wizCompletedRedirectUrl) {
    location.href = wizCompletedRedirectUrl;
    return;
  }
  closeModal('modal-setup-wizard');
  checkSession();
}
// ---------------------------------------------------------------- MODO DESARROLLO (LOG EN ESCRITORIO)
let devModeActive = false;
let devFileHandle = null;
let devFileName = '';
let devFileNeedsResume = false;
let devLastServerSeq = 0;
let devLines = [];
let devPendingClient = [];
let devPendingFile = [];
let devSyncTimer = null;
let devFlushInFlight = false;
let devWriteChain = Promise.resolve();
let devInConsoleHook = false;
let devHooksInstalled = false;

const DEV_MAX_LINES = 800;
const DEV_SECRET_KEY_RE = /pass|pwd|secret|token|key|psk|webhook|old|new|auth|cookie|jnsid/i;

function devIsNoisyUrl(url) {
  if (!url) return false;
  return url.startsWith('/api/home') || url.startsWith('/api/topbar') ||
    url.startsWith('/api/processes') || url.startsWith('/api/tasks/progress') || url.startsWith('/api/devlog/');
}

function devRedactStr(s) {
  let out = String(s == null ? '' : s).replace(/[\r\n\t]+/g, ' ');
  out = out.replace(/("(?:password|passwd|pass|pwd|token|secret|webhook|priv|privatekey|psk|cookie|authorization|jnsid|smbpass|old|new|clientsecret|apikey)"\s*:\s*")([^"\\]|\\.)*"/gi, '$1[REDACTED]"');
  out = out.replace(/\bBearer\s+[A-Za-z0-9\-._~+/]+=*/gi, 'Bearer [REDACTED]');
  out = out.replace(/\b(password|passwd|pass|pwd|token|secret|webhook|psk|cookie|authorization|jnsid|smbpass)(\s*[=:]\s*)([^\s,&;"]+)/gi, '$1$2[REDACTED]');
  out = out.trim();
  if (out.length > 500) out = out.slice(0, 497) + '...';
  return out;
}

function devRedactObj(val, depth = 0) {
  if (depth > 5 || val == null) return val;
  if (typeof val === 'string') return devRedactStr(val);
  if (Array.isArray(val)) return val.slice(0, 40).map(v => devRedactObj(v, depth + 1));
  if (typeof val === 'object') {
    const out = {};
    for (const [k, v] of Object.entries(val)) {
      out[k] = DEV_SECRET_KEY_RE.test(k) ? '[REDACTED]' : devRedactObj(v, depth + 1);
    }
    return out;
  }
  return val;
}

function devRedactJsonBody(bodyStr) {
  if (!bodyStr) return '';
  try {
    const parsed = JSON.parse(bodyStr);
    return devRedactStr(JSON.stringify(devRedactObj(parsed)));
  } catch (_) {
    return devRedactStr(bodyStr);
  }
}

function devTimestamp() {
  const d = new Date();
  const p2 = n => String(n).padStart(2, '0');
  const p3 = n => String(n).padStart(3, '0');
  return `${d.getFullYear()}-${p2(d.getMonth() + 1)}-${p2(d.getDate())} ${p2(d.getHours())}:${p2(d.getMinutes())}:${p2(d.getSeconds())}.${p3(d.getMilliseconds())}`;
}

function devFileStamp() {
  const d = new Date();
  const p2 = n => String(n).padStart(2, '0');
  return `${d.getFullYear()}${p2(d.getMonth() + 1)}${p2(d.getDate())}-${p2(d.getHours())}${p2(d.getMinutes())}${p2(d.getSeconds())}`;
}

function devFormatLine(src, cat, level, ts, msg, detail) {
  const base = `${ts} [${src}/${cat}] [${level}] ${msg}`;
  return detail ? `${base} | ${detail}` : base;
}

function devPushLine(line, toFile = true) {
  devLines.push(line);
  if (devLines.length > DEV_MAX_LINES) devLines = devLines.slice(devLines.length - DEV_MAX_LINES);
  if (toFile && devFileHandle && !devFileNeedsResume) {
    devPendingFile.push(line);
    if (devPendingFile.length > DEV_MAX_LINES) devPendingFile = devPendingFile.slice(devPendingFile.length - DEV_MAX_LINES);
  }
}

function devRecord(level, cat, msg, detail = '', immediate = false) {
  if (!devModeActive) return;
  const ts = devTimestamp();
  const lvl = (level === 'ERROR' || level === 'WARN') ? level : 'INFO';
  const c = String(cat || 'APP').toUpperCase().replace(/[^A-Z0-9_-]/g, '').slice(0, 16) || 'APP';
  const m = devRedactStr(msg);
  const d = devRedactStr(detail);
  if (!m) return;
  devPendingClient.push({ ts, level: lvl, cat: c, msg: m, detail: d });
  if (devPendingClient.length > 200) devPendingClient = devPendingClient.slice(devPendingClient.length - 200);
  devPushLine(devFormatLine('CLI', c, lvl, ts, m, d), true);
  devRenderPreviews();
  if (immediate) devSyncTick(true);
}

// --- Persistencia de FileSystemFileHandle en IndexedDB ---
function devIdbOpen() {
  return new Promise((resolve, reject) => {
    if (typeof indexedDB === 'undefined') { reject(new Error('no indexedDB')); return; }
    const reqDB = indexedDB.open('jeconas-devlog', 1);
    reqDB.onupgradeneeded = () => {
      try { reqDB.result.createObjectStore('handles'); } catch (_) {}
    };
    reqDB.onsuccess = () => resolve(reqDB.result);
    reqDB.onerror = () => reject(reqDB.error || new Error('idb error'));
  });
}

async function devIdbSaveHandle(handle) {
  try {
    const db = await devIdbOpen();
    await new Promise((res, rej) => {
      const tx = db.transaction('handles', 'readwrite');
      tx.objectStore('handles').put(handle, 'desktopLog');
      tx.oncomplete = () => res();
      tx.onerror = () => rej(tx.error);
    });
    db.close();
  } catch (_) {}
}

async function devIdbLoadHandle() {
  try {
    const db = await devIdbOpen();
    const h = await new Promise((res, rej) => {
      const tx = db.transaction('handles', 'readonly');
      const r = tx.objectStore('handles').get('desktopLog');
      r.onsuccess = () => res(r.result || null);
      r.onerror = () => rej(r.error);
    });
    db.close();
    return h;
  } catch (_) { return null; }
}

async function devIdbClearHandle() {
  try {
    const db = await devIdbOpen();
    await new Promise((res) => {
      const tx = db.transaction('handles', 'readwrite');
      tx.objectStore('handles').delete('desktopLog');
      tx.oncomplete = () => res();
      tx.onerror = () => res();
    });
    db.close();
  } catch (_) {}
}

function devBuildHeaderBanner() {
  const host = (document.getElementById('top-host')?.innerText || 'jeconas').trim();
  const ver = (document.getElementById('top-version')?.innerText || '').trim();
  const plat = (typeof currentPlatform !== 'undefined' ? currentPlatform : '') || '';
  const ua = (typeof navigator !== 'undefined' && navigator.userAgent) ? navigator.userAgent : '';
  const url = (typeof location !== 'undefined' && location.href) ? location.href : '';
  const vp = (typeof window !== 'undefined' && window.innerWidth) ? `${window.innerWidth}x${window.innerHeight}` : '';
  return [
    '================================================================================',
    `JecoNAS OS - Log en Vivo de Modo Desarrollo (${devTimestamp()})`,
    `Host: ${host} | Panel: ${ver} | Plataforma: ${plat} | URL: ${url}`,
    `Navegador: ${ua} | Viewport: ${vp}`,
    '================================================================================'
  ].join('\n') + '\n';
}

function devAppendToFile(text) {
  if (!devFileHandle || !text) return Promise.resolve();
  const handle = devFileHandle;
  devWriteChain = devWriteChain.then(async () => {
    try {
      const file = await handle.getFile();
      const writable = await handle.createWritable({ keepExistingData: true });
      await writable.write({ type: 'write', position: file.size, data: text });
      await writable.close();
    } catch (err) {
      if (err && (err.name === 'NotAllowedError' || err.name === 'SecurityError')) {
        devFileNeedsResume = true;
        refreshDevModeUI();
      }
    }
  });
  return devWriteChain;
}

async function devPickDesktopFile(fromManualBtn = false) {
  if (typeof window === 'undefined' || typeof window.showSaveFilePicker !== 'function') {
    if (fromManualBtn) {
      toast("Tu navegador o conexión HTTP no soporta escritura directa al Escritorio. Usa 'Descargar log (.log)' o accede por HTTPS.", 'warn');
    }
    return false;
  }
  const hostRaw = (document.getElementById('top-host')?.innerText || 'jeconas').trim();
  const host = hostRaw.replace(/[^a-zA-Z0-9._-]+/g, '_').replace(/^_+|_+$/g, '') || 'jeconas';
  const suggestedName = `jeconas-dev-${host}-${devFileStamp()}.log`;
  try {
    const handle = await window.showSaveFilePicker({
      suggestedName,
      startIn: 'desktop',
      types: [{ description: 'Archivo de log JecoNAS', accept: { 'text/plain': ['.log', '.txt'] } }]
    });
    devFileHandle = handle;
    devFileName = handle.name || suggestedName;
    devFileNeedsResume = false;
    await devIdbSaveHandle(handle);

    const existing = devLines.length ? (devLines.join('\n') + '\n') : '';
    devPendingFile = [];
    await devAppendToFile(devBuildHeaderBanner() + existing);
    if (devModeActive) {
      devRecord('INFO', 'DEV', `Archivo en Escritorio enlazado: ${devFileName}`, '');
    }
    refreshDevModeUI();
    if (fromManualBtn) toast(`Guardando log en vivo en ${devFileName}`, 'ok');
    return true;
  } catch (err) {
    if (err && err.name === 'AbortError') return false;
    if (fromManualBtn) toast('No se pudo enlazar archivo en Escritorio: ' + (err?.message || err), 'warn');
    return false;
  }
}

async function devResumeDesktopFile() {
  if (!devFileHandle) {
    return devPickDesktopFile(true);
  }
  try {
    const perm = await devFileHandle.requestPermission({ mode: 'readwrite' });
    if (perm === 'granted') {
      devFileNeedsResume = false;
      const pending = devPendingFile.splice(0, devPendingFile.length);
      const header = `${devTimestamp()} [CLI/DEV] [INFO] Escritura en Escritorio reanudada (${devFileName})\n`;
      await devAppendToFile(header + (pending.length ? pending.join('\n') + '\n' : ''));
      refreshDevModeUI();
      toast('Escritura directa en Escritorio reanudada', 'ok');
    } else {
      toast('Permiso denegado para escribir en el archivo', 'warn');
    }
  } catch (err) {
    toast('No se pudo reanudar el archivo: ' + (err?.message || err), 'err');
  }
}

function devInstallGlobalHooks() {
  if (devHooksInstalled || typeof window === 'undefined') return;
  devHooksInstalled = true;

  window.addEventListener('error', (ev) => {
    if (!devModeActive) return;
    const loc = ev.filename ? `${ev.filename}:${ev.lineno || 0}:${ev.colno || 0}` : '';
    const stack = ev.error && ev.error.stack ? ev.error.stack : loc;
    devRecord('ERROR', 'JS', ev.message || 'Error JavaScript', stack, true);
  });

  window.addEventListener('unhandledrejection', (ev) => {
    if (!devModeActive) return;
    const reason = ev.reason;
    const msg = reason instanceof Error ? reason.message : String(reason || 'Promesa rechazada');
    const stack = reason instanceof Error && reason.stack ? reason.stack : '';
    devRecord('ERROR', 'PROMISE', msg, stack, true);
  });

  if (typeof console !== 'undefined') {
    const origErr = console.error ? console.error.bind(console) : null;
    const origWarn = console.warn ? console.warn.bind(console) : null;
    if (origErr) {
      console.error = function(...args) {
        if (devModeActive && !devInConsoleHook) {
          devInConsoleHook = true;
          try {
            const txt = args.map(a => a instanceof Error ? `${a.message} ${a.stack || ''}` : (typeof a === 'object' ? JSON.stringify(devRedactObj(a)) : String(a))).join(' ');
            devRecord('ERROR', 'CONSOLE', txt, '', true);
          } catch (_) {}
          devInConsoleHook = false;
        }
        return origErr(...args);
      };
    }
    if (origWarn) {
      console.warn = function(...args) {
        if (devModeActive && !devInConsoleHook) {
          devInConsoleHook = true;
          try {
            const txt = args.map(a => typeof a === 'object' ? JSON.stringify(devRedactObj(a)) : String(a)).join(' ');
            devRecord('WARN', 'CONSOLE', txt, '', false);
          } catch (_) {}
          devInConsoleHook = false;
        }
        return origWarn(...args);
      };
    }
  }

  if (typeof document !== 'undefined' && document.addEventListener) {
    document.addEventListener('click', (ev) => {
      if (!devModeActive || !ev.target || !ev.target.closest) return;
      const el = ev.target.closest('button, a, [data-act], .tab-btn, .subtab-btn');
      if (!el) return;
      if (el.id === 'btn-devmode' || el.id === 'btn-devmodal-resume' || el.id === 'btn-devmodal-pick') return;
      const tag = (el.tagName || '').toLowerCase();
      const id = el.id ? '#' + el.id : '';
      const act = el.dataset && el.dataset.act ? ` [${el.dataset.act}]` : '';
      const txt = (el.innerText || el.title || '').replace(/\s+/g, ' ').trim().slice(0, 48);
      devRecord('INFO', 'UI', `Click ${tag}${id}${act}`, txt ? `"${txt}"` : '');
    }, true);

    document.addEventListener('change', (ev) => {
      if (!devModeActive || !ev.target) return;
      const el = ev.target;
      const type = (el.type || '').toLowerCase();
      if (type === 'password' || DEV_SECRET_KEY_RE.test(el.id || '') || DEV_SECRET_KEY_RE.test(el.name || '')) return;
      const tag = (el.tagName || '').toLowerCase();
      if (tag !== 'select' && type !== 'checkbox' && type !== 'radio') return;
      const id = el.id || el.name || tag;
      const val = (type === 'checkbox' || type === 'radio') ? String(!!el.checked) : String(el.value || '').slice(0, 80);
      devRecord('INFO', 'UI', `Cambio ${id} -> ${val}`, '');
    }, true);
  }
}

function devStopTimer() {
  if (devSyncTimer) {
    clearInterval(devSyncTimer);
    devSyncTimer = null;
  }
}

function devStartTimer() {
  devStopTimer();
  devSyncTimer = setInterval(() => { devSyncTick(false); }, 2500);
}

async function devFlushClient() {
  if (!devPendingClient.length) return;
  const batch = devPendingClient.splice(0, 100);
  try {
    const r = await fetch('/api/devlog/client', {
      method: 'POST',
      headers: { 'X-JN': '1', 'Content-Type': 'application/json' },
      body: JSON.stringify({ events: batch })
    });
    if (!r.ok && r.status !== 401) {
      devPendingClient = batch.concat(devPendingClient).slice(-200);
    }
  } catch (_) {
    devPendingClient = batch.concat(devPendingClient).slice(-200);
  }
}

async function devSyncTick(force = false) {
  if (!devModeActive) return;
  if (devFlushInFlight && !force) return;
  devFlushInFlight = true;
  try {
    await devFlushClient();
    const r = await fetch(`/api/devlog/pull?since=${devLastServerSeq}&src=SRV`);
    if (r.ok) {
      const data = await r.json();
      if (typeof data.enabled === 'boolean' && !data.enabled) {
        devModeActive = false;
        devStopTimer();
        refreshDevModeUI();
        return;
      }
      const entries = Array.isArray(data.entries) ? data.entries : [];
      for (const e of entries) {
        if (e.seq && e.seq > devLastServerSeq) devLastServerSeq = e.seq;
        devPushLine(devFormatServerLine(e), true);
      }
      if (typeof data.seq === 'number' && data.seq > devLastServerSeq) {
        devLastServerSeq = data.seq;
      }
    }
    if (devFileHandle && !devFileNeedsResume && devPendingFile.length) {
      const chunk = devPendingFile.splice(0, devPendingFile.length).join('\n') + '\n';
      await devAppendToFile(chunk);
    }
    devRenderPreviews();
  } catch (_) {
  } finally {
    devFlushInFlight = false;
  }
}

function devRenderPreviews() {
  const txt = devLines.length ? devLines.slice(-120).join('\n') : (devModeActive ? 'Esperando eventos...' : 'Modo desarrollo desactivado.');
  ['devmode-preview', 'devmodal-preview'].forEach(id => {
    const el = document.getElementById(id);
    if (!el) return;
    const atBottom = (el.scrollHeight - el.scrollTop - el.clientHeight) < 32;
    el.textContent = txt;
    if (atBottom) el.scrollTop = el.scrollHeight;
  });
}

function refreshDevModeUI() {
  const pill = document.getElementById('btn-devmode');
  if (pill) {
    pill.style.display = devModeActive ? 'inline-block' : 'none';
    pill.classList.remove('needs-resume');
    pill.title = 'Modo Desarrollo activo — ver o descargar log';
  }
  const tag = document.getElementById('devmode-status-tag');
  if (tag) {
    tag.innerText = devModeActive ? 'ACTIVO' : 'INACTIVO';
    tag.className = 'status-tag ' + (devModeActive ? 'status-yellow' : '');
  }
  const toggleBtn = document.getElementById('btn-devmode-toggle');
  if (toggleBtn) {
    toggleBtn.innerText = devModeActive ? '⏹ Desactivar Modo Desarrollo' : '🛠 Activar Modo Desarrollo';
    toggleBtn.className = 'wb-btn ' + (devModeActive ? 'danger' : 'primary');
  }
  const disBtn = document.getElementById('btn-devmodal-disable');
  if (disBtn) {
    disBtn.innerText = devModeActive ? '⏹ Desactivar Modo Desarrollo' : '🛠 Activar Modo Desarrollo';
    disBtn.className = 'wb-btn ' + (devModeActive ? 'danger' : 'primary');
  }

  const fileTxt = devModeActive
    ? '● Grabando en memoria del NAS. Pulsa "Descargar log (.log)" cuando quieras.'
    : 'Modo desarrollo desactivado.';
  const st1 = document.getElementById('devmode-file-status');
  if (st1) st1.innerText = fileTxt;
  const st2 = document.getElementById('devmodal-file-status');
  if (st2) st2.innerText = fileTxt;

  devRenderPreviews();
}

async function initDevModeFromSession(active) {
  devModeActive = !!active;
  devFileHandle = null;
  devFileNeedsResume = false;
  devInstallGlobalHooks();
  if (devModeActive) {
    devStartTimer();
    await devSyncTick(true);
  } else {
    devStopTimer();
  }
  refreshDevModeUI();
}

async function maybeDownloadDevLogBeforeAction(actionLabel) {
  if (!devModeActive) return;
  const dl = await uiConfirm(
    'Descargar log de desarrollo',
    `El Modo Desarrollo está activo. ¿Deseas descargar el archivo .log antes de ${actionLabel}?`,
    false
  );
  if (dl) {
    await downloadDevLog();
    await new Promise(r => setTimeout(r, 350));
  }
}

async function toggleDevMode() {
  if (!devModeActive) {
    try {
      const res = await req('/api/devlog/toggle', { method: 'POST', body: JSON.stringify({ enabled: true }) });
      devModeActive = !!res.enabled;
      devInstallGlobalHooks();
      devLastServerSeq = 0;
      devStartTimer();
      await devSyncTick(true);
      refreshDevModeUI();
      toast('Modo Desarrollo activado', 'ok');
    } catch (err) {
      toast('Error activando Modo Desarrollo: ' + err.message, 'err');
    }
  } else {
    await maybeDownloadDevLogBeforeAction('desactivar el Modo Desarrollo');
    try {
      await devFlushClient();
      const res = await req('/api/devlog/toggle', { method: 'POST', body: JSON.stringify({ enabled: false }) });
      devModeActive = !!res.enabled;
      devStopTimer();
      refreshDevModeUI();
      toast('Modo Desarrollo desactivado', 'info');
    } catch (err) {
      toast('Error desactivando Modo Desarrollo: ' + err.message, 'err');
    }
  }
}

function openDevLogModal() {
  refreshDevModeUI();
  showModal('modal-devlog');
  if (devModeActive) devSyncTick(true);
}

function devAddManualNote() {
  const inp = document.getElementById('devmodal-note-input');
  if (!inp) return;
  const txt = inp.value.trim();
  if (!txt) return;
  if (!devModeActive) {
    toast('Activa primero el Modo Desarrollo para añadir notas al log', 'warn');
    return;
  }
  devRecord('INFO', 'NOTE', txt, '', true);
  inp.value = '';
  toast('Nota registrada en el log', 'ok');
}

async function clearDevLog() {
  try {
    await req('/api/devlog/clear', { method: 'POST', body: '{}' });
    devLines = [];
    devPendingClient = [];
    devPendingFile = [];
    devLastServerSeq = 0;
    refreshDevModeUI();
    toast('Log de desarrollo limpiado', 'info');
  } catch (err) {
    toast('Error limpiando log: ' + err.message, 'err');
  }
}

async function downloadDevLog() {
  try {
    await devFlushClient();
  } catch (_) {}
  const hostRaw = (document.getElementById('top-host')?.innerText || 'jeconas').trim();
  const host = hostRaw.replace(/[^a-zA-Z0-9._-]+/g, '_').replace(/^_+|_+$/g, '') || 'jeconas';
  let fname = `jeconas-dev-${host}-${devFileStamp()}.log`;
  let blobText = '';
  try {
    const r = await fetch('/api/devlog/download');
    if (!r.ok) throw new Error('HTTP ' + r.status);
    const cd = r.headers.get('Content-Disposition') || '';
    const m = cd.match(/filename="([^"]+)"/);
    if (m && m[1]) fname = m[1];
    blobText = await r.text();
  } catch (_) {
    blobText = devBuildHeaderBanner() + devLines.join('\n') + '\n';
  }
  const blob = new Blob([blobText], { type: 'text/plain;charset=utf-8' });
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = fname;
  document.body.appendChild(a);
  a.click();
  setTimeout(() => { a.remove(); URL.revokeObjectURL(url); }, 1000);
  toast(`Log descargado: ${fname}`, 'ok');
}


// ---------------------------------------------------------------- DDNS NATIVO + IP WAN
let ddnsHasToken = false;

function ddnsProviderChanged() {
  const pv = document.getElementById('ddns-provider')?.value || 'duckdns';
  const ug = document.getElementById('ddns-user-grp');
  const zg = document.getElementById('ddns-zone-grp');
  const cg = document.getElementById('ddns-custom-grp');
  const lbl = document.getElementById('ddns-token-lbl');
  if (ug) ug.style.display = (pv === 'dynu' || pv === 'noip') ? '' : 'none';
  if (zg) zg.style.display = (pv === 'cloudflare') ? '' : 'none';
  if (cg) cg.style.display = (pv === 'custom') ? '' : 'none';
  if (lbl) {
    lbl.innerText = (pv === 'dynu' || pv === 'noip') ? 'Contraseña / Update Key:'
      : (pv === 'cloudflare' ? 'Cloudflare API Token (DNS:Edit):'
      : (pv === 'custom' ? 'Bearer Token (opcional):' : 'Token de actualización:'));
  }
}

function renderDDNS(d) {
  const c = (d && d.config) || {};
  ddnsHasToken = !!(d && d.hasToken);
  const enEl = document.getElementById('ddns-enabled'); if (enEl) enEl.checked = !!c.enabled;
  const pvEl = document.getElementById('ddns-provider'); if (pvEl) pvEl.value = c.provider || 'duckdns';
  const hnEl = document.getElementById('ddns-hostname'); if (hnEl) hnEl.value = c.hostname || '';
  const usEl = document.getElementById('ddns-user'); if (usEl) usEl.value = c.username || '';
  const znEl = document.getElementById('ddns-zone'); if (znEl) znEl.value = c.zoneId || '';
  const cuEl = document.getElementById('ddns-custom-url'); if (cuEl) cuEl.value = c.customUrl || '';
  const ivEl = document.getElementById('ddns-interval'); if (ivEl) ivEl.value = c.intervalMin || 15;
  const tkEl = document.getElementById('ddns-token');
  if (tkEl) {
    tkEl.value = '';
    tkEl.placeholder = ddnsHasToken ? '•••••••• (guardado — dejar vacío para conservar)' : 'Introduce token DDNS';
  }
  const wanEl = document.getElementById('ddns-wan-ip');
  if (wanEl) wanEl.innerText = (d && d.wanIP) || c.lastIP || '-';
  const lipEl = document.getElementById('ddns-last-ip');
  if (lipEl) lipEl.innerText = c.lastIP || '-';
  const luEl = document.getElementById('ddns-last-update');
  if (luEl) luEl.innerText = c.lastUpdate || '-';
  const errEl = document.getElementById('ddns-last-error');
  if (errEl) {
    if (c.lastError) {
      errEl.innerText = 'Último error: ' + c.lastError;
      errEl.style.display = 'block';
    } else {
      errEl.style.display = 'none';
    }
  }
  const tag = document.getElementById('ddns-status-tag');
  if (tag) {
    tag.className = 'status-tag ' + (c.enabled ? (c.lastStatus === 'error' ? 'status-red' : 'status-green') : '');
    tag.innerText = !c.enabled ? 'DESACTIVADO' : (c.lastStatus === 'error' ? 'ERROR' : (c.lastIP ? ('ACTIVO (' + c.lastIP + ')') : 'ACTIVO'));
  }
  setSubtabDot('dot-net-ddns', c.enabled ? (c.lastStatus === 'error' ? 'err' : 'on') : '');
  if (c.enabled && c.hostname) rdDDNSDefaultHost = c.hostname;
  ddnsProviderChanged();
}

async function loadDDNS() {
  try {
    const d = await req('/api/network/ddns');
    renderDDNS(d);
  } catch (e) { toast(e.message, 'err'); }
}

async function saveDDNS(e) {
  e.preventDefault();
  const payload = {
    enabled: !!document.getElementById('ddns-enabled')?.checked,
    provider: document.getElementById('ddns-provider')?.value || 'duckdns',
    hostname: (document.getElementById('ddns-hostname')?.value || '').trim(),
    username: (document.getElementById('ddns-user')?.value || '').trim(),
    zoneId: (document.getElementById('ddns-zone')?.value || '').trim(),
    customUrl: (document.getElementById('ddns-custom-url')?.value || '').trim(),
    token: (document.getElementById('ddns-token')?.value || '').trim(),
    intervalMin: parseInt(document.getElementById('ddns-interval')?.value || '15', 10) || 15,
  };
  try {
    const r = await req('/api/network/ddns', { method: 'POST', body: JSON.stringify(payload) });
    renderDDNS(r);
    if (r.warning) toast('DDNS guardado con aviso: ' + r.warning, 'warn');
    else toast(payload.enabled ? 'DDNS guardado y actualizado' : 'Configuración DDNS guardada', 'ok');
  } catch (err) { toast(err.message, 'err'); }
}

async function updateDDNSNow() {
  try {
    const r = await req('/api/network/ddns/update', { method: 'POST', body: '{}' });
    renderDDNS(r);
    toast('DDNS actualizado correctamente (' + (r.wanIP || 'OK') + ')', 'ok');
  } catch (err) { toast(err.message, 'err'); loadDDNS(); }
}

async function detectDDNSWanIP() {
  try {
    const r = await req('/api/network/public-ip?force=1');
    const wanEl = document.getElementById('ddns-wan-ip');
    if (wanEl && r.ip) wanEl.innerText = r.ip;
    toast('IP pública WAN: ' + (r.ip || '-'), 'ok');
  } catch (err) { toast(err.message, 'err'); }
}

async function fillDDNSInto(targetId, prefix = '', onAfter) {
  try {
    let host = rdDDNSDefaultHost;
    if (!host) {
      const d = await req('/api/network/ddns');
      host = d?.config?.hostname || '';
    }
    if (!host) {
      toast('Configura y activa primero un dominio en RED → DDNS', 'warn');
      return;
    }
    rdDDNSDefaultHost = host;
    const el = document.getElementById(targetId);
    if (el) el.value = (prefix || '') + host;
    if (typeof onAfter === 'function') onAfter();
    checkRustDeskPrivateIPWarning();
    toast('Rellenado con DDNS: ' + host, 'ok');
  } catch (err) { toast(err.message, 'err'); }
}

async function detectPublicIPInto(targetId, onAfter) {
  try {
    const r = await req('/api/network/public-ip?force=1');
    if (r.ip) {
      const el = document.getElementById(targetId);
      if (el) el.value = r.ip;
      if (typeof onAfter === 'function') onAfter();
      checkRustDeskPrivateIPWarning();
      toast('IP pública detectada: ' + r.ip, 'ok');
    }
  } catch (err) { toast(err.message, 'err'); }
}

// ---------------------------------------------------------------- SELECTOR VISUAL DE CARPETA DEL NAS
let fpTargetInputId = '';
let fpOpts = {};
let fpCurrentDir = '';
let fpSelectedDir = '';

async function openFolderPicker(targetInputId, opts = {}) {
  fpTargetInputId = targetInputId;
  fpOpts = opts || {};
  const inp = document.getElementById(targetInputId);
  let startPath = (inp?.value || '').split(',')[0].trim();
  if (!startPath || !startPath.startsWith('/')) startPath = '';
  showModal('modal-folder-picker');
  await fpBrowse(startPath);
}

async function fpBrowse(dirPath) {
  const listEl = document.getElementById('fp-dir-list');
  const curEl = document.getElementById('fp-current-path');
  const selEl = document.getElementById('fp-selected-path');
  const volSel = document.getElementById('fp-volume-select');
  if (listEl) listEl.innerHTML = '<div style="padding:12px; color:var(--text-dim);">Cargando...</div>';
  try {
    const q = dirPath ? ('?path=' + encodeURIComponent(dirPath) + '&fallback=1') : '';
    const r = await req('/api/files/list' + q);
    const mounts = r.mounts || [];
    if (volSel) {
      volSel.innerHTML = mounts.length
        ? mounts.map(m => `<option value="${esc(m)}">${esc(m)}</option>`).join('')
        : '<option value="">(Sin volúmenes)</option>';
      const matchM = mounts.find(m => r.current === m || (r.current || '').startsWith(m + '/'));
      if (matchM) volSel.value = matchM;
    }
    fpCurrentDir = r.current || '';
    fpSelectedDir = fpCurrentDir;
    if (curEl) curEl.innerText = fpCurrentDir || '(Ningún volumen montado)';
    if (selEl) selEl.innerText = fpSelectedDir || '-';
    const dirs = (r.entries || []).filter(e => e.isDir);
    if (!listEl) return;
    if (!fpCurrentDir) {
      listEl.innerHTML = '<div style="padding:12px; color:var(--text-dim);">Monta primero un volumen en Almacenamiento.</div>';
      return;
    }
    if (!dirs.length) {
      listEl.innerHTML = '<div style="padding:12px; color:var(--text-dim);">Carpeta vacía (puedes seleccionarla o crear una subcarpeta).</div>';
      return;
    }
    listEl.innerHTML = dirs.map(d => `
      <div class="fp-row" data-fp-path="${esc(d.path)}">
        <span>📁 ${esc(d.name)}</span>
        <span style="color:var(--text-dim); font-size:10px;">Doble clic para abrir</span>
      </div>
    `).join('');
  } catch (err) {
    // Si la ruta inicial aún no existía, reintentar en la raíz del primer volumen montado
    if (dirPath) {
      fpBrowse('');
      return;
    }
    if (listEl) listEl.innerHTML = `<div style="padding:12px; color:var(--danger);">${esc(err.message)}</div>`;
  }
}

document.addEventListener('click', e => {
  const row = e.target.closest('#fp-dir-list .fp-row');
  if (!row) return;
  document.querySelectorAll('#fp-dir-list .fp-row').forEach(r => r.classList.remove('selected'));
  row.classList.add('selected');
  fpSelectedDir = row.dataset.fpPath || fpCurrentDir;
  const selEl = document.getElementById('fp-selected-path');
  if (selEl) selEl.innerText = fpSelectedDir || '-';
});

document.addEventListener('dblclick', e => {
  const row = e.target.closest('#fp-dir-list .fp-row');
  if (!row || !row.dataset.fpPath) return;
  fpBrowse(row.dataset.fpPath);
});

function fpGoUp() {
  if (!fpCurrentDir) return;
  const volSel = document.getElementById('fp-volume-select');
  const rootM = volSel ? volSel.value : '/data';
  if (fpCurrentDir === rootM || !fpCurrentDir.includes('/')) return;
  const parent = fpCurrentDir.slice(0, fpCurrentDir.lastIndexOf('/')) || rootM;
  if (parent.length < rootM.length) fpBrowse(rootM);
  else fpBrowse(parent);
}

async function fpCreateFolder() {
  if (!fpCurrentDir) return toast('Monta un volumen primero', 'err');
  const name = await uiPrompt('Nueva carpeta', 'Nombre de la carpeta a crear en ' + fpCurrentDir + ':', 'nueva-carpeta');
  if (!name || !name.trim()) return;
  try {
    await req('/api/files/mkdir', { method: 'POST', body: JSON.stringify({ parent: fpCurrentDir, name: name.trim() }) });
    const created = fpCurrentDir.replace(/\/+$/, '') + '/' + name.trim();
    await fpBrowse(fpCurrentDir);
    fpSelectedDir = created;
    const selEl = document.getElementById('fp-selected-path');
    if (selEl) selEl.innerText = fpSelectedDir;
    toast('Carpeta creada: ' + name.trim(), 'ok');
  } catch (err) { toast(err.message, 'err'); }
}

function confirmFolderPicker() {
  const chosen = fpSelectedDir || fpCurrentDir;
  const inp = document.getElementById(fpTargetInputId);
  if (inp && chosen) {
    let val = chosen;
    if (fpOpts.stripMount) {
      const rootM = (document.getElementById('fp-volume-select')?.value || '').replace(/\/+$/, '');
      if (rootM && val === rootM) {
        val = '';
      } else if (rootM && val.startsWith(rootM + '/')) {
        val = val.slice(rootM.length + 1);
      }
      val = val.replace(/^\/+/, '');
    }
    if (fpOpts.appendComma) {
      const existing = inp.value.split(/[,;\n]+/).map(s => s.trim()).filter(Boolean);
      if (val && !existing.includes(val)) existing.push(val);
      inp.value = existing.join(', ');
    } else {
      inp.value = val;
    }
  }
  closeModal('modal-folder-picker');
}

// ================================================================ v1.13.0 MODULOS UI

// --- Punto 3: Añadir disco a volumen Btrfs ---
function openBtrfsAddDiskModal(mount) {
  const free = storageCache.free || [];
  if (!free.length) { toast('No hay discos libres disponibles para añadir', 'warn'); return; }
  document.getElementById('badd-mount').value = mount;
  document.getElementById('badd-mount-lbl').innerText = mount;
  document.getElementById('badd-dev').innerHTML = free.map(f =>
    `<option value="${esc(f.name)}">/dev/${esc(f.name)} (${formatBytes(f.size)}${f.model ? ' · ' + esc(f.model) : ''})</option>`
  ).join('');
  document.getElementById('badd-profile').value = 'meta-raid1';
  document.getElementById('badd-confirm').value = '';
  showModal('modal-btrfs-add-disk');
}

async function submitBtrfsAddDisk(e) {
  e.preventDefault();
  const payload = {
    mount: document.getElementById('badd-mount').value,
    device: document.getElementById('badd-dev').value,
    profile: document.getElementById('badd-profile').value,
    confirm: document.getElementById('badd-confirm').value.trim(),
  };
  try {
    const r = await req('/api/storage/volume/add-disk', { method: 'POST', body: JSON.stringify(payload) });
    closeModal('modal-btrfs-add-disk');
    toast('Disco añadido a ' + payload.mount + (r.steps ? ': ' + r.steps.join(' · ') : ''), 'ok');
    loadStorage();
  } catch (err) { toast(err.message, 'err'); }
}

// --- Punto 4: Migración / Expansión RAID mdadm ---
function openArrayGrowModal(arrName, action) {
  const arr = (storageCache.arrays || []).find(a => a.name === arrName);
  if (!arr) return;
  document.getElementById('rgrow-array').value = arrName;
  document.getElementById('rgrow-action').value = action;
  document.getElementById('rgrow-confirm').value = '';
  document.getElementById('rgrow-title').innerText = action === 'expand'
    ? `Expandir Capacidad: /dev/${arrName}`
    : `Migrar / Crecer Array: /dev/${arrName} (${String(arr.level || '').toUpperCase()})`;
  const migWrap = document.getElementById('rgrow-migrate-wrap');
  const expMsg = document.getElementById('rgrow-expand-msg');
  if (action === 'expand') {
    migWrap.style.display = 'none';
    expMsg.style.display = 'block';
  } else {
    migWrap.style.display = 'block';
    expMsg.style.display = 'none';
    const cur = String(arr.level || '').toLowerCase();
    const opts = [];
    if (cur === 'raid1') {
      opts.push({ v: 'raid1', l: 'Ampliar espejo RAID 1 (más miembros)' });
      opts.push({ v: 'raid5', l: 'Migrar RAID 1 → RAID 5 (mín. 3 discos)' });
    } else if (cur === 'raid5') {
      opts.push({ v: 'raid5', l: 'Expandir RAID 5 (añadir disco + crecer)' });
      opts.push({ v: 'raid6', l: 'Migrar RAID 5 → RAID 6 (mín. 4 discos)' });
    }
    document.getElementById('rgrow-level').innerHTML = opts.map(o => `<option value="${o.v}">${o.l}</option>`).join('');
    const free = storageCache.free || [];
    document.getElementById('rgrow-dev').innerHTML = '<option value="">(Ninguno — usar miembros/spare actuales)</option>' +
      free.map(f => `<option value="${esc(f.name)}">/dev/${esc(f.name)} (${formatBytes(f.size)})</option>`).join('');
  }
  showModal('modal-raid-grow');
}

async function submitArrayGrow(e) {
  e.preventDefault();
  const action = document.getElementById('rgrow-action').value;
  const payload = {
    array: document.getElementById('rgrow-array').value,
    action,
    targetLevel: action === 'migrate' ? document.getElementById('rgrow-level').value : '',
    device: action === 'migrate' ? document.getElementById('rgrow-dev').value : '',
    confirm: document.getElementById('rgrow-confirm').value.trim(),
  };
  try {
    const r = await req('/api/storage/array/grow', { method: 'POST', body: JSON.stringify(payload) });
    closeModal('modal-raid-grow');
    toast(`Operación ${action} completada en /dev/${payload.array}`, 'ok');
    loadStorage();
  } catch (err) { toast(err.message, 'err'); }
}

// --- Punto 5: Cuotas Btrfs / SMB + Purga Automática Papelera ---
async function loadQuotas() {
  const bar = document.getElementById('quotas-vols-bar');
  const tbody = document.querySelector('#table-quotas tbody');
  if (!bar || !tbody) return;
  try {
    const r = await req('/api/storage/quotas');
    bar.innerHTML = (r.volumes || []).map(v => `
      <div style="display:flex; gap:8px; align-items:center; background:var(--bg-subpanel); border:1px solid var(--border); padding:6px 10px; border-radius:4px;">
        <span><b>${esc(v.mount)}</b></span>
        <span class="status-tag ${v.enabled ? 'status-green' : ''}">${v.enabled ? 'QGROUPS ACTIVOS' : 'DESACTIVADOS'}</span>
        <button type="button" class="wb-btn" data-act="qgroup-toggle" data-mount="${esc(v.mount)}" data-enable="${!v.enabled}">${v.enabled ? 'Desactivar' : 'Activar qgroups'}</button>
      </div>`).join('') || '<span style="color:var(--text-dim); font-size:11px;">Sin volúmenes Btrfs montados</span>';
    tbody.innerHTML = (r.shares || []).map(s => `<tr>
      <td><b>${esc(s.name)}</b></td>
      <td><code>${esc(s.path)}</code></td>
      <td>${Number(s.usedMB || 0)} MB</td>
      <td>${s.quotaGB > 0 ? `<span class="status-tag status-green">${Number(s.quotaGB)} GB</span>` : '<span style="color:var(--text-dim);">Sin límite</span>'}</td>
      <td><button type="button" class="wb-btn" data-act="quota-set" data-name="${esc(s.name)}" data-q="${Number(s.quotaGB || 0)}">Ajustar Cuota</button></td>
    </tr>`).join('') || '<tr><td colspan="5">No hay carpetas compartidas</td></tr>';
    syncStorSectionState('sec-stor-quotas', 'badge-stor-quotas', (r.volumes || []).length + (r.shares || []).length);
  } catch (e) { notifyLoaderError(e); }
}

async function toggleBtrfsQuota(mount, enabled) {
  try {
    await req('/api/storage/quotas/toggle', { method: 'POST', body: JSON.stringify({ mount, enabled }) });
    toast(`Cuotas Btrfs ${enabled ? 'activadas' : 'desactivadas'} en ${mount}`, 'ok');
    loadQuotas();
  } catch (err) { toast(err.message, 'err'); }
}

async function setShareQuotaPrompt(name, cur) {
  const val = await uiPrompt('Cuota de Carpeta Compartida', `Límite máximo en GB para "${name}" (0 = sin límite):`, String(cur || 0));
  if (val === null) return;
  const q = parseInt(val, 10);
  if (isNaN(q) || q < 0) return toast('Valor de cuota inválido', 'err');
  try {
    await req('/api/storage/quotas/set', { method: 'POST', body: JSON.stringify({ shareName: name, quotaGB: q }) });
    toast(`Cuota actualizada para '${name}'`, 'ok');
    loadQuotas();
    loadShares();
  } catch (err) { toast(err.message, 'err'); }
}

async function loadRecyclePolicy() {
  try {
    const r = await req('/api/shares/recycle/policy');
    const p = r.policy || {};
    const enEl = document.getElementById('rec-pol-enabled');
    if (enEl) enEl.checked = !!p.enabled;
    const dEl = document.getElementById('rec-pol-days');
    if (dEl) dEl.value = p.maxAgeDays || 30;
    const mEl = document.getElementById('rec-pol-maxmb');
    if (mEl) mEl.value = p.maxSizeMB || 0;
    const st = document.getElementById('rec-pol-status');
    if (st) { st.className = 'status-tag ' + (p.enabled ? 'status-green' : ''); st.innerText = p.enabled ? 'ACTIVA' : 'DESACTIVADA'; }
    const last = document.getElementById('rec-pol-last');
    if (last) last.innerText = p.lastRun ? `Última purga: ${p.lastRun} (${p.lastPurgedFiles || 0} archivos, ${formatBytes(p.lastFreedBytes || 0)})` : '';
  } catch (e) { notifyLoaderError(e); }
}

async function saveRecyclePolicy(e) {
  e.preventDefault();
  const payload = {
    enabled: document.getElementById('rec-pol-enabled').checked,
    maxAgeDays: parseInt(document.getElementById('rec-pol-days').value, 10) || 30,
    maxSizeMB: parseInt(document.getElementById('rec-pol-maxmb').value, 10) || 0,
  };
  try {
    await req('/api/shares/recycle/policy', { method: 'POST', body: JSON.stringify(payload) });
    toast('Política de purga automática guardada', 'ok');
    loadRecyclePolicy();
  } catch (err) { toast(err.message, 'err'); }
}

async function purgeRecycleNow() {
  const ok = await uiConfirm('Purgar Papelera SMB', '¿Ejecutar ahora la limpieza de archivos antiguos/excedentes en todas las papeleras .recycle?', true);
  if (!ok) return;
  try {
    const r = await req('/api/shares/recycle/purge', { method: 'POST', body: '{}' });
    const p = r.policy || {};
    toast(`Purga completada: ${p.lastPurgedFiles || 0} archivos liberados (${formatBytes(p.lastFreedBytes || 0)})`, 'ok');
    loadRecyclePolicy();
  } catch (err) { toast(err.message, 'err'); }
}

// --- Punto 6: Copias a la Nube Encriptadas (rclone) ---
let cloudCache = { remotes: [], jobs: [], mounts: [] };

async function loadCloudBackups() {
  try {
    const r = await req('/api/backups/cloud');
    cloudCache = r;
    const tag = document.getElementById('rclone-status-tag');
    const btnInst = document.getElementById('btn-install-rclone');
    if (tag) {
      tag.className = 'status-tag ' + (r.installed ? 'status-green' : 'status-yellow');
      tag.innerText = r.installed ? (r.version || 'RCLONE INSTALADO') : 'NO INSTALADO';
    }
    if (btnInst) btnInst.style.display = r.installed ? 'none' : 'inline-flex';
    document.querySelector('#table-cloud-remotes tbody').innerHTML = (r.remotes || []).map(rem => {
      const id = esc(rem.id);
      return `<tr>
        <td><b>${esc(rem.name)}</b></td>
        <td><span class="badge-flag">${esc(String(rem.provider || '').toUpperCase())}</span></td>
        <td><code>${esc(rem.bucket || rem.host || 'OAuth')}</code></td>
        <td>${rem.cryptEnabled ? '<span class="status-tag status-green">AES Crypt</span>' : '<span class="status-tag">Plano</span>'}</td>
        <td><div class="btn-group">
          <button type="button" class="wb-btn" data-act="clrem-test" data-id="${id}">Probar</button>
          <button type="button" class="wb-btn" data-act="clrem-edit" data-id="${id}">Editar</button>
          <button type="button" class="wb-btn danger" data-act="clrem-del" data-id="${id}">Eliminar</button>
        </div></td>
      </tr>`;
    }).join('') || '<tr><td colspan="5" style="color:var(--text-dim);">Sin destinos nube — pulsa "+ Añadir Nube"</td></tr>';

    const remNameById = {};
    (r.remotes || []).forEach(x => { remNameById[x.id] = x.name; });
    document.querySelector('#table-cloud-jobs tbody').innerHTML = (r.jobs || []).map(j => {
      const id = esc(j.id);
      const stCls = j.lastStatus === 'ok' ? 'status-green' : (j.lastStatus === 'error' ? 'status-red' : (j.lastStatus === 'running' ? 'status-yellow' : ''));
      return `<tr>
        <td><b>${esc(j.name)}</b></td>
        <td><code>${esc(j.src)}</code></td>
        <td><b>${esc(remNameById[j.remoteId] || j.remoteId)}:</b> <code>${esc(j.remotePath || '/')}</code></td>
        <td>${esc(j.schedule)} ${j.schedule === 'daily' || j.schedule === 'weekly' ? esc(j.time || '') : ''}</td>
        <td>${esc(j.lastRun || '-')}</td>
        <td><span class="status-tag ${stCls}" title="${esc(j.lastMsg || '')}">${esc(j.lastStatus || 'idle')}</span></td>
        <td><div class="btn-group">
          <button type="button" class="wb-btn success" data-act="cljob-run" data-id="${id}">Ejecutar</button>
          <button type="button" class="wb-btn" data-act="cljob-edit" data-id="${id}">Editar</button>
          <button type="button" class="wb-btn danger" data-act="cljob-del" data-id="${id}">Eliminar</button>
        </div></td>
      </tr>`;
    }).join('') || '<tr><td colspan="7" style="color:var(--text-dim);">Sin tareas nube configuradas</td></tr>';
  } catch (e) { notifyLoaderError(e); }
}

async function installRclone() {
  const m = (cloudCache.mounts && cloudCache.mounts[0]) || '/data';
  try {
    toast('Descargando y verificando SHA-256 de rclone...', 'info');
    await req('/api/backups/cloud/install-rclone', { method: 'POST', body: JSON.stringify({ mount: m }) });
    toast('rclone instalado y verificado correctamente', 'ok');
    loadCloudBackups();
  } catch (err) { toast(err.message, 'err'); }
}

function toggleCloudRemoteFields() {
  const p = document.getElementById('clrem-prov').value;
  document.getElementById('clrem-obj-fields').style.display = (p === 'b2' || p === 's3') ? 'block' : 'none';
  document.getElementById('clrem-sftp-fields').style.display = p === 'sftp' ? 'block' : 'none';
  document.getElementById('clrem-oauth-fields').style.display = (p === 'drive' || p === 'onedrive') ? 'block' : 'none';
}

function openCloudRemoteModal(id = '') {
  const rem = id ? (cloudCache.remotes || []).find(x => x.id === id) : null;
  document.getElementById('clrem-id').value = rem ? rem.id : '';
  document.getElementById('clrem-name').value = rem ? rem.name : '';
  document.getElementById('clrem-prov').value = rem ? rem.provider : 'b2';
  document.getElementById('clrem-bucket').value = rem ? (rem.bucket || '') : '';
  document.getElementById('clrem-endpoint').value = rem ? (rem.endpoint || '') : '';
  document.getElementById('clrem-ak').value = rem ? (rem.accessKey || '') : '';
  document.getElementById('clrem-sk').value = '';
  document.getElementById('clrem-host').value = rem ? (rem.host || '') : '';
  document.getElementById('clrem-port').value = rem && rem.port ? rem.port : 22;
  document.getElementById('clrem-user').value = rem ? (rem.user || '') : '';
  document.getElementById('clrem-pass').value = '';
  document.getElementById('clrem-token').value = '';
  const cryptOn = rem ? !!rem.cryptEnabled : true;
  document.getElementById('clrem-crypt').checked = cryptOn;
  document.getElementById('clrem-crypt-wrap').style.display = cryptOn ? 'flex' : 'none';
  document.getElementById('clrem-cpass').value = '';
  document.getElementById('clrem-csalt').value = '';
  toggleCloudRemoteFields();
  showModal('modal-cloud-remote');
}

async function submitCloudRemote(e) {
  e.preventDefault();
  const payload = {
    id: document.getElementById('clrem-id').value,
    name: document.getElementById('clrem-name').value.trim(),
    provider: document.getElementById('clrem-prov').value,
    bucket: document.getElementById('clrem-bucket').value.trim(),
    endpoint: document.getElementById('clrem-endpoint').value.trim(),
    accessKey: document.getElementById('clrem-ak').value.trim(),
    secretKey: document.getElementById('clrem-sk').value,
    host: document.getElementById('clrem-host').value.trim(),
    port: parseInt(document.getElementById('clrem-port').value, 10) || 22,
    user: document.getElementById('clrem-user').value.trim(),
    password: document.getElementById('clrem-pass').value,
    tokenJson: document.getElementById('clrem-token').value.trim(),
    cryptEnabled: document.getElementById('clrem-crypt').checked,
    cryptPass: document.getElementById('clrem-cpass').value,
    cryptSalt: document.getElementById('clrem-csalt').value,
  };
  try {
    await req('/api/backups/cloud/remote/save', { method: 'POST', body: JSON.stringify(payload) });
    closeModal('modal-cloud-remote');
    toast('Destino nube guardado', 'ok');
    loadCloudBackups();
  } catch (err) { toast(err.message, 'err'); }
}

async function testCloudRemote(id) {
  try {
    const r = await req('/api/backups/cloud/remote/test', { method: 'POST', body: JSON.stringify({ id }) });
    toast(r.msg || 'Conexión nube OK', 'ok');
  } catch (err) { toast(err.message, 'err'); }
}

async function deleteCloudRemote(id) {
  const ok = await uiConfirm('Eliminar Destino Nube', '¿Eliminar este destino nube?', true);
  if (!ok) return;
  try {
    await req('/api/backups/cloud/remote/delete', { method: 'POST', body: JSON.stringify({ id }) });
    toast('Destino nube eliminado', 'ok');
    loadCloudBackups();
  } catch (err) { toast(err.message, 'err'); }
}

function openCloudJobModal(id = '') {
  const rems = cloudCache.remotes || [];
  if (!rems.length) return toast('Crea primero un destino nube en "+ Añadir Nube"', 'warn');
  document.getElementById('cljob-remote').innerHTML = rems.map(r => `<option value="${esc(r.id)}">${esc(r.name)} (${esc(r.provider)})</option>`).join('');
  const j = id ? (cloudCache.jobs || []).find(x => x.id === id) : null;
  document.getElementById('cljob-id').value = j ? j.id : '';
  document.getElementById('cljob-name').value = j ? j.name : '';
  if (j && j.remoteId) document.getElementById('cljob-remote').value = j.remoteId;
  document.getElementById('cljob-src').value = j ? j.src : ((cloudCache.mounts && cloudCache.mounts[0]) || '/data');
  document.getElementById('cljob-rpath').value = j ? (j.remotePath || '') : '';
  document.getElementById('cljob-bw').value = j ? (j.bwLimit || '') : '';
  document.getElementById('cljob-mode').value = j ? (j.mode || 'copy') : 'copy';
  document.getElementById('cljob-sched').value = j ? (j.schedule || 'manual') : 'daily';
  document.getElementById('cljob-time').value = j ? (j.time || '03:30') : '03:30';
  document.getElementById('cljob-enabled').checked = j ? !!j.enabled : true;
  showModal('modal-cloud-job');
}

async function submitCloudJob(e) {
  e.preventDefault();
  const payload = {
    id: document.getElementById('cljob-id').value,
    name: document.getElementById('cljob-name').value.trim(),
    remoteId: document.getElementById('cljob-remote').value,
    src: document.getElementById('cljob-src').value.trim(),
    remotePath: document.getElementById('cljob-rpath').value.trim(),
    bwLimit: document.getElementById('cljob-bw').value.trim(),
    mode: document.getElementById('cljob-mode').value,
    schedule: document.getElementById('cljob-sched').value,
    time: document.getElementById('cljob-time').value,
    enabled: document.getElementById('cljob-enabled').checked,
  };
  try {
    await req('/api/backups/cloud/job/save', { method: 'POST', body: JSON.stringify(payload) });
    closeModal('modal-cloud-job');
    toast('Tarea nube guardada', 'ok');
    loadCloudBackups();
  } catch (err) { toast(err.message, 'err'); }
}

async function runCloudJob(id) {
  try {
    await req('/api/backups/cloud/job/run', { method: 'POST', body: JSON.stringify({ id }) });
    toast('Copia a la nube iniciada en segundo plano', 'ok');
    loadCloudBackups();
  } catch (err) { toast(err.message, 'err'); }
}

async function deleteCloudJob(id) {
  const ok = await uiConfirm('Eliminar Tarea Nube', '¿Eliminar esta tarea de copia nube?', true);
  if (!ok) return;
  try {
    await req('/api/backups/cloud/job/delete', { method: 'POST', body: JSON.stringify({ id }) });
    toast('Tarea nube eliminada', 'ok');
    loadCloudBackups();
  } catch (err) { toast(err.message, 'err'); }
}

// --- Puntos 7, 8, 9: Puertos Panel, ACME Let's Encrypt, 2FA TOTP ---
async function loadPanelPorts() {
  try {
    const r = await req('/api/system/ports');
    document.getElementById('port-http').value = r.httpPort || 80;
    document.getElementById('port-https').value = r.httpsPort || 443;
  } catch (e) { notifyLoaderError(e); }
}

async function savePanelPorts(e) {
  e.preventDefault();
  const httpPort = parseInt(document.getElementById('port-http').value, 10);
  const httpsPort = parseInt(document.getElementById('port-https').value, 10);
  try {
    const r = await req('/api/system/ports', { method: 'POST', body: JSON.stringify({ httpPort, httpsPort }) });
    if (r && r.restarting && r.newURL) {
      toast('Puertos guardados. Reiniciando panel y redirigiendo...', 'ok');
      setTimeout(() => { location.href = r.newURL; }, 2600);
    } else {
      toast('Puertos del panel actualizados', 'ok');
    }
  } catch (err) { toast(err.message, 'err'); }
}

async function loadACME() {
  try {
    const r = await req('/api/system/acme');
    const c = r.config || {};
    window._jnACMEDDNSHost = r.ddnsHostname || '';
    document.getElementById('acme-domain').value = c.domain || '';
    document.getElementById('acme-email').value = c.email || '';
    document.getElementById('acme-challenge').value = c.challengeType || 'http-01';
    document.getElementById('acme-enabled').checked = !!c.enabled;
    document.getElementById('acme-staging').checked = !!c.staging;
    const tag = document.getElementById('acme-status-tag');
    if (tag) {
      tag.className = 'status-tag ' + (r.certActive ? 'status-green' : (c.lastStatus === 'error' ? 'status-red' : ''));
      tag.innerText = r.certActive ? 'LET\'S ENCRYPT ACTIVO' : (c.lastStatus === 'error' ? 'ERROR ACME' : 'CA LOCAL');
    }
    const inf = document.getElementById('acme-exp-info');
    if (inf) {
      inf.innerText = c.expiresAt ? `Caduca: ${c.expiresAt}` : (c.lastError ? `Último error: ${c.lastError}` : '');
    }
  } catch (e) { notifyLoaderError(e); }
}

function fillACMEFromDDNS() {
  if (!window._jnACMEDDNSHost) return toast('Activa primero un dominio en RED → DDNS', 'warn');
  document.getElementById('acme-domain').value = window._jnACMEDDNSHost;
}

async function saveACMEConfig(e) {
  e.preventDefault();
  const payload = {
    enabled: document.getElementById('acme-enabled').checked,
    domain: document.getElementById('acme-domain').value.trim(),
    email: document.getElementById('acme-email').value.trim(),
    challengeType: document.getElementById('acme-challenge').value,
    staging: document.getElementById('acme-staging').checked,
  };
  try {
    await req('/api/system/acme', { method: 'POST', body: JSON.stringify(payload) });
    toast('Configuración ACME guardada', 'ok');
    loadACME();
  } catch (err) { toast(err.message, 'err'); }
}

async function issueACMECert() {
  const payload = {
    enabled: true,
    domain: document.getElementById('acme-domain').value.trim(),
    email: document.getElementById('acme-email').value.trim(),
    challengeType: document.getElementById('acme-challenge').value,
    staging: document.getElementById('acme-staging').checked,
  };
  try {
    toast('Solicitando certificado Let\'s Encrypt...', 'info');
    await req('/api/system/acme/issue', { method: 'POST', body: JSON.stringify(payload) });
    toast('Certificado Let\'s Encrypt emitido y aplicado en caliente', 'ok');
    loadACME();
  } catch (err) { toast(err.message, 'err'); loadACME(); }
}

async function disableACMECert() {
  const ok = await uiConfirm('Desactivar Let\'s Encrypt', '¿Desactivar ACME y revertir el panel HTTPS al certificado autofirmado de la CA local?', true);
  if (!ok) return;
  try {
    await req('/api/system/acme/disable', { method: 'POST', body: '{}' });
    toast('Certificado revertido a CA local', 'ok');
    loadACME();
  } catch (err) { toast(err.message, 'err'); }
}

async function load2FA() {
  try {
    const r = await req('/api/auth/2fa');
    const on = !!r.enabled;
    const tag = document.getElementById('totp-status-tag');
    if (tag) { tag.className = 'status-tag ' + (on ? 'status-green' : ''); tag.innerText = on ? 'ACTIVA' : 'DESACTIVADA'; }
    document.getElementById('totp-off-box').style.display = on ? 'none' : 'block';
    document.getElementById('totp-on-box').style.display = on ? 'block' : 'none';
    const rc = document.getElementById('totp-rec-count');
    if (rc) rc.innerText = String(r.recoveryCount || 0);
    setSubtabDot('dot-adv-sec', on ? 'on' : '');
  } catch (e) { notifyLoaderError(e); }
}

async function start2FASetup() {
  try {
    const r = await req('/api/auth/2fa/setup', { method: 'POST', body: '{}' });
    document.getElementById('totp-qr-img').src = r.qrPng;
    document.getElementById('totp-secret-txt').innerText = r.secret;
    document.getElementById('totp-setup-area').style.display = 'block';
    document.getElementById('totp-recovery-box').style.display = 'none';
  } catch (err) { toast(err.message, 'err'); }
}

async function enable2FA(e) {
  e.preventDefault();
  const payload = {
    password: document.getElementById('totp-en-pass').value,
    code: document.getElementById('totp-en-code').value.trim(),
  };
  try {
    const r = await req('/api/auth/2fa/enable', { method: 'POST', body: JSON.stringify(payload) });
    document.getElementById('totp-en-pass').value = '';
    document.getElementById('totp-en-code').value = '';
    document.getElementById('totp-setup-area').style.display = 'none';
    if (r.recoveryCodes && r.recoveryCodes.length) {
      document.getElementById('totp-recovery-list').innerText = r.recoveryCodes.join('\n');
      document.getElementById('totp-recovery-box').style.display = 'block';
    }
    toast('Autenticación 2FA activada correctamente', 'ok');
    load2FA();
  } catch (err) { toast(err.message, 'err'); }
}

async function disable2FA(e) {
  e.preventDefault();
  const payload = {
    password: document.getElementById('totp-dis-pass').value,
    code: document.getElementById('totp-dis-code').value.trim(),
  };
  try {
    await req('/api/auth/2fa/disable', { method: 'POST', body: JSON.stringify(payload) });
    document.getElementById('totp-dis-pass').value = '';
    document.getElementById('totp-dis-code').value = '';
    document.getElementById('totp-recovery-box').style.display = 'none';
    toast('Autenticación 2FA desactivada', 'ok');
    load2FA();
  } catch (err) { toast(err.message, 'err'); }
}

// --- Punto 10: Firewall (nftables) e IPs bloqueadas ---
let fwCache = { rules: [], blockedIps: [] };

async function loadFirewall() {
  try {
    const r = await req('/api/network/firewall');
    const c = r.config || {};
    fwCache = c;
    document.getElementById('fw-enabled').checked = !!c.enabled;
    document.getElementById('fw-policy').value = c.defaultPolicy || 'drop';
    document.getElementById('fw-allow-lan').checked = c.allowLan !== false;
    document.getElementById('fw-allow-panel').checked = c.allowPanelPorts !== false;
    const tag = document.getElementById('fw-status-tag');
    if (tag) { tag.className = 'status-tag ' + (c.enabled ? 'status-green' : ''); tag.innerText = c.enabled ? 'ACTIVO' : 'DESACTIVADO'; }
    setSubtabDot('dot-net-fw', (c.enabled || (c.blockedIps && c.blockedIps.length)) ? 'on' : '');

    document.querySelector('#table-fw-rules tbody').innerHTML = (c.rules || []).map(rl => `<tr>
      <td><b>${esc(rl.name)}</b></td>
      <td><code>${esc(String(rl.proto || '').toUpperCase())}</code></td>
      <td><code>${esc(rl.port)}</code></td>
      <td>${esc(rl.srcCidr || 'Cualquiera')}</td>
      <td><span class="status-tag ${rl.action === 'accept' ? 'status-green' : 'status-red'}">${esc(String(rl.action || '').toUpperCase())}</span></td>
      <td>${rl.enabled ? 'Activa' : 'Inactiva'}</td>
      <td><div class="btn-group">
        <button type="button" class="wb-btn" data-act="fw-rule-edit" data-id="${esc(rl.id)}">Editar</button>
        <button type="button" class="wb-btn danger" data-act="fw-rule-del" data-id="${esc(rl.id)}">Eliminar</button>
      </div></td>
    </tr>`).join('') || '<tr><td colspan="7" style="color:var(--text-dim);">Sin reglas personalizadas</td></tr>';

    const blkRows = [];
    (r.loginBlockedIps || []).forEach(b => {
      blkRows.push(`<tr>
        <td><code>${esc(b.ip)}</code></td>
        <td><span class="status-tag status-yellow">Fuerza Bruta Login</span></td>
        <td>${Number(b.attempts || 8)} intentos fallidos</td>
        <td>Expira ${esc(b.expires || '')}</td>
        <td><button type="button" class="wb-btn primary" data-act="fw-unblock" data-ip="${esc(b.ip)}">Desbloquear</button></td>
      </tr>`);
    });
    (c.blockedIps || []).forEach(b => {
      blkRows.push(`<tr>
        <td><code>${esc(b.ip)}</code></td>
        <td><span class="status-tag status-red">Manual (nftables)</span></td>
        <td>${esc(b.reason || '-')}</td>
        <td>${esc(b.createdAt || '-')}</td>
        <td><button type="button" class="wb-btn primary" data-act="fw-unblock" data-ip="${esc(b.ip)}">Desbloquear</button></td>
      </tr>`);
    });
    document.querySelector('#table-fw-blocked tbody').innerHTML = blkRows.join('') || '<tr><td colspan="5" style="color:var(--text-dim);">No hay IPs bloqueadas actualmente</td></tr>';
  } catch (e) { notifyLoaderError(e); }
}

async function saveFirewallConfig(e) {
  e.preventDefault();
  const payload = {
    enabled: document.getElementById('fw-enabled').checked,
    defaultPolicy: document.getElementById('fw-policy').value,
    allowLan: document.getElementById('fw-allow-lan').checked,
    allowPanelPorts: document.getElementById('fw-allow-panel').checked,
  };
  try {
    await req('/api/network/firewall/config', { method: 'POST', body: JSON.stringify(payload) });
    toast('Firewall nftables actualizado', 'ok');
    loadFirewall();
  } catch (err) { toast(err.message, 'err'); }
}

function openFWRuleModal(id = '') {
  const rl = id ? (fwCache.rules || []).find(x => x.id === id) : null;
  document.getElementById('fwr-id').value = rl ? rl.id : '';
  document.getElementById('fwr-name').value = rl ? rl.name : '';
  document.getElementById('fwr-proto').value = rl ? rl.proto : 'tcp';
  document.getElementById('fwr-port').value = rl ? rl.port : '';
  document.getElementById('fwr-src').value = rl ? (rl.srcCidr || '') : '';
  document.getElementById('fwr-action').value = rl ? rl.action : 'accept';
  document.getElementById('fwr-enabled').checked = rl ? !!rl.enabled : true;
  showModal('modal-fw-rule');
}

async function addFWPreset(name, proto, port) {
  try {
    await req('/api/network/firewall/rule/save', { method: 'POST', body: JSON.stringify({ name, proto, port, action: 'accept', enabled: true }) });
    toast(`Regla '${name}' añadida`, 'ok');
    loadFirewall();
  } catch (err) { toast(err.message, 'err'); }
}

async function submitFWRule(e) {
  e.preventDefault();
  const payload = {
    id: document.getElementById('fwr-id').value,
    name: document.getElementById('fwr-name').value.trim(),
    proto: document.getElementById('fwr-proto').value,
    port: document.getElementById('fwr-port').value.trim(),
    srcCidr: document.getElementById('fwr-src').value.trim(),
    action: document.getElementById('fwr-action').value,
    enabled: document.getElementById('fwr-enabled').checked,
  };
  try {
    await req('/api/network/firewall/rule/save', { method: 'POST', body: JSON.stringify(payload) });
    closeModal('modal-fw-rule');
    toast('Regla de firewall guardada', 'ok');
    loadFirewall();
  } catch (err) { toast(err.message, 'err'); }
}

async function deleteFWRule(id) {
  const ok = await uiConfirm('Eliminar Regla de Firewall', '¿Eliminar esta regla de nftables? El cambio se aplica inmediatamente.', true);
  if (!ok) return;
  try {
    await req('/api/network/firewall/rule/delete', { method: 'POST', body: JSON.stringify({ id }) });
    toast('Regla eliminada', 'ok');
    loadFirewall();
  } catch (err) { toast(err.message, 'err'); }
}

async function blockIPSubmit(e) {
  e.preventDefault();
  const payload = {
    ip: document.getElementById('fw-block-ip').value.trim(),
    reason: document.getElementById('fw-block-reason').value.trim(),
  };
  try {
    await req('/api/network/firewall/block', { method: 'POST', body: JSON.stringify(payload) });
    document.getElementById('fw-block-ip').value = '';
    document.getElementById('fw-block-reason').value = '';
    toast(`IP ${payload.ip} bloqueada en nftables`, 'ok');
    loadFirewall();
  } catch (err) { toast(err.message, 'err'); }
}

async function unblockIP(ip) {
  const ok = await uiConfirm('Desbloquear IP', `¿Desbloquear la dirección IP ${ip} en el firewall / protección de login?`, false);
  if (!ok) return;
  try {
    await req('/api/network/firewall/unblock', { method: 'POST', body: JSON.stringify({ ip }) });
    toast(`IP ${ip} desbloqueada`, 'ok');
    loadFirewall();
  } catch (err) { toast(err.message, 'err'); }
}

// --- Punto 11: WebDAV y SFTP ---
async function loadWebDAV() {
  try {
    const r = await req('/api/shares/webdav');
    const c = r.config || {};
    document.getElementById('wd-enabled').checked = !!c.enabled;
    document.getElementById('wd-tls').checked = c.tls !== false;
    document.getElementById('wd-ro').checked = !!c.readOnly;
    document.getElementById('wd-port').value = c.port || 5006;
    document.getElementById('wd-root').value = c.rootPath || ((r.mounts && r.mounts[0]) || '/data');
    document.getElementById('wd-user').value = c.username || 'admin';
    document.getElementById('wd-pass').value = '';
    const tag = document.getElementById('webdav-status-tag');
    if (tag) { tag.className = 'status-tag ' + (r.running ? 'status-green' : ''); tag.innerText = r.running ? `ACTIVO (:${c.port || 5006})` : 'INACTIVO'; }
    const proto = c.tls !== false ? 'https' : 'http';
    const prev = document.getElementById('wd-url-preview');
    if (prev) prev.innerText = c.enabled ? `URL WebDAV: ${proto}://${location.hostname}:${c.port || 5006}/` : '';
    setSubtabDot('dot-shr-webdav', c.enabled ? 'on' : '');
  } catch (e) { notifyLoaderError(e); }
}

async function saveWebDAV(e) {
  e.preventDefault();
  const payload = {
    enabled: document.getElementById('wd-enabled').checked,
    tls: document.getElementById('wd-tls').checked,
    readOnly: document.getElementById('wd-ro').checked,
    port: parseInt(document.getElementById('wd-port').value, 10) || 5006,
    rootPath: document.getElementById('wd-root').value.trim(),
    username: document.getElementById('wd-user').value.trim(),
    password: document.getElementById('wd-pass').value,
  };
  try {
    await req('/api/shares/webdav', { method: 'POST', body: JSON.stringify(payload) });
    toast('Configuración WebDAV aplicada', 'ok');
    loadWebDAV();
  } catch (err) { toast(err.message, 'err'); }
}

async function loadSFTP() {
  try {
    const r = await req('/api/shares/sftp');
    const c = r.config || {};
    document.getElementById('sftp-enabled').checked = !!c.enabled;
    document.getElementById('sftp-chroot').checked = !!c.chrootEnabled;
    document.getElementById('sftp-root').value = c.rootPath || ((r.mounts && r.mounts[0]) || '/data');
    document.getElementById('sftp-users').value = c.allowUsers || '';
    const tag = document.getElementById('sftp-status-tag');
    if (tag) { tag.className = 'status-tag ' + (c.enabled && r.sshActive ? 'status-green' : ''); tag.innerText = c.enabled ? (r.sshActive ? 'ACTIVO (:22)' : 'CONFIGURADO') : 'INACTIVO'; }
  } catch (e) { notifyLoaderError(e); }
}

async function saveSFTP(e) {
  e.preventDefault();
  const payload = {
    enabled: document.getElementById('sftp-enabled').checked,
    chrootEnabled: document.getElementById('sftp-chroot').checked,
    rootPath: document.getElementById('sftp-root').value.trim(),
    allowUsers: document.getElementById('sftp-users').value.trim(),
  };
  try {
    await req('/api/shares/sftp', { method: 'POST', body: JSON.stringify(payload) });
    toast('Configuración SFTP guardada', 'ok');
    loadSFTP();
  } catch (err) { toast(err.message, 'err'); }
}

// --- Punto 12: Enlaces Temporales Públicos ---
let publicLinksCache = [];

function buildPublicLinkURL(id) {
  return `${location.origin}/s/${id}`;
}

async function loadPublicLinks() {
  const tbody = document.querySelector('#table-public-links tbody');
  if (!tbody) return;
  try {
    const r = await req('/api/files/links');
    publicLinksCache = r.links || [];
    tbody.innerHTML = publicLinksCache.map(l => {
      const dlTxt = l.maxDownloads > 0 ? `${l.downloads}/${l.maxDownloads}` : `${l.downloads} (∞)`;
      return `<tr>
        <td><b>${l.isDir ? '📁' : '📄'} ${esc(l.name)}</b></td>
        <td><code>${esc(l.path)}</code></td>
        <td>${l.hasPassword ? '<span class="status-tag status-green">Protegido</span>' : 'Abierto'}</td>
        <td>${dlTxt}</td>
        <td>${l.expiresAt ? esc(l.expiresAt.replace('T', ' ').slice(0, 16)) : 'Sin límite'}</td>
        <td><div class="btn-group">
          <button type="button" class="wb-btn primary" data-act="plink-copy" data-id="${esc(l.id)}">Copiar URL</button>
          <button type="button" class="wb-btn danger" data-act="plink-del" data-id="${esc(l.id)}">Revocar</button>
        </div></td>
      </tr>`;
    }).join('') || '<tr><td colspan="6" style="color:var(--text-dim);">Sin enlaces temporales activos — pulsa 🔗 en cualquier archivo o carpeta</td></tr>';
  } catch (e) { notifyLoaderError(e); }
}

function openShareLinkModal(path) {
  document.getElementById('slink-path').value = path;
  document.getElementById('slink-path-lbl').innerText = path;
  document.getElementById('slink-hours').value = 24;
  document.getElementById('slink-maxdl').value = 0;
  document.getElementById('slink-pass').value = '';
  document.getElementById('slink-result-wrap').style.display = 'none';
  showModal('modal-share-link');
}

async function submitShareLink(e) {
  e.preventDefault();
  const payload = {
    path: document.getElementById('slink-path').value,
    expireHours: parseInt(document.getElementById('slink-hours').value, 10) || 0,
    maxDownloads: parseInt(document.getElementById('slink-maxdl').value, 10) || 0,
    password: document.getElementById('slink-pass').value,
  };
  try {
    const r = await req('/api/files/links/create', { method: 'POST', body: JSON.stringify(payload) });
    const url = buildPublicLinkURL(r.link.id);
    document.getElementById('slink-result-url').value = url;
    document.getElementById('slink-result-wrap').style.display = 'block';
    toast('Enlace temporal generado', 'ok');
    loadPublicLinks();
  } catch (err) { toast(err.message, 'err'); }
}

function copyShareLinkResult() {
  const inp = document.getElementById('slink-result-url');
  if (inp && inp.value) {
    navigator.clipboard?.writeText(inp.value).then(() => toast('Enlace copiado', 'ok')).catch(() => { inp.select(); document.execCommand('copy'); toast('Enlace copiado', 'ok'); });
  }
}

function copyPublicLinkById(id) {
  const url = buildPublicLinkURL(id);
  navigator.clipboard?.writeText(url).then(() => toast('Enlace copiado al portapapeles', 'ok')).catch(() => toast(url, 'info'));
}

async function deletePublicLink(id) {
  const ok = await uiConfirm('Revocar Enlace Público', '¿Revocar permanentemente este enlace temporal /s/? Dejará de funcionar de inmediato.', true);
  if (!ok) return;
  try {
    await req('/api/files/links/delete', { method: 'POST', body: JSON.stringify({ id }) });
    toast('Enlace revocado', 'ok');
    loadPublicLinks();
  } catch (err) { toast(err.message, 'err'); }
}

async function prunePublicLinks() {
  try {
    const r = await req('/api/files/links/prune', { method: 'POST', body: '{}' });
    toast(`Limpieza completada (${r.removed || 0} enlaces eliminados)`, 'ok');
    loadPublicLinks();
  } catch (err) { toast(err.message, 'err'); }
}


// ================================================================ v2.1.0 FEATURES

function setRecyclePresetDays(d) {
  const el = document.getElementById('rec-pol-days');
  if (el) el.value = String(d);
}

async function syncDualESPNow() {
  try {
    const r = await req('/api/storage/esp/sync', { method: 'POST', body: '{}' });
    toast(r.output || 'ESP secundaria sincronizada correctamente', 'ok');
    if (typeof loadHome === 'function') loadHome();
    if (typeof loadStorage === 'function') loadStorage();
  } catch (err) { toast(err.message, 'err'); }
}

async function openRaidReplaceWizard(arrName) {
  const title = document.getElementById('raid-rep-title');
  const body = document.getElementById('raid-rep-body');
  if (title) title.innerText = 'Asistente guiado de reemplazo — /dev/' + arrName;
  if (body) body.innerHTML = '<div style="color:var(--text-dim);">Analizando array y discos disponibles...</div>';
  openModal('modal-raid-replace');
  try {
    const plan = await req('/api/storage/raid/replace/plan?array=' + encodeURIComponent(arrName));
    const arr = plan.array || {};
    const members = arr.devices || [];
    const cands = plan.candidates || [];
    const memRows = members.map(m => {
      const tag = m.faulty ? '<span class="status-tag status-red">FALLIDO</span>' : (m.spare ? '<span class="status-tag status-yellow">SPARE</span>' : '<span class="status-tag status-green">ACTIVO</span>');
      const acts = plan.isSystem ? '<span style="color:var(--text-dim);font-size:11px;">Protegido (SO)</span>' :
        (m.faulty ? `<button type="button" class="wb-btn danger" onclick="raidReplaceStepExec('${esc(arrName)}','remove','${esc(m.name)}')">2. Retirar</button>` :
        `<button type="button" class="wb-btn" onclick="raidReplaceStepExec('${esc(arrName)}','mark-faulty','${esc(m.name)}')">1. Marcar fallido</button>`);
      return `<tr><td><code>/dev/${esc(m.name)}</code></td><td>${esc(m.role)}</td><td>${tag}</td><td>${acts}</td></tr>`;
    }).join('') || '<tr><td colspan="4" style="color:var(--text-dim);">Sin miembros reportados</td></tr>';
    const candOpts = cands.map(d => `<option value="${esc(d.name)}">/dev/${esc(d.name)} — ${esc(d.model || '-')} (${formatBytes(d.size || 0)}${d.rota ? ', HDD' : ', SSD'})</option>`).join('');
    body.innerHTML = `
      <div style="font-size:12px; color:var(--text-dim); margin-bottom:10px;">${esc(plan.hint || '')}</div>
      <div style="margin-bottom:8px;"><b>Estado:</b> <code>/dev/${esc(arrName)}</code> (${esc((arr.level || '').toUpperCase())}) — ${plan.degraded ? '<span class="status-tag status-red">DEGRADADO ' + esc(arr.status || '') + '</span>' : '<span class="status-tag status-green">' + esc(arr.status || 'OK') + '</span>'}</div>
      <table class="wb-table" style="margin-bottom:12px;">
        <thead><tr><th>Miembro</th><th>Rol</th><th>Estado</th><th>Acción</th></tr></thead>
        <tbody>${memRows}</tbody>
      </table>
      <div style="border-top:1px solid var(--border); padding-top:10px;">
        <div style="font-size:12px; font-weight:700; margin-bottom:6px;">3. Añadir disco sano de reemplazo</div>
        ${cands.length ? `<div style="display:flex; gap:8px; flex-wrap:wrap; align-items:center;">
          <select id="raid-rep-cand" class="form-control" style="flex:1; min-width:220px;">${candOpts}</select>
          <button type="button" class="wb-btn primary" onclick="raidReplaceAddSelected('${esc(arrName)}')">Añadir e iniciar reconstrucción</button>
        </div>` : '<div style="font-size:11px; color:var(--warning);">No hay discos libres sanos de tamaño suficiente detectados. Inserta una unidad nueva y vuelve a abrir este asistente.</div>'}
      </div>`;
  } catch (err) {
    if (body) body.innerHTML = `<div style="color:var(--danger);">Error: ${esc(err.message)}</div>`;
  }
}

async function raidReplaceAddSelected(arrName) {
  const dev = document.getElementById('raid-rep-cand')?.value || '';
  if (!dev) return;
  await raidReplaceStepExec(arrName, 'add-replacement', dev);
}

async function raidReplaceStepExec(arrName, step, dev) {
  const labelMap = {
    'mark-faulty': 'marcar como fallido /dev/' + dev,
    'remove': 'retirar /dev/' + dev,
    'add-replacement': 'añadir /dev/' + dev + ' para reconstruir',
  };
  const ok = await uiConfirm('Confirmar paso RAID', `¿Seguro que deseas ${labelMap[step] || step} en /dev/${arrName}?`, 'Confirmar', step !== 'add-replacement');
  if (!ok) return;
  try {
    const r = await req('/api/storage/raid/replace/step', { method: 'POST', body: JSON.stringify({ array: arrName, step, device: dev, confirm: arrName }) });
    toast(r.message || 'Paso completado', 'ok');
    openRaidReplaceWizard(arrName);
    if (typeof loadStorage === 'function') loadStorage();
  } catch (err) { toast(err.message, 'err'); }
}

// ---- Backup automático programado de configuración ----
async function loadConfigBackupSchedule() {
  try {
    const r = await req('/api/system/config-backup/schedule');
    const c = r.config || {};
    const vols = r.volumes || [];
    const en = document.getElementById('cfgbkp-enabled'); if (en) en.checked = !!c.enabled;
    const fq = document.getElementById('cfgbkp-freq'); if (fq) fq.value = c.freq || 'weekly';
    const wd = document.getElementById('cfgbkp-weekday'); if (wd) wd.value = String(c.weekday ?? 0);
    const hr = document.getElementById('cfgbkp-hour'); if (hr) hr.value = String(c.hour ?? 3);
    const rt = document.getElementById('cfgbkp-retention'); if (rt) rt.value = String(c.retention ?? 7);
    const sel = document.getElementById('cfgbkp-vol');
    if (sel) {
      sel.innerHTML = vols.map(v => `<option value="${esc(v)}">${esc(v)}</option>`).join('') || '<option value="">(Sin volúmenes)</option>';
      if (c.destMount && vols.includes(c.destMount)) sel.value = c.destMount;
    }
    const tag = document.getElementById('cfgbkp-status-tag');
    if (tag) {
      tag.className = 'status-tag ' + (c.enabled ? 'status-green' : '');
      tag.innerText = c.enabled ? 'ACTIVO' : 'DESACTIVADO';
    }
    const last = document.getElementById('cfgbkp-last');
    if (last) last.innerText = c.lastRun ? `Último: ${c.lastRun} (${c.lastStatus || '-'}) ${c.lastFile || ''}` : 'Sin ejecuciones todavía.';
    const tb = document.querySelector('#table-cfgbkp-files tbody');
    const files = r.files || [];
    if (tb) {
      tb.innerHTML = files.length ? files.map(f => `<tr><td><code>${esc(f.name)}</code></td><td>${formatBytes(f.size || 0)}</td><td>${esc(f.modTime || '')}</td><td><div class="btn-group"><a class="wb-btn" href="/api/system/config-backup/download?file=${encodeURIComponent(f.name)}">Descargar</a><button type="button" class="wb-btn danger" onclick="deleteConfigBackupFile('${esc(f.name)}')">Eliminar</button></div></td></tr>`).join('') :
        '<tr><td colspan="4" style="color:var(--text-dim);">Sin copias guardadas</td></tr>';
    }
  } catch (e) { notifyLoaderError(e); }
}

async function saveConfigBackupSchedule(e) {
  e.preventDefault();
  try {
    await req('/api/system/config-backup/schedule', { method: 'POST', body: JSON.stringify({
      enabled: !!document.getElementById('cfgbkp-enabled')?.checked,
      freq: document.getElementById('cfgbkp-freq')?.value || 'weekly',
      weekday: parseInt(document.getElementById('cfgbkp-weekday')?.value || '0', 10),
      hour: parseInt(document.getElementById('cfgbkp-hour')?.value || '3', 10),
      destMount: document.getElementById('cfgbkp-vol')?.value || '',
      subdir: '.jeconas-config-backups',
      retention: parseInt(document.getElementById('cfgbkp-retention')?.value || '7', 10),
    })});
    toast('Programación de backup de configuración guardada', 'ok');
    loadConfigBackupSchedule();
  } catch (err) { toast(err.message, 'err'); }
}

async function runConfigBackupNowUI() {
  try {
    const r = await req('/api/system/config-backup/run', { method: 'POST', body: '{}' });
    toast('Backup guardado: ' + (r.file || ''), 'ok');
    loadConfigBackupSchedule();
  } catch (err) { toast(err.message, 'err'); }
}

async function deleteConfigBackupFile(name) {
  const ok = await uiConfirm('Eliminar copia', '¿Eliminar la copia ' + name + '?', 'Eliminar', true);
  if (!ok) return;
  try {
    await req('/api/system/config-backup/delete', { method: 'POST', body: JSON.stringify({ file: name }) });
    toast('Copia eliminada', 'ok');
    loadConfigBackupSchedule();
  } catch (err) { toast(err.message, 'err'); }
}

// ---- Docker / Docker Compose (EXCLUSIVO x86-64) ----
let dockerTemplatesCache = [];
let dockerStacksCache = [];

function showDockerOutput(txt) {
  const el = document.getElementById('docker-output');
  if (!el) return;
  if (!txt) { el.style.display = 'none'; return; }
  el.style.display = 'block';
  el.innerText = txt;
}

async function loadDocker() {
  try {
    const r = await req('/api/docker/status');
    const tab = document.getElementById('apps-subtab-docker');
    if (!r.supported) {
      if (tab) tab.style.display = 'none';
      return;
    }
    if (tab) tab.style.display = '';
    const tag = document.getElementById('docker-status-tag');
    const instBox = document.getElementById('docker-install-box');
    const metaBar = document.getElementById('docker-meta-bar');
    const runWrap = document.getElementById('docker-runtime-wrap');
    dockerTemplatesCache = r.templates || [];
    dockerStacksCache = r.stacks || [];

    if (!r.installed) {
      if (tag) { tag.className = 'status-tag status-yellow'; tag.innerText = 'NO INSTALADO'; }
      if (instBox) instBox.style.display = 'block';
      if (metaBar) metaBar.style.display = 'none';
      if (runWrap) runWrap.style.display = 'none';
      const sel = document.getElementById('docker-install-vol');
      if (sel) sel.innerHTML = (r.volumes || []).map(v => `<option value="${esc(v)}">${esc(v)}</option>`).join('') || '<option value="">(Sin volúmenes de datos)</option>';
      return;
    }
    if (instBox) instBox.style.display = 'none';
    if (metaBar) metaBar.style.display = 'flex';
    if (runWrap) runWrap.style.display = 'block';
    if (tag) {
      tag.className = 'status-tag ' + (r.running ? 'status-green' : 'status-yellow');
      tag.innerText = r.running ? 'ACTIVO' : 'DETENIDO';
    }
    setSubtabDot('dot-app-docker', r.running ? 'on' : '');
    const mt = document.getElementById('docker-meta-txt');
    if (mt) mt.innerText = `${r.version || 'Docker'} · data-root: ${r.dataRoot || '-'} · Compose: ${r.compose ? 'OK' : 'no'}`;

    const tplSel = document.getElementById('docker-tpl-select');
    if (tplSel) {
      tplSel.innerHTML = '<option value="">Plantilla 1-clic...</option>' + dockerTemplatesCache.map(t => `<option value="${esc(t.id)}">${esc(t.name)} (:${esc(t.ports)})</option>`).join('');
    }
    const ctb = document.querySelector('#table-docker-containers tbody');
    const cs = r.containers || [];
    if (ctb) {
      ctb.innerHTML = cs.length ? cs.map(c => {
        const badge = c.state === 'running' ? '<span class="status-tag status-green">running</span>' : `<span class="status-tag">${esc(c.state || c.status)}</span>`;
        return `<tr><td><b>${esc(c.name)}</b><br><code style="font-size:10px;">${esc((c.id || '').slice(0, 12))}</code></td><td>${esc(c.image)}</td><td>${badge}</td><td style="font-size:11px;">${esc(c.ports || '-')}</td><td><div class="btn-group">
          <button type="button" class="wb-btn" onclick="dockerContainerAction('${esc(c.id)}','start')">▶</button>
          <button type="button" class="wb-btn" onclick="dockerContainerAction('${esc(c.id)}','stop')">⏹</button>
          <button type="button" class="wb-btn" onclick="dockerContainerAction('${esc(c.id)}','restart')">↻</button>
          <button type="button" class="wb-btn" onclick="dockerContainerLogs('${esc(c.id)}')">Logs</button>
          <button type="button" class="wb-btn danger" onclick="dockerContainerAction('${esc(c.id)}','remove')">🗑</button>
        </div></td></tr>`;
      }).join('') : '<tr><td colspan="5" style="color:var(--text-dim);">Sin contenedores</td></tr>';
    }
    const stb = document.querySelector('#table-docker-stacks tbody');
    if (stb) {
      stb.innerHTML = dockerStacksCache.length ? dockerStacksCache.map(s => `<tr><td><code>${esc(s.name)}</code></td><td><div class="btn-group">
        <button type="button" class="wb-btn" onclick="editDockerStack('${esc(s.name)}')">Editar</button>
        <button type="button" class="wb-btn" onclick="dockerStackAction('${esc(s.name)}','up')">Up</button>
        <button type="button" class="wb-btn" onclick="dockerStackAction('${esc(s.name)}','down')">Down</button>
        <button type="button" class="wb-btn danger" onclick="dockerStackAction('${esc(s.name)}','delete')">Eliminar</button>
      </div></td></tr>`).join('') : '<tr><td colspan="2" style="color:var(--text-dim);">Sin stacks guardados</td></tr>';
    }
    const itb = document.querySelector('#table-docker-images tbody');
    const imgs = r.images || [];
    if (itb) {
      itb.innerHTML = imgs.length ? imgs.map(i => `<tr><td>${esc(i.repository)}</td><td><code>${esc(i.tag)}</code></td><td>${esc(i.size)}</td></tr>`).join('') :
        '<tr><td colspan="3" style="color:var(--text-dim);">Sin imágenes</td></tr>';
    }
  } catch (err) {
    if (err && String(err.message || '').includes('x86-64')) {
      const tab = document.getElementById('apps-subtab-docker');
      if (tab) tab.style.display = 'none';
      return;
    }
    notifyLoaderError(err);
  }
}

async function installDocker() {
  const vol = document.getElementById('docker-install-vol')?.value || '';
  if (!vol) { toast('Selecciona un volumen de datos para Docker', 'err'); return; }
  const ok = await uiConfirm('Instalar Docker', `Se instalará docker.io + docker-compose en segundo plano usando ${vol}/.docker como data-root. ¿Continuar?`, 'Instalar');
  if (!ok) return;
  try {
    const r = await req('/api/docker/install', { method: 'POST', body: JSON.stringify({ dataVolume: vol }) });
    toast(r.message || 'Instalación iniciada', 'ok');
    setTimeout(loadDocker, 5000);
  } catch (err) { toast(err.message, 'err'); }
}

async function dockerServiceAction(action) {
  try {
    await req('/api/docker/service', { method: 'POST', body: JSON.stringify({ action }) });
    toast('Docker: ' + action + ' OK', 'ok');
    loadDocker();
  } catch (err) { toast(err.message, 'err'); }
}

async function dockerContainerAction(id, action) {
  if (action === 'remove') {
    const ok = await uiConfirm('Eliminar contenedor', '¿Eliminar forzosamente el contenedor ' + id.slice(0, 12) + '?', 'Eliminar', true);
    if (!ok) return;
  }
  try {
    await req('/api/docker/container', { method: 'POST', body: JSON.stringify({ id, action }) });
    toast('Contenedor: ' + action + ' OK', 'ok');
    loadDocker();
  } catch (err) { toast(err.message, 'err'); }
}

async function dockerContainerLogs(id) {
  try {
    const r = await req('/api/docker/container/logs?id=' + encodeURIComponent(id) + '&tail=120');
    showDockerOutput(r.logs || '(sin salida)');
  } catch (err) { toast(err.message, 'err'); }
}

function applyDockerTemplate(id) {
  if (!id) return;
  const t = dockerTemplatesCache.find(x => x.id === id);
  if (!t) return;
  const nEl = document.getElementById('docker-stack-name'); if (nEl) nEl.value = t.id;
  const yEl = document.getElementById('docker-stack-yaml'); if (yEl) yEl.value = t.yaml || '';
}

function editDockerStack(name) {
  const s = dockerStacksCache.find(x => x.name === name);
  if (!s) return;
  const nEl = document.getElementById('docker-stack-name'); if (nEl) nEl.value = s.name;
  const yEl = document.getElementById('docker-stack-yaml'); if (yEl) yEl.value = s.content || '';
}

async function saveDockerStack() {
  const name = document.getElementById('docker-stack-name')?.value.trim() || '';
  const content = document.getElementById('docker-stack-yaml')?.value || '';
  try {
    await req('/api/docker/stack/save', { method: 'POST', body: JSON.stringify({ name, content }) });
    toast('Stack ' + name + ' guardado', 'ok');
    loadDocker();
  } catch (err) { toast(err.message, 'err'); }
}

async function dockerStackActionCurrent(action) {
  const name = document.getElementById('docker-stack-name')?.value.trim() || '';
  if (!name) { toast('Indica el nombre del stack', 'err'); return; }
  await dockerStackAction(name, action);
}

async function dockerStackAction(name, action) {
  if (action === 'delete') {
    const ok = await uiConfirm('Eliminar stack', '¿Detener y eliminar el stack ' + name + '?', 'Eliminar', true);
    if (!ok) return;
  }
  try {
    const r = await req('/api/docker/stack/action', { method: 'POST', body: JSON.stringify({ name, action }) });
    showDockerOutput(r.output || 'OK');
    toast('Stack ' + name + ': ' + action + ' OK', 'ok');
    loadDocker();
  } catch (err) { toast(err.message, 'err'); }
}

async function dockerPrune() {
  const ok = await uiConfirm('Limpiar Docker', '¿Eliminar contenedores detenidos e imágenes huérfanas (sin tocar volúmenes de datos)?', 'Limpiar');
  if (!ok) return;
  try {
    const r = await req('/api/docker/prune', { method: 'POST', body: '{}' });
    showDockerOutput(r.output || 'OK');
    toast('Limpieza completada', 'ok');
    loadDocker();
  } catch (err) { toast(err.message, 'err'); }
}
