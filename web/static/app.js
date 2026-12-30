const installButton = document.querySelector("[data-install]");
let installPrompt;

if ("serviceWorker" in navigator) {
  navigator.serviceWorker.register("/sw.js").catch((error) => {
    console.warn("无法注册青笺的 Service Worker", error);
  });
}

if (installButton) {
  window.addEventListener("beforeinstallprompt", (event) => {
    event.preventDefault();
    installPrompt = event;
    installButton.hidden = false;
  });

  installButton.addEventListener("click", async () => {
    if (!installPrompt) return;
    const prompt = installPrompt;
    installPrompt = undefined;
    installButton.hidden = true;
    await prompt.prompt();
  });
}

window.addEventListener("pageshow", (event) => {
  if (event.persisted) window.location.reload();
});

const noteForm = document.querySelector("#note-form");

if (noteForm) {
  const title = document.querySelector("#note-title");
  const body = document.querySelector("#note-body");
  const preview = document.querySelector("#markdown-preview");
  const modeControls = document.querySelector("[data-editor-modes]");
  const modes = modeControls.querySelectorAll("button");
  const saveStatus = document.querySelector("[data-save-status]");
  const initialTitle = title.value;
  const initialBody = body.value;
  const initialStatus = saveStatus.textContent;
  let previewRequest;

  function warnUnsaved(event) {
    event.preventDefault();
    event.returnValue = true;
  }

  function showPreviewMessage(message) {
    const paragraph = document.createElement("p");
    paragraph.className = "preview-empty";
    paragraph.textContent = message;
    preview.replaceChildren(paragraph);
  }

  modeControls.hidden = false;
  modeControls.addEventListener("click", async (event) => {
    const button = event.target.closest("[data-mode]");
    if (!button || button.getAttribute("aria-pressed") === "true") return;

    for (const mode of modes) mode.setAttribute("aria-pressed", String(mode === button));
    const previewing = button.dataset.mode === "preview";
    body.hidden = previewing;
    preview.hidden = !previewing;
    previewRequest?.abort();
    if (!previewing) return;
    if (!body.value.trim()) {
      showPreviewMessage("写一点内容后，这里就会显示预览。");
      return;
    }

    const request = new AbortController();
    previewRequest = request;
    showPreviewMessage("正在生成预览…");
    try {
      const response = await fetch("/markdown/preview", {
        method: "POST",
        body: body.value,
        signal: request.signal,
      });
      if (response.ok && !response.redirected) {
        const html = await response.text();
        if (!request.signal.aborted) preview.innerHTML = html;
      } else if (response.status === 401) {
        showPreviewMessage("登录已过期。请在新的标签页重新登录后再试。");
      } else if (response.status === 413) {
        showPreviewMessage("每篇笔记正文最多 256 KB。");
      } else {
        showPreviewMessage("无法生成预览，请稍后重试。");
      }
    } catch (error) {
      if (error.name !== "AbortError") showPreviewMessage("无法连接服务，请联网后再试。");
    }
  });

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
