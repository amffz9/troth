// Menus, shortcuts and the list of actions: everything can be reached from the
// thing itself, with or without a mouse, and what cannot run now says why.
import { after, before, describe, it } from "node:test";
import assert from "node:assert/strict";
import { command, expandBilling, isOpen, openRow, openSearch, pressButton, session, skip } from "./scene.mjs";

/** A fresh window before all tests of a group, closed after them. */
function eachFresh(use) {
  let started;
  before(async () => {
    use((started = await session()));
    // The clipboard of the computer is not for tests.
    await started.page.eval(
      `navigator.clipboard.writeText = async (text) => void (window.__copied = text); undefined`,
    );
  });
  after(async () => started?.stop());
}

const copied = (page) =>
  page.eval(`(() => { const text = window.__copied; window.__copied = undefined; return text; })()`);

const menuHead = (page) => page.text(".menu .menu-head");

const menuIsOpen = (page) => page.waitFor(`!!document.querySelector('.menu')`, 2000, "a menu");

/** The entries of the menu that was opened last, "-" before one that cannot run. */
const entries = (page) =>
  page.eval(
    `[...[...document.querySelectorAll('.menu')].at(-1).querySelectorAll('[role^=menuitem]')].map(entry =>
      (entry.getAttribute('aria-disabled') ? '-' : '') + entry.querySelector('.menu-label').firstElementChild.textContent)`,
  );

/** Walks down to an entry, as a person would who only has a keyboard. */
async function walkTo(page, label) {
  const focused = `document.activeElement.querySelector('.menu-label')?.firstElementChild.textContent`;
  for (let i = 0; i < 40; i++) {
    if ((await page.eval(focused)) === label) return;
    await page.press("ArrowDown");
  }
  assert.fail(`no entry ${label} in ${await entries(page)}`);
}

async function selectRow(page, name) {
  await page.eval(`document.getElementById('tree').focus()`);
  await page.press("Home");
  const selected = `document.querySelector('#tree .trow[aria-selected=true] .name')?.textContent`;
  for (let i = 0; i < 80; i++) {
    if ((await page.eval(selected)) === name) return;
    await page.press("ArrowDown");
  }
  assert.fail(`no row ${name}`);
}

describe("Menus of the explorer", { skip }, () => {
  let page, wire;
  eachFresh((started) => ({ page, wire } = started));

  it("names the thing and its place, and is walked by keyboard", async () => {
    await expandBilling(page);
    await selectRow(page, "Orders");
    await page.press("F10", ["Shift"]);
    await menuIsOpen(page);
    assert.match(await menuHead(page), /dbo\.Orders.*billing-dev › Billing/);
    // Expect: what needs the columns says so before they are read.
    await walkTo(page, "Copy");
    await page.press("ArrowRight");
    await page.waitFor(`document.querySelectorAll('.menu').length === 2`, 2000, "the submenu");
    assert.deepEqual(await entries(page), [
      "Name",
      "Qualified name",
      "-Columns for a SELECT",
      "-SELECT statement",
      "-Generated DDL",
    ]);
    await walkTo(page, "Qualified name");
    await page.press("Enter");
    await page.waitFor(`window.__copied !== undefined`, 2000, "copied");
    assert.equal(await copied(page), "dbo.Orders");
    // Expect: the menu is gone and the explorer has the focus again.
    await page.waitFor(`document.activeElement?.id === 'tree'`, 2000, "back in the explorer");
  });

  it("opens at the row under the pointer, also when another is selected", async () => {
    await selectRow(page, "Orders");
    await page.eval(
      `[...document.querySelectorAll('#tree .trow')].find(row => row.querySelector('.name')?.textContent === 'Customers').dataset.test = 'here'`,
    );
    await page.rightClick("#tree [data-test=here]");
    await menuIsOpen(page);
    assert.match(await menuHead(page), /dbo\.Customers.*billing-dev › Billing/);
    await page.press("Escape");
    await page.waitFor(`!document.querySelector('.menu')`, 2000, "closed");
  });

  it("copies the name of the selected row by its shortcut", async () => {
    await selectRow(page, "Orders");
    await page.press("c", ["Ctrl"]);
    await page.waitFor(`window.__copied !== undefined`, 2000, "copied");
    assert.equal(await copied(page), "Orders");
    await page.press("c", ["Ctrl", "Shift"]);
    await page.waitFor(`window.__copied !== undefined`, 2000, "copied again");
    assert.equal(await copied(page), "dbo.Orders");
  });

  it("says why an entry cannot run, and does not run it", async () => {
    await selectRow(page, "Archive");
    await page.press("F10", ["Shift"]);
    await menuIsOpen(page);
    assert.match(await menuHead(page), /Archive.*billing-dev/);
    await page.press("Escape");
    // A database of a connection that is not connected.
    await selectRow(page, "old-dev");
    await page.press("ArrowRight");
    await selectRow(page, "Inventory");
    await page.press("F10", ["Shift"]);
    await menuIsOpen(page);
    await walkTo(page, "Read the names again");
    const reason = await page.eval(`document.activeElement.querySelector('small').textContent`);
    const view = (await page.core("connections")).value.find((one) => one.profile.id === "p-old");
    assert.equal(reason, view.databases[0].read.reason, "the reason of the program, in full");
    await page.press("Enter");
    assert.deepEqual(await wire.calls("loadNames"), [], "nothing was asked of the server");
    await page.press("Escape");
  });
});

describe("Read all details", { skip }, () => {
  let page;
  eachFresh((started) => ({ page } = started));

  const progress = () => page.text(".details-load");
  const isReading = `document.querySelector('.details-load')?.textContent.match(/: \\d+ of \\d+/)`;
  const isOver = `!document.querySelector('.details-load')`;
  const lastMessage = `[...document.querySelectorAll('.message p')].at(-1)?.textContent`;

  it("reads every object of a database, and says at the end what came of it", async () => {
    await expandBilling(page);
    await selectRow(page, "Billing");
    await page.press("F10", ["Shift"]);
    await menuIsOpen(page);
    await walkTo(page, "Read all details");
    await page.press("Enter");
    await page.waitFor(isReading, 3000, "how far it is");
    assert.match(await progress(), /Reading details of Billing: \d+ of \d+/);
    await page.waitFor(isOver, 20000, "the end");
    await page.waitFor(`${lastMessage}?.startsWith('Details of ')`, 2000, "the end sentence");
    assert.match(
      await page.eval(lastMessage),
      /^Details of billing-dev › Billing: \d+ read, \d+ already held, \d+ could not be read\.$/,
    );
    // Expect: an object that was never opened is held now.
    const { objects } = (await page.core("names", { profile: "p-billing", database: "p-billing/billing" }))
      .value;
    assert.equal(objects.find(({ object }) => object.name === "OrderLines").state, "read");
  });

  it("can be stopped in the status line and from the menu, and says how much is left", async () => {
    const stopped = /^Stopped\. Details of .*Reporting: \d+ read, \d+ already held, .*\d+ not reached\.$/;
    await command(page, "Read all details", "Reporting");
    await page.waitFor(isReading, 3000, "how far it is");
    await pressButton(page, ".details-load button", "Stop");
    await page.waitFor(`${lastMessage}?.startsWith('Stopped')`, 3000, "the end sentence");
    assert.match(await page.eval(lastMessage), stopped);
    await page.waitFor(isOver, 2000, "the progress is gone");

    await command(page, "Read all details", "Reporting");
    await page.waitFor(isReading, 3000, "how far it is");
    await command(page, "Stop reading details", "Reporting");
    await page.waitFor(isOver, 3000, "stopped again");
    await page.waitFor(`${lastMessage}?.startsWith('Stopped')`, 3000, "the end sentence");
    assert.match(await page.eval(lastMessage), stopped);
  });
});

describe("Menus of a page", { skip }, () => {
  let page;
  eachFresh((started) => ({ page } = started));

  before(async () => {
    await expandBilling(page);
    await openRow(page, "Orders");
    await page.waitFor(isOpen("dbo.Orders"), 5000, "Orders");
    await page.waitFor(`!!document.querySelector('.structure [data-row]')`, 5000, "its structure");
  });

  const focusRow = (text) =>
    page.eval(
      `[...document.querySelectorAll('.structure [data-row]')].find(row => row.textContent.includes(${JSON.stringify(text)})).focus()`,
    );

  it("a column can be copied, and followed to the table its key names", async () => {
    await focusRow("CustomerId");
    await page.press("c", ["Ctrl"]);
    await page.waitFor(`window.__copied !== undefined`, 2000, "copied");
    assert.equal(await copied(page), "CustomerId");
    await page.press("F10", ["Shift"]);
    await menuIsOpen(page);
    assert.match(await menuHead(page), /CustomerId.*billing-dev › Billing, dbo\.Orders/);
    await walkTo(page, "Go to dbo.Customers");
    await page.press("Enter");
    await page.waitFor(isOpen("dbo.Customers"), 5000, "Customers");
  });

  it("selected text is copied as it is, not the name of the row", async () => {
    await page.waitFor(`!!document.querySelector('.structure [data-row]')`, 5000, "its structure");
    await page.eval(`(() => {
      const row = document.querySelector('.structure [data-row]');
      row.focus();
      document.getSelection().selectAllChildren(row);
    })()`);
    await page.press("c", ["Ctrl"]);
    assert.equal(await copied(page), undefined);
    await page.eval(`document.getSelection().removeAllRanges()`);
  });

  it("a tab closes the others from its menu", async () => {
    await command(page, "Keep this tab");
    await openRow(page, "Orders");
    await page.waitFor(`document.querySelectorAll('.tabs .tab').length === 2`, 3000, "two tabs");
    await page.rightClick(".tabs .tab.on");
    await menuIsOpen(page);
    await walkTo(page, "Close the others here");
    await page.press("Enter");
    await page.waitFor(`document.querySelectorAll('.tabs .tab').length === 1`, 3000, "one tab");
    assert.equal(await page.text(".tabs .tab .tab-name"), "dbo.Orders");
  });
});

describe("The list of actions", { skip }, () => {
  let page;
  eachFresh((started) => ({ page } = started));

  const groups = () =>
    page.eval(`[...document.querySelectorAll('#palette-list .palette-group')].map(one => one.textContent)`);

  it("begins with what had the focus, and says what it is about", async () => {
    await expandBilling(page);
    await selectRow(page, "Orders");
    await page.press("F1");
    await page.waitFor(`document.activeElement?.id === 'palette-input'`, 2000, "the list of actions");
    assert.equal((await groups())[0], "dbo.Orders, billing-dev › Billing");
    // Expect: an action that cannot run now is there with its reason, and choosing it does nothing.
    await page.type("Copy: SELECT statement");
    const first = "#palette-list [role=option]";
    await page.waitFor(
      `document.querySelector('${first}')?.textContent.includes('Open it first')`,
      2000,
      "the reason",
    );
    await page.press("Enter");
    assert.ok(await page.eval(`!!document.querySelector('.palette')`), "still open");
    await page.press("Escape");
    await page.waitFor(`document.activeElement?.id === 'tree'`, 2000, "the focus is back");
  });

  it("every word has to occur, in the action or in its place", async () => {
    await page.press("F1");
    await page.waitFor(`document.activeElement?.id === 'palette-input'`, 2000, "the list of actions");
    await page.type("settings ci-sql");
    await page.waitFor(
      `document.querySelectorAll('#palette-list [role=option]').length === 1`,
      2000,
      "one action",
    );
    assert.match(await page.text("#palette-list"), /ci-sql.*Connection settings…/);
    await page.press("Escape");
  });

  it("puts the name that begins with the text first, and goes round with the arrow keys", async () => {
    await page.press("F1");
    await page.waitFor(`document.activeElement?.id === 'palette-input'`, 2000, "the list of actions");
    await page.type("settings");
    const selected = `document.querySelector('#palette-list [aria-selected=true]')?.title`;
    // Every connection has "Connection settings…"; the program's own "Settings" is what was typed.
    await page.waitFor(`${selected}?.startsWith('Settings, Troth')`, 2000, "Settings first");
    const last = await page.eval(
      `[...document.querySelectorAll('#palette-list [role=option]')].at(-1).title`,
    );
    await page.press("ArrowUp");
    assert.equal(await page.eval(selected), last, "up from the first entry is the last one");
    await page.press("ArrowDown");
    assert.match(await page.eval(selected), /^Settings, Troth/);
    await page.press("Escape");
  });

  it("leads to the search when no action has the name", async () => {
    await page.press("F1");
    await page.waitFor(`document.activeElement?.id === 'palette-input'`, 2000, "the list of actions");
    await page.type("Customers zzz");
    await page.waitFor(`!!document.querySelector('.palette-foot .link')`, 2000, "the way to the search");
    await page.eval(`document.querySelector('.palette-foot .link').click()`);
    await page.waitFor(`!!document.querySelector('.palette .coverage')`, 2000, "the search");
    assert.equal(await page.eval(`document.getElementById('palette-input').value`), "Customers zzz");
    await page.press("Escape");
  });
});

describe("Search and the keys of the window", { skip }, () => {
  let page;
  eachFresh((started) => ({ page } = started));

  it("Ctrl+Enter opens a hit in a tab that stays", async () => {
    await openSearch(page, "Orders");
    await page.press("Enter", ["Ctrl"]);
    await page.waitFor(`!!document.querySelector('.tabs .tab.on')`, 5000, "the tab");
    assert.ok(await page.eval(`!document.querySelector('.tabs .tab.preview')`), "it is no preview");
  });

  it("looks for the same name in other databases", async () => {
    await command(page, "Find dbo.Orders in other databases…");
    await page.waitFor(
      `document.querySelector('.palette .coverage')?.dataset.query === 'dbo.Orders'`,
      3000,
      "the search for the name",
    );
    const places = () =>
      page.eval(`[...document.querySelectorAll('#palette-list .where')].map(where => where.textContent)`);
    const isHere = (place) => /billing-dev › Billing$/.test(place);
    assert.ok(!(await places()).some(isHere), "not the table it started from: " + (await places()));
    assert.match(await page.text(".palette .coverage"), /other database/);
    await pressButton(page, ".palette .link", "Similar names too");
    await page.waitFor(`document.querySelector('.palette .coverage')?.dataset.query === 'Orders'`);
    const broad = await places();
    assert.ok(broad.some(isHere) && new Set(broad).size > 1, "each hit says where it is: " + broad);
    await page.press("Escape");
    // The focus goes back once the window has drawn. The next test must not be overtaken by that.
    await page.waitFor(
      `document.activeElement?.closest('#tree, #panel')`,
      2000,
      "the focus back where it was",
    );
  });

  // For a moment after a tab opens, nothing has the focus. The keys must not be dead afterwards.
  it("Escape puts the focus somewhere, also when nothing had it before", async () => {
    await page.eval(`document.activeElement.blur()`);
    await page.press("F1");
    await page.waitFor(`document.activeElement?.id === 'palette-input'`, 2000, "the list of actions");
    await page.press("Escape");
    await page.waitFor(`document.activeElement?.closest('#tree, #panel')`, 2000, "the focus in the window");
  });

  it("F6 goes round the parts of the window", async () => {
    await page.eval(`document.getElementById('tree').focus()`);
    const at = () =>
      page.eval(
        `['tree', 'panel', 'details'].find(id => document.getElementById(id)?.contains(document.activeElement))`,
      );
    await page.press("F6");
    assert.equal(await at(), "panel");
    await page.press("F6", ["Shift"]);
    assert.equal(await at(), "tree");
    await page.press("F6", ["Shift"]);
    assert.equal(await at(), "panel");
  });
});
