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

for (const share of document.querySelectorAll("[data-share-link]")) {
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
