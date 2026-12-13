// GoRex's Chrome extension. It connects the GoRex hub, which Chrome starts
// as a native messaging host (GoRex.exe), to the tabs of this Chrome
// profile: the hub sends requests, which the extension answers, and the
// extension reports the events of the tabs it drives. GoRex writes
// gorex.json beside this file, naming the profile this copy is for and
// the build of its files.

const HOST = "org.goclaw.gorex";
let port = null;
let info = { profile: "", build: "" };
// driven are the tabs the extension attached Chrome's debugger to.
const driven = new Set();
// parts are the pieces of the hub's messages too large for one, by id.
const parts = new Map();

function post(m) {
  if (port) port.postMessage(m);
}

// groupOf is the tab group titled title, in a window that still exists,
// or null.
async function groupOf(title) {
  for (const g of await chrome.tabGroups.query({ title })) {
    try {
      await chrome.windows.get(g.windowId);
      return g;
    } catch (e) {}
  }
  return null;
}

// createTab opens url in the tab group of the host, in its own Chrome
// window, which it makes if the host has none yet, and attaches the
// debugger. The tab is the selected one of its window, so that pictures
// of it can be taken; the window does not take the focus.
async function createTab(m) {
  const g = await groupOf(m.group);
  let tab;
  if (g) {
    tab = await chrome.tabs.create({ url: m.url, windowId: g.windowId, active: true });
    await chrome.tabs.group({ groupId: g.id, tabIds: [tab.id] });
  } else {
    const w = await chrome.windows.create({ url: m.url, focused: false });
    tab = w.tabs[0];
    const id = await chrome.tabs.group({ tabIds: [tab.id], createProperties: { windowId: w.id } });
    await chrome.tabGroups.update(id, { title: m.group, color: "blue" });
  }
  await chrome.debugger.attach({ tabId: tab.id }, "1.3");
  driven.add(tab.id);
  return { tabId: tab.id, windowId: tab.windowId };
}

async function closeTab(tabId) {
  driven.delete(tabId);
  try {
    await chrome.debugger.detach({ tabId });
  } catch (e) {}
  try {
    await chrome.tabs.remove(tabId);
  } catch (e) {}
  return null;
}

async function handle(m) {
  switch (m.op) {
    case "createTab":
      return createTab(m);
    case "send":
      return (await chrome.debugger.sendCommand({ tabId: m.tabId }, m.method, m.params || {})) ?? {};
    case "closeTab":
      return closeTab(m.tabId);
    case "select": {
      await chrome.tabs.update(m.tabId, { active: true });
      return null;
    }
    case "show": {
      const tab = await chrome.tabs.update(m.tabId, { active: true });
      await chrome.windows.update(tab.windowId, { focused: true });
      return null;
    }
    case "reload":
      setTimeout(() => chrome.runtime.reload(), 100);
      return null;
  }
  throw new Error("GoRex's extension does not know the request " + m.op);
}

function receive(m) {
  if (m.chunk !== undefined) {
    const got = parts.get(m.chunk) || [];
    got[m.i] = m.data;
    parts.set(m.chunk, got);
    if (got.filter((s) => s !== undefined).length < m.n) return;
    parts.delete(m.chunk);
    m = JSON.parse(got.join(""));
  }
  handle(m).then(
    (result) => post({ id: m.id, result: result ?? null }),
    (e) => post({ id: m.id, error: String((e && e.message) || e) }),
  );
}

async function connect() {
  try {
    info = await (await fetch(chrome.runtime.getURL("gorex.json"))).json();
  } catch (e) {}
  port = chrome.runtime.connectNative(HOST);
  port.onMessage.addListener(receive);
  port.onDisconnect.addListener(() => {
    port = null;
    setTimeout(connect, 5000);
  });
  post({ hello: "gorex", profile: info.profile, build: info.build });
}

chrome.debugger.onEvent.addListener((source, method, params) => {
  if (driven.has(source.tabId) && !source.sessionId) post({ event: method, tabId: source.tabId, params });
});
chrome.debugger.onDetach.addListener((source, reason) => {
  if (!driven.delete(source.tabId)) return;
  post({ event: "detached", tabId: source.tabId, reason });
});
chrome.tabs.onUpdated.addListener((tabId, change, tab) => {
  if (driven.has(tabId) && (change.url || change.title || change.status)) {
    post({ event: "tab", tabId, url: tab.url, title: tab.title, status: tab.status });
  }
});
chrome.tabs.onActivated.addListener(({ tabId, windowId }) => post({ event: "active", tabId, windowId }));
chrome.tabs.onRemoved.addListener((tabId) => {
  if (driven.delete(tabId)) post({ event: "removed", tabId });
});
chrome.runtime.onStartup.addListener(() => {});
chrome.runtime.onInstalled.addListener(() => {});

connect();
