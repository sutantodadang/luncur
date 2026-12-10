(function () {
  async function requestSettingSecret(form, signal) {
    const response = await fetch(form.dataset.secretUrl, {
      method: "POST",
      body: new URLSearchParams({ _csrf: form.elements._csrf.value }),
      redirect: "error",
      signal,
    });
    if (!response.ok) throw new Error("Could not load the saved value.");
    const { value } = await response.json();
    if (signal.aborted || !form.isConnected) throw new Error("Settings page was closed.");
    return value;
  }

  async function copySettingSecret(value) {
    const clipboard = navigator.clipboard;
    if (clipboard.write && typeof ClipboardItem === "function") {
      const text = value.then((secret) => new Blob([secret], { type: "text/plain" }));
      // Start the write during the click, even if the value is still loading.
      try {
        await clipboard.write([new ClipboardItem({ "text/plain": text })]);
      } finally {
        await text.catch(() => {});
      }
    } else {
      await clipboard.writeText(await value);
    }
  }

  function bindSettingSecret(form, page) {
    const key = form.elements.key.value;
    const show = form.querySelector("[data-show-secret]");
    const copy = form.querySelector("[data-copy-secret]");
    const output = form.querySelector("pre");
    const status = form.querySelector('[role="status"]');
    let pending = null;

    function setVisible(value) {
      const visible = value !== null;
      output.textContent = value ?? "";
      output.hidden = !visible;
      show.textContent = visible ? "hide" : "show";
      show.setAttribute("aria-label", `${visible ? "Hide" : "Show"} ${key}`);
      show.setAttribute("aria-expanded", String(visible));
    }

    function clear() {
      pending?.abort();
      setVisible(null);
      status.textContent = "";
    }

    async function run(action, failure) {
      pending = new AbortController();
      const signal = pending.signal;
      show.setAttribute("aria-disabled", "true");
      copy.setAttribute("aria-disabled", "true");
      status.textContent = "Loading saved value…";
      try {
        await action(signal);
      } catch {
        if (!signal.aborted) status.textContent = failure;
      } finally {
        pending = null;
        show.removeAttribute("aria-disabled");
        copy.removeAttribute("aria-disabled");
      }
    }

    show.addEventListener("click", () => {
      if (pending) return;
      if (!output.hidden) {
        clear();
        return;
      }
      run(async (signal) => {
        const value = await requestSettingSecret(form, signal);
        if (signal.aborted) return;
        setVisible(value);
        status.textContent = "";
      }, "Could not load the saved value. Try again.");
    });

    copy.addEventListener("click", () => {
      if (pending) return;
      if (!navigator.clipboard) {
        status.textContent = "Clipboard unavailable. Use Show to copy the value manually.";
        return;
      }
      run(async (signal) => {
        const value = output.hidden ? requestSettingSecret(form, signal) : Promise.resolve(output.textContent);
        await copySettingSecret(value);
        if (!signal.aborted) status.textContent = "Copied";
      }, "Could not copy the saved value. Try again or use Show to copy it manually.");
    });

    window.addEventListener("pagehide", clear, { signal: page.signal });
    form.addEventListener("htmx:beforeCleanupElement", (event) => {
      if (event.target === form) clear();
    });
  }

  const fields = document.getElementById("settings-fields");
  if (!fields) return;
  const page = new AbortController();
  fields.addEventListener("htmx:beforeCleanupElement", (event) => {
    if (event.target === fields) page.abort();
  });
  fields.querySelectorAll("[data-secret-url]").forEach((form) => bindSettingSecret(form, page));
})();
