import { defaultKeymap, history, historyKeymap, isolateHistory } from "@codemirror/commands";
import { markdown } from "@codemirror/lang-markdown";
import { EditorState, Prec } from "@codemirror/state";
import { drawSelection, EditorView, keymap, placeholder } from "@codemirror/view";
import { GFM } from "@lezer/markdown";
import { enableAutosave } from "./autosave.js";
import { formatEdit, maxTableSize } from "./format.js";
import { pasteMarkdown } from "./paste.js";
import { inlinePreview } from "./preview.js";

const host = document.querySelector("#live-editor");
const body = document.querySelector("#note-body");
const toolbar = document.querySelector("[data-markdown-tools]");
const form = document.querySelector("#note-form");

if (form) enableAutosave(form);

function applyFormat(view, action, options) {
  if (view.compositionStarted) return false;
  const { from, to } = view.state.selection.main;
  const change = formatEdit(view.state.doc.toString(), from, to, action, options);
  if (!change) return false;
  const { anchor, head, ...changes } = change;
  view.dispatch({ changes, selection: { anchor, head }, scrollIntoView: true,
    userEvent: "input.format", annotations: isolateHistory.of("full") });
  view.focus();
  return true;
}

function enableTablePicker(view, toolbar) {
  const button = toolbar.querySelector('[data-markdown-action="table"]');
  const picker = toolbar.querySelector("#table-size-picker");
  if (!button || !picker) return;
  const grid = picker.querySelector("#table-size-grid");
  const size = picker.querySelector("[data-table-size]");
  const rows = picker.querySelector("#table-rows");
  const columns = picker.querySelector("#table-columns");
  const gridSize = 6;
  for (const select of [rows, columns]) {
    for (let value = 1; value <= maxTableSize; value++) select.add(new Option(value, value));
    select.value = "2";
  }

  const cells = [];
  for (let row = 1; row <= gridSize; row++) {
    const gridRow = document.createElement("div");
    gridRow.setAttribute("role", "row");
    for (let column = 1; column <= gridSize; column++) {
      const gridCell = document.createElement("div");
      gridCell.setAttribute("role", "gridcell");
      const cell = document.createElement("button");
      cell.type = "button";
      cell.tabIndex = -1;
      cell.dataset.row = row;
      cell.dataset.column = column;
      cell.setAttribute("aria-label", `插入 ${row} 行 × ${column} 列的表格`);
      gridCell.append(cell);
      gridRow.append(gridCell);
      cells.push(cell);
    }
    grid.append(gridRow);
  }
  let activeCell = cells[gridSize + 1];
  activeCell.tabIndex = 0;

  function showSize(row, column) {
    const label = `${row} 行 × ${column} 列`;
    if (size.textContent === label) return;
    size.textContent = label;
    const fitsGrid = row <= gridSize && column <= gridSize;
    for (const cell of cells) {
      const highlighted = fitsGrid && Number(cell.dataset.row) <= row && Number(cell.dataset.column) <= column;
      cell.toggleAttribute("data-highlighted", highlighted);
    }
  }

  function showChosenSize() {
    showSize(Number(rows.value), Number(columns.value));
  }

  function focusCell(row, column) {
    activeCell.tabIndex = -1;
    activeCell = cells[(row - 1) * gridSize + column - 1];
    activeCell.tabIndex = 0;
    activeCell.focus();
  }

  function setOpen(open) {
    picker.hidden = !open;
    button.setAttribute("aria-expanded", String(open));
  }

  function insertTable(row, column) {
    if (!applyFormat(view, "table", { rows: row, columns: column })) return;
    rows.value = String(row);
    columns.value = String(column);
    setOpen(false);
  }

  button.addEventListener("click", () => {
    const open = picker.hidden;
    setOpen(open);
    if (!open) {
      button.focus();
    } else {
      const row = Number(rows.value);
      const column = Number(columns.value);
      showSize(row, column);
      if (row <= gridSize && column <= gridSize) focusCell(row, column);
      else rows.focus();
    }
  });
  // A resting pointer should not replace the keyboard preview when the grid opens.
  for (const type of ["pointermove", "focusin"]) {
    grid.addEventListener(type, (event) => {
      const cell = event.target.closest("button");
      if (cell) showSize(Number(cell.dataset.row), Number(cell.dataset.column));
    });
  }
  grid.addEventListener("pointerleave", () => {
    const focused = grid.querySelector("button:focus-visible");
    if (focused) showSize(Number(focused.dataset.row), Number(focused.dataset.column));
    else showChosenSize();
  });
  grid.addEventListener("focusout", (event) => {
    if (!grid.contains(event.relatedTarget)) showChosenSize();
  });
  grid.addEventListener("click", (event) => {
    const cell = event.target.closest("button");
    if (cell) insertTable(Number(cell.dataset.row), Number(cell.dataset.column));
  });
  const arrowOffsets = { ArrowUp: [-1, 0], ArrowDown: [1, 0], ArrowLeft: [0, -1], ArrowRight: [0, 1] };
  grid.addEventListener("keydown", (event) => {
    const offset = arrowOffsets[event.key];
    if (!offset) return;
    event.preventDefault();
    const row = Number(event.target.dataset.row) + offset[0];
    const column = Number(event.target.dataset.column) + offset[1];
    if (row >= 1 && row <= gridSize && column >= 1 && column <= gridSize) focusCell(row, column);
  });
  // Choosing a size does not change the note.
  picker.addEventListener("input", (event) => {
    event.stopPropagation();
    showChosenSize();
  });
  picker.querySelector("[data-insert-table]").addEventListener("click", () => {
    insertTable(Number(rows.value), Number(columns.value));
  });
  toolbar.addEventListener("keydown", (event) => {
    if (picker.hidden || event.key !== "Escape") return;
    event.preventDefault();
    setOpen(false);
    button.focus();
  });
  document.addEventListener("click", (event) => {
    if (!picker.hidden && !picker.contains(event.target) && !button.contains(event.target)) setOpen(false);
  });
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
      Prec.high(pasteMarkdown),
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
    if (action && action !== "table") applyFormat(view, action);
  });
  enableTablePicker(view, toolbar);
}
