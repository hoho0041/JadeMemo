import assert from "node:assert/strict";
import { test } from "node:test";
import { createAutosave, SaveRejected } from "./autosave.js";

function setup(t, initial = { title: "", body: "" }) {
  t.mock.timers.enable({ apis: ["setTimeout", "Date"] });
  let note = initial;
  let message = "";
  let pending;
  const requests = [];
  const autosave = createAutosave({
    read: () => note,
    online: () => fixture.online,
    report: (status) => { message = status; },
    setPending: (value) => { pending = value; },
    save: (snapshot) => new Promise((resolve, reject) => requests.push({ snapshot, resolve, reject })),
  });
  const fixture = {
    autosave, requests, online: true,
    get message() { return message; },
    get pending() { return pending; },
    edit(changes) {
      note = { ...note, ...changes };
      autosave.changed();
    },
    async tick(ms) {
      t.mock.timers.tick(ms);
      await new Promise(setImmediate);
    },
  };
  return fixture;
}

test("changing only the category saves the note", async (t) => {
  const { edit, tick, requests, autosave } = setup(t, { title: "笔记", body: "正文", category_id: "1" });
  edit({ category_id: "2" });
  await tick(1000);
  assert.equal(requests.length, 1);
  assert.deepEqual(requests[0].snapshot, { title: "笔记", body: "正文", category_id: "2" });
  requests[0].resolve();
  assert.equal(await autosave.flush(), true);
});

test("saves both fields after a second of inactivity and skips an untouched note", async (t) => {
  const { edit, tick, requests, autosave } = setup(t);
  await tick(1000);
  assert.equal(requests.length, 0);
  edit({ title: "标题" });
  await tick(800);
  edit({ body: "正文" });
  await tick(999);
  assert.equal(requests.length, 0);
  await tick(1);
  assert.deepEqual(requests[0].snapshot, { title: "标题", body: "正文" });
  requests[0].resolve();
  await tick(1000);
  assert.equal(requests.length, 1);
  assert.equal(autosave.pending(), false);
});

test("continuous input saves within ten seconds and stops when deletion begins", async (t) => {
  const f = setup(t);
  for (let i = 0; i < 20; i++) {
    f.edit({ body: String(i) });
    await f.tick(500);
  }
  assert.equal(f.requests.length, 1);
  assert.equal(f.requests[0].snapshot.body, "19");
  f.edit({ body: "待删除" });
  f.autosave.stop();
  f.requests[0].resolve();
  await f.tick(0);
  await f.tick(20000);
  assert.equal(f.requests.length, 1);
  assert.equal(f.pending, false);
});

test("keeps newer edits pending while one save is active and sends them after it finishes", async (t) => {
  const f = setup(t, { title: "已有笔记", body: "" });
  f.edit({ body: "第一版" });
  await f.tick(1000);
  f.edit({ body: "第二版" });
  await f.tick(1000);
  assert.equal(f.requests.length, 1);
  f.requests[0].resolve();
  await f.tick(0);
  assert.equal(f.pending, true);
  await f.tick(1000);
  assert.equal(f.requests[1].snapshot.body, "第二版");
  f.requests[1].resolve();
  await f.tick(0);
  assert.equal(f.message, "已自动保存");
  assert.equal(f.pending, false);
});

test("flushing for navigation waits for the latest edit to finish saving", async (t) => {
  const f = setup(t);
  f.edit({ title: "旧标题" });
  await f.tick(1000);
  f.edit({ title: "新标题" });
  const flushed = f.autosave.flush();
  f.requests[0].resolve();
  await f.tick(0);
  assert.equal(f.requests[1].snapshot.title, "新标题");
  assert.equal(f.pending, true);
  f.requests[1].resolve();
  assert.equal(await flushed, true);
  assert.equal(f.pending, false);
});

test("offline changes remain pending and flush after reconnection", async (t) => {
  const f = setup(t);
  f.online = false;
  f.edit({ body: "离线编辑" });
  await f.tick(1000);
  assert.equal(f.requests.length, 0);
  assert.equal(await f.autosave.flush(), false);
  assert.equal(f.message, "离线，联网后自动保存");
  f.online = true;
  const flushed = f.autosave.flush();
  await f.tick(0);
  f.requests[0].resolve();
  assert.equal(await flushed, true);
});

test("does not save intermediate IME text or an edit undone before sending", async (t) => {
  const f = setup(t);
  f.autosave.composition(true);
  f.edit({ title: "ni" });
  await f.tick(3000);
  assert.equal(await f.autosave.flush(), false);
  f.edit({ title: "你" });
  f.autosave.composition(false);
  f.edit({ title: "" });
  await f.tick(1000);
  assert.equal(f.requests.length, 0);
  assert.equal(f.pending, false);
});

test("a rejected snapshot does not block a corrected edit made during the request", async (t) => {
  const f = setup(t);
  f.edit({ title: "过长的标题" });
  await f.tick(1000);
  f.edit({ title: "短标题" });
  f.requests[0].reject(new SaveRejected("标题最多 120 个字符。"));
  await f.tick(0);
  await f.tick(1000);
  assert.equal(f.requests[1].snapshot.title, "短标题");
  f.requests[1].resolve();
  await f.tick(0);
  assert.equal(f.pending, false);
});

test("a lost response keeps the original text pending when a change is undone in flight", async (t) => {
  const f = setup(t, { title: "标题", body: "原始正文" });
  f.edit({ body: "另一版" });
  await f.tick(1000);
  f.edit({ body: "原始正文" });
  f.requests[0].reject(new Error("Disconnected"));
  await f.tick(0);
  assert.equal(f.message, "有未保存的更改");
  assert.equal(f.requests.length, 1);
  assert.equal(f.pending, true);
  const retried = f.autosave.flush(true);
  await f.tick(0);
  assert.equal(f.requests[1].snapshot.body, "原始正文");
  f.requests[1].resolve();
  assert.equal(await retried, true);
  assert.equal(f.message, "已保存");
});

test("failure leaves edits pending without repeated requests until retry", async (t) => {
  const f = setup(t);
  f.edit({ body: "保留未保存正文" });
  await f.tick(1000);
  f.requests[0].reject(new Error("Disconnected"));
  await f.tick(0);
  await f.tick(10000);
  assert.equal(f.message, "保存失败，请重试");
  assert.equal(f.requests.length, 1);
  assert.equal(f.pending, true);
  const retry = f.autosave.flush(true);
  await f.tick(0);
  f.requests[1].resolve();
  assert.equal(await retry, true);
  assert.equal(f.pending, false);
});
