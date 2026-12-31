import assert from "node:assert/strict";
import { test } from "node:test";
import { htmlToMarkdown } from "./paste.js";

test("web content keeps headings, inline formatting, links, lists, and quotes", () => {
  const html = `<h2>剪贴板</h2>
    <p><strong>粗体</strong>、<em>斜体</em>、<del>删除线</del>和<a href="https://example.org/">链接</a>。</p>
    <ul><li>第一项</li><li>第二项</li></ul>
    <blockquote><p>引用文字</p></blockquote>`;

  assert.equal(htmlToMarkdown(html), [
    "## 剪贴板",
    "**粗体**、*斜体*、~~删除线~~和[链接](https://example.org/)。",
    "-   第一项\n-   第二项",
    "> 引用文字",
  ].join("\n\n"));
});

test("pasted tables and code blocks use Markdown that the editor can render", () => {
  const html = `<table><tr><th>名称</th><th>值</th></tr><tr><td>A | B</td><td><b>二</b></td></tr></table>
    <pre><code class="language-js">  first()\n\nsecond()\n</code></pre>`;

  assert.equal(htmlToMarkdown(html), [
    "| 名称 | 值 |\n| --- | --- |\n| A \\| B | **二** |",
    "```js\n  first()\n\nsecond()\n```",
  ].join("\n\n"));
});

test("pasted formatting can come from inline web styles", () => {
  const html = '<p><span style="font-weight: 700">粗体</span>、<span style="font-style: italic">斜体</span>、' +
    '<span style="text-decoration: line-through">删除线</span></p>';
  assert.equal(htmlToMarkdown(html), "**粗体**、*斜体*、~~删除线~~");
});

test("a table caption stays outside a table without column headings", () => {
  const html = "<table><caption>数据</caption><tr><td>甲</td><td>乙</td></tr></table>";
  assert.equal(htmlToMarkdown(html), "数据\n\n|  |  |\n| --- | --- |\n| 甲 | 乙 |");
});

test("non-content elements and invalid link or image destinations are omitted", () => {
  const html = `<style>.hidden { display: none; }</style><script>ignored()</script>
    <p><a href="javascript:alert(1)">可读文字</a> <img src="data:image/png,invalid" alt="图片"></p>`;
  assert.equal(htmlToMarkdown(html), "可读文字 图片");
  assert.equal(htmlToMarkdown("<script>ignored()</script><p><br></p>"), "");
});
