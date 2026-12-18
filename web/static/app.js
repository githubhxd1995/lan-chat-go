"use strict";
const $ = (id) => document.getElementById(id);
const paths = {
  logo: "M5 17 3 21l6-2h8a4 4 0 0 0 4-4V8a4 4 0 0 0-4-4H7a4 4 0 0 0-4 4v6q0 2 2 3ZM8 10h8M8 14h5",
  users:
    "M15 21v-2a5 5 0 0 0-5-5H7a5 5 0 0 0-5 5v2M12 7a3.5 3.5 0 1 1-7 0 3.5 3.5 0 0 1 7 0ZM16 4a3.5 3.5 0 0 1 0 7m1 3q5 1 5 7",
  logout: "M10 3H4v18h6M9 12h12m-5-5 5 5-5 5",
  search: "M17 10a7 7 0 1 1-14 0 7 7 0 0 1 14 0ZM15 15l6 6",
  back: "M15 5 8 12l7 7",
  close: "M6 6l12 12M6 18 18 6",
  send: "M3 3 22 12 3 21l3-9-3-9ZM6 12h15",
  reply: "M10 5 3 11l7 6v-4q8-1 11 6 0-10-11-10Z",
  undo: "M9 4 3 10l6 6M3 10h11q7 0 7 9",
  smile: "M22 12a10 10 0 1 1-20 0 10 10 0 0 1 20 0M8 14q4 6 8 0M9 9v1m6-1v1",
  attach:
    "M20 11 11 20a6 6 0 0 1-8-9L12 2a4 4 0 0 1 6 6l-9 9a2 2 0 0 1-3-3l9-9",
};
const icon = (k) =>
  `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linejoin="round" stroke-linecap="round" aria-hidden="true"><path d="${paths[k]}"/></svg>`;
document
  .querySelectorAll("[data-icon]")
  .forEach((el) => (el.innerHTML = icon(el.dataset.icon)));
const esc = (s) =>
  String(s ?? "").replace(
    /[&<>"']/g,
    (c) =>
      ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[
        c
      ])
  );
let me,
  users = [],
  rooms = [],
  online = [],
  cfg = {},
  ws,
  retry,
  cid = 1,
  query = "",
  messages = [],
  reply,
  file;
let refreshID = 0,
  toastTimer,
  sending = false;
const uid = (id) => users.find((u) => u.id === id);
const nameOf = (u) => u?.nickname || u?.username || "已停用成员";
const room = () => rooms.find((c) => c.id === cid);
const title = () => (cid === 1 ? "全员群聊" : nameOf(uid(room()?.peer_id)));
const excerpt = (m) => m?.content || m?.filename || "原消息未加载或已撤回";
const historyBox = $("history");
const values = (form) => Object.fromEntries(new FormData(form));
function toast(msg) {
  $("toast").textContent = msg;
  $("toast").showPopover?.();
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => {
    $("toast").hidePopover?.();
    $("toast").textContent = "";
  }, 3600);
}
function safe(fn, prevent = true) {
  return async (e) => {
    if (prevent) e?.preventDefault();
    try {
      await fn(e);
    } catch (err) {
      if (err.message) toast(err.message);
    }
  };
}
async function api(path, method = "GET", data) {
  const opts = { method, cache: "no-store" };
  if (data instanceof FormData) opts.body = data;
  else if (method !== "GET") {
    opts.headers = { "Content-Type": "application/json" };
    opts.body = JSON.stringify(data || {});
  }
  const res = await fetch("/api/" + path, opts);
  if (res.status === 401 && path !== "login") {
    if (me) exit();
    throw Error("");
  }
  const result = await res.json().catch(() => ({}));
  if (!res.ok) throw Error(result.error || "请求失败，请重试");
  return result;
}
function avatar(u) {
  if (!u) return '<span class="avatar group">' + icon("users") + "</span>";
  const img = /^\/api\//.test(u.avatar)
    ? `<img src="${esc(u.avatar)}" alt="">`
    : esc(Array.from(nameOf(u))[0]);
  return `<span class="avatar tone${u.id % 4} ${
    online.includes(u.id) ? "online" : ""
  }">${img}</span>`;
}
function contact(u) {
  const c = rooms.find((r) => r.peer_id === (u?.id || 0));
  return `<button class="contact ${c?.id === cid ? "active" : ""}" data-peer="${
    u?.id || 0
  }">
    ${avatar(u)}<span class="grow clip">${u ? esc(nameOf(u)) : "全员群聊"}${
    u?.disabled ? "（已停用）" : ""
  }</span>
    ${c?.unread ? `<span class="badge">${c.unread}</span>` : ""}</button>`;
}
function sidebar() {
  $("contacts").innerHTML =
    "<h3>工作区</h3>" +
    contact() +
    "<h3>私聊</h3>" +
    (users
      .filter(
        (u) =>
          u.id !== me.id &&
          (!u.disabled || rooms.some((c) => c.peer_id === u.id))
      )
      .map(contact)
      .join("") || "<small>暂无其他成员</small>");
  $("profileBtn").innerHTML =
    avatar(me) + '<span class="grow clip">' + esc(nameOf(me)) + "</span>";
  $("title").textContent = title();
  $("status").textContent =
    ws?.readyState !== 1
      ? "正在连接…"
      : cid === 1
      ? online.length + " 人在线"
      : online.includes(room()?.peer_id)
      ? "在线"
      : "离线";
  const count = rooms.reduce((v, r) => v + r.unread, 0);
  document.title = (count ? "(" + count + ") " : "") + "LAN Chat";
}
function attachmentHTML(m) {
  if (!m.attachment_id) return "";
  const src = "/api/files/" + m.attachment_id;
  const name = esc(m.filename);
  if (/^video\/(mp4|webm|quicktime)$/.test(m.mime)) {
    return `<div class="video-card">
      <video controls playsinline preload="metadata" src="${src}" aria-label="${name}"></video>
      <small hidden>浏览器无法播放该视频，请下载后查看。</small>
      <a href="${src}?download=1" download>↓ 下载 · ${name}</a>
    </div>`;
  }
  if (/^image\/(png|jpeg|gif|webp)$/.test(m.mime))
    return `<button type="button" class="open-image" aria-label="预览 ${name}"><img class="preview" src="${src}" alt="${name}"></button>`;
  return `<a href="${src}" download>⬇ ${name}</a>`;
}

const viewer = $("viewer");
function zoomImage(zoomed) {
  const image = $("fullImage");
  image.style.width =
    zoomed && image.clientWidth ? image.clientWidth * 2 + "px" : "";
  $("imageStage").classList.toggle("zoomed", zoomed);
  $("zoom").setAttribute("aria-pressed", String(zoomed));
  $("zoom").textContent = zoomed ? "适应窗口" : "放大";
  const stage = $("imageStage");
  stage.scrollLeft = (stage.scrollWidth - stage.clientWidth) / 2;
  stage.scrollTop = (stage.scrollHeight - stage.clientHeight) / 2;
}
function openImage(img, id) {
  viewer.dataset.mid = id;
  $("imageName").textContent = $("fullImage").alt = img.alt;
  $("fullImage").src = img.src;
  $("saveImage").href = img.src + "?download=1";
  viewer.showModal();
  zoomImage(false);
}
$("zoom").onclick = $("fullImage").onclick = () =>
  zoomImage(!$("imageStage").classList.contains("zoomed"));
$("closeImage").onclick = () => viewer.close();
$("imageStage").onclick = (e) => {
  if (e.target === $("imageStage")) viewer.close();
};
viewer.onclose = () => {
  $("fullImage").removeAttribute("src");
  $("saveImage").removeAttribute("href");
  $("imageName").textContent = $("fullImage").alt = "";
};

const timeline = $("messages");
// Limit portrait height via width, keeping the native video aspect ratio.
timeline.addEventListener(
  "loadedmetadata",
  ({ target: v }) => {
    if (v.tagName !== "VIDEO" || !v.videoWidth || !v.videoHeight) return;
    const pinned = nearEnd();
    v.parentElement.style.setProperty(
      "--video-ratio",
      String(v.videoWidth / v.videoHeight)
    );
    if (pinned) historyBox.scrollTop = historyBox.scrollHeight;
  },
  true
);
timeline.addEventListener(
  "error",
  (e) => {
    if (e.target.tagName === "VIDEO") {
      e.target.nextElementSibling.hidden = false;
    }
  },
  true
);
timeline.addEventListener(
  "play",
  (e) => {
    if (e.target.tagName === "VIDEO") {
      for (const video of timeline.querySelectorAll("video"))
        if (video !== e.target && !video.paused) video.pause();
    }
  },
  true
);

// Leave mounted players in place so incoming messages don't reset playback.
function updateTimeline(html) {
  const template = document.createElement("template");
  template.innerHTML = html;
  const players = new Map();
  for (const video of timeline.querySelectorAll("video")) {
    const article = video.closest("article");
    players.set(article.dataset.mid, article);
  }
  if (!players.size) {
    timeline.replaceChildren(template.content);
    return;
  }
  const keep = new Set(
    [...template.content.querySelectorAll("article")].map(
      (el) => el.dataset.mid
    )
  );
  for (const node of [...timeline.childNodes]) {
    const key = node.dataset?.mid;
    if (!keep.has(key) || players.get(key) !== node) node.remove();
  }
  let next = timeline.firstChild;
  for (const node of [...template.content.children]) {
    if (next && next.dataset.mid === node.dataset.mid) {
      const quote = next.querySelector("blockquote");
      if (quote)
        quote.textContent = node.querySelector("blockquote").textContent;
      next = next.nextElementSibling;
    } else timeline.insertBefore(node, next);
  }
}
function render() {
  const byID = new Map(messages.map((m) => [m.id, m]));
  if (viewer.open && !byID.has(Number(viewer.dataset.mid))) viewer.close();
  let lastDate = "";
  const html =
    messages
      .map((m) => {
        const own = m.user_id === me.id,
          user = uid(m.user_id);
        const d = new Date(m.created_at * 1000),
          date = d.toLocaleDateString("zh-CN");
        const dateHTML =
          lastDate === date ? "" : '<div class="date">' + date + "</div>";
        lastDate = date;
        return (
          dateHTML +
          `<article class="msg ${own ? "mine" : ""}" data-mid="${m.id}">
      ${avatar(user || { id: m.user_id })}
      <div class="body"><div class="meta">${esc(
        nameOf(user)
      )} · ${d.toLocaleTimeString("zh-CN", {
            hour: "2-digit",
            minute: "2-digit",
          })}</div>
      <div class="bubble">
        ${
          m.reply_to
            ? '<blockquote class="clip">' +
              esc(excerpt(byID.get(m.reply_to))) +
              "</blockquote>"
            : ""
        }
        ${attachmentHTML(m)}
        <div class="copy">${stickerArt.get(m.content) || esc(m.content)}</div>
      </div></div>
      <div class="row actions"><button title="回复" data-reply>${icon(
        "reply"
      )}</button>
      ${
        own
          ? '<button title="撤回并删除" data-remove>' +
            icon("undo") +
            "</button>"
          : ""
      }</div></article>`
        );
      })
      .join("") ||
    `<div class="empty"><i>${icon(query ? "search" : "logo")}</i><h2>${
      query ? "未找到消息" : esc(title())
    }</h2>
  <small>${query ? "试试其他关键词" : "发条消息，开始对话吧"}</small></div>`;
  updateTimeline(html);
}
const nearEnd = () =>
  historyBox.scrollHeight - historyBox.scrollTop - historyBox.clientHeight < 90;
function bottom() {
  historyBox.scrollTop = historyBox.scrollHeight;
  $("messages")
    .querySelectorAll("img.preview")
    .forEach(
      (img) =>
        (img.onload = () => {
          historyBox.scrollTop = historyBox.scrollHeight;
        })
    );
}
async function read() {
  const c = room(),
    id = messages.at(-1)?.id;
  if (!me || document.hidden || query || !nearEnd() || !id || !c?.unread)
    return;
  await api("read", "POST", { conversation_id: cid, message_id: id });
  if (me && c === room()) {
    c.unread = 0;
    sidebar();
  }
}
historyBox.onscroll = safe(async () => {
  $("latest").hidden = nearEnd();
  await read();
});
function notify(previous) {
  if (
    !document.hidden ||
    !previous.length ||
    !rooms.some(
      (c) =>
        c.unread &&
        c.last_id > (previous.find((r) => r.id === c.id)?.last_id || 0)
    )
  )
    return;
  if (
    window.Notification?.permission === "granted" &&
    localStorage.notify === "1"
  ) {
    try {
      new Notification("LAN Chat", { body: "收到新消息", tag: "lan-chat" });
    } catch {}
  }
}
async function refresh(reset = false) {
  const id = ++refreshID;
  const [all, convs, config, current] = await Promise.all([
    api("users"),
    api("conversations"),
    api("config"),
    api("me"),
  ]);
  if (!me || refreshID !== id) return;
  if (current.id !== me.id) {
    exit();
    return;
  }
  users = all;
  me = current;
  cfg = config;
  detectPost();
  const prev = rooms;
  rooms = convs;
  notify(prev);
  sidebar();
  $("expiry").textContent = "保留 " + cfg.retention_days + " 天";
  // Re-fetch loaded pages to reflect withdrawals, even on reconnect.
  const rows = [];
  let batch;
  do {
    const before = rows.length ? "&before=" + rows[0].id : "";
    batch =
      (await api(
        "messages?conversation_id=" +
          cid +
          "&q=" +
          encodeURIComponent(query) +
          before
      )) || [];
    if (!me || refreshID !== id) return;
    rows.unshift(...batch);
  } while (!reset && batch.length === 50 && rows.length < messages.length);
  const end = reset || nearEnd();
  if (reset || JSON.stringify(rows) !== JSON.stringify(messages)) {
    messages = rows;
    if (reply && !rows.some((m) => m.id === reply.id)) {
      reply = null;
      context();
    }
    render();
    if (end) bottom();
  }
  $("older").hidden = batch.length < 50;
  await read();
}
$("older").onclick = safe(async () => {
  const id = ++refreshID;
  const batch =
    (await api(
      "messages?conversation_id=" +
        cid +
        "&q=" +
        encodeURIComponent(query) +
        "&before=" +
        messages[0].id
    )) || [];
  if (id !== refreshID) return;
  const height = historyBox.scrollHeight;
  messages.unshift(...batch);
  render();
  $("older").hidden = batch.length < 50;
  historyBox.scrollTop += historyBox.scrollHeight - height;
});
$("latest").onclick = bottom;
function connect() {
  const socket = new WebSocket(
    (location.protocol === "https:" ? "wss://" : "ws://") +
      location.host +
      "/ws"
  );
  ws = socket;
  socket.onopen = safe(() => socket === ws && refresh());
  socket.onmessage = safe((e) => {
    if (socket !== ws) return;
    const data = JSON.parse(e.data);
    if (data.type === "online") {
      online = data.ids || [];
      sidebar();
    }
    if (data.type === "refresh") return refresh();
  });
  socket.onclose = () => {
    if (socket !== ws || !me) return;
    online = [];
    sidebar();
    retry = setTimeout(reconnect, 1800);
  };
}
async function reconnect() {
  try {
    await refresh();
    if (me) connect();
  } catch {
    if (me) retry = setTimeout(reconnect, 3000);
  }
}
function context() {
  $("context").innerHTML = [
    ["reply", reply ? "回复 " + excerpt(reply) : ""],
    ["file", file?.name],
  ]
    .map(([k, s]) =>
      s
        ? `<div class="row"><span class="grow clip">${esc(
            s
          )}</span><button type="button" data-cancel="${k}" title="取消">${icon(
            "close"
          )}</button></div>`
        : ""
    )
    .join("");
}
function clearDraft() {
  file = reply = null;
  $("compose").reset();
  detectPost();
  context();
}
$("context").onclick = (e) => {
  const key = e.target.closest("button")?.dataset.cancel;
  if (key === "reply") reply = null;
  if (key === "file") file = null;
  context();
};
$("contacts").onclick = safe(async (e) => {
  const btn = e.target.closest("button");
  if (!btn || sending) return;
  const peer_id = Number(btn.dataset.peer);
  const c =
    rooms.find((r) => r.peer_id === peer_id) ||
    (await api("conversations", "POST", { peer_id }));
  $("workspace").classList.remove("list");
  if (c.id === cid) return;
  cid = c.id;
  messages = [];
  query = "";
  $("search").hidden = true;
  $("search").reset();
  clearDraft();
  $("messages").replaceChildren();
  $("older").hidden = true;
  sidebar();
  await refresh(true);
});
$("back").onclick = () => $("workspace").classList.add("list");
$("messages").onclick = safe(async (e) => {
  const b = e.target.closest("button");
  if (!b) return;
  const id = Number(b.closest("article").dataset.mid);
  if (b.classList.contains("open-image"))
    return openImage(b.querySelector("img"), id);
  if (b.hasAttribute("data-reply")) {
    reply = messages.find((m) => m.id === id);
    context();
    $("text").focus();
  } else if (confirm("撤回这条消息并删除关联附件？")) {
    await api("messages/" + id, "DELETE");
    await refresh();
  }
}, false);
$("find").onclick = () => {
  $("search").hidden = false;
  $("search").querySelector("input").focus();
};
$("search").onsubmit = safe(() => {
  query = $("search").querySelector("input").value.trim();
  return refresh(true);
});
$("clear").onclick = safe(() => {
  $("search").hidden = true;
  $("search").reset();
  query = "";
  return refresh(true);
});
function attach(f) {
  if (!f || sending) return;
  if (f.size > cfg.max_mb * 1024 * 1024)
    return toast("文件不能超过 " + cfg.max_mb + " MB");
  file = f;
  context();
}
$("attach").onclick = () => $("file").click();
$("file").onchange = (e) => {
  attach(e.target.files[0]);
  e.target.value = "";
};
// Parsing a draft must never make an external request.
const xDialog = $("xDialog");
let xSession;
function draftPost() {
  if (!cfg.x_media) return;
  const match = $("text")
    .value.trim()
    .match(
      /^https?:\/\/(?:(?:www|mobile|m)\.)?(?:x\.com|twitter\.com)\/(?:[a-z0-9_]{1,15}\/status(?:es)?|i\/web\/status)\/([1-9]\d{0,19})(?:\/(?:photo|video)\/\d+)?\/?(?:[?#]\S*)?$/i
    );
  return match?.[1];
}
function detectPost() {
  $("xHint").hidden = !draftPost();
}
$("text").addEventListener("input", detectPost);
function clearMedia() {
  if (!xSession) return;
  xSession.controller.abort();
  for (const url of xSession.urls) URL.revokeObjectURL(url);
  xSession = null;
  $("xItems").replaceChildren();
}
xDialog.onclose = clearMedia;
$("xClose").onclick = () => xDialog.close();
const xExt = {
  "image/png": "png",
  "image/jpeg": "jpg",
  "image/webp": "webp",
  "image/gif": "gif",
  "video/mp4": "mp4",
  "video/webm": "webm",
  "video/quicktime": "mov",
};
async function previewMedia(session, item, index) {
  const row = document.createElement("div");
  row.className = "x-item";
  const label =
    { video: "视频", photo: "图片", gif: "动图" }[item.type] || "媒体";
  row.textContent = label + " " + index + " · 下载中…";
  $("xItems").append(row);
  try {
    const response = await fetch("/api/x/media", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ token: item.token }),
      signal: session.controller.signal,
    });
    if (!response.ok) throw Error((await response.json()).error || "提取失败");
    const blob = await response.blob();
    if (session !== xSession) return;
    const ext = xExt[blob.type];
    if (!ext) throw Error("无法预览此文件");
    const name = "x-" + session.id + "-" + index + "." + ext;
    const url = URL.createObjectURL(blob);
    session.urls.push(url);
    const isVideo = blob.type.startsWith("video/");
    const preview = document.createElement(isVideo ? "video" : "img");
    if (isVideo) {
      preview.controls = true;
      preview.playsInline = true;
      if (item.type === "gif") {
        preview.loop = true;
        preview.muted = true;
        preview.autoplay = true;
      }
    } else preview.alt = label + " " + index;
    preview.src = url;
    const actions = document.createElement("div");
    actions.className = "row";
    const info = document.createElement("small");
    info.className = "grow";
    info.textContent =
      label +
      " " +
      index +
      " · " +
      ext.toUpperCase() +
      " · " +
      Math.ceil(blob.size / 1024) +
      " KB";
    const save = document.createElement("a");
    save.href = url;
    save.download = name;
    save.textContent = "下载";
    const send = document.createElement("button");
    send.className = "primary";
    send.textContent = "发送";
    send.onclick = async () => {
      if (session !== xSession || session.room !== cid || send.disabled) return;
      send.disabled = true;
      send.textContent = "发送中";
      try {
        const form = new FormData();
        form.append("file", blob, name);
        const attachment = await api("upload", "POST", form);
        if (session !== xSession || session.room !== cid || !me) return;
        await api("messages", "POST", {
          conversation_id: session.room,
          attachment_id: attachment.id,
          content: "",
        });
        send.textContent = "已发送";
        if (draftPost() === session.id) {
          $("text").value = "";
          detectPost();
        }
        await refresh(true);
      } catch (err) {
        if (send.textContent !== "已发送") {
          send.disabled = false;
          send.textContent = "重试";
        }
        toast(err.message);
      }
    };
    actions.append(info, save, send);
    row.replaceChildren(preview, actions);
    return true;
  } catch (err) {
    row.textContent = label + " " + index + " · " + err.message;
    return false;
  }
}
$("extractX").onclick = async () => {
  const id = draftPost();
  if (!id || sending) return;
  clearMedia();
  const session = (xSession = {
    id,
    room: cid,
    urls: [],
    controller: new AbortController(),
  });
  $("xDestination").textContent = "发送至「" + title() + "」";
  $("xStatus").textContent = "正在解析公开帖子…";
  xDialog.showModal();
  try {
    const items = await api("x/resolve", "POST", { id });
    let done = 0;
    for (const [i, item] of items.entries()) {
      if (session !== xSession) return;
      $("xStatus").textContent = "正在提取 " + (i + 1) + " / " + items.length;
      if (await previewMedia(session, item, i + 1)) done++;
    }
    if (session === xSession)
      $("xStatus").textContent =
        "已提取 " +
        done +
        " / " +
        items.length +
        " 项，点击发送才会分享到聊天。";
  } catch (err) {
    if (session === xSession)
      $("xStatus").textContent = err.message || "提取失败";
  }
};

$("text").onpaste = (e) => {
  if (e.clipboardData.files.length) {
    e.preventDefault();
    attach(e.clipboardData.files[0]);
  }
};
$("text").onkeydown = (e) => {
  if (e.key === "Enter" && !e.shiftKey && !e.isComposing && e.keyCode !== 229) {
    e.preventDefault();
    $("compose").requestSubmit();
  }
};
// Store a readable fallback so older clients, search and quotes still work.
const stickers = [
  [
    "收到",
    "#ffcf60",
    "M38 48v5m24-5v5M44 58q6 6 12 0",
    '<path d="M70 26l7 7 13-16" stroke="#168564" stroke-width="6"/>',
  ],
  [
    "哈哈哈",
    "#ffd364",
    "M34 53l7-4-7-4m32 8-7-4 7-4",
    '<path d="M40 56h20q-1 16-10 16T40 56" fill="#803b39"/><path d="M45 67q5-4 10 0" stroke="#ff9984"/>',
  ],
  [
    "好耶",
    "#9de2c9",
    "M31 50q5-10 10 0m18 0q5-10 10 0M43 56q7 12 14 0",
    '<path d="M10 24l7 5m3-16 4 8m66 3-7 5m-3-16-4 8" stroke="#ff9950" stroke-width="4"/>',
  ],
  [
    "辛苦啦",
    "#f9b8cb",
    "M30 50q6 6 12 0m16 0q6 6 12 0M45 57q5 5 10 0",
    '<path d="M76 34C49 17 73 6 76 19 86 4 100 20 76 34" fill="#f3536a" stroke="#b33954"/>',
  ],
  [
    "摸鱼中",
    "#99d5ff",
    "M29 49h12m18 0h12M47 57h6",
    '<path d="M30 65q17-16 34-2l8-6v16l-8-6q-17 14-34-2Z" fill="#ffb859"/><circle cx="42" cy="64" r="2" fill="#263135" stroke="none"/>',
  ],
  [
    "救命",
    "#baaefb",
    "M30 43l11 3m18 0 11-3M31 50h10m18 0h10M45 61q5-8 10 0",
    '<path d="M36 52v16m28-16v16" stroke="#c9f6ff" stroke-width="7"/>',
  ],
  [
    "真的吗",
    "#ffbe8e",
    "M30 44l9-3m21 4h10M38 51v3m24-3v3M48 60h4",
    '<path d="M74 17q1-9 9-6t1 10q-5 2-5 5m0 6v.5" stroke-width="4"/>',
  ],
  [
    "下班啦",
    "#ffdb70",
    "M46 60q5 5 11-1",
    '<path d="M23 45h54m-47 0q3 20 16 6l1-6m6 0 1 6q13 14 16-6" fill="#253536"/><path d="M37 48l-2 3m26-3-2 3" stroke="white" stroke-width="2"/>',
  ],
];
const stickerArt = new Map(
  stickers.map(([label, color, face, detail]) => [
    "[表情包：" + label + "]",
    `<svg class="sticker" viewBox="0 0 100 100" role="img" aria-label="${label}">
    <g fill="none" stroke="#283c39" stroke-width="3" stroke-linejoin="round" stroke-linecap="round">
      <path fill="${color}" d="M17 48Q10 8 26 18L39 26Q50 23 61 26L74 18Q90 8 83 48C97 88 3 88 17 48Z"/>
      <path d="M43 26l2 7m6-8v7m7-6-2 7" opacity=".23"/>
      <path stroke="#ff8378" stroke-width="5" d="M26 58h5m38 0h5" opacity=".75"/>
      <path d="${face}"/>${detail}
    </g>
    <text x="50" y="94" text-anchor="middle" font-size="18" font-weight="900" fill="#233e38" stroke="#fff" stroke-width="4" paint-order="stroke">${label}</text>
  </svg>`,
  ])
);
const emojiList =
  "😀 😆 😂 🤣 😊 😎 😍 🥰 😘 🤗 🤔 🫡 😅 🥹 😭 🤯 😤 😴 🙃 😏 😱 🫠 🤫 😇 👍 👎 👌 ✌️ 🤝 🙌 👏 🙏 💪 💯 ❤️ 💔 🔥 🎉 ✨ 🚀 ☕ 🍻 🍉 🍗 🐱 🐶 🐟 🐼 👀 ✅ ❌ ⏰ 💡 🌹 🥳 😬".split(
    " "
  );
function initPicker() {
  const toggle = $("smile"),
    panel = $("picker"),
    input = $("text");
  $("stickers").innerHTML = Array.from(
    stickerArt,
    ([key, svg]) =>
      `<button type="button" data-sticker="${key}" title="发送${key}">${svg}</button>`
  ).join("");
  $("emojis").innerHTML = emojiList
    .map((v) => `<button type="button" data-emoji="${v}">${v}</button>`)
    .join("");
  function show(open) {
    panel.hidden = !open;
    toggle.setAttribute("aria-expanded", String(open));
  }
  toggle.onclick = () => show(panel.hidden);
  document.addEventListener("pointerdown", (e) => {
    if (!panel.contains(e.target) && !toggle.contains(e.target)) show(false);
  });
  document.addEventListener("keydown", (e) => {
    if (e.key === "Escape" && !panel.hidden) {
      show(false);
      toggle.focus();
    }
  });
  panel.onclick = safe(async (e) => {
    const btn = e.target.closest("button");
    if (!btn || sending) return;
    const { tab, emoji, sticker } = btn.dataset;
    if (tab) {
      for (const el of panel.querySelectorAll("[data-tab]")) {
        $(el.dataset.tab).hidden = el !== btn;
        el.setAttribute("aria-pressed", String(el === btn));
      }
    } else if (emoji) {
      if (
        input.value.length +
          emoji.length -
          (input.selectionEnd - input.selectionStart) >
        input.maxLength
      )
        return toast("消息已达长度上限");
      input.setRangeText(
        emoji,
        input.selectionStart,
        input.selectionEnd,
        "end"
      );
      detectPost();
      input.focus();
    } else if (stickerArt.has(sticker)) {
      show(false);
      await sendMessage(sticker);
    }
  });
}
initPicker();

$("compose").onsubmit = safe(() => sendMessage());
async function sendMessage(sticker) {
  $("picker").hidden = true;
  $("smile").setAttribute("aria-expanded", "false");
  const upload = sticker ? null : file;
  const body = {
    conversation_id: cid,
    content: sticker || $("text").value.trim(),
    reply_to: reply?.id || 0,
  };
  if (sending || (!file && !body.content)) return;
  sending =
    $("smile").disabled =
    $("send").disabled =
    $("text").disabled =
      true;
  try {
    if (upload) {
      const form = new FormData();
      form.append("file", upload);
      const attachment = await api("upload", "POST", form);
      body.attachment_id = attachment.id;
    }
    await api("messages", "POST", body);
    if (sticker) {
      reply = null;
      context();
    } else clearDraft();
    query = "";
    $("search").hidden = true;
    $("search").reset();
    await refresh(true);
  } finally {
    sending =
      $("smile").disabled =
      $("send").disabled =
      $("text").disabled =
        false;
    $("text").focus();
  }
}
function showSettings(admin) {
  $("profile").hidden = admin;
  $("admin").hidden = !admin;
  $("dialogTitle").textContent = admin ? "管理工作区" : "个人设置";
  $("personal").elements.nickname.value = me.nickname;
  $("notify").textContent =
    localStorage.notify === "1" ? "关闭桌面通知" : "启用桌面通知（隐藏正文）";
  $("retention").elements.retention_days.value = cfg.retention_days;
  $("members").innerHTML = users
    .map(
      (u) => `<div class="member">${avatar(u)}<div class="grow clip">${esc(
        nameOf(u)
      )}<br><small>${esc(u.username)}</small></div>
  ${
    u.admin
      ? "管理员"
      : `<button data-toggle="${u.id}">${u.disabled ? "启用" : "停用"}</button>`
  }</div>`
    )
    .join("");
  if (!$("settings").open) $("settings").showModal();
}
$("profileBtn").onclick = () => showSettings(false);
$("adminBtn").onclick = safe(async () => {
  await refresh();
  showSettings(true);
});
$("close").onclick = () => $("settings").close();
$("settings").onclose = () =>
  $("settings")
    .querySelectorAll("form")
    .forEach((el) => el.reset());
$("personal").onsubmit = safe(async (e) => {
  const { nickname, avatar } = values(e.target);
  await api("profile", "PATCH", { nickname });
  if (avatar.size) {
    const data = new FormData();
    data.append("file", avatar);
    await api("avatar", "POST", data);
  }
  $("settings").close();
  await refresh(true);
  toast("已保存资料");
});
$("password").onsubmit = safe(async (e) => {
  await api("profile", "PATCH", values(e.target));
  $("settings").close();
  toast("密码已更新");
});
$("notify").onclick = safe(async () => {
  if (localStorage.notify === "1") localStorage.notify = "0";
  else if (
    window.Notification &&
    (await Notification.requestPermission()) === "granted"
  )
    localStorage.notify = "1";
  else return toast("请使用 HTTPS，并允许浏览器通知");
  showSettings(false);
});
$("members").onclick = safe(async (e) => {
  const user = uid(Number(e.target.dataset.toggle));
  if (
    !user ||
    !confirm((user.disabled ? "启用" : "停用") + "账号 " + user.username + "？")
  )
    return;
  await api("admin/users/" + user.id, "PATCH", { disabled: !user.disabled });
  await refresh();
  showSettings(true);
});
$("create").onsubmit = safe(async (e) => {
  await api("admin/users", "POST", values(e.target));
  e.target.reset();
  await refresh();
  showSettings(true);
  toast("已添加成员");
});
$("retention").onsubmit = safe(async (e) => {
  const days = Number(values(e.target).retention_days);
  if (
    days < cfg.retention_days &&
    !confirm("缩短保留期限会永久删除超期消息和附件，确定继续？")
  )
    return;
  await api("config", "PATCH", { retention_days: days });
  await refresh();
  toast("已更新保留期限");
});
async function enter(user) {
  me = user;
  $("loginPage").hidden = true;
  $("workspace").hidden = false;
  $("adminBtn").hidden = !me.admin;
  $("older").hidden = true;
  try {
    await refresh(true);
    if (me) connect();
  } catch (err) {
    if (me) retry = setTimeout(reconnect, 3000);
    throw err;
  }
}
function exit() {
  me = null;
  clearTimeout(retry);
  ws?.close();
  ws = null;
  if (viewer.open) viewer.close();
  if (xDialog.open) xDialog.close();
  $("settings").close();
  $("workspace").hidden = true;
  location.replace(location.pathname);
}
async function logout() {
  if (!me) return;
  if (viewer.open) viewer.close();
  if (xDialog.open) xDialog.close();
  $("workspace").hidden = true;
  $("settings").close();
  me = null;
  clearTimeout(retry);
  ws?.close();
  ws = null;
  try {
    await api("logout", "POST");
  } finally {
    window.history.replaceState(null, "", location.pathname + "#locked");
    location.reload();
  }
}
$("logout").onclick = safe(logout);
// Let the browser manage credentials. Never persist passwords in app storage.
async function rememberLogin({ username, password }) {
  try {
    if (window.PasswordCredential && navigator.credentials?.store) {
      await navigator.credentials.store(
        new PasswordCredential({ id: username.trim(), password })
      );
      return;
    }
  } catch {
    // Credential storage may be disabled by browser policy.
  }
  toast("已保持登录 30 天。密码自动填充需在浏览器中开启。");
}
$("login").onsubmit = safe(async (e) => {
  const btn = e.target.querySelector("button");
  btn.disabled = true;
  try {
    const credentials = values(e.target);
    const remember = $("rememberPassword").checked;
    const user = await api("login", "POST", { ...credentials, remember });
    if (remember) void rememberLogin(credentials);
    window.history.replaceState(null, "", location.pathname);
    e.target.reset();
    await enter(user);
  } finally {
    btn.disabled = false;
  }
});
document.addEventListener(
  "visibilitychange",
  safe(() => {
    if (!document.hidden && me) return refresh();
  })
);
setInterval(
  safe(() => {
    if (me && !document.hidden) return refresh();
  }),
  30000
);
window.addEventListener("pageshow", (e) => {
  if (e.persisted) location.reload();
});
if (location.hash !== "#locked") safe(async () => enter(await api("me")))();
