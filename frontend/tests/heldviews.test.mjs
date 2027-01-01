// What the window shows must never look current when it is not. These tests
// put the wire (wire.mjs) between window and core to reorder, delay, fail or
// change single answers, which the demo core alone never does.
//
// "Elsewhere" means through page.core(): the core changes without the window
// having asked, so the window hears of it only by an event.
import assert from "node:assert/strict";
import { after, before, describe, it } from "node:test";
import {
  closePalette,
  command,
  expandBilling,
  header,
  isOpen,
  isRead,
  openRow,
  openSearch,
  panel,
  pressButton,
  footOf,
  reloadList,
  rowWords,
  session,
  skip,
} from "./scene.mjs";

const BILLING = { profile: "p-billing", database: "p-billing/billing" };
const treeIncludes = (text) =>
  `document.getElementById('tree').textContent.includes(${JSON.stringify(text)})`;
const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

/** Starts each test of a group with a fresh window and core. */
function eachFresh(use) {
  let started;
  before(async () => {
    started = await session();
    use(started);
  });
  after(async () => {
    await started?.stop();
  });
}

async function keyOf(page, name) {
  const names = (await page.core("names", BILLING)).value;
  return names.objects.find((row) => row.object.name === name).object.key;
}

describe("Held views: an older answer never replaces a newer one", { skip }, () => {
  let page, wire;
  eachFresh((s) => ({ page, wire } = s));

  it("the newest state stays when answers arrive in reverse order", async () => {
    // Act: ask for the list while connected, and again after a disconnect elsewhere.
    await wire.hold("connections");
    await reloadList(page);
    await wire.waitForHeld();
    await page.core("disconnect", { profile: "p-billing" });
    await wire.releaseNewestFirst();
    // Expect: the window ends on the later answer.
    assert.match(await rowWords(page, "billing-dev"), /^not connected/);
  });

  it("the details panel shows the newest target when the older one answers last", async () => {
    await wire.release("connections");
    await page.rowKey("qa-box", null);
    await page.press("i", ["Ctrl"]);
    await page.waitFor(`document.querySelector('.details .field')`);
    await wire.hold("details");
    await page.rowKey("live-main", null);
    await wire.waitForHeld();
    await page.rowKey("old-dev", null);
    await wire.releaseNewestFirst();
    const title = await page.text(".details h3");
    assert.ok(title.includes("old-dev"), title);
  });
});

describe("Held views: events", { skip }, () => {
  let page;
  eachFresh((s) => ({ page } = s));

  it("an event that names only the connection reaches its loaded names and open objects", async () => {
    // Set up: names loaded and an object open, both current.
    await expandBilling(page);
    await openRow(page, "Customers");
    assert.equal(await rowWords(page, "Customers"), "");
    assert.ok(await page.eval(isRead));
    // Act: disconnect elsewhere; the core sends one event without a database.
    await page.core("disconnect", { profile: "p-billing" });
    // Expect: nothing still looks current.
    await page.waitFor(
      `document.querySelector('.tab.on').textContent.includes('stale')`,
      5000,
      "object stale",
    );
    assert.equal(await rowWords(page, "Customers"), "stale");
  });
});

describe("Held views: losing contact with the program", { skip }, () => {
  let page, wire;
  eachFresh((s) => ({ page, wire } = s));

  it("says so above the window, shows nothing as read, and fetches everything on recovery", async () => {
    await expandBilling(page);
    await openRow(page, "Customers");
    // Act: the program stops answering, and something changes meanwhile.
    await wire.offline(true);
    await page.core("disconnect", { profile: "p-billing" });
    await page.waitFor(`document.querySelector('.lost-contact[role=alert]')`, 5000, "lost-contact banner");
    // Expect: the banner, and no mark that claims a current read anywhere.
    assert.match(await page.text(".lost-contact"), /No contact with the program.*may be out of date/);
    assert.ok(!(await page.eval(isRead)), "a read time is still shown as current");
    assert.equal(
      await page.eval(`document.querySelectorAll('#tree .dot').length`),
      0,
      "a connection is still shown as connected",
    );
    assert.match(await header(page), /unconfirmed/);
    // Act: the program answers again.
    await wire.offline(false);
    await page.waitFor(`!document.querySelector('.lost-contact')`, 8000, "banner gone");
    // Expect: what changed meanwhile is on screen by the time the banner goes.
    assert.equal(await rowWords(page, "billing-dev"), "not connected");
    assert.match(await header(page), /stale/);
  });
});

describe("The window while nothing is answered", { skip }, () => {
  let page, wire;
  eachFresh((s) => ({ page, wire } = s));

  it("can still be used: move, filter, open and close, type in a form", async () => {
    await expandBilling(page);
    // Act: from here on, no call of any kind gets an answer.
    for (const method of [
      "connections",
      "names",
      "object",
      "openObject",
      "loadNames",
      "search",
      "connect",
      "saveConnection",
    ])
      await wire.hold(method);
    await page.rowKey("Customers", "Enter", { exact: true });
    await wire.waitForHeld();
    // Expect: the tab is there at once and says that it waits, and everything else goes on.
    assert.match(await page.text(".tabs"), /Customers/);
    await page.eval(`document.querySelector('.explorer-head input').focus()`);
    await page.type("Ord");
    await page.waitFor(
      `!document.getElementById('tree').textContent.includes('Customers')`,
      1000,
      "the filter works",
    );
    await page.press("n", ["Ctrl"]);
    await page.waitFor(`document.activeElement?.closest('.connform')`, 1000, "the form opens");
    await page.type("typed while waiting");
    assert.equal(await page.eval(`document.activeElement.value`), "typed while waiting");
    await page.press("w", ["Ctrl"]);
    await page.press("k", ["Ctrl"]);
    await page.waitFor(`document.activeElement?.id === 'palette-input'`, 1000, "the search opens");
    await page.press("Escape");
    await page.waitFor(`!document.querySelector('.palette')`, 1000, "and closes");
  });
});

describe("Held views: a slow answer", { skip }, () => {
  let page, wire;
  eachFresh((s) => ({ page, wire } = s));

  it("leaves nothing marked as read while it is awaited", async () => {
    await expandBilling(page);
    await openRow(page, "Customers");
    assert.ok(await page.eval(isRead));
    // Act: the database changes state elsewhere, and the new state is slow to arrive.
    await wire.hold("object");
    await wire.hold("names");
    await page.core("disconnect", { profile: "p-billing" });
    // Expect: the window knows something happened, so it does not call its content read.
    await page.waitFor(
      `document.querySelector('.tab.on').textContent.includes('unconfirmed')`,
      2000,
      "unconfirmed while waiting",
    );
    // The row says the same, or that it is being read if that news came first; never nothing, which means read.
    assert.match(await rowWords(page, "Customers"), /^(unconfirmed|reading…)$/);
    // Act and expect: the answer settles it.
    await wire.release("object");
    await wire.release("names");
    await page.waitFor(
      `document.querySelector('.tab.on').textContent.includes('stale')`,
      5000,
      "the new state",
    );
  });

  it("is not confirmed by an answer that something has overtaken", async () => {
    // Set up: a view that could not be fetched.
    await page.core("connect", { profile: "p-billing", password: "demo" });
    await command(page, "Read again", "dbo.Customers,");
    await page.waitFor(isRead, 6000, "read again");
    await wire.fail("object");
    await page.core("setDatabaseSettings", { ...BILLING, settings: { access: "read-only", tag: "staging" } });
    await page.waitFor(`document.querySelector('.panel .outdated')`, 3000, "outdated notice");
    // Act: its next answer is held back, and an event arrives meanwhile.
    await wire.hold("object");
    await wire.waitForHeld();
    await page.core("setDatabaseSettings", { ...BILLING, settings: { access: "", tag: "" } });
    await pause(200);
    await page.eval(`window.__wire.held.shift().release()`);
    await wire.waitForHeld();
    // Expect: the overtaken answer did not clear the notice.
    assert.ok(await page.eval(`!!document.querySelector('.panel .outdated')`));
    await wire.release("object");
    await page.waitFor(`!document.querySelector('.panel .outdated')`, 5000, "settled by the last answer");
  });
});

describe("Held views: under steady events", { skip }, () => {
  let page, wire;
  eachFresh((s) => ({ page, wire } = s));

  it("an answer is shown even if the next one was already asked for", async () => {
    await expandBilling(page);
    await openRow(page, "Customers");
    // Act: two events, the second while the answer to the first is on its way.
    await wire.change("object", `(reply) => { reply.value.detail.columns[0].name = 'FirstAnswer'; }`);
    await wire.hold("object");
    await page.core("setDatabaseSettings", { ...BILLING, settings: { access: "read-only", tag: "staging" } });
    await wire.waitForHeld();
    await wire.unchange("object");
    await page.core("setDatabaseSettings", { ...BILLING, settings: { access: "", tag: "" } });
    await pause(200);
    await page.eval(`window.__wire.held.shift().release()`);
    await wire.waitForHeld();
    // Expect: the first answer is on screen while the second is awaited.
    assert.match(await panel(page), /FirstAnswer/);
    await wire.release("object");
    await page.waitFor(`!document.getElementById('panel').textContent.includes('FirstAnswer')`);
  });
});

describe("Held views: a failed fetch", { skip }, () => {
  let page, wire;
  eachFresh((s) => ({ page, wire } = s));

  it("marks the view as possibly out of date and is tried again until it works", async () => {
    await expandBilling(page);
    await openRow(page, "Customers");
    // Act: an event comes, and the fetches it causes fail once.
    await wire.fail("object");
    await wire.fail("names");
    await page.core("setDatabaseSettings", { ...BILLING, settings: { access: "read-only", tag: "staging" } });
    // Expect: both views say so and carry no read mark.
    await page.waitFor(
      `document.querySelector('.panel .outdated') && ${treeIncludes("may be out of date")}`,
      3000,
      "outdated notices",
    );
    assert.match(await header(page), /unconfirmed/);
    assert.ok(!(await page.eval(isRead)));
    assert.equal(await rowWords(page, "Customers"), "unconfirmed");
    // Expect: without any further event, the window recovers by itself.
    await page.waitFor(
      `!document.querySelector('.panel .outdated') && !${treeIncludes("may be out of date")}`,
      6000,
      "recovered",
    );
    assert.ok(await page.eval(isRead));
    assert.match(await header(page), /staging/);
  });
});

describe("Held views: closing and deleting", { skip }, () => {
  let page, wire;
  eachFresh((s) => ({ page, wire } = s));

  it("closing a tab while it reads ends its chain of calls", async () => {
    await expandBilling(page);
    await wire.hold("openObject");
    await page.rowKey("Customers", "Enter", { exact: true });
    await wire.waitForHeld();
    await page.press("w", ["Ctrl"]);
    await page.waitFor(`!document.querySelector('.tabs .tab')`);
    const before = (await wire.calls("object")).length;
    await wire.release("openObject");
    await pause(500);
    assert.equal((await wire.calls("object")).length, before, "a closed tab asked for its object");
    assert.equal(await page.eval(`document.querySelectorAll('.tabs .tab').length`), 0);
  });

  it("deleting a connection closes its tabs and drops its names, selection and details", async () => {
    // Set up: an object, the overview of a changed database and the form of billing-dev, with details open.
    await expandBilling(page);
    await openRow(page, "Customers");
    await command(page, "Open overview", "Ledger, billing-dev");
    await page.waitFor(`document.querySelector('.different')`);
    await page.press("i", ["Ctrl"]);
    await page.waitFor(`document.querySelector('.details .field')`);
    await command(page, "Connection settings…", "billing-dev, 127");
    await page.waitFor(`document.querySelector('.connform')`);
    // Three places are open: the two databases, and billing-dev itself with its form.
    assert.equal(await page.eval(`document.querySelectorAll('.place').length`), 3);
    // Act: delete it from its form.
    const warningsBefore = (await wire.calls("warnings")).length;
    await wire.change("warnings", `(reply) => ({ ...reply, value: ["The log could not be written."] })`);
    await pressButton(page, ".connform .dock button", "Remove from Troth…");
    await pressButton(page, ".connform .dock button", "Remove it");
    // Expect: nothing of it is left on screen.
    await page.waitFor(`!document.querySelector('.tabs .tab')`, 5000, "tabs closed");
    assert.ok(!(await page.text("#tree")).includes("billing-dev"));
    assert.equal(await page.eval(`document.querySelectorAll('.place').length`), 0);
    assert.equal(await page.eval(`document.querySelectorAll('.details .field').length`), 0);
    // Expect: a failed log write, which sends no event, is still shown.
    await command(page, "What to look at");
    await page.waitFor(
      `document.querySelector('.from-troth')?.textContent.includes('log could not be written')`,
      3000,
      "warning shown",
    );
    assert.ok((await wire.calls("warnings")).length > warningsBefore);
    await page.press("w", ["Ctrl"]);
  });

  it("a connection deleted elsewhere takes its tabs along too", async () => {
    await page.rowKey("live-main", "Enter");
    await command(page, "Connection settings…", "live-main,");
    await page.waitFor(`document.querySelector('.connform')`);
    await page.core("deleteConnection", { profile: "p-live" });
    await page.waitFor(`!document.querySelector('.tabs .tab')`, 5000, "tabs closed");
    assert.ok(!(await page.text("#tree")).includes("live-main"));
  });
});

describe("Held views: source text", { skip }, () => {
  let page, wire;
  eachFresh((s) => ({ page, wire } = s));

  it("is the one the core holds: stale or gone when the core says so, and never read unasked", async () => {
    // Set up: the source of vOpenOrders, just read.
    await expandBilling(page);
    await page.rowKey("Views", "ArrowRight", { exact: true });
    await page.rowKey("vOpenOrders", "Enter", { exact: true });
    await page.waitFor(`${isOpen("vOpenOrders")} && ${isRead}`, 6000);
    await pressButton(page, ".views button", "Definition");
    await page.waitFor(
      `/read \\d\\d:\\d\\d:\\d\\d/.test(document.querySelector('.source-head')?.textContent)`,
      6000,
      "source read",
    );
    const readsBefore = (await wire.calls("source")).length;
    // Act: the connection ends elsewhere.
    await page.core("disconnect", { profile: "p-billing" });
    // Expect: the text stays, marked stale.
    await page.waitFor(
      `document.querySelector('.tab.on').textContent.includes('stale') && !document.querySelector('.source-head').textContent.includes('read ')`,
      5000,
      "stale source",
    );
    assert.ok((await page.text(".source pre.code")).includes("CREATE VIEW"));
    // Act: the core holds no source any more, as after another database was accepted here.
    await wire.change("object", `(reply) => { reply.value.source = null; return reply; }`);
    await page.core("setDatabaseSettings", { ...BILLING, settings: { access: "", tag: "" } });
    // Expect: the text of the earlier database is gone, and nothing was read of its own accord.
    await page.waitFor(`!document.querySelector('.source pre.code')`, 5000, "earlier source gone");
    assert.match(await page.text(".source"), /Not read/);
    assert.equal((await wire.calls("source")).length, readsBefore, "the source was read without being asked");
    // Set up for the next test: connected, with the source as the core holds it.
    await wire.unchange("object");
    await page.core("connect", { profile: "p-billing", password: "demo" });
    await page.core("setDatabaseSettings", { ...BILLING, settings: { access: "", tag: "" } });
    await page.waitFor(`document.querySelector('.source pre.code')`, 5000, "source back");
  });

  it("is not shown once the connection list refuses the database, even before the object view says so", async () => {
    // Act: only the list reports the refusal.
    await wire.change(
      "connections",
      `(reply) => { const billing = reply.value.find(c => c.profile.id === "p-billing").databases.find(d => d.id === "p-billing/billing");
      billing.identity = "changed"; billing.show = { allow: false, reason: "refused by the test" }; return reply; }`,
    );
    await reloadList(page);
    // Expect: no source, no structure and no names; the reason instead.
    await page.waitFor(
      `document.querySelector('.panel .refusal')?.textContent.includes('refused by the test')`,
      5000,
      "refusal",
    );
    assert.ok(!(await panel(page)).includes("CREATE VIEW"), "refused source still shown");
    assert.ok(!(await page.text("#tree")).includes("Customers"), "refused names still shown");
    assert.ok(!(await page.eval(isRead)));
  });
});

describe("A database that is another one than before", { skip }, () => {
  let page, wire;
  eachFresh((s) => ({ page, wire } = s));

  const accept = "#accept-database";
  const ledger = async () =>
    (await page.core("connections")).value[0].databases.find((database) => database.name === "Ledger");

  it("shows both databases, and accepting sends exactly the evidence on screen", async () => {
    await command(page, "Open overview", "Ledger, billing-dev");
    await page.waitFor(`document.querySelector('.different')`);
    const { difference } = await ledger();
    const text = await page.text(".different");
    for (const value of [difference.before.guid, difference.now.guid, difference.now.serverName])
      assert.ok(text.includes(value), value);
    // Act: the window is shown other evidence than the core has.
    await wire.change(
      "connections",
      `(reply) => { reply.value[0].databases.find(d => d.name === "Ledger").difference.token = "older"; return reply; }`,
    );
    await reloadList(page);
    await pause(300);
    await pressButton(page, accept);
    // Expect: refused, and said so.
    await page.waitFor(
      `document.querySelector('.messages').textContent.includes('changed since it was shown')`,
    );
    assert.equal((await wire.calls("acceptDatabases"))[0].items[0].token, "older");
    assert.equal((await ledger()).identity, "changed");
  });

  it("accepting makes it readable, and the warnings are fetched for the log", async () => {
    await wire.unchange("connections");
    await reloadList(page);
    await pause(300);
    const warningsBefore = (await wire.calls("warnings")).length;
    await pressButton(page, accept);
    await page.waitFor(`!document.querySelector('.different')`, 5000, "Ledger accepted");
    assert.equal((await ledger()).identity, "matching");
    await pause(300);
    assert.ok((await wire.calls("warnings")).length > warningsBefore);
  });

  it("a database can be read-only on a connection that allows changes, and go back", async () => {
    const access = async () => {
      const { value } = await page.core("connections");
      const billing = value[0].databases.find((database) => database.name === "Billing");
      return [billing.readOnly, billing.ownAccess];
    };
    await command(page, "Queries: Read-only, for Billing only", "Billing, billing-dev");
    await pause(300);
    assert.deepEqual(await access(), [true, "read-only"]);
    // Going back allows changes again, so it asks first.
    await command(page, "Queries: As billing-dev: changes allowed", "Billing, billing-dev");
    await page.waitFor(`document.querySelector('.question')`);
    await pressButton(page, ".question button", "Allow changes");
    await pause(300);
    assert.deepEqual(await access(), [false, ""]);
  });
});

describe("Held views: a renamed object", { skip }, () => {
  let page, wire;
  eachFresh((s) => ({ page, wire } = s));

  it("the tab and the commands take the new name and say the old one", async () => {
    await expandBilling(page);
    await openRow(page, "Customers");
    await wire.change("object", `(reply) => { reply.value.detail.object.name = "Clients"; return reply; }`);
    await page.core("setDatabaseSettings", { ...BILLING, settings: { access: "read-only", tag: "staging" } });
    await page.waitFor(
      `document.querySelector('.tabs [role=tab]').textContent.includes('Clients')`,
      5000,
      "new name in the tab",
    );
    assert.match(await page.text(".tabs [role=tab]"), /dbo\.Clients.*was dbo\.Customers/);
    await command(page, "Go to billing-dev › Billing › dbo.Clients (was dbo.Customers)");
    await wire.unchange("object"); // or every object the next tests open would be called Clients
  });

  it("Enter pressed before the results arrive opens the typed name, not an earlier result", async () => {
    // Set up: results on screen, then another name typed whose results are held back.
    await openSearch(page, "Customers");
    await wire.hold("search");
    await page.press("a", ["Ctrl"]);
    await page.type("OrderLines");
    await page.press("Enter");
    await wire.waitForHeld();
    assert.ok(await page.eval(`!!document.querySelector('.palette')`), "an earlier result was opened");
    // Act and expect: its own results arrive, and the first of them opens.
    await wire.release("search");
    await page.waitFor(isOpen("OrderLines"), 6000, "the typed name opened");
  });

  it("Enter after a search without results opens what is typed next", async () => {
    await openSearch(page, "qqqq");
    assert.ok((await page.text(".palette")).includes("Nothing found in what was searched."));
    await wire.hold("search");
    await page.press("a", ["Ctrl"]);
    await page.type("Invoices");
    await page.press("Enter");
    await wire.waitForHeld();
    await wire.release("search");
    await page.waitFor(isOpen("Invoices"), 6000, "the typed name opened");
  });

  it("Escape also takes back an Enter that waits for results", async () => {
    const openTabs = () => page.eval(`document.querySelector('.tabs')?.textContent ?? ""`);
    const before = await openTabs();
    await openSearch(page, "Customers");
    await wire.hold("search");
    await page.press("a", ["Ctrl"]);
    await page.type("Orders");
    await page.press("Enter");
    await wire.waitForHeld();
    await closePalette(page);
    await wire.release("search");
    await pause(300); // nothing is to happen
    assert.equal(await openTabs(), before, "a tab was opened");
  });

  it("search results follow an event and say how many are not shown", async () => {
    await wire.change("search", `(reply) => ({ ...reply, value: { ...reply.value, total: 5000 } })`);
    await openSearch(page, "Customers");
    const hits = await page.eval(`document.querySelectorAll('#palette-list [role=option]').length`);
    assert.ok((await page.text(".palette .coverage")).includes(`${hits} of 5000 shown`));
    assert.ok((await keyOf(page, "Customers")).id);
  });
});

describe("Held views: a database expanded before its names are there", { skip }, () => {
  let page, wire;
  eachFresh((s) => ({ page, wire } = s));

  it("opens dbo when they arrive, as it does for names that were there already", async () => {
    // Set up: Billing expanded while the program has no names of it yet.
    await wire.change(
      "names",
      `(reply) => { reply.value.objects = []; reply.value.database.names.state = "loading"; return reply; }`,
    );
    await page.rowKey("billing-dev", "Enter");
    await page.rowKey("Billing", "Enter", { exact: true });
    await page.waitFor(`window.__wire.calls.some(c => c.method === "names")`);
    await pause(200); // the empty list is shown
    assert.ok(!(await page.eval(treeIncludes("Customers"))));
    // Act: the names are there, and an event says so.
    await wire.unchange("names");
    await page.core("loadNames", BILLING);
    // Expect
    await page.waitFor(treeIncludes("Customers"), 5000, "the tables of dbo listed");
  });
});

describe("The names and objects of a database that another one replaced", { skip }, () => {
  let page, wire;
  eachFresh((s) => ({ page, wire } = s));

  /** As the core does it when everything held for a database is thrown away. */
  const replaceBilling = (method, find) =>
    wire.change(
      method,
      `(reply) => { const database = ${find}; if (database) database.generation = 7; return reply; }`,
    );
  const listed = `reply.value[0].databases.find(d => d.name === "Billing")`;

  it("are not shown under the new one before its own arrive", async () => {
    await expandBilling(page);
    await openRow(page, "Customers");
    // Act: the connection list tells of the new one, and the answers about its content are late.
    await wire.hold("names");
    await wire.hold("object");
    await replaceBilling("connections", listed);
    await reloadList(page);
    // Expect: no table of the earlier one in the explorer, and nothing of it on the open page.
    await page.waitFor(`!${treeIncludes("OrderLines")}`, 3000, "the earlier tables gone");
    assert.ok(await page.eval(treeIncludes("The names are being read")));
    assert.ok(await page.eval(`!document.querySelector('.structure')`), "the earlier structure is shown");
    assert.ok(!(await page.eval(isRead)));
  });

  it("appear when both agree", async () => {
    await replaceBilling("names", "reply.value.database.id === 'p-billing/billing' && reply.value.database");
    await replaceBilling("object", "reply.value.database");
    await page.core("loadNames", BILLING); // an event, so the window asks for both
    await pause(300);
    await wire.release("names");
    await wire.release("object");
    await page.waitFor(treeIncludes("OrderLines"), 5000, "the tables of the new one");
    await page.waitFor(`document.querySelector('.structure')`, 5000, "the structure from the new one");
  });
});
