// The editor is kept outside the keyed SSE rows so a live delta never replaces
// a draft, its focus or the document's scroll position.
window.createNativeMutationEditor = function (dashboard) {
  'use strict';
  const $ = id => document.getElementById(id);
  const dialog = $('mutation-dialog'), form = $('mutation-form'), action = $('mutation-action');
  const notice = $('mutation-status'), apply = $('mutation-apply'), retry = $('mutation-retry');
  let key, editedRow, state, releases, controller, openingPosition, busy = false, blocked = false, epoch = 0;
  const fields = ['mutation-replicas','mutation-configmaps','mutation-secrets','mutation-image','mutation-release'];
  const quote = text => "'" + text.replace(/'/g, "'\"'\"'") + "'";
  const refs = id => $(id).value.split(/\r?\n/).map(x => x.trim()).filter(Boolean);
  const dns = name => name.length <= 253 && /^[a-z0-9](?:[-a-z0-9.]*[a-z0-9])?$/.test(name) &&
    name.split('.').every(part => /^[a-z0-9](?:[-a-z0-9]*[a-z0-9])?$/.test(part));
  const validRefs = items => items.length <= 32 && new Set(items).size === items.length && items.every(dns);
  const equal = (a, b) => JSON.stringify(a) === JSON.stringify(b);
  const endpoint = name => '/api/applications/' + encodeURIComponent(name) + '/mutation';
  function status(text) { notice.textContent = text; notice.hidden = !text; }
  function clear() {
    epoch++;
    if (controller) controller.abort();
    controller = null; key = editedRow = state = releases = null; busy = blocked = false;
    form.hidden = retry.hidden = true; apply.disabled = true;
    for (const field of fields) $(field).value = '';
    $('mutation-release-options').replaceChildren();
    $('mutation-context').textContent = $('mutation-preview').textContent = $('mutation-cli').textContent = '';
    status('');
    if (dialog.open) {
      const position = openingPosition;
      dialog.close();
      if (position) {
        // Some mobile browsers scroll when restoring the trigger's focus.
        // Restore the actual pre-dialog viewport instead of jumping to top.
        if (position.trigger?.isConnected) position.trigger.focus({preventScroll: true});
        window.scrollTo(position.x, position.y);
      }
    }
    openingPosition = null;
  }
  function setBusy(value) {
    busy = value;
    for (const field of fields) $(field).disabled = value;
    action.disabled = $('mutation-reload').disabled = retry.disabled = value;
    apply.disabled = value || blocked || !state;
    apply.textContent = value ? 'Working…' : 'Apply change';
  }
  function options() {
    const term = $('mutation-release').value.toLowerCase();
    const matching = (releases || []).filter(r => !term || r.name.toLowerCase().includes(term)).slice(0, 100);
    $('mutation-release-options').replaceChildren(...matching.map(r => {
      const option = document.createElement('option');
      option.value = r.name; option.label = r.image || r.name;
      return option;
    }));
  }
  function payload() {
    if (!state || !editedRow) return null;
    const q = {uid: state.uid, resourceVersion: state.resourceVersion, action: action.value};
    const patch = {};
    let preview = '', changed = true;
    switch (action.value) {
      case 'scale': {
        if (state.autoscaling || state.scheduled || $('mutation-replicas').value === '') return null;
        const n = Number($('mutation-replicas').value);
        if (!Number.isInteger(n) || n < 0 || n > 1000) return null;
        q.replicas = patch.replicas = n;
        changed = n !== state.replicas;
        preview = 'Replicas: ' + state.replicas + ' → ' + n + (n === 0 ? ' · pauses workload traffic' : '');
        break;
      }
      case 'environment':
        q.configMapRefs = patch.configMapRefs = refs('mutation-configmaps');
        q.secretRefs = patch.secretRefs = refs('mutation-secrets');
        if (!validRefs(q.configMapRefs) || !validRefs(q.secretRefs)) return null;
        changed = !equal(q.configMapRefs, state.configMapRefs) || !equal(q.secretRefs, state.secretRefs);
        preview = 'ConfigMap references: ' + state.configMapRefs.length + ' → ' + q.configMapRefs.length +
          ' · Secret references: ' + state.secretRefs.length + ' → ' + q.secretRefs.length;
        break;
      case 'image': {
        const image = $('mutation-image').value;
        if (!image || image.length > 512 || /[\s?#\x00-\x1f\x7f]/.test(image) || image.includes('://')) return null;
        q.image = patch.image = image; patch.releaseRef = null;
        changed = state.image !== image || !!state.release;
        preview = (state.release?.name || state.image || '—') + ' → ' + image;
        break;
      }
      case 'release': {
        const release = releases.find(r => r.name === $('mutation-release').value);
        if (!release) return null;
        q.release = patch.releaseRef = {name: release.name, uid: release.uid}; patch.image = null;
        changed = state.release?.uid !== release.uid || !!state.image;
        preview = (state.release?.name || state.image || '—') + ' → ' + release.name + ' · ' + release.image;
        break;
      }
      default: return null;
    }
    return {q, patch, changed, preview};
  }
  function update() {
    for (const field of dialog.querySelectorAll('[data-operation]')) field.hidden = field.dataset.operation !== action.value;
    const value = payload();
    $('mutation-preview').textContent = value ? value.preview + (value.changed ? '' : ' · no change') : 'Choose valid values for this operation.';
    $('mutation-cli').textContent = value ? '$ kubectl -n ' + quote(editedRow.namespace) + ' patch applications.luncur.dev ' +
      quote(editedRow.name) + ' --type=merge -p ' + quote(JSON.stringify({
        metadata: {uid: state.uid, resourceVersion: state.resourceVersion}, spec: value.patch
      })) : 'Command appears after valid input.';
    $('mutation-copy').disabled = !value;
    apply.disabled = busy || blocked || !value?.changed;
  }
  async function errorText(response) {
    if (response.status === 401) {
      dashboard.unauthorized();
      return 'Authentication expired.';
    }
    // The mutation API deliberately returns only fixed error messages.
    if (response.headers.get('content-type')?.startsWith('application/json')) {
      const body = await response.json();
      if (typeof body.error === 'string') return body.error;
    }
    return 'Request failed. Check access or reload the current desired state.';
  }
  async function load() {
    const row = dashboard.row(key);
    if (!row || !dashboard.available(key) || (editedRow && row.uid !== editedRow.uid)) {
      status('Application is unavailable or was replaced. Close the editor and select the current resource.');
      form.hidden = true; retry.hidden = false; return;
    }
    editedRow = row;
    state = null; blocked = false; setBusy(true);
    form.hidden = retry.hidden = true; status('Loading desired state and permissions…');
    if (controller) controller.abort();
    controller = new AbortController(); const current = ++epoch;
    try {
      const response = await fetch(endpoint(row.name), {cache: 'no-store', redirect: 'error', credentials: 'same-origin', signal: controller.signal});
      if (current !== epoch) return;
      if (!response.ok) { const text = await errorText(response); if (current === epoch) { status(text); retry.hidden = false; } return; }
      const result = await response.json();
      if (current !== epoch) return;
      if (result.uid !== row.uid || typeof result.resourceVersion !== 'string' || !Array.isArray(result.configMapRefs) || !Array.isArray(result.secretRefs)) {
        status('Application identity changed. Close and reopen the current resource.'); retry.hidden = false; return;
      }
      state = result; releases = dashboard.releases(row.namespace);
      $('mutation-replicas').value = state.replicas;
      $('mutation-configmaps').value = state.configMapRefs.join('\n');
      $('mutation-secrets').value = state.secretRefs.join('\n');
      $('mutation-image').value = state.image || '';
      $('mutation-release').value = state.release?.name || '';
      action.querySelector('[value="scale"]').disabled = !!(state.autoscaling || state.scheduled);
      action.value = state.autoscaling || state.scheduled ? 'environment' : 'scale';
      options(); form.hidden = false;
      status(state.scheduled ? 'Scheduled workload. Change its cron configuration through Kubernetes.' : state.autoscaling ? 'Autoscaling owns replica count. Manual scale is disabled.' : '');
    } catch (_) {
      if (current === epoch) { status('Could not load desired state. Check the connection and retry.'); retry.hidden = false; }
    } finally {
      if (current === epoch) { setBusy(false); update(); }
    }
  }
  function open(nextKey, trigger) {
    if (!dashboard.available(nextKey)) return;
    clear(); key = nextKey; editedRow = dashboard.row(key);
    $('mutation-context').textContent = editedRow.namespace + '/' + editedRow.name;
    openingPosition = {x: window.scrollX, y: window.scrollY, trigger};
    dialog.showModal();
    window.scrollTo(openingPosition.x, openingPosition.y);
    load();
  }
  $('mutation-close').addEventListener('click', clear);
  dialog.addEventListener('cancel', event => { event.preventDefault(); clear(); });
  $('mutation-reload').addEventListener('click', load);
  retry.addEventListener('click', load);
  form.addEventListener('input', event => { if (event.target.id === 'mutation-release') options(); update(); });
  form.addEventListener('change', update);
  $('mutation-copy').addEventListener('click', async () => {
    try { await navigator.clipboard.writeText($('mutation-cli').textContent.replace(/^\$ /, '')); }
    catch (_) { status('Select and copy the command manually.'); }
  });
  form.addEventListener('submit', async event => {
    event.preventDefault();
    const proposed = payload();
    if (busy || blocked || !proposed?.changed || !dashboard.available(key)) return;
    const row = editedRow, current = ++epoch;
    controller = new AbortController(); setBusy(true); status('Submitting using your Kubernetes identity…');
    try {
      const response = await fetch(endpoint(row.name), {
        method: 'POST', credentials: 'same-origin', redirect: 'error', cache: 'no-store',
        headers: {'Content-Type': 'application/json'}, body: JSON.stringify(proposed.q), signal: controller.signal
      });
      if (current !== epoch) return;
      if (response.status !== 204) {
        const text = await errorText(response);
        if (current === epoch) { blocked = true; status(text); }
        return;
      }
      dashboard.accepted(row); clear();
    } catch (_) {
      if (current === epoch) { blocked = true; status('Write outcome unknown. Reload latest and inspect state before retrying.'); }
    } finally {
      if (current === epoch) { setBusy(false); update(); }
    }
  });
  return {open, clear};
};
