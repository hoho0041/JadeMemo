import assert from "node:assert/strict";
import { test } from "node:test";
import { codeLines, formatEdit, safeURL } from "./format.js";

test("inline formatting preserves spaces and can be undone by toggling", () => {
  assert.deepEqual(formatEdit("甲 空格 乙", 1, 5, "bold"), {
    from: 1, to: 5, insert: " **空格** ", anchor: 4, head: 6,
  });
  assert.deepEqual(formatEdit("**空格**", 2, 4, "bold"), {
    from: 0, to: 6, insert: "空格", anchor: 0, head: 2,
  });
});

test("formatting a selection through the end of a line leaves the next line alone", () => {
  assert.equal(formatEdit("第一行\n第二行", 0, 4, "task").insert, "- [ ] 第一行");
  assert.equal(formatEdit("- [x] 完成", 7, 7, "ordered").insert, "1. 完成");
});

test("tables and code fences are inserted as separate Markdown blocks", () => {
  assert.equal(formatEdit("起始结尾", 2, 2, "table").insert, "\n\n| 列一 | 列二 |\n| --- | --- |\n| 内容 | 内容 |\n\n");
  const fence = "\x60".repeat(3);
  assert.equal(formatEdit(fence, 0, 3, "code-block").insert, fence + "\x60\n" + fence + "\n" + fence + "\x60");
});

test("table dimensions include the header and preserve selected text in the first cell", () => {
  assert.deepEqual(formatEdit("甲|乙", 0, 3, "table", { rows: 3, columns: 4 }), {
    from: 0, to: 3,
    insert: "| 甲\\|乙 | 列二 | 列3 | 列4 |\n| --- | --- | --- | --- |\n| 内容 | 内容 | 内容 | 内容 |\n| 内容 | 内容 | 内容 | 内容 |",
    anchor: 2, head: 6,
  });
  assert.equal(formatEdit("", 0, 0, "table", { rows: 1, columns: 1 }).insert, "| 列一 |\n| --- |");
  assert.equal(formatEdit("甲\\|乙", 0, 4, "table", { rows: 1, columns: 1 }).insert, "| 甲\\|乙 |\n| --- |");
});

test("preview URLs allow ordinary links and reject executable URL schemes", () => {
  assert.equal(safeURL("/images/photo.png", true), "/images/photo.png");
  assert.equal(safeURL("https://example.org"), "https://example.org");
  assert.equal(safeURL("mailto:hello@example.org"), "mailto:hello@example.org");
  assert.equal(safeURL("mailto:hello@example.org", true), null);
  assert.equal(safeURL("javascript:alert(1)"), null);
  assert.equal(safeURL("  java\nscript:alert(1)"), null);
  assert.equal(safeURL("data:text/html,example"), null);
});

test("code preview keeps blank lines and maps them to the source", () => {
  const source = "~~~go\n甲\n\n乙\n\n  ~~~";
  assert.deepEqual(codeLines(source, source.lastIndexOf("~~~")), [
    { line: "甲", offset: 6 }, { line: "", offset: 8 },
    { line: "乙", offset: 9 }, { line: "", offset: 11 },
  ]);
  assert.deepEqual(codeLines("~~~\n~~~", 4), [{ line: "", offset: 3 }]);
  assert.deepEqual(codeLines("~~~\n\n~~~", 5), [{ line: "", offset: 4 }]);
  assert.deepEqual(codeLines("~~~\na\n"), [{ line: "a", offset: 4 }, { line: "", offset: 6 }]);
});
