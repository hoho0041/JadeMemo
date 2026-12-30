if ("serviceWorker" in navigator) {
  navigator.serviceWorker.register("/sw.js").catch((error) => {
    console.warn("无法注册青笺的 Service Worker", error);
  });
}

window.addEventListener("pageshow", (event) => {
  if (event.persisted) window.location.reload();
});

const noteForm = document.querySelector("#note-form");

if (noteForm) {
  const title = document.querySelector("#note-title");
  const body = document.querySelector("#note-body");
  const saveStatus = document.querySelector("[data-save-status]");
  const initialTitle = title.value;
  const initialBody = body.value;
  const initialStatus = saveStatus.textContent;

  function warnUnsaved(event) {
    event.preventDefault();
    event.returnValue = true;
  }

  noteForm.addEventListener("input", () => {
    const dirty = title.value !== initialTitle || body.value !== initialBody;
    saveStatus.textContent = dirty ? "有未保存的更改" : initialStatus;
    if (dirty) {
      window.addEventListener("beforeunload", warnUnsaved);
    } else {
      window.removeEventListener("beforeunload", warnUnsaved);
    }
  });

  noteForm.addEventListener("submit", (event) => {
    if (!navigator.onLine) {
      event.preventDefault();
      saveStatus.textContent = "请联网后再保存";
      return;
    }
    window.removeEventListener("beforeunload", warnUnsaved);
  });

  const deleteForm = document.querySelector("[data-confirm-delete]");
  deleteForm?.addEventListener("submit", (event) => {
    if (window.confirm("确定删除这篇笔记吗？")) {
      window.removeEventListener("beforeunload", warnUnsaved);
    } else {
      event.preventDefault();
    }
  });
}
