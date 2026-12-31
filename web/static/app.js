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
