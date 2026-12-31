const inlineFormats = {
  bold: ["**", "粗体文字"],
  italic: ["*", "斜体文字"],
  strike: ["~~", "删除线文字"],
};
const lineFormats = {
  heading: () => "## ",
  bullet: () => "- ",
  ordered: (index) => (index + 1) + ". ",
  task: () => "- [ ] ",
  quote: () => "> ",
};
export const maxTableSize = 20;

function edit(from, to, insert, start, end = start) {
  return { from, to, insert, anchor: from + start, head: from + end };
}

export function blockSpacing(left, right) {
  return {
    prefix: left ? "\n".repeat(2 - left.match(/\n{0,2}$/)[0].length) : "",
    suffix: right ? "\n".repeat(2 - right.match(/^\n{0,2}/)[0].length) : "",
  };
}

function insertBlock(value, from, to, before, content, after, selectionLength) {
  const { prefix: leading, suffix: trailing } = blockSpacing(value.slice(Math.max(0, from - 2), from), value.slice(to, to + 2));
  const prefix = leading + before;
  const suffix = after + trailing;
  return edit(from, to, prefix + content + suffix, prefix.length, prefix.length + selectionLength);
}

export function codeFence(text, minLength) {
  const length = (text.match(/\x60+/g) ?? []).reduce((max, run) => Math.max(max, run.length + 1), minLength);
  return "\x60".repeat(length);
}

export function formatEdit(value, from, to, action, { rows = 2, columns = 2 } = {}) {
  const selected = value.slice(from, to);
  if (Object.hasOwn(lineFormats, action)) {
    const start = from ? value.lastIndexOf("\n", from - 1) + 1 : 0;
    const nextLine = value.indexOf("\n", selected.endsWith("\n") ? to - 1 : to);
    const end = nextLine === -1 ? value.length : nextLine;
    const lines = value.slice(start, end).split("\n");
    const marker = /^( {0,3})(#{1,6}(?:[ \t]+|$)|(?:[-+*]|\d+[.)])(?:[ \t]+\[[ xX]\])?(?:[ \t]+|$)|>[ \t]?)/;
    let index = 0;
    let caret = from - start;
    const replacement = lines.map((line) => {
      if (!line.trim() && lines.length > 1) return line;
      const old = line.match(marker);
      const indent = old?.[1] ?? line.match(/^\s*/)[0];
      const oldMark = old?.[2] ?? "";
      const prefix = lineFormats[action](index++);
      const mark = oldMark === prefix ? "" : prefix;
      if (from === to) caret = caret < indent.length ? caret : indent.length + mark.length + Math.max(0, caret - indent.length - oldMark.length);
      return indent + mark + line.slice(indent.length + oldMark.length);
    }).join("\n");
    return from === to ? edit(start, end, replacement, caret) : edit(start, end, replacement, 0, replacement.length);
  }
  if (Object.hasOwn(inlineFormats, action)) {
    const [marker, placeholder] = inlineFormats[action];
    const text = selected.trim() || placeholder;
    const leading = selected.match(/^\s*/)[0];
    const trailing = selected.slice(leading.length).match(/\s*$/)[0];
    if (text.startsWith(marker) && text.endsWith(marker) && text.length > marker.length * 2) {
      const unwrapped = text.slice(marker.length, -marker.length);
      return edit(from, to, leading + unwrapped + trailing, leading.length, leading.length + unwrapped.length);
    }
    if (selected && from >= marker.length && value.slice(from - marker.length, from) === marker && value.startsWith(marker, to)) {
      return edit(from - marker.length, to + marker.length, selected, 0, selected.length);
    }
    const prefix = leading + marker;
    return edit(from, to, prefix + text + marker + trailing, prefix.length, prefix.length + text.length);
  }
  if (action === "link") {
    const label = (selected.trim() || "链接文字").replace(/\s*\n\s*/g, " ").replace(/[\\[\]]/g, "\\$&");
    const url = "https://example.com";
    const prefix = "[" + label + "](";
    return edit(from, to, prefix + url + ")", prefix.length, prefix.length + url.length);
  }
  if (action === "code-block") {
    const text = selected || "代码";
    const fence = codeFence(text, 3);
    return insertBlock(value, from, to, fence + "\n", text, (text.endsWith("\n") ? "" : "\n") + fence, text.length);
  }
  if (action === "code") {
    const text = selected || "代码";
    const fence = codeFence(text, 1);
    const padding = /^\x60|\x60$|^ .* $/.test(text) ? " " : "";
    const prefix = fence + padding;
    return edit(from, to, prefix + text + padding + fence, prefix.length, prefix.length + text.length);
  }
  if (action === "table") {
    if (![rows, columns].every(size => Number.isInteger(size) && size >= 1 && size <= maxTableSize)) return null;
    const cell = (selected.trim() || "列一").replace(/\s*\n\s*/g, " ")
      .replace(/(\\*)\|/g, (pipe, backslashes) => backslashes.length % 2 ? pipe : backslashes + "\\|");
    const headers = Array.from({ length: columns - 1 }, (_, index) => index === 0 ? "列二" : `列${index + 2}`);
    const separator = Array(columns).fill("---");
    const bodyRow = Array(columns).fill("内容");
    const table = [[cell, ...headers], separator, ...Array(rows - 1).fill(bodyRow)]
      .map(cells => cells.join(" | ") + " |")
      .join("\n| ");
    return insertBlock(value, from, to, "| ", table, "", cell.length);
  }
  return null;
}

export function safeURL(value, image = false) {
  if (!value || /[\u0000-\u0020\u007f]/.test(value)) return null;
  const scheme = value.match(/^[a-z][a-z\d+.-]*:/i)?.[0].toLowerCase();
  if (!scheme || scheme === "http:" || scheme === "https:" || (!image && scheme === "mailto:")) return value;
  return null;
}

export function codeLines(source, closingMarker) {
  const openingEnd = source.indexOf("\n");
  if (openingEnd < 0) return [{ line: "", offset: source.length }];
  let offset = openingEnd + 1;
  // Exclude the newline before the closing fence while keeping blank code lines.
  const end = closingMarker === undefined ? source.length : source.lastIndexOf("\n", closingMarker);
  if (end < offset) return [{ line: "", offset: openingEnd }];
  return source.slice(offset, end).split("\n").map(line => {
    const row = { line, offset };
    offset += line.length + 1;
    return row;
  });
}
