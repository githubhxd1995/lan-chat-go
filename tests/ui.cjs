const { JSDOM } = require("jsdom"),
  fs = require("fs"),
  assert = require("node:assert");
const p = require("child_process").spawn(
  "./bin/lan-bridge",
  ["-test.run", "TestBridge"],
  { env: { ...process.env, TEST_BRIDGE: "1" } }
);
let q = [];
require("readline")
  .createInterface({ input: p.stdout })
  .on("line", (line) => {
    if (q.length) q.shift()(JSON.parse(line));
  });
function open(user) {
  const w = new JSDOM(fs.readFileSync("web/static/index.html", "utf8"), {
    url: "https://localhost/#locked",
    runScripts: "outside-only",
    pretendToBeVisual: true,
  }).window;
  w.WebSocket = class {
    readyState = 1;
    constructor() {
      w.sock = this;
    }
  };
  w.fetch = async (url, { method, body }) => {
    const [status, data] = await new Promise((r) => {
      q.push(r);
      p.stdin.write(JSON.stringify({ user, url, method, body }) + "\n");
    });
    if (status >= 400) console.log(status, url, data);
    return { ok: status < 400, status, json: async () => JSON.parse(data) };
  };
  for (const dialog of w.document.querySelectorAll("dialog")) {
    dialog.showModal = function () {
      this.open = true;
    };
    dialog.close = function () {
      this.open = false;
      this.onclose?.();
    };
  }
  w.eval(fs.readFileSync("web/static/app.js", "utf8"));
  const $ = (sel) => w.document.querySelector(sel);
  const send = async (id, inputs) => {
    const f = $(id);
    for (const k in inputs) f.elements[k].value = inputs[k];
    await f.onsubmit({ preventDefault() {}, target: f });
  };
  return {
    w,
    $,
    send,
    login: () => send("#login", { username: user, password: user + "-test" }),
  };
}
(async () => {
  const a = open("admin"),
    b = open("alice");
  let remember;
  const loginFetch = a.w.fetch;
  a.w.fetch = (url, opts) => {
    if (url === "/api/login") remember = JSON.parse(opts.body).remember;
    return loginFetch(url, opts);
  };
  const stored = [];
  for (const { w } of [a, b]) {
    w.PasswordCredential = class {
      constructor(data) {
        Object.assign(this, data);
      }
    };
    Object.defineProperty(w.navigator, "credentials", {
      value: { store: async (credential) => stored.push(credential) },
    });
  }
  assert.equal(a.$("#rememberPassword").checked, false);
  a.$("#rememberPassword").checked = true;
  await a.send("#login", { username: "admin", password: "wrong-password" });
  assert.equal(stored.length, 0);
  await a.login();
  assert.equal(remember, true);
  const reopened = open("admin");
  const restored = await reopened.w.fetch("/api/me", { method: "GET" });
  assert.equal((await restored.json()).username, "admin");
  reopened.w.close();
  assert.equal(stored.length, 1);
  assert.equal(stored[0].id, "admin");
  assert.equal(stored[0].password, "admin-test");
  assert.equal(a.w.localStorage.length, 0);
  assert.equal(a.w.sessionStorage.length, 0);
  await a.$("#adminBtn").onclick();
  await a.send("#create", {
    username: "alice",
    password: "alice-test",
    nickname: "小艾",
  });
  await b.login();
  assert.equal(stored.length, 1);
  assert.ok(b.$('[data-peer="1"]'));
  await b
    .$("#contacts")
    .onclick({ preventDefault() {}, target: b.$('[data-peer="1"]') });
  b.$("#text").value = "<b>你好</b>";
  await b.send("#compose", {});
  assert.equal(b.$(".copy").textContent, "<b>你好</b>");
  await a.w.sock.onmessage({ preventDefault() {}, data: '{"type":"refresh"}' });
  assert.ok(!a.$(".copy"));
  await a
    .$("#contacts")
    .onclick({ preventDefault() {}, target: a.$('[data-peer="2"]') });
  assert.equal(a.$(".copy").textContent, "<b>你好</b>");
  const pick = async (selector) =>
    b.$("#picker").onclick({ preventDefault() {}, target: b.$(selector) });
  b.$("#text").value = "你好";
  b.$("#text").setSelectionRange(1, 1);
  b.$("#smile").click();
  assert.equal(b.$("#picker").hidden, false);
  await pick('[data-tab="emojis"]');
  await pick('[data-emoji="😀"]');
  assert.equal(b.$("#text").value, "你😀好");
  await pick('[data-tab="stickers"]');
  await pick("#stickers button svg path");
  assert.equal(b.$("#text").value, "你😀好");
  assert.equal(b.$("#picker").hidden, true);
  await a.w.sock.onmessage({ preventDefault() {}, data: '{"type":"refresh"}' });
  assert.equal(a.$(".copy .sticker").getAttribute("aria-label"), "收到");
  await b.send("#compose", {});
  await a.w.sock.onmessage({ preventDefault() {}, data: '{"type":"refresh"}' });
  assert.equal(a.$("#messages article:last-child .copy").textContent, "你😀好");
  const originalFetch = a.w.fetch;
  let submitted, shared;
  const input = a.$("#text");
  const paste = (value) => {
    input.value = value;
    input.dispatchEvent(new a.w.Event("input"));
  };
  a.w.URL.createObjectURL = () => "blob:test";
  a.w.URL.revokeObjectURL = () => {};
  a.w.fetch = async (url, opts) => {
    const ok = (value) => ({ ok: true, status: 200, json: async () => value });
    if (url === "/api/x/resolve") {
      submitted = JSON.parse(opts.body);
      return ok([{ token: "ok", type: "gif" }]);
    }
    if (url === "/api/x/media")
      return {
        ok: true,
        blob: async () => new a.w.Blob(["clip"], { type: "video/mp4" }),
      };
    if (url === "/api/upload") return ok({ id: 123 });
    if (url === "/api/messages" && opts.method === "POST") {
      shared = JSON.parse(opts.body);
      return ok({});
    }
    return originalFetch(url, opts);
  };
  paste("https://x.com.evil.test/test/status/123");
  assert.ok(a.$("#xHint").hidden);
  paste("https://twitter.com/test/status/123/photo/1");
  assert.ok(!a.$("#xHint").hidden);
  paste("https://x.com/user/status/9876543211234567890?s=20");
  assert.ok(!a.$("#xHint").hidden);
  assert.equal(submitted, undefined);
  await a.$("#extractX").onclick();
  assert.deepEqual(submitted, { id: "9876543211234567890" });
  assert.ok(a.$("#xItems video").loop);
  assert.equal(a.$("#xItems a").download, "x-9876543211234567890-1.mp4");
  assert.equal(shared, undefined);
  await a.$("#xItems button").onclick();
  assert.equal(shared.attachment_id, 123);
  assert.equal(shared.content, "");
  a.$("#xClose").click();
  assert.equal(a.$("#xItems video"), null);
  a.w.fetch = originalFetch;
  const clip = {
    id: 900,
    user_id: 1,
    attachment_id: 12,
    filename: "video.mp4",
    mime: "video/mp4",
    content: "",
    created_at: 1,
  };
  const fetch = a.w.fetch;
  const draw = async (list) => {
    a.w.fetch = async (url, opts) =>
      url.startsWith("/api/messages?")
        ? { ok: true, status: 200, json: async () => list }
        : fetch(url, opts);
    await a.w.sock.onmessage({
      preventDefault() {},
      data: '{"type":"refresh"}',
    });
  };
  const photo = { ...clip, mime: "image/jpeg", filename: "照片.jpg" };
  await draw([photo]);
  assert.equal(a.$("img.preview").closest("a"), null);
  a.$("img.preview").click();
  assert.ok(a.$("#viewer").open);
  assert.equal(
    a.$("#fullImage").getAttribute("src"),
    "https://localhost/api/files/12"
  );
  assert.ok(a.$("#saveImage").href.endsWith("/12?download=1"));
  a.$("#zoom").click();
  assert.ok(a.$("#imageStage").classList.contains("zoomed"));
  a.$("#imageStage").click();
  assert.ok(!a.$("#viewer").open);
  a.$("img.preview").click();
  await draw([]);
  assert.ok(!a.$("#viewer").open);
  await draw([clip]);
  const player = a.$("#messages video");
  assert.ok(player.controls);
  assert.equal(player.getAttribute("src"), "/api/files/12");
  for (const [width, height] of [
    [720, 1280],
    [1280, 720],
    [720, 720],
  ]) {
    Object.defineProperties(player, {
      videoWidth: { value: width, configurable: true },
      videoHeight: { value: height, configurable: true },
    });
    player.dispatchEvent(new a.w.Event("loadedmetadata"));
    assert.equal(
      Number(player.parentElement.style.getPropertyValue("--video-ratio")),
      width / height
    );
  }
  player.currentTime = 6;
  await draw([clip, { ...clip, id: 901, attachment_id: 0, content: "下一条" }]);
  assert.equal(a.$("#messages video"), player);
  assert.equal(player.currentTime, 6);
  player.dispatchEvent(new a.w.Event("error"));
  assert.equal(a.$(".video-card small").hidden, false);
  assert.equal(
    a.$(".video-card a").getAttribute("href"),
    "/api/files/12?download=1"
  );
  await draw([]);
  assert.equal(a.$("#messages video"), null);
  console.log("DOM + Go API smoke passed");
})()
  .then(() => process.exit(0))
  .catch((e) => {
    console.error(e);
    process.exit(1);
  });
