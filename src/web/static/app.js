if ("serviceWorker" in navigator) {
  navigator.serviceWorker.register("/sw.js").catch((error) => {
    console.warn("无法注册青笺的 Service Worker", error);
  });
}

window.addEventListener("pageshow", (event) => {
  if (event.persisted) window.location.reload();
});

document.querySelector("[data-confirm-delete]")?.addEventListener("submit", (event) => {
  if (!window.confirm("确定删除这篇笔记吗？")) event.preventDefault();
});

document.querySelector("[data-create-share]")?.addEventListener("submit", (event) => {
  if (!window.confirm("创建链接后，任何持有链接的人都能查看这篇笔记。确定分享吗？")) {
    event.preventDefault();
  }
});

function enableCopy(share) {
  const link = share.querySelector("a");
  const copy = share.querySelector("[data-copy-share]");
  const status = share.querySelector("[role=status]");
  link.textContent = link.href;
  copy.hidden = false;
  copy.addEventListener("click", async () => {
    try {
      await navigator.clipboard.writeText(link.href);
      status.textContent = "链接已复制";
    } catch {
      const selection = window.getSelection();
      const range = document.createRange();
      range.selectNodeContents(link);
      selection.removeAllRanges();
      selection.addRange(range);
      status.textContent = "请手动复制选中的链接";
    }
  });
}

document.querySelectorAll("[data-share-link]").forEach(enableCopy);

const sharesPane = document.querySelector("#shares-pane");
if (sharesPane) enableShares(sharesPane);

function enableShares(pane) {
  const notes = document.querySelector("#notes-pane");
  const shares = document.querySelector('[aria-controls="shares-pane"]');
  const previous = document.querySelector(".navigation-scroll a[aria-current]");
  const list = pane.querySelector(".shares-scroll");
  const back = document.querySelector(".mobile-back");
  const backHref = back.href;
  const originalEmptyState = document.querySelector(".empty-state");
  const editor = document.querySelector("#note-form");

  function showShares(active) {
    notes.hidden = active;
    pane.hidden = !active;
    (active ? previous : shares).removeAttribute("aria-current");
    (active ? shares : previous).setAttribute("aria-current", "page");
    back.href = active ? shares.href : backHref;
    back.lastChild.textContent = active ? "我的分享" : "笔记列表";
    if (!active && originalEmptyState) document.querySelector(".empty-state").replaceWith(originalEmptyState);
  }

  function syncShareStatus() {
    const currentPath = editor && new URL(editor.action).pathname;
    const sharedPaths = new Set();
    for (const link of list.querySelectorAll("h2 a")) {
      sharedPaths.add(link.pathname);
      if (link.pathname === currentPath) link.setAttribute("aria-current", "page");
    }
    for (const badge of notes.querySelectorAll(".share-badge")) {
      badge.hidden = !sharedPaths.has(badge.closest("a").pathname);
    }
    const panel = document.querySelector("[data-share-panel][data-shared]");
    if (panel && !sharedPaths.has(currentPath)) {
      panel.removeAttribute("data-shared");
      panel.querySelector("details").remove();
      panel.querySelector("[data-create-share]").hidden = false;
    }
  }

  async function refresh(form) {
    if (list.inert) return;
    list.inert = true;
    list.setAttribute("aria-busy", "true");
    try {
      const response = form
        ? await fetch(form.action, { method: "POST", body: new URLSearchParams(new FormData(form)) })
        : await fetch(shares.href);
      if (!response.ok) throw new Error();
      const page = new DOMParser().parseFromString(await response.text(), "text/html");
      const updated = page.querySelector(".shares-scroll");
      if (!updated || updated.dataset.owner !== list.dataset.owner) throw new Error();
      list.replaceChildren(...updated.childNodes);
      list.querySelectorAll("[data-share-link]").forEach(enableCopy);
      syncShareStatus();
      if (!pane.hidden && originalEmptyState) {
        document.querySelector(".empty-state").replaceWith(page.querySelector(".empty-state"));
      }
    } catch {
      const error = document.createElement("p");
      error.className = "notice error";
      error.setAttribute("role", "alert");
      error.textContent = "无法更新分享列表，请重试。";
      list.querySelector('[role="alert"]')?.remove();
      list.prepend(error);
    } finally {
      list.inert = false;
      list.removeAttribute("aria-busy");
    }
  }

  function plainClick(event) {
    return event.button === 0 && !event.ctrlKey && !event.metaKey && !event.shiftKey && !event.altKey;
  }

  shares.addEventListener("click", (event) => {
    if (!plainClick(event)) return;
    event.preventDefault();
    showShares(true);
    void refresh();
  });
  if (previous !== shares) previous.addEventListener("click", (event) => {
    if (!plainClick(event) || pane.hidden) return;
    event.preventDefault();
    showShares(false);
  });
  list.addEventListener("submit", (event) => {
    event.preventDefault();
    void refresh(event.target);
  });
}
