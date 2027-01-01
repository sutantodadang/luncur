(() => {
  'use strict';
  const $ = id => document.getElementById(id);
  const teamMode = document.documentElement.dataset.teamMode === 'true';
  const mutationsEnabled = teamMode && document.documentElement.dataset.mutations === 'true';
  const kinds = ['applications', 'deployments', 'builds', 'releases', 'cronjobs', 'jobs'];
  const names = {applications: 'Applications', deployments: 'Deployments', builds: 'Builds', releases: 'Releases', cronjobs: 'CronJobs', jobs: 'Jobs'};
  const resources = {applications: 'applications.luncur.dev', deployments: 'deployments.apps', builds: 'builds.luncur.dev', releases: 'releases.luncur.dev', cronjobs: 'cronjobs.batch', jobs: 'jobs.batch'};
  const data = new Map(), sources = new Map(), nodes = new Map();
  const pageSize = 50;
  let kind = 'applications', page = 0, connected = false, initialized = false, pendingRender = false;
  let stream, reconnectTimer, reconnectDelay = 1000, stopped = false, lastSeen = 0, attempts = 0;
  const tone = phase => ['Ready','Succeeded','Recorded','Watching','Connected'].includes(phase) ? 'ok' :
    ['Failed','Unavailable'].includes(phase) ? 'error' :
    ['Starting','Running','Progressing','Reconnecting','Syncing','Terminating'].includes(phase) ? 'warn' : 'neutral';
  function chip(el, text) {
    el.textContent = text;
    el.classList.remove('neutral', 'ok', 'warn', 'error');
    el.classList.add('chip', tone(text));
  }
  function schedule() {
    if (pendingRender) return;
    pendingRender = true;
    requestAnimationFrame(() => { pendingRender = false; render(); });
  }
  function message(text) { $('latest').textContent = text; }
  const editor = mutationsEnabled ? window.createNativeMutationEditor({
    row: key => data.get(key),
    releases: namespace => [...data.values()].filter(r => r.kind === 'releases' && r.namespace === namespace && r.phase !== 'Terminating'),
    available: key => connected && sources.get('applications')?.state === 'Watching' && data.has(key),
    accepted: row => message(row.namespace + '/' + row.name + ' · Desired state accepted; watching rollout'),
    unauthorized: () => disconnect()
  }) : null;
  if (editor) $('dashboard-mode').textContent = 'Team mode · Kubernetes RBAC';
  function validRow(row) {
    return row && kinds.includes(row.kind) && typeof row.key === 'string' && typeof row.uid === 'string' &&
      typeof row.name === 'string' && typeof row.namespace === 'string';
  }
  function validSource(source) { return source && kinds.includes(source.kind) && typeof source.namespace === 'string'; }
  function parse(event, callback) {
    try { callback(JSON.parse(event.data)); }
    catch (_) {
      // A broken stream must not be considered current; request a fresh snapshot.
      disconnect();
    }
  }
  function disconnect() {
    connected = false;
    chip($('connection'), 'Reconnecting');
    if (stream) { stream.close(); stream = null; }
    if (teamMode) {
      // A disconnected team session may have lost authorization. Remove
      // resource names, counts, details and ticker immediately, also on BFCache.
      if (editor) editor.clear();
      data.clear(); sources.clear(); initialized = false; page = 0;
      message('Access or connection lost · data cleared');
      render();
    } else schedule();
    // Explicit retry handles HTTP 503/closed EventSource as well as network errors.
    if (!reconnectTimer && !stopped) {
      reconnectTimer = setTimeout(() => { reconnectTimer = null; connect(); }, reconnectDelay + Math.floor(Math.random() * 400));
      reconnectDelay = Math.min(reconnectDelay * 2, 10000);
    }
  }
  function connect() {
    if (stopped) return;
    const current = new EventSource(attempts++ === 0 ? '/events' : '/events?reconnect=1');
    stream = current;
    const handle = (name, callback) => current.addEventListener(name, event => {
      if (stream !== current) return;
      lastSeen = Date.now();
      parse(event, callback);
    });
    handle('snapshot', s => {
      if (!s || !Array.isArray(s.rows) || !Array.isArray(s.sources)) throw new Error('invalid snapshot');
      const next = new Map(), nextSources = new Map();
      for (const row of s.rows) { if (!validRow(row)) throw new Error('invalid row'); next.set(row.key, row); }
      for (const src of s.sources) { if (!validSource(src)) throw new Error('invalid source'); nextSources.set(src.kind, src); }
      data.clear(); for (const [key, row] of next) data.set(key, row);
      sources.clear(); for (const [key, src] of nextSources) sources.set(key, src);
      initialized = connected = true; reconnectDelay = 1000;
      chip($('connection'), 'Connected');
      message('Snapshot received · ' + new Date().toLocaleTimeString());
      schedule();
    });
    handle('upsert', row => {
      if (!connected || !validRow(row)) throw new Error('invalid delta');
      data.set(row.key, row);
      message(row.namespace + '/' + row.name + ' · ' + row.phase);
      schedule();
    });
    handle('delete', row => {
      if (!connected || !row || typeof row.key !== 'string') throw new Error('invalid delete');
      const old = data.get(row.key);
      if (old && old.uid === row.uid) { data.delete(row.key); message(old.namespace + '/' + old.name + ' · Removed'); schedule(); }
    });
    handle('source', src => {
      if (!connected || !validSource(src)) throw new Error('invalid source');
      sources.set(src.kind, src); message(names[src.kind] + ' · ' + src.state); schedule();
    });
    handle('heartbeat', () => {});
    handle('access-lost', () => { if (teamMode) disconnect(); });
    current.onerror = () => { if (stream === current) disconnect(); };
  }

  function choose(value) {
    kind = value; page = 0; $('phase').value = ''; $('search').value = '';
    for (const b of document.querySelectorAll('.nav-item')) {
      const active = b.dataset.kind === kind;
      b.classList.toggle('active', active);
      if (active) b.setAttribute('aria-current','page'); else b.removeAttribute('aria-current');
    }
    schedule();
  }
  for (const b of document.querySelectorAll('.nav-item')) b.addEventListener('click', () => choose(b.dataset.kind));
  $('search').addEventListener('input', () => { page = 0; schedule(); });
  $('phase').addEventListener('change', () => { page = 0; schedule(); });
  $('previous').addEventListener('click', () => { if (page > 0) page--; schedule(); });
  $('next').addEventListener('click', () => { page++; schedule(); });

  function createRow(key) {
    const node = $('resource-template').content.firstElementChild.cloneNode(true);
    node.dataset.key = key;
    if (editor) node.querySelector('.edit-app').addEventListener('click', event => editor.open(key, event.currentTarget));
    node.querySelector('.copy').addEventListener('click', async () => {
      const button = node.querySelector('.copy');
      try {
        await navigator.clipboard.writeText(node.querySelector('.command').textContent.replace(/^\$ /, ''));
        button.textContent = 'Copied';
      } catch (_) { button.textContent = 'Select command'; }
      setTimeout(() => { button.textContent = 'Copy'; }, 1400);
    });
    return node;
  }
  function put(node, selector, value) {
    const el = node.querySelector(selector);
    const text = String(value || '—');
    if (el.textContent !== text) el.textContent = text;
  }
  function updateRow(node, row) {
    put(node, '.name', row.name);
    put(node, '.resource-namespace', row.namespace);
    const status = node.querySelector('.phase');
    if (status.textContent !== row.phase) chip(status, row.phase);
    put(node, '.summary', row.replicasKnown ? row.available + ' / ' + row.desired + (row.kind === 'jobs' ? ' completed' : ' available') :
      (row.release ? 'Release ' + row.release : row.owner ? (row.kind === 'jobs' ? 'CronJob ' : 'App ') + row.owner : row.revision ? 'Pinned revision' : '—'));
    put(node, '.created', row.created ? new Date(row.created).toLocaleString() : '—');
    put(node, '.image', row.image || (row.release ? 'Release ' + row.release : '—'));
    put(node, '.revision', row.revision || (row.owner ? (row.kind === 'jobs' ? 'CronJob ' : 'App ') + row.owner : row.release ? 'Release ' + row.release : '—'));
    put(node, '.command', '$ kubectl -n ' + row.namespace + ' get ' + resources[row.kind] + ' ' + row.name + ' -o yaml');
    const edit = node.querySelector('.edit-app');
    edit.hidden = !editor || row.kind !== 'applications';
    edit.disabled = !editor || !connected || sources.get('applications')?.state !== 'Watching' || row.phase === 'Terminating';
  }
  function render() {
    if ((kind === 'jobs' || kind === 'cronjobs') && !sources.has(kind)) {
      choose('applications');
    }
    const counts = Object.fromEntries(kinds.map(k => [k, 0]));
    for (const row of data.values()) counts[row.kind]++;
    for (const k of kinds) {
      const src = sources.get(k);
      if (k === 'jobs' || k === 'cronjobs') {
        $('nav-' + k).hidden = !src;
        $('total-' + k).hidden = !src;
      }
      const label = initialized && !src ? 'Not configured' : !connected && initialized ? 'Disconnected' : src ? src.state : 'Syncing';
      const number = initialized && src ? String(counts[k]) : '—';
      $('count-' + k).textContent = number;
      $('metric-' + k).textContent = number;
      $('watch-' + k).textContent = label;
    }
    const src = sources.get(kind);
    $('page-title').textContent = names[kind];
    $('breadcrumb').textContent = 'Kubernetes / ' + (src ? src.namespace + ' / ' : '') + names[kind];
    $('namespace').textContent = src ? src.namespace : initialized ? 'Not configured' : 'Waiting for namespace…';
    chip($('source-status'), initialized && !src ? 'Not configured' : !connected && initialized ? 'Reconnecting' : src ? src.state : 'Syncing');
    const notice = $('connection-notice');
    const stale = !connected || !src || src.state !== 'Watching';
    notice.hidden = !stale;
    if (stale) {
      notice.textContent = !connected ? (teamMode ? 'Waiting for authorized connection. If access is lost, reload to sign in again or check namespace permissions.' : initialized ? 'Connection lost. Showing last known data; reconnecting automatically.' : 'Waiting for the first Kubernetes snapshot.') :
        !src ? 'This resource watch is not configured. Start the dashboard with --build-namespace to include Builds.' :
        'Kubernetes watch ' + src.state.toLowerCase() + '. Last known data may be incomplete or stale. Check namespace, CRD and RBAC.';
    }
    const term = $('search').value.trim().toLowerCase(), phase = $('phase').value;
    const filtered = Array.from(data.values()).filter(r => r.kind === kind &&
      (!phase || r.phase === phase) && (!term || [r.name,r.namespace,r.image,r.release,r.revision,r.owner].some(v => v && v.toLowerCase().includes(term))));
    filtered.sort((a,b) => a.name.localeCompare(b.name) || a.namespace.localeCompare(b.namespace));
    const pages = Math.max(1, Math.ceil(filtered.length / pageSize));
    page = Math.min(page, pages - 1);
    const visible = filtered.slice(page * pageSize, (page + 1) * pageSize);
    const keys = new Set(visible.map(r => r.key));
    for (const [key,node] of nodes) if (!keys.has(key)) { node.remove(); nodes.delete(key); }
    const container = $('rows');
    let cursor = container.firstElementChild;
    for (const row of visible) {
      let node = nodes.get(row.key);
      // A recreated object with the same name must not retain old disclosure state.
      if (node && node.dataset.uid !== row.uid) { if (cursor === node) cursor = node.nextElementSibling; node.remove(); nodes.delete(row.key); node = null; }
      if (!node) { node = createRow(row.key); node.dataset.uid = row.uid; nodes.set(row.key, node); }
      updateRow(node, row);
      if (node !== cursor) container.insertBefore(node, cursor);
      cursor = node.nextElementSibling;
    }
    $('result-count').textContent = filtered.length + ' of ' + counts[kind] + ' items';
    $('empty').hidden = visible.length !== 0;
    $('empty').textContent = !initialized ? 'Waiting for resources.' : stale ? 'No cached resources. Watch is not current.' :
      term || phase ? 'No resources match the filters.' : 'No ' + names[kind].toLowerCase() + ' in this namespace.';
    $('pagination').hidden = pages === 1;
    $('page-info').textContent = (page + 1) + ' / ' + pages;
    $('previous').disabled = page === 0;
    $('next').disabled = page + 1 >= pages;
  }

  function theme(value) {
    document.documentElement.dataset.theme = value;
    $('theme').textContent = value === 'dark' ? 'Light theme' : 'Dark theme';
    try { localStorage.setItem('luncur-native-theme',value); } catch (_) {}
  }
  try { theme(localStorage.getItem('luncur-native-theme') === 'light' ? 'light' : 'dark'); } catch (_) { theme('dark'); }
  $('theme').addEventListener('click', () => theme(document.documentElement.dataset.theme === 'dark' ? 'light' : 'dark'));
  window.addEventListener('pagehide', () => { stopped = true; if (stream) stream.close(); if (reconnectTimer) clearTimeout(reconnectTimer); reconnectTimer = null; if (teamMode) disconnect(); });
  window.addEventListener('pageshow', event => { if (event.persisted) { stopped = false; disconnect(); } });
  // Only checks the browser connection, never polls the Kubernetes API.
  const checkStream = () => { if (!stopped && connected && !document.hidden && Date.now() - lastSeen > 45000) disconnect(); };
  setInterval(checkStream, 15000);
  document.addEventListener('visibilitychange', checkStream);
  render(); connect();
})();
