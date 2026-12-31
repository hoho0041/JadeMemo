const saveDelay = 1000;
const maxDelay = 10000;

function sameNote(a, b) {
  return a.title === b.title && a.body === b.body && a.category_id === b.category_id;
}

export function createAutosave({ read, save, report, online, setPending, initialStatus = "" }) {
  let saved = read();
  let savedStatus = initialStatus;
  let timer;
  let deadline;
  let inFlight;
  let composing = false;
  let stopped = false;
  let uncertain = false;
  let failure = "";

  const dirty = () => uncertain || !sameNote(read(), saved);
  const pending = () => !stopped && (Boolean(inFlight) || dirty());

  function refresh() {
    setPending(pending());
    if (stopped) return;
    report(inFlight ? "正在保存…" : !dirty() ? savedStatus :
      !online() ? "离线，联网后自动保存" : failure || "有未保存的更改");
  }

  function schedule() {
    clearTimeout(timer);
    refresh();
    if (!pending() || inFlight || !online() || failure) {
      deadline = undefined;
      return;
    }
    deadline ??= Date.now() + maxDelay;
    if (!composing) {
      const delay = Math.max(0, Math.min(saveDelay, deadline - Date.now()));
      timer = setTimeout(() => void saveOnce(false), delay);
    }
  }

  function changed() {
    failure = "";
    schedule();
  }

  function saveOnce(manual) {
    if (inFlight) return inFlight;
    deadline = undefined;
    const snapshot = read();
    failure = "";
    inFlight = Promise.resolve().then(() => save(snapshot)).then(() => {
      saved = snapshot;
      savedStatus = manual ? "已保存" : "已自动保存";
      uncertain = false;
      return true;
    }, (error) => {
      // A lost response can leave the server ahead of the last confirmed contents.
      if (!(error instanceof SaveRejected)) uncertain = true;
      if (sameNote(read(), snapshot)) {
        failure = error instanceof SaveRejected ? error.message : "保存失败，请重试";
      }
      return false;
    }).finally(() => {
      inFlight = undefined;
      schedule();
    });
    refresh();
    return inFlight;
  }

  async function flush(manual = false) {
    while (!stopped && (inFlight || dirty() || manual)) {
      clearTimeout(timer);
      if (composing || !online()) break;
      if (!await saveOnce(manual)) break;
      manual = false;
    }
    refresh();
    return !pending();
  }

  return {
    changed, pending, flush,
    composition(active) {
      composing = active;
      schedule();
    },
    stop() {
      stopped = true;
      clearTimeout(timer);
      refresh();
    },
  };
}

export class SaveRejected extends Error {}

export function enableAutosave(form) {
  const title = form.elements.namedItem("title");
  const body = form.elements.namedItem("body");
  const category = form.elements.namedItem("category_id");
  const draftKey = form.elements.namedItem("draft_key");
  const owner = form.elements.namedItem("note_owner");
  const status = document.querySelector("[data-save-status]");
  const updated = document.querySelector("[data-note-updated]");
  const deleteForm = document.querySelector("[data-confirm-delete]");
  const sharePanel = document.querySelector("[data-share-panel]");
  const createShareForm = sharePanel.querySelector("[data-create-share]");
  const navigationForms = document.querySelectorAll('form[action="/logout"], [data-create-category], [data-revoke-share]');
  const noteList = document.querySelector(".note-list");
  const filterID = noteList.dataset.categoryId;
  const filterQuery = filterID === "0" ? "" : "?category=" + filterID;
  const emptyList = noteList.querySelector(".sidebar-empty");
  const linkTemplate = document.querySelector("#note-link-template");
  let leaving = false;
  let deleting = false;

  function warnUnsaved(event) {
    event.preventDefault();
    event.returnValue = true;
  }

  const autosave = createAutosave({
    read: () => ({ title: title.value, body: body.value, category_id: category.value }),
    save: async (snapshot) => {
      const response = await fetch(form.action, {
        method: "POST",
        headers: { Accept: "application/json" },
        body: new URLSearchParams({ ...snapshot, draft_key: draftKey.value, note_owner: owner.value }),
        redirect: "error",
        signal: AbortSignal.timeout?.(20000),
      });
      if ([400, 401, 403, 413, 422].includes(response.status)) {
        throw new SaveRejected((await response.text()).trim());
      }
      if (response.status === 404) throw new SaveRejected("笔记已不存在，无法保存");
      if (!response.ok) throw new Error("Save failed");
      const note = await response.json();
      if (!/^\/notes\/[1-9][0-9]*$/.test(note.path)) throw new Error("Invalid note path");
      if (!deleting) showSavedNote(note);
    },
    report: (message) => {
      if (status.textContent !== message) status.textContent = message;
    },
    online: () => navigator.onLine,
    initialStatus: status.textContent,
    setPending: (pending) => {
      if (pending) window.addEventListener("beforeunload", warnUnsaved);
      else window.removeEventListener("beforeunload", warnUnsaved);
    },
  });

  function showSavedNote(note) {
    const path = note.path + filterQuery;
    if (form.getAttribute("action") !== path) {
      form.action = path;
      draftKey.value = "";
      history.replaceState(history.state, "", path);
      document.querySelector(".workspace-label").textContent = "编辑笔记";
      deleteForm.action = note.path + "/delete" + filterQuery;
      deleteForm.hidden = false;
      if (createShareForm) createShareForm.action = note.path + "/share" + filterQuery;
      sharePanel.hidden = false;
    }
    document.title = note.title + " · 青笺";
    updated.textContent = "更新于 " + note.fullDate;
    updated.hidden = false;
    const error = document.querySelector(".editor .notice.error");
    if (error) error.hidden = true;

    const shared = document.querySelector('.share-list a[aria-current="page"]');
    if (shared) {
      shared.textContent = note.title;
      const item = shared.closest("li");
      item.querySelector("small").textContent = updated.textContent;
      if (item.previousElementSibling) item.parentElement.prepend(item);
    }

    const current = noteList.querySelector('[aria-current="page"]');
    if (filterID !== "0" && filterID !== note.categoryId) {
      current?.remove();
      emptyList.hidden = Boolean(noteList.querySelector(".note-link"));
      return;
    }
    const link = current || linkTemplate.content.firstElementChild.cloneNode(true);
    if (!current) link.querySelector(".share-badge").hidden = !sharePanel.hasAttribute("data-shared");
    link.href = path;
    link.querySelector(".note-link-title").textContent = note.title;
    const excerpt = link.querySelector(".note-link-excerpt");
    excerpt.textContent = note.excerpt;
    excerpt.hidden = !note.excerpt;
    const date = link.querySelector(".note-link-date");
    date.textContent = note.shortDate;
    date.title = note.fullDate;
    emptyList.hidden = true;
    if (noteList.firstElementChild !== link) noteList.prepend(link);
  }

  form.addEventListener("input", autosave.changed);
  form.addEventListener("compositionstart", () => autosave.composition(true), true);
  form.addEventListener("compositionend", () => autosave.composition(false), true);
  form.addEventListener("submit", (event) => {
    event.preventDefault();
    if (!navigator.onLine && !autosave.pending()) {
      status.textContent = "请联网后再保存";
      return;
    }
    void autosave.flush(true);
  });
  window.addEventListener("online", () => { if (autosave.pending()) void autosave.flush(); });
  window.addEventListener("offline", autosave.changed);
  document.addEventListener("visibilitychange", () => {
    if (document.hidden && autosave.pending()) void autosave.flush();
  });

  async function saveBeforeLeaving(leave, allowDiscard = true) {
    if (leaving) return;
    leaving = true;
    const saved = await autosave.flush();
    leaving = false;
    if (deleting) return;
    if (!saved) {
      if (!allowDiscard || !window.confirm("还有改动未保存，确定离开并放弃这些改动吗？")) return;
      autosave.stop();
    }
    leave();
  }

  document.addEventListener("click", (event) => {
    if (event.defaultPrevented || event.button !== 0 || event.ctrlKey || event.metaKey ||
        event.shiftKey || event.altKey || !autosave.pending()) return;
    const link = event.target.closest(".sidebar a[href], .mobile-back[href]");
    if (!link || (link.target && link.target !== "_self") || link.hasAttribute("download")) return;
    event.preventDefault();
    void saveBeforeLeaving(() => window.location.assign(link.href));
  });

  for (const navigationForm of navigationForms) {
    navigationForm.addEventListener("submit", (event) => {
      if (!autosave.pending()) return;
      event.preventDefault();
      void saveBeforeLeaving(() => navigationForm.submit());
    });
  }

  createShareForm?.addEventListener("submit", (event) => {
    if (event.defaultPrevented || !autosave.pending()) return;
    event.preventDefault();
    void saveBeforeLeaving(() => createShareForm.submit(), false);
  });

  deleteForm.addEventListener("submit", (event) => {
    if (event.defaultPrevented) return;
    deleting = true;
    autosave.stop();
  });
}
