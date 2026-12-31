import { syntaxTree } from "@codemirror/language";
import { StateEffect, StateField } from "@codemirror/state";
import { Decoration, EditorView, WidgetType } from "@codemirror/view";
import { codeLines, safeURL } from "./format.js";

const changeFocus = StateEffect.define();
const changeComposition = StateEffect.define();
const inlineTags = { StrongEmphasis: "strong", Emphasis: "em", Strikethrough: "del", InlineCode: "code" };
const inlineMarkers = new Set(["EmphasisMark", "StrikethroughMark", "CodeMark"]);

function linkParts(node) {
  const marks = node.getChildren("LinkMark");
  const url = node.getChild("URL");
  if (node.name === "Autolink") return url && { from: url.from, to: url.to, url, hide: marks.length > 0 };
  if (url && marks.length >= 4) return { from: marks[0].to, to: marks[1].from, url, hide: true };
  return null;
}

function focusAt(view, pos) {
  view.dispatch({ selection: { anchor: pos }, scrollIntoView: true });
  view.focus();
}

class InlineWidget extends WidgetType {
  constructor(kind, text, url = null) {
    super();
    this.kind = kind;
    this.text = text;
    this.url = url;
  }
  eq(other) {
    return this.kind === other.kind && this.text === other.text && this.url === other.url;
  }
  toDOM(view) {
    const doc = view.dom.ownerDocument;
    if (this.kind === "image") {
      const img = doc.createElement("img");
      img.className = "md-image";
      img.alt = this.text;
      img.src = this.url;
      img.loading = "lazy";
      img.referrerPolicy = "no-referrer";
      return img;
    }
    if (this.kind === "task") {
      const box = doc.createElement("span");
      const checked = /x/i.test(this.text);
      box.className = "md-task";
      box.setAttribute("role", "checkbox");
      box.setAttribute("aria-checked", String(checked));
      box.setAttribute("aria-label", checked ? "已完成" : "未完成");
      box.textContent = checked ? "☑" : "☐";
      box.addEventListener("mousedown", (event) => {
        if (event.button === 0) event.preventDefault();
      });
      box.addEventListener("click", () => {
        const from = view.posAtDOM(box);
        if (!/^\[[ xX]\]$/.test(view.state.sliceDoc(from, from + 3))) return;
        view.dispatch({ changes: { from: from + 1, to: from + 2, insert: checked ? " " : "x" }, userEvent: "input" });
      });
      return box;
    }
    const span = doc.createElement("span");
    span.className = "md-marker";
    span.textContent = this.text;
    return span;
  }
  ignoreEvent() { return this.kind === "task"; }
}

function appendInline(parent, node, source, base, from = node.from, to = node.to) {
  let position = from;
  const slice = (start, end) => source.slice(start - base, end - base);
  for (let child = node.firstChild; child; child = child.nextSibling) {
    if (child.from < from || child.to > to) continue;
    parent.append(slice(position, child.from));
    if (Object.hasOwn(inlineTags, child.name)) {
      const element = parent.ownerDocument.createElement(inlineTags[child.name]);
      appendInline(element, child, source, base);
      parent.append(element);
    } else if (child.name === "Link" || child.name === "Autolink") {
      const parts = linkParts(child);
      if (parts) {
        const label = parent.ownerDocument.createElement("span");
        label.className = "md-link";
        appendInline(label, child, source, base, parts.from, parts.to);
        parent.append(label);
      } else {
        parent.append(slice(child.from, child.to));
      }
    } else if (child.name === "Escape") {
      parent.append(slice(child.from + 1, child.to));
    } else if (!inlineMarkers.has(child.name)) {
      parent.append(slice(child.from, child.to));
    }
    position = child.to;
  }
  parent.append(slice(position, to));
}

class BlockWidget extends WidgetType {
  constructor(node, source) {
    super();
    this.node = node;
    this.source = source;
  }
  eq(other) { return this.node.name === other.node.name && this.source === other.source; }

  toDOM(view) {
    const { node, source } = this;
    const doc = view.dom.ownerDocument;
    const wrapper = doc.createElement("div");
    wrapper.className = "md-block-widget";
    const editOffset = new WeakMap();
    if (node.name === "Table") {
      const table = doc.createElement("table");
      const head = table.createTHead();
      const body = table.createTBody();
      const delimiter = node.getChild("TableDelimiter");
      const alignments = delimiter && source.slice(delimiter.from - node.from, delimiter.to - node.from).trim()
        .replace(/^\||\|$/g, "").split("|").map((column) => {
          const text = column.trim();
          return text.endsWith(":") ? (text.startsWith(":") ? "center" : "right") : "left";
        });
      const headers = node.getChild("TableHeader").getChildren("TableCell");
      for (const row of [node.getChild("TableHeader"), ...node.getChildren("TableRow")]) {
        const tr = (row.name === "TableHeader" ? head : body).insertRow();
        const cells = row.getChildren("TableCell");
        headers.forEach((_, index) => {
          const td = doc.createElement(row.name === "TableHeader" ? "th" : "td");
          if (alignments) td.className = "md-align-" + alignments[index];
          const cell = cells[index];
          if (cell) appendInline(td, cell, source, node.from);
          editOffset.set(td, (cell?.from ?? row.to) - node.from);
          tr.append(td);
        });
      }
      wrapper.append(table);
    } else {
      const pre = doc.createElement("pre");
      const code = doc.createElement("code");
      const closing = node.getChildren("CodeMark")[1];
      for (const { line, offset } of codeLines(source, closing && closing.from - node.from)) {
        const span = doc.createElement("span");
        span.textContent = line || "\u00a0";
        editOffset.set(span, offset);
        code.append(span);
      }
      pre.append(code);
      wrapper.append(pre);
    }
    wrapper.title = "点击编辑此处";
    wrapper.addEventListener("mousedown", (event) => {
      if (event.button === 0) event.preventDefault();
    });
    wrapper.addEventListener("click", (event) => {
      const target = event.target.closest("th, td, code > span");
      focusAt(view, view.posAtDOM(wrapper) + (editOffset.get(target) ?? 0));
    });
    return wrapper;
  }
}

function collectDecorations(state, tree, focused) {
  const { doc } = state;
  const ranges = [];
  const activeLines = focused ? state.selection.ranges.map(({ from, to }) => [doc.lineAt(from).number, doc.lineAt(to).number]) : [];
  const active = (from, to) => {
    const start = doc.lineAt(from).number;
    const end = doc.lineAt(to).number;
    return activeLines.some(([first, last]) => start <= last && end >= first);
  };
  const hide = (from, to, widget) => {
    if (to > from) ranges.push(Decoration.replace({ widget }).range(from, to));
  };
  const mark = (from, to, spec) => {
    if (to > from) ranges.push(Decoration.mark(spec).range(from, to));
  };
  const line = (number, attributes) => ranges.push(Decoration.line({ attributes }).range(doc.line(number).from));
  const slice = (from, to) => doc.sliceString(from, to);

  // Keep Markdown in CodeMirror's document. Decorations only change how ranges are displayed.
  tree.iterate({ enter(ref) {
    const { name, from, to, node } = ref;
    const isActive = active(from, to);
    if (name === "Table" || name === "FencedCode") {
      // Nested blocks stay as source so list and quote prefixes keep their positions.
      if (!isActive && node.parent.name === "Document") {
        ranges.push(Decoration.replace({ block: true, widget: new BlockWidget(node, slice(from, to)) }).range(from, to));
        return false;
      }
      const className = name === "FencedCode" ? "md-code-line" : "md-table-source";
      for (let n = doc.lineAt(from).number; n <= doc.lineAt(to).number; n++) line(n, { class: className });
      return false;
    }
    if (/^(ATX|Setext)Heading[1-6]$/.test(name)) {
      const first = doc.lineAt(from).number;
      const last = doc.lineAt(to).number;
      const setext = name.startsWith("Setext");
      for (let n = first; n <= (setext ? last - 1 : last); n++) {
        line(n, { class: "md-heading md-h" + name.at(-1) });
      }
      if (!isActive) for (const marker of node.getChildren("HeaderMark")) {
        if (setext) {
          line(last, { class: "md-setext-marker" });
          hide(marker.from, marker.to);
        } else if (marker.from === from) {
          const spaces = slice(marker.to, to).match(/^[ \t]*/)[0];
          hide(marker.from, marker.to + spaces.length);
        } else {
          hide(marker.from, marker.to);
        }
      }
    } else if (Object.hasOwn(inlineTags, name)) {
      mark(from, to, { tagName: inlineTags[name], class: "md-inline" });
    } else if (inlineMarkers.has(name)) {
      if (!active(node.parent.from, node.parent.to)) hide(from, to);
      else mark(from, to, { class: "md-syntax" });
    } else if (name === "Link" || name === "Autolink" || name === "Image") {
      const parts = linkParts(node);
      if (!parts) return;
      const url = safeURL(slice(parts.url.from, parts.url.to), name === "Image");
      if (name === "Image") {
        if (!isActive && url) {
          hide(from, to, new InlineWidget("image", slice(parts.from, parts.to), url));
          return false;
        }
      } else {
        mark(parts.from, parts.to, { class: "md-link", attributes: url ? { "data-md-url": url } : {} });
        if (!isActive && parts.hide) {
          hide(from, parts.from);
          hide(parts.to, to);
        }
      }
    } else if (name === "TaskMarker" && !isActive) {
      hide(from, to, new InlineWidget("task", slice(from, to)));
    } else if (name === "ListMark" && !isActive && /^[-+*]$/.test(slice(from, to))) {
      const task = node.parent.getChild("Task");
      const spaces = task ? slice(to, task.from) : "";
      if (task && /^[ \t]*$/.test(spaces)) hide(from, task.from);
      else hide(from, to, new InlineWidget("bullet", "•"));
    } else if (name === "QuoteMark") {
      line(doc.lineAt(from).number, { class: "md-quote" });
      if (!isActive) hide(from, to);
    } else if (name === "HorizontalRule" && !isActive) {
      line(doc.lineAt(from).number, { class: "md-rule" });
      hide(from, to);
    } else if ((name === "HeaderMark" || name === "ListMark" || name === "TaskMarker") && isActive) {
      mark(from, to, { class: "md-syntax" });
    }
  } });
  return Decoration.set(ranges, true);
}

const preview = StateField.define({
  create(state) {
    const tree = syntaxTree(state);
    return { tree, focused: false, composing: false, decorations: collectDecorations(state, tree, false) };
  },
  update(previous, transaction) {
    let { focused, composing } = previous;
    for (const effect of transaction.effects) {
      if (effect.is(changeFocus)) focused = effect.value;
      if (effect.is(changeComposition)) composing = effect.value;
    }
    const tree = syntaxTree(transaction.state);
    if (composing) return { ...previous, focused, composing, decorations: previous.decorations.map(transaction.changes) };
    if (transaction.docChanged || transaction.selection || previous.composing || previous.focused !== focused || previous.tree !== tree) {
      return { tree, focused, composing, decorations: collectDecorations(transaction.state, tree, focused) };
    }
    return previous;
  },
  provide: (field) => EditorView.decorations.from(field, (value) => value.decorations),
});

export const inlinePreview = [
  preview,
  EditorView.focusChangeEffect.of((state, focusing) => changeFocus.of(focusing)),
  EditorView.domEventHandlers({
    compositionstart(event, view) { view.dispatch({ effects: changeComposition.of(true) }); },
    compositionend(event, view) {
      setTimeout(() => {
        if (!view.compositionStarted) view.dispatch({ effects: changeComposition.of(false) });
      }, 50);
    },
    mousedown(event) {
      if ((event.ctrlKey || event.metaKey) && event.target.closest("[data-md-url]")) {
        event.preventDefault();
        return true;
      }
      return false;
    },
    click(event) {
      const url = event.target.closest("[data-md-url]")?.dataset.mdUrl;
      if (!url || !(event.ctrlKey || event.metaKey)) return false;
      window.open(url, "_blank", "noopener,noreferrer");
      return true;
    },
  }),
];
