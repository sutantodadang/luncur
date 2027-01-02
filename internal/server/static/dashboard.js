/* The dashboard is server-rendered. Poll one authenticated fragment snapshot
 * per visible page and replace only changed, explicitly opted-in regions.
 * HTMX still handles actions/navigation; SSE still handles log streams. */
(function () {
  'use strict';
  const FAST = 5000;
  const SLOW = 15000;
  let timer, controller, generation = 0;
  const requests = new Set();

  const regionSelector = '[data-live]';
  const pageContent = () => document.getElementById('page-content');
  const activeTab = () => document.querySelector('.tab-link.active')?.getAttribute('href') || '';
  function snapshotURL() {
    // HTMX boosted forms can follow a 303 without updating the browser URL.
    // The rendered path and active tab identify the actual visible resource.
    const path = pageContent()?.dataset.pagePath || location.pathname;
    const url = new URL(path, location.origin);
    const tab = activeTab();
    if (tab) url.search = tab;
    return url.pathname + url.search;
  }
  const routeKey = () => snapshotURL();

  function refreshable() {
    const content = pageContent();
    return content && content.querySelector(regionSelector);
  }

  function interval() {
    return document.querySelector('[data-live="nodes-live"]') ? SLOW : FAST;
  }

  function cancel() {
    clearTimeout(timer);
    generation++;
    if (controller) controller.abort();
    controller = undefined;
  }

  function schedule(delay = interval()) {
    clearTimeout(timer);
    if (!document.hidden && refreshable() && requests.size === 0 && !controller) {
      timer = setTimeout(refresh, delay);
    }
  }

  // Do not discard an edited input when it blurs, a selected option, or a
  // focused/scrolled table. An explicit action gets priority over polling.
  function isDirty(region) {
    return Array.from(region.querySelectorAll('input, textarea, select')).some(el => {
      if (el.type === 'hidden' || el.readOnly || el.disabled) return false;
      if (el.type === 'checkbox' || el.type === 'radio') return el.checked !== el.defaultChecked;
      if (el.tagName === 'SELECT') {
        const defaults = Array.from(el.options).filter(option => option.defaultSelected);
        if (!el.multiple && defaults.length === 0) return el.selectedIndex !== 0;
        return Array.from(el.options).some(option => option.selected !== option.defaultSelected);
      }
      return el.value !== el.defaultValue;
    });
  }

  function canReplace(region) {
    const selection = window.getSelection();
    return !region.contains(document.activeElement) &&
      !region.querySelector('.htmx-request') &&
      !isDirty(region) &&
      !(selection && !selection.isCollapsed && region.contains(selection.anchorNode)) &&
      !Array.from(region.querySelectorAll('[data-live-keep]')).some(el => el.childElementCount || el.textContent.trim());
  }

  function disclosureKey(el, index) {
    return el.querySelector('summary a[href]')?.getAttribute('href') || el.id || String(index);
  }

  function replaceRegion(region, next) {
    if (!canReplace(region)) return false;
    // Preserve expanded projects/history and local table scroll positions.
    const open = new Map(Array.from(region.querySelectorAll('details'), (el, i) => [disclosureKey(el, i), el.open]));
    Array.from(next.querySelectorAll('details')).forEach((el, i) => {
      const key = disclosureKey(el, i);
      if (open.has(key)) el.open = open.get(key);
    });
    if (region.innerHTML === next.innerHTML) return false;
    const scrolled = Array.from(region.querySelectorAll('.table-scroll'), el => el.scrollLeft);
    const treeScroll = region.scrollTop;
    // Give HTMX a chance to clean up nested polling/listeners before removing
    // nodes. htmx.remove() runs its cleanup lifecycle.
    while (region.firstElementChild) htmx.remove(region.firstElementChild);
    region.replaceChildren(...Array.from(next.childNodes));
    htmx.process(region);
    region.scrollTop = treeScroll;
    Array.from(region.querySelectorAll('.table-scroll')).forEach((el, i) => { el.scrollLeft = scrolled[i] || 0; });
    return true;
  }

  async function refresh() {
    if (document.hidden || requests.size || controller || !refreshable()) return;
    const key = routeKey();
    const current = ++generation;
    const request = new AbortController();
    controller = request;
    const timeout = setTimeout(() => request.abort(), 10000);
    try {
      const response = await fetch(key, {
        credentials: 'same-origin',
        cache: 'no-store',
        signal: request.signal,
        headers: {'X-Luncur-Live': '1'}
      });
      // Login redirects and errors must never replace the current interface.
      if (!response.ok || response.redirected || response.headers.get('X-Luncur-Live') !== '1') return;
      const html = await response.text();
      if (current !== generation || key !== routeKey() || document.hidden || requests.size) return;
      const snapshot = new DOMParser().parseFromString(html, 'text/html');
      const regions = new Map(Array.from(snapshot.querySelectorAll(regionSelector), el => [el.dataset.live, el]));
      let changed = false;
      for (const region of document.querySelectorAll(regionSelector)) {
        const next = regions.get(region.dataset.live);
        if (next) changed = replaceRegion(region, next) || changed;
      }
      if (changed) document.dispatchEvent(new Event('luncur:live-updated'));
    } catch (error) {
      // A temporary offline state is not an action failure. Keep the current
      // snapshot and retry on the next interval or visibility/online event.
    } finally {
      clearTimeout(timeout);
      if (controller === request) controller = undefined;
      if (current === generation) schedule();
    }
  }

  // HTMX boosts a POST into a body swap by default, resetting the viewport.
  // When a successful POST returns the same resource and tab, swap only the
  // edited card (or main content) and restore scroll for that specific XHR
  // (never a poll).
  const mutations = new WeakMap();
  const submitForms = new WeakMap();
  function disableSubmit(form, on) {
    if (!form) return;
    form.dataset.submitting = on ? '1' : '';
    form.querySelectorAll('button[type="submit"], input[type="submit"]').forEach(btn => {
      if (on) {
        if (!btn.disabled) {
          btn.dataset.autoDisabled = '1';
          btn.disabled = true;
          btn.setAttribute('aria-busy', 'true');
        }
      } else if (btn.dataset.autoDisabled === '1') {
        delete btn.dataset.autoDisabled;
        btn.disabled = false;
        btn.removeAttribute('aria-busy');
      }
    });
  }
  function pageIdentity(doc, url) {
    const tab = doc.querySelector('.tab-link.active')?.getAttribute('href') || '';
    const app = doc.querySelector('#tab-content')?.dataset.appId;
    return app ? 'app:' + app + ':' + tab : (doc.getElementById('page-content')?.dataset.pagePath || url.pathname);
  }

  function isBackground(detail) {
    const trigger = detail.elt?.getAttribute('hx-trigger') || '';
    return trigger.includes('every') && !detail.boosted;
  }

  document.body.addEventListener('htmx:beforeRequest', e => {
    if (isBackground(e.detail)) return;
    requests.add(e.detail.xhr);
    cancel();
    const submitForm = e.detail.elt?.closest?.('form');
    if (submitForm && submitForm.dataset.submitting === '1') {
      e.preventDefault();
      return;
    }
    if (submitForm) {
      submitForms.set(e.detail.xhr, submitForm);
      disableSubmit(submitForm, true);
    }
    if (e.detail.boosted && e.detail.requestConfig?.verb === 'post') {
      mutations.set(e.detail.xhr, {
        identity: pageIdentity(document, location),
        section: e.detail.elt.closest("[data-mutation-section]")?.id,
        x: window.scrollX, y: window.scrollY
      });
    }
  });

  document.body.addEventListener('htmx:beforeSwap', e => {
    const saved = mutations.get(e.detail.xhr);
    if (!saved || !e.detail.shouldSwap || !pageContent()) return;
    const next = new DOMParser().parseFromString(e.detail.serverResponse, 'text/html');
    const url = new URL(e.detail.xhr.responseURL || location.href);
    if (!next.getElementById('page-content') || saved.identity !== pageIdentity(next, url)) return;
    saved.inPlace = true;
    // Independent editors can replace just their card. If the server
    // redirected with a warning/error, use the main content so its banner
    // and any related state are visible.
    const section = saved.section && document.getElementById(saved.section);
    const hasNotice = Array.from(url.searchParams.keys()).some(key => key !== 'tab');
    if (section && next.getElementById(saved.section) && !hasNotice) {
      e.detail.target = section;
      e.detail.selectOverride = '#' + saved.section;
    } else {
      e.detail.target = pageContent();
      e.detail.selectOverride = '#page-content';
    }
    e.detail.swapOverride = 'outerHTML show:none';
  });

  document.body.addEventListener('htmx:afterSettle', e => {
    if (isBackground(e.detail)) return;
    const saved = mutations.get(e.detail.xhr);
    if (saved?.inPlace) {
      mutations.delete(e.detail.xhr);
      window.luncurConsumeFlash?.();
      requestAnimationFrame(() => window.scrollTo(saved.x, saved.y));
    }
    initNavigation();
    schedule(saved?.inPlace ? 0 : interval());
  });

  // afterRequest is emitted on the original element and possibly an ancestor
  // when it was removed by the swap. Set.delete is intentionally idempotent.
  for (const name of ['htmx:afterRequest', 'htmx:sendError', 'htmx:responseError', 'htmx:timeout', 'htmx:sendAbort']) {
    document.body.addEventListener(name, e => {
      const submitForm = submitForms.get(e.detail.xhr);
      if (submitForm) {
        submitForms.delete(e.detail.xhr);
        disableSubmit(submitForm, false);
      }
      if (requests.delete(e.detail.xhr)) schedule();
    });
  }
  // HTMX history restores cached DOM without a normal network swap.
  document.body.addEventListener('htmx:historyRestore', () => {
    cancel();
    initNavigation();
    schedule(0);
  });
  document.addEventListener('visibilitychange', () => {
    cancel();
    if (!document.hidden) schedule(0);
  });
  window.addEventListener('online', () => schedule(0));

  function initNavigation() {
    const nav = document.getElementById('workspace-nav');
    if (nav) nav.classList.add('nav-ready');
  }
  document.body.addEventListener('click', e => {
    const toggle = e.target.closest('.mobile-nav-toggle');
    if (!toggle) return;
    const nav = document.getElementById('workspace-nav');
    const open = nav.classList.toggle('nav-open');
    toggle.setAttribute('aria-expanded', String(open));
  });
  initNavigation();
  schedule();
})();
