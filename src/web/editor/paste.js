import { EditorSelection } from "@codemirror/state";
import { EditorView } from "@codemirror/view";
import TurndownService from "turndown";
import { blockSpacing, codeFence, safeURL } from "./format.js";

const converter = new TurndownService({
  headingStyle: "atx",
  bulletListMarker: "-",
  emDelimiter: "*",
  codeBlockStyle: "fenced",
  preformattedCode: true,
});

converter.addRule("inlineFormatting", {
  filter: ["span", "b", "strong", "i", "em", "s", "strike", "del"],
  replacement(content, node) {
    if (!content) return "";
    const { fontWeight, fontStyle, textDecoration, textDecorationLine } = node.style;
    const bold = fontWeight ? fontWeight === "bold" || Number(fontWeight) >= 600 : node.matches("b, strong");
    const italic = fontStyle ? /^(?:italic|oblique)\b/.test(fontStyle) : node.matches("i, em");
    const strike = node.matches("s, strike, del") || /\bline-through\b/.test(`${textDecoration} ${textDecorationLine}`);
    const emphasis = (bold ? "**" : "") + (italic ? "*" : "");
    const marker = strike ? "~~" : "";
    return marker + emphasis + content + emphasis + marker;
  },
});

converter.addRule("preformattedBlock", {
  filter: "pre",
  replacement(_content, node) {
    const code = node.textContent;
    const language = node.querySelector("code")?.className.match(/(?:^|\s)language-([\w.+#-]+)(?=\s|$)/)?.[1] ?? "";
    const fence = codeFence(code, 3);
    return `\n\n${fence}${language}\n${code}${code.endsWith("\n") ? "" : "\n"}${fence}\n\n`;
  },
});

converter.addRule("tableCell", {
  filter: ["th", "td"],
  replacement(content) {
    return `${content.trim().replace(/\s*\n\s*/g, " ").replace(/\|/g, "\\|")} | `;
  },
});

converter.addRule("tableRow", {
  filter: "tr",
  replacement: (content) => `| ${content.trimEnd()}\n`,
});

converter.addRule("tableCaption", {
  filter: "caption",
  replacement: (content) => `\n\n${content.trim()}\n\n`,
});

converter.addRule("table", {
  filter: "table",
  replacement(content, node) {
    const rows = Array.from(node.rows).filter(row => row.cells.length);
    if (!rows.length) return content;
    const columns = rows.reduce((width, row) => Math.max(width, row.cells.length), 0);
    const lines = content.trim().split("\n");
    const caption = lines.splice(0, lines.length - rows.length).join("\n").trim();
    const hasHeader = rows[0].parentNode.nodeName === "THEAD" || Array.from(rows[0].cells).every(cell => cell.nodeName === "TH");
    const header = hasHeader ? lines.shift() + "  |".repeat(columns - rows[0].cells.length) : "|" + "  |".repeat(columns);
    const table = [header, "|" + " --- |".repeat(columns), ...lines].join("\n");
    return `\n\n${caption ? caption + "\n\n" : ""}${table}\n\n`;
  },
});

converter.addRule("formInput", {
  filter: "input",
  replacement(_content, node) {
    if (node.type === "checkbox" && node.closest("li")) return node.checked ? "[x] " : "[ ] ";
    return "";
  },
});

converter.addRule("invalidDestination", {
  filter(node) {
    if (node.nodeName === "IMG") return !safeURL(node.getAttribute("src")?.trim(), true);
    return node.nodeName === "A" && !safeURL(node.getAttribute("href")?.trim());
  },
  replacement(content, node) {
    return node.nodeName === "IMG" ? converter.escape(node.getAttribute("alt") ?? "") : content;
  },
});

converter.addRule("ignoredContent", {
  filter: ["script", "style", "title", "template", "iframe", "object", "noscript"],
  replacement: () => "",
});

export function htmlToMarkdown(input) {
  return converter.turndown(input);
}

export const pasteMarkdown = EditorView.domEventHandlers({
  paste(event, view) {
    if (view.state.readOnly) return false;
    const html = event.clipboardData?.getData("text/html");
    if (!html) return false;

    const template = view.contentDOM.ownerDocument.createElement("template");
    let markdown;
    try {
      // Template contents stay inert while the clipboard HTML is converted to text.
      template.innerHTML = html;
      markdown = htmlToMarkdown(template.content);
    } catch {
      return false;
    }
    if (!markdown.trim()) return false;

    const { state } = view;
    const block = template.content.querySelector("h1, h2, h3, h4, h5, h6, ul, ol, blockquote, pre, table, hr");
    const changes = block ? state.changeByRange(range => {
      const left = state.sliceDoc(Math.max(0, range.from - 2), range.from);
      const right = state.sliceDoc(range.to, Math.min(state.doc.length, range.to + 2));
      const { prefix, suffix } = blockSpacing(left, right);
      const insert = prefix + markdown + suffix;
      return {
        changes: { from: range.from, to: range.to, insert },
        range: EditorSelection.cursor(range.from + prefix.length + markdown.length),
      };
    }) : state.replaceSelection(markdown);
    view.dispatch(changes, { scrollIntoView: true, userEvent: "input.paste" });
    return true;
  },
});
