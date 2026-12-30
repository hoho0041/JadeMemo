import { defaultKeymap, history, historyKeymap, isolateHistory } from "@codemirror/commands";
import { markdown } from "@codemirror/lang-markdown";
import { EditorState, Prec } from "@codemirror/state";
import { drawSelection, EditorView, keymap, placeholder } from "@codemirror/view";
import { GFM } from "@lezer/markdown";
import { formatEdit } from "./format.js";
import { inlinePreview } from "./preview.js";

const host = document.querySelector("#live-editor");
const body = document.querySelector("#note-body");
const toolbar = document.querySelector("[data-markdown-tools]");
const form = document.querySelector("#note-form");

function applyFormat(view, action) {
  if (view.compositionStarted) return false;
  const { from, to } = view.state.selection.main;
  const change = formatEdit(view.state.doc.toString(), from, to, action);
  if (!change) return false;
  const { anchor, head, ...changes } = change;
  view.dispatch({ changes, selection: { anchor, head }, scrollIntoView: true,
    userEvent: "input.format", annotations: isolateHistory.of("full") });
  view.focus();
  return true;
}

if (host && body && toolbar && form) {
  const state = EditorState.create({
    doc: body.value,
    extensions: [
      EditorView.cspNonce.of(document.currentScript.nonce),
      EditorView.lineWrapping,
      EditorView.contentAttributes.of({ "aria-labelledby": "note-body-label", spellcheck: "false" }),
      placeholder(body.placeholder),
      drawSelection(),
      history(),
      markdown({ extensions: GFM, completeHTMLTags: false }),
      inlinePreview,
      Prec.high(keymap.of([
        { key: "Mod-b", run: (view) => applyFormat(view, "bold") },
        { key: "Mod-i", run: (view) => applyFormat(view, "italic") },
        { key: "Mod-k", run: (view) => applyFormat(view, "link") },
        { key: "Mod-s", run: () => { form.requestSubmit(); return true; } },
      ])),
      keymap.of([...defaultKeymap, ...historyKeymap]),
      EditorView.updateListener.of((update) => {
        if (update.docChanged) {
          body.value = update.state.doc.toString();
          body.dispatchEvent(new Event("input", { bubbles: true }));
        }
      }),
    ],
  });
  const view = new EditorView({ state, parent: host });
  body.hidden = true;
  host.hidden = false;
  toolbar.hidden = false;
  toolbar.addEventListener("mousedown", (event) => {
    if (event.button === 0 && event.target.closest("[data-markdown-action]")) event.preventDefault();
  });
  toolbar.addEventListener("click", (event) => {
    const action = event.target.closest("[data-markdown-action]")?.dataset.markdownAction;
    if (action) applyFormat(view, action);
  });
}
