// What the window shows must never look current when it is not. These tests
// put the wire (wire.mjs) between window and core to reorder, delay, fail or
// change single answers, which the demo core alone never does.
//
// "Elsewhere" means through page.core(): the core changes without the window
// having asked, so the window hears of it only by an event.
import assert from "node:assert/strict";
import { after, before, describe, it } from "node:test";
import {
  command,
  expandBilling,
  header,
  openRow,
  openSearch,
  panel,
  pressButton,
  rowText,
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
    await pressButton(page, ".explorer-head button", "Refresh");
    await wire.waitForHeld();
    await page.core("disconnect", { profile: "p-billing" });
    await wire.releaseNewestFirst();
    // Expect: the window ends on the later answer.
    assert.ok((await page.findRow("billing-dev")).includes("DISCONNECTED"));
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
    assert.match(await rowText(page, "Customers"), /◷read/);
    assert.match(await header(page), /◷read/);
    // Act: disconnect elsewhere; the core sends one event without a database.
    await page.core("disconnect", { profile: "p-billing" });
    // Expect: nothing still looks current.
    await page.waitFor(
      `document.querySelector('.objpanel .ohead').textContent.includes('⚠STALE')`,
      5000,
      "object stale",
    );
    assert.match(await rowText(page, "Customers"), /⚠STALE/);
  });
});

describe("Held views: losing contact with the program", { skip }, () => {
  let page, wire;
  eachFresh((s) => ({ page, wire } = s));

  it("says so in a banner, shows nothing as read, and fetches everything on recovery", async () => {
    await expandBilling(page);
    await openRow(page, "Customers");
    // Act: the program stops answering, and something changes meanwhile.
    await wire.offline(true);
    await page.core("disconnect", { profile: "p-billing" });
    await page.waitFor(`document.querySelector('.lost-contact[role=alert]')`, 5000, "lost-contact banner");
    // Expect: the banner, and no mark that claims a current read anywhere.
    assert.match(await page.text(".lost-contact"), /lost contact with the program.*may be out of date/);
    const shown = await page.text("body");
    assert.ok(!shown.includes("◷"), "a read mark is still shown");
    assert.doesNotMatch(shown, /●\s*CONNECTED/, "a connection is still shown as connected");
    assert.match(await header(page), /UNCONFIRMED/);
    // Act: the program answers again.
    await wire.offline(false);
    await page.waitFor(`!document.querySelector('.lost-contact')`, 8000, "banner gone");
    // Expect: what changed meanwhile is on screen by the time the banner goes.
    assert.match(await page.findRow("billing-dev"), /DISCONNECTED/);
    assert.match(await header(page), /⚠STALE/);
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
    assert.match(await header(page), /◷read/);
    // Act: the database changes state elsewhere, and the new state is slow to arrive.
    await wire.hold("object");
    await wire.hold("names");
    await page.core("disconnect", { profile: "p-billing" });
    // Expect: the window knows something happened, so it does not call its content read.
    await page.waitFor(
      `document.querySelector('.objpanel .ohead').textContent.includes('UNCONFIRMED')`,
      2000,
      "unconfirmed while waiting",
    );
    assert.match(await rowText(page, "Customers"), /UNCONFIRMED/);
    // Act and expect: the answer settles it.
    await wire.release("object");
    await wire.release("names");
    await page.waitFor(
      `document.querySelector('.objpanel .ohead').textContent.includes('STALE')`,
      5000,
      "the new state",
    );
  });

  it("is not confirmed by an answer that something has overtaken", async () => {
    // Set up: a view that could not be fetched.
    await page.core("connect", { profile: "p-billing", password: "demo" });
    await command(page, "Refresh dbo.Customers");
    await page.waitFor(
      `document.querySelector('.objpanel .ohead').textContent.includes('◷read')`,
      6000,
      "read again",
    );
    await wire.fail("object");
    await page.core("setEnvironment", { ...BILLING, environment: "staging" });
    await page.waitFor(`document.querySelector('.objpanel .outdated')`, 3000, "outdated notice");
    // Act: its next answer is held back, and an event arrives meanwhile.
    await wire.hold("object");
    await wire.waitForHeld();
    await page.core("setEnvironment", { ...BILLING, environment: "dev" });
    await pause(200);
    await page.eval(`window.__wire.held.shift().release()`);
    await wire.waitForHeld();
    // Expect: the overtaken answer did not clear the notice.
    assert.ok(await page.eval(`!!document.querySelector('.objpanel .outdated')`));
    await wire.release("object");
    await page.waitFor(`!document.querySelector('.objpanel .outdated')`, 5000, "settled by the last answer");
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
    await page.core("setEnvironment", { ...BILLING, environment: "staging" });
    await wire.waitForHeld();
    await wire.unchange("object");
    await page.core("setEnvironment", { ...BILLING, environment: "dev" });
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
    await page.core("setEnvironment", { ...BILLING, environment: "staging" });
    // Expect: both views say so and carry no read mark.
    await page.waitFor(
      `document.querySelector('.objpanel .outdated') && ${treeIncludes("MAY BE OUT OF DATE")}`,
      3000,
      "outdated notices",
    );
    assert.match(await header(page), /UNCONFIRMED/);
    assert.ok(!(await header(page)).includes("◷"));
    assert.match(await rowText(page, "Customers"), /UNCONFIRMED/);
    // Expect: without any further event, the window recovers by itself.
    await page.waitFor(
      `!document.querySelector('.objpanel .outdated') && !${treeIncludes("MAY BE OUT OF DATE")}`,
      6000,
      "recovered",
    );
    assert.match(await header(page), /◷read/);
    assert.match(await header(page), /STAGING/);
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
    // Set up: an object, the approval panel and the form of billing-dev, with details open.
    await expandBilling(page);
    await openRow(page, "Customers");
    await command(page, "Review databases on billing-dev");
    await page.waitFor(`document.querySelector('.approval tr.arow')`);
    await page.press("i", ["Ctrl"]);
    await page.waitFor(`document.querySelector('.details .field')`);
    await command(page, "Edit connection billing-dev");
    await page.waitFor(`document.querySelector('.connform')`);
    assert.equal(await page.eval(`document.querySelectorAll('.tabs .tab').length`), 3);
    // Act: delete it from its form.
    const warningsBefore = (await wire.calls("warnings")).length;
    await wire.change(
      "warnings",
      `(reply) => ({ ...reply, value: ["The approval log could not be written."] })`,
    );
    await pressButton(page, ".connform .afoot button", "Delete");
    await pressButton(page, ".connform .afoot button", "Confirm");
    // Expect: nothing of it is left on screen.
    await page.waitFor(`!document.querySelector('.tabs .tab')`, 5000, "tabs closed");
    assert.ok(!(await page.text("#tree")).includes("billing-dev"));
    assert.match(await page.text(".ctx .where"), /No connection selected/);
    assert.equal(await page.eval(`document.querySelectorAll('.details .field').length`), 0);
    // Expect: a failed log write, which sends no event, is still shown.
    await page.waitFor(
      `document.querySelector('.warnings')?.textContent.includes('approval log could not be written')`,
      3000,
      "warning shown",
    );
    assert.ok((await wire.calls("warnings")).length > warningsBefore);
  });

  it("a connection deleted elsewhere takes its tabs along too", async () => {
    await page.rowKey("live-main", "Enter");
    await command(page, "Review databases on live-main");
    await page.waitFor(`document.querySelector('.approval tr.arow')`);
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
    await page.rowKey("vOpenOrders", "Enter", { exact: true });
    await page.waitFor(`document.querySelector('.objpanel .ohead')?.textContent.includes('◷read')`, 6000);
    await pressButton(page, ".subtabs button", "Source");
    await page.waitFor(
      `document.querySelector('.source-head')?.textContent.includes('◷read')`,
      6000,
      "source read",
    );
    const readsBefore = (await wire.calls("source")).length;
    // Act: the connection ends elsewhere.
    await page.core("disconnect", { profile: "p-billing" });
    // Expect: the text stays, marked stale.
    await page.waitFor(
      `document.querySelector('.source-head').textContent.includes('STALE')`,
      5000,
      "stale source",
    );
    assert.ok((await page.text(".source pre.code")).includes("CREATE VIEW"));
    // Act: the core holds no source any more, as after another database was approved here.
    await wire.change("object", `(reply) => { reply.value.source = null; return reply; }`);
    await page.core("setEnvironment", { ...BILLING, environment: "dev" });
    // Expect: the text of the earlier database is gone, and nothing was read of its own accord.
    await page.waitFor(`!document.querySelector('.source pre.code')`, 5000, "earlier source gone");
    assert.match(await page.text(".source"), /Not read/);
    assert.equal((await wire.calls("source")).length, readsBefore, "the source was read without being asked");
    // Set up for the next test: connected, with the source as the core holds it.
    await wire.unchange("object");
    await page.core("connect", { profile: "p-billing", password: "demo" });
    await page.core("setEnvironment", { ...BILLING, environment: "dev" });
    await page.waitFor(`document.querySelector('.source pre.code')`, 5000, "source back");
  });

  it("is not shown once the connection list refuses the database, even before the object view says so", async () => {
    // Act: only the list reports the refusal.
    await wire.change(
      "connections",
      `(reply) => { const billing = reply.value.find(c => c.profile.id === "p-billing").databases.find(d => d.id === "p-billing/billing");
      billing.identity = "changed"; billing.show = { allow: false, reason: "refused by the test" }; return reply; }`,
    );
    await pressButton(page, ".explorer-head button", "Refresh");
    // Expect: no source, no structure and no names; the reason instead.
    await page.waitFor(
      `document.querySelector('.objpanel .refusal')?.textContent.includes('refused by the test')`,
      5000,
      "refusal",
    );
    assert.ok(!(await panel(page)).includes("CREATE VIEW"), "refused source still shown");
    assert.ok(!(await page.text("#tree")).includes("Customers"), "refused names still shown");
    assert.ok(!(await header(page)).includes("◷"));
  });
});

describe("Held views: approval evidence", { skip }, () => {
  let page, wire;
  eachFresh((s) => ({ page, wire } = s));

  const shopBox = `document.querySelector('.approval input[aria-label="Select Shop"]')`;

  it("evidence that changes under a selection clears it and says so; only the token seen is ever sent", async () => {
    await command(page, "Review databases on billing-dev");
    await page.waitFor(shopBox, 5000, "Shop can be approved");
    await page.eval(`${shopBox}.focus()`);
    await page.press(" ");
    await page.waitFor(`${shopBox}.checked`);
    // Act: the core now has other evidence for Shop; any event makes the window fetch it.
    await wire.change(
      "approval",
      `(reply) => { const row = reply.value.rows.find(r => r.observed?.name === "Shop"); row.evidenceToken = "newer-token"; return reply; }`,
    );
    await page.core("setEnvironment", { ...BILLING, environment: "staging" });
    // Expect: unselected, with the reason; approving now sends nothing.
    await page.waitFor(`document.querySelector('.changed-evidence')`, 5000, "changed-evidence notice");
    assert.equal(await page.eval(`${shopBox}.checked`), false);
    assert.match(await page.text(".changed-evidence"), /Look at the evidence again/);
    await pressButton(page, "#approve-selected");
    assert.equal((await wire.calls("approve")).length, 0);
    // Act: select it again, having looked, and approve.
    await page.eval(`${shopBox}.focus()`);
    await page.press(" ");
    await page.waitFor(`!document.querySelector('.changed-evidence')`);
    await pressButton(page, "#approve-selected");
    await page.waitFor(`window.__wire.calls.some(c => c.method === "approve")`, 3000);
    assert.equal((await wire.calls("approve"))[0].items[0].evidenceToken, "newer-token");
  });

  it("warnings are fetched after approving and after setting an environment", async () => {
    await wire.unchange("approval");
    for (const [action, act] of [
      [
        "approve",
        async () => {
          await pressButton(page, ".explorer-head button", "Refresh");
          await page.core("setEnvironment", { ...BILLING, environment: "dev" }); // brings the true tokens back
          await pause(500);
          await page.eval(`(() => { const b = ${shopBox}; if (b && !b.checked) b.click(); })()`);
          await pressButton(page, "#approve-selected");
        },
      ],
      ["setEnvironment", () => command(page, "Set environment of Billing on billing-dev to staging")],
    ]) {
      await pause(500);
      const callsBefore = (await wire.calls(action)).length;
      await page.eval(`window.__wire.calls.push({ method: "marker " + ${JSON.stringify(action)} })`);
      await act();
      await page.waitFor(
        `window.__wire.calls.filter(c => c.method === ${JSON.stringify(action)}).length > ${callsBefore}`,
        3000,
        action + " sent",
      );
      await page.waitFor(
        `(() => { const all = window.__wire.calls.map(c => c.method); const sent = all.lastIndexOf(${JSON.stringify(action)}); return all.indexOf("warnings", sent) > sent; })()`,
        3000,
        "warnings fetched after " + action,
      );
    }
  });

  it("the evidence names the server it came from", async () => {
    await command(page, "Review databases on billing-dev");
    await pressButton(page, ".approval button[aria-label='Show evidence: Billing']");
    const server = (await page.core("approval", { profile: "p-billing" })).value.rows.find(
      (r) => r.observed?.name === "Billing",
    ).observed.serverName;
    assert.ok(server);
    assert.ok((await page.text(".evidence")).includes("server " + server), await page.text(".evidence"));
  });
});

describe("Held views: a renamed object", { skip }, () => {
  let page, wire;
  eachFresh((s) => ({ page, wire } = s));

  it("the tab and the commands take the new name and say the old one", async () => {
    await expandBilling(page);
    await openRow(page, "Customers");
    await wire.change("object", `(reply) => { reply.value.detail.object.name = "Clients"; return reply; }`);
    await page.core("setEnvironment", { ...BILLING, environment: "staging" });
    await page.waitFor(
      `document.querySelector('.tabs [role=tab]').textContent.includes('Clients')`,
      5000,
      "new name in the tab",
    );
    assert.match(await page.text(".tabs [role=tab]"), /dbo\.Clients.*was dbo\.Customers/);
    await command(page, "Go to tab: dbo.Clients (was dbo.Customers)");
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
    await page.waitFor(
      `document.querySelector('.objpanel .ohead')?.textContent.includes('OrderLines')`,
      6000,
      "the typed name opened",
    );
  });

  it("search results follow an event and say how many are not shown", async () => {
    await wire.change("search", `(reply) => ({ ...reply, value: { ...reply.value, total: 5000 } })`);
    await openSearch(page, "Customers");
    const hits = await page.eval(`document.querySelectorAll('.palette .hits [role=option]').length`);
    assert.ok((await page.text(".palette .coverage")).includes(`${hits} of 5000 shown`));
    assert.ok((await keyOf(page, "Customers")).id);
  });
});
