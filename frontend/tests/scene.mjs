// Scenes and user actions the window's browser tests share.
import { findBrowser, launchBrowser, startDemo } from "./cdp.mjs";
import { wireInto } from "./wire.mjs";

/** A reason to skip browser tests, or false. */
export const skip = findBrowser() ? false : "no Edge or Chrome found: what the window shows stays unproven";

/**
 * An expression: whether the page has stood unchanged for a moment. What the
 * window asks for at its start comes in one by one, and moves and counts anew.
 */
const hasComeToRest = `(async () => {
  const before = document.body.innerText;
  await new Promise((resolve) => setTimeout(resolve, 300));
  return document.body.innerText === before;
})()`;

/** A fresh demo server and a page showing its explorer, with the wire in between. */
export async function session() {
  const demo = await startDemo();
  let page;
  const stop = async () => {
    await page?.close();
    demo.stop();
  };
  try {
    page = await launchBrowser({ width: 1440, height: 900 });
    await page.goto(demo.url);
    await page.waitFor(`document.querySelectorAll('.trow').length >= 8`, 10000, "explorer rows");
    await page.waitFor(hasComeToRest, 10000, "a page that no longer changes");
    return { demo, page, wire: await wireInto(page), stop };
  } catch (error) {
    await stop(); // or the browser and the server would keep the test run alive
    throw error;
  }
}

export const rowText = (page, name) => page.findRow(name, { exact: true });

const rowNamed = (name) =>
  `[...document.querySelectorAll('#tree .trow')].find(r => r.querySelector('.name')?.textContent === ${JSON.stringify(name)})`;

/** The words at the end of a row. A row that is in order has none. */
export async function rowWords(page, name) {
  await rowText(page, name);
  return page.eval(
    `[...${rowNamed(name)}.querySelectorAll('.word')].map(w => w.textContent.trim()).join(' ')`,
  );
}

/** Everything a row stands for in words, as its tooltip gives it. */
export async function rowTitle(page, name) {
  await rowText(page, name);
  return page.eval(`${rowNamed(name)}.title`);
}

/** Selects a row, and returns what the foot of the explorer says about it. */
export async function footOf(page, name) {
  await page.rowKey(name, null, { exact: true });
  await page.waitFor(`${rowNamed(name)}?.classList.contains('sel')`);
  return page.eval(`document.getElementById('tree-foot')?.textContent ?? ""`);
}

/** Has the window ask for the connection list again. */
export const reloadList = (page) => command(page, "Reload the connection list");

/** Opens the search palette and waits for the results of this query, not of an earlier one. */
export async function openSearch(page, query) {
  await page.press("k", ["Ctrl"]);
  await page.waitFor(`document.activeElement?.id === 'palette-input'`, 3000, "search input focused");
  await page.type(query);
  await page.waitFor(
    `document.querySelector('.palette .coverage')?.dataset.query === ${JSON.stringify(query)}`,
    5000,
    "results for " + query,
  );
}

export async function closePalette(page) {
  await page.press("Escape");
  await page.waitFor(`!document.querySelector('.palette')`);
}

/**
 * Runs an action by typing its name into the list of actions. where is the
 * beginning of what it is about, for an action that many things have.
 */
export async function command(page, label, where = "") {
  // Right after the page has loaded, the first key can come before the window
  // listens for keys. A user would press again, and so does this.
  const isOpen = `document.activeElement?.id === 'palette-input'`;
  for (let attempt = 1; !(await page.eval(isOpen)); attempt++) {
    await page.press("p", ["Ctrl", "Shift"]);
    await page.waitFor(isOpen, 1500, "action input focused").catch((error) => {
      if (attempt === 3) throw error;
    });
  }
  await page.type(`${label} ${where}`.trim());
  // Others can have the same words; move down to the one asked for.
  const position = await page.waitFor(
    `1 + [...document.querySelectorAll('#palette-list [role=option]')].findIndex((li) => li.title.startsWith(${JSON.stringify(`${label}, ${where}`)}))`,
    3000,
    `action ${label}, ${where}`,
  );
  for (let i = 1; i < position; i++) await page.press("ArrowDown");
  await page.press("Enter");
  // The action runs, and the focus goes back, with the next drawings. A key
  // pressed sooner than anybody can would go to the wrong place.
  await page.eval(`(async () => {
    for (let i = 0; i < 3; i++) await new Promise((drawn) => requestAnimationFrame(drawn));
  })()`);
}

/** Expands billing-dev and Billing, whose names are loaded, unless they already are. */
export async function expandBilling(page) {
  if ((await page.text("#tree")).includes("Customers")) return;
  await page.rowKey("billing-dev", "Enter");
  await page.rowKey("Billing", "Enter", { exact: true });
  await page.waitFor(`document.getElementById('tree').textContent.includes('Customers')`);
}

/** Opens an object from the explorer and waits until its structure is shown. */
export async function openRow(page, name) {
  await page.rowKey(name, "Enter", { exact: true });
  await page.waitFor(
    `${isOpen(name)} && document.querySelector('.structure') && ${isSettled}`,
    6000,
    "open " + name,
  );
}

/** An expression: whether the open tab has this in its name. */
export const isOpen = (name) =>
  `!!document.querySelector('.tab.on .tab-name')?.textContent.includes(${JSON.stringify(name)})`;

/** An expression: whether the open object is not being read any more. */
export const isSettled = `!document.querySelector('.panel .band-info, .panel .wait')`;

/** An expression: whether the time of a current read stands in the place row. */
export const isRead = `!!document.getElementById('read-at')`;

/** Presses a button by keyboard, once it can be: it may still wait for a drawing. selector may match several; text picks one. */
export async function pressButton(page, selector, text = "") {
  await page.waitFor(
    `(() => { const b = [...document.querySelectorAll(${JSON.stringify(selector)})].find(b => b.textContent.includes(${JSON.stringify(text)})); b?.focus(); return !!b && document.activeElement === b; })()`,
    3000,
    `button ${selector} "${text}" to focus`,
  );
  await page.press("Enter");
}

/** What stands above the page about what is open: its place, its tab, when it was read, and the bands. */
export const header = (page) =>
  page.eval(
    `[...document.querySelectorAll('.place.here, .tab.on, #read-at, .panel .band')].map(e => e.textContent).join(' ')`,
  );
export const panel = (page) => page.text("#panel");

/** Has the program pass on that the user wants to close the window. Needs a wire (wire.mjs). */
export async function requestToClose(page) {
  await page.eval(`(() => { const { changes } = window.__wire; let isSent = false;
    changes.events = reply => {
      if (isSent) return;
      isSent = true;
      return { ...reply, events: [...(reply.events ?? []), { seq: reply.seq, event: {}, closing: true }] };
    }; })()`);
  // Any change ends the wait for events. One of these is a change.
  for (const tag of ["staging", ""]) {
    await page.core("setDatabaseSettings", {
      profile: "p-billing",
      database: "p-billing/archive",
      settings: { access: "", tag },
    });
  }
}
