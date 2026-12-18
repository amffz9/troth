// A small Chrome DevTools Protocol driver for headless Edge or Chrome, over
// --remote-debugging-pipe so the browser opens no debugging port. It starts
// `troth --demo --serve` (built with -tags devserver) on a loopback port.
// No third-party packages.
import { spawn, spawnSync } from "node:child_process";
import { existsSync, mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
export const repo = resolve(here, "..", "..");

export function findBrowser() {
  const env = process.env.TROTH_TEST_BROWSER;
  const candidates = [
    env,
    "C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe",
    "C:/Program Files/Microsoft/Edge/Application/msedge.exe",
    "C:/Program Files/Google/Chrome/Application/chrome.exe",
    "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
    "/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
    "/usr/bin/google-chrome",
    "/usr/bin/chromium",
    "/usr/bin/chromium-browser",
    "/usr/bin/microsoft-edge",
  ].filter(Boolean);
  return candidates.find((p) => existsSync(p));
}

function goBinary() {
  const local = join(repo, ".tools", "go", "bin", process.platform === "win32" ? "go.exe" : "go");
  return existsSync(local) ? local : "go";
}

/** Builds the development server once per process. */
let built;
export function buildDevServer() {
  if (built) return built;
  const dir = mkdtempSync(join(tmpdir(), "troth-ui-"));
  const out = join(dir, process.platform === "win32" ? "troth-dev.exe" : "troth-dev");
  const build = spawnSync(
    goBinary(),
    ["build", "-tags", "devserver", "-o", out, "./internal/shell/demoserver"],
    { cwd: repo, encoding: "utf8" },
  );
  if (build.status !== 0) throw new Error("go build failed: " + build.stderr);
  built = { bin: out, dir };
  return built;
}

/** Starts the demo on a free loopback port and resolves with its URL. */
export function startDemo() {
  const { bin } = buildDevServer();
  const proc = spawn(bin, ["127.0.0.1:0"], { stdio: ["ignore", "pipe", "pipe"] });
  return new Promise((ok, fail) => {
    let output = "";
    const timer = setTimeout(() => fail(new Error("demo did not start: " + output)), 20000);
    proc.stdout.on("data", (d) => {
      output += d;
      const found = /TROTH-DEV-URL (\S+)/.exec(output);
      if (found) {
        clearTimeout(timer);
        ok({ url: found[1], proc, stop: () => stopPid(proc) });
      }
    });
    proc.stderr.on("data", (d) => {
      output += d;
    });
    proc.on("exit", (code) => {
      clearTimeout(timer);
      fail(new Error(`demo exited ${code}: ${output}`));
    });
  });
}

function stopPid(proc) {
  if (proc.exitCode !== null) return;
  try {
    proc.kill();
  } catch {
    /* already gone */
  }
}

export async function launchBrowser({ width = 1440, height = 900 } = {}) {
  const exe = findBrowser();
  if (!exe) return null;
  const profile = mkdtempSync(join(tmpdir(), "troth-browser-"));
  const proc = spawn(
    exe,
    [
      "--headless=new",
      "--remote-debugging-pipe",
      `--user-data-dir=${profile}`,
      "--no-first-run",
      "--no-default-browser-check",
      "--disable-extensions",
      "--disable-sync",
      "--disable-background-networking",
      "--disable-component-update",
      "--force-device-scale-factor=1",
      `--window-size=${width},${height}`,
      "about:blank",
    ],
    { stdio: ["ignore", "ignore", "ignore", "pipe", "pipe"] },
  );
  const toBrowser = proc.stdio[3];
  const fromBrowser = proc.stdio[4];
  let id = 0;
  const waiting = new Map();
  const listeners = new Set();
  let pending = Buffer.alloc(0);
  fromBrowser.on("data", (chunk) => {
    pending = Buffer.concat([pending, chunk]);
    let end;
    while ((end = pending.indexOf(0)) >= 0) {
      const msg = JSON.parse(pending.subarray(0, end).toString("utf8"));
      pending = pending.subarray(end + 1);
      if (msg.id && waiting.has(msg.id)) {
        const waiter = waiting.get(msg.id);
        waiting.delete(msg.id);
        if (msg.error) waiter.fail(new Error(msg.error.message));
        else waiter.ok(msg.result);
      } else {
        for (const listener of listeners) listener(msg);
      }
    }
  });
  const send = (method, params = {}, sessionId) =>
    new Promise((ok, fail) => {
      const requestId = ++id;
      waiting.set(requestId, { ok, fail });
      toBrowser.write(JSON.stringify({ id: requestId, method, params, sessionId }) + "\0");
    });

  const { targetInfos } = await send("Target.getTargets");
  let page = targetInfos.find((t) => t.type === "page");
  if (!page) page = { targetId: (await send("Target.createTarget", { url: "about:blank" })).targetId };
  const { sessionId } = await send("Target.attachToTarget", { targetId: page.targetId, flatten: true });
  const sendToPage = (method, params) => send(method, params, sessionId);
  await sendToPage("Page.enable");
  await sendToPage("Runtime.enable");
  await sendToPage("Emulation.setDeviceMetricsOverride", {
    width,
    height,
    deviceScaleFactor: 1,
    mobile: false,
  });

  const consoleErrors = [];
  const cspViolations = [];
  listeners.add((message) => {
    if (message.sessionId !== sessionId) return;
    if (message.method === "Runtime.exceptionThrown")
      consoleErrors.push(
        message.params.exceptionDetails.text +
          " " +
          (message.params.exceptionDetails.exception?.description ?? ""),
      );
    if (message.method === "Runtime.consoleAPICalled" && message.params.type === "error")
      consoleErrors.push(message.params.args.map((a) => a.value ?? a.description).join(" "));
    if (
      message.method === "Runtime.consoleAPICalled" &&
      String(message.params.args?.[0]?.value ?? "").includes("Content Security Policy")
    )
      cspViolations.push(message.params.args[0].value);
  });

  const api = {
    send: sendToPage,
    consoleErrors,
    cspViolations,
    async goto(url) {
      const loaded = new Promise((ok) => {
        const onLoad = (m) => {
          if (m.sessionId === sessionId && m.method === "Page.loadEventFired") {
            listeners.delete(onLoad);
            ok();
          }
        };
        listeners.add(onLoad);
      });
      await sendToPage("Page.navigate", { url });
      await loaded;
    },
    async eval(expression) {
      const reply = await sendToPage("Runtime.evaluate", {
        expression,
        awaitPromise: true,
        returnByValue: true,
      });
      if (reply.exceptionDetails)
        throw new Error(
          "eval failed: " + (reply.exceptionDetails.exception?.description ?? reply.exceptionDetails.text),
        );
      return reply.result.value;
    },
    async waitFor(expression, timeout = 8000, what = expression) {
      const end = Date.now() + timeout;
      for (;;) {
        const value = await api.eval(expression).catch(() => false);
        if (value) return value;
        if (Date.now() > end) throw new Error("timed out waiting for: " + what);
        await new Promise((r) => setTimeout(r, 50));
      }
    },
    async text(selector = "body") {
      return api.eval(`(document.querySelector(${JSON.stringify(selector)})||{}).textContent||""`);
    },
    async press(key, mods = []) {
      const modifiers =
        (mods.includes("Alt") ? 1 : 0) |
        (mods.includes("Ctrl") ? 2 : 0) |
        (mods.includes("Meta") ? 4 : 0) |
        (mods.includes("Shift") ? 8 : 0);
      const named = {
        Enter: [13, "Enter", "\r"],
        Tab: [9, "Tab", ""],
        Escape: [27, "Escape", ""],
        ArrowDown: [40, "ArrowDown", ""],
        ArrowUp: [38, "ArrowUp", ""],
        ArrowLeft: [37, "ArrowLeft", ""],
        ArrowRight: [39, "ArrowRight", ""],
        Home: [36, "Home", ""],
        End: [35, "End", ""],
        " ": [32, "Space", " "],
        Backspace: [8, "Backspace", ""],
        F1: [112, "F1", ""],
        F2: [113, "F2", ""],
        Delete: [46, "Delete", ""],
        F5: [116, "F5", ""],
        F6: [117, "F6", ""],
        F10: [121, "F10", ""],
        ",": [188, "Comma", ","],
        PageDown: [34, "PageDown", ""],
        PageUp: [33, "PageUp", ""],
      };
      let keyCode, code, text;
      if (named[key]) [keyCode, code, text] = named[key];
      else {
        keyCode = key.toUpperCase().charCodeAt(0);
        code = /^[0-9]$/.test(key) ? "Digit" + key : "Key" + key.toUpperCase();
        text = modifiers & ~8 ? "" : modifiers & 8 ? key.toUpperCase() : key;
      }
      await sendToPage("Input.dispatchKeyEvent", {
        type: text ? "keyDown" : "rawKeyDown",
        key,
        code,
        windowsVirtualKeyCode: keyCode,
        modifiers,
        text: text || undefined,
      });
      await sendToPage("Input.dispatchKeyEvent", {
        type: "keyUp",
        key,
        code,
        windowsVirtualKeyCode: keyCode,
        modifiers,
      });
      // Letting go of Ctrl ends a walk through the tabs.
      if (mods.includes("Ctrl"))
        await sendToPage("Input.dispatchKeyEvent", {
          type: "keyUp",
          key: "Control",
          code: "ControlLeft",
          windowsVirtualKeyCode: 17,
        });
    },
    async type(text) {
      await sendToPage("Input.insertText", { text });
    },
    /** Clicks the middle of an element with the mouse, as a user would. */
    async click(selector) {
      const at = await api.eval(
        `(() => { const box = document.querySelector(${JSON.stringify(selector)}).getBoundingClientRect(); return { x: box.x + box.width / 2, y: box.y + box.height / 2 }; })()`,
      );
      await api.mouse("mousePressed", at);
      await api.mouse("mouseReleased", at);
    },
    /** One event of the left mouse button: mousePressed, mouseMoved or mouseReleased. */
    /** Asks for the menu of what is there. */
    async rightClick(selector) {
      const at = await api.eval(
        `(() => { const box = document.querySelector(${JSON.stringify(selector)}).getBoundingClientRect(); return { x: box.x + 20, y: box.y + box.height / 2 }; })()`,
      );
      for (const type of ["mousePressed", "mouseReleased"])
        await sendToPage("Input.dispatchMouseEvent", {
          type,
          ...at,
          button: "right",
          buttons: 2,
          clickCount: 1,
        });
    },
    async mouse(type, at) {
      await sendToPage("Input.dispatchMouseEvent", {
        type,
        ...at,
        button: "left",
        buttons: 1,
        clickCount: 1,
      });
    },
    async theme(dark) {
      await sendToPage("Emulation.setEmulatedMedia", {
        features: [{ name: "prefers-color-scheme", value: dark ? "dark" : "light" }],
      });
    },
    async screenshot() {
      const reply = await sendToPage("Page.captureScreenshot", { format: "png" });
      return Buffer.from(reply.data, "base64");
    },
    /** Scrolls the explorer until a row containing text is rendered; returns its text. */
    async findRow(text, { exact = false } = {}) {
      const quoted = JSON.stringify(text);
      const match = exact
        ? `r.querySelector('.name')?.textContent === ${quoted}`
        : `r.textContent.includes(${quoted})`;
      await api.eval(`document.getElementById('tree').scrollTop = 0`);
      for (let i = 0; i < 600; i++) {
        await new Promise((r) => setTimeout(r, 25));
        const found = await api.eval(
          `(() => { const r = [...document.querySelectorAll('.trow')].find(r => ${match}); return r ? r.textContent : null; })()`,
        );
        if (found !== null) return found;
        const atEnd = await api.eval(
          `(() => { const e = document.getElementById('tree'); const b = e.scrollTop; e.scrollTop += e.clientHeight - 48; return e.scrollTop === b; })()`,
        );
        if (atEnd && i > 2) throw new Error("row not found: " + text);
      }
      throw new Error("row not found: " + text);
    },
    /** Selects a row, focuses the explorer and presses a key there. */
    async rowKey(text, key = "Enter", opts = {}) {
      await api.findRow(text, opts);
      const quoted = JSON.stringify(text);
      const match = opts.exact
        ? `r.querySelector('.name')?.textContent === ${quoted}`
        : `r.textContent.includes(${quoted})`;
      await api.eval(`[...document.querySelectorAll('.trow')].find(r => ${match}).click()`);
      await api.eval(`document.getElementById('tree').focus()`);
      if (key) await api.press(key);
    },
    /** Calls the core through the same protocol the window uses. */
    async core(method, args) {
      return api.eval(
        `fetch('/wails/runtime', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ object: 0, method: 0, args: { 'call-id': 't' + Math.random(), methodName: 'troth/internal/shell.Service.Invoke', args: [${JSON.stringify(method)}, ${JSON.stringify(args ?? null)}] } }) }).then(r => r.json())`,
      );
    },
    async focused() {
      return api.eval(
        `(() => { const a = document.activeElement; if (!a) return ""; return (a.id ? "#" + a.id + " " : "") + a.tagName + " " + (a.getAttribute("aria-label") || a.textContent || "").slice(0, 120); })()`,
      );
    },
    async close() {
      try {
        await send("Browser.close");
      } catch {
        /* closing */
      }
      await new Promise((r) => setTimeout(r, 300));
      if (proc.exitCode === null) {
        try {
          proc.kill();
        } catch {
          /* gone */
        }
      }
      try {
        rmSync(profile, { recursive: true, force: true });
      } catch {
        /* the browser may hold files briefly */
      }
    },
  };
  return api;
}
