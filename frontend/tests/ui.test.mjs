// Browser tests of the window against the demo core, in headless Edge or
// Chrome. Rows U1, U2 and X2 of section 9, plus the content security policy
// and list virtualisation. Run: npm test (needs Go and a Chromium browser).
//
// Each describe block starts its own demo server and browser page. Each test
// sets up a scene, acts as a user would (by keyboard where it can), and then
// checks what the user sees. Expected words and reasons are read from the core
// where the window must show them as given, so the test does not copy them.
import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
import { join } from "node:path";
import { after, before, describe, it } from "node:test";
import { repo } from "./cdp.mjs";
import {
  closePalette,
  command,
  header,
  isOpen,
  isRead,
  isSettled,
  openSearch,
  panel,
  pressButton,
  footOf,
  rowTitle,
  rowWords,
  session,
  skip,
} from "./scene.mjs";

describe(
  "U1: every row of 6.2 and mark of 6.3 is shown with its word and the core's reason",
  { skip },
  () => {
    let started, page;
    before(async () => {
      started = await session();
      page = started.page;
      await page.rowKey("billing-dev", "Enter");
      await page.rowKey("live-main", "Enter");
      await page.rowKey("old-dev", "ArrowRight");
    });
    after(async () => {
      await started?.stop();
    });

    it("the transport states have their word", async () => {
      for (const [name, words] of [
        ["edge-mac", /connecting…/],
        ["staging-copy", /^not connected$/],
        ["qa-box", /^no engine answers$/],
        ["ci-sql", /^login refused$/],
        ["old-dev", /^unreachable$/],
      ])
        assert.match(await rowWords(page, name), words);
      // A connected one needs no word. It has the dot.
      assert.ok(
        await page.eval(
          `!![...document.querySelectorAll('.trow')].find(r => r.textContent.includes('live-main')).querySelector('.dot')`,
        ),
      );
    });

    it("row 1, identity changed: tree word, refusal reason as given, history label", async () => {
      const ledgerNames = (await page.core("names", { profile: "p-billing", database: "p-billing/ledger" }))
        .value;
      assert.equal(await rowWords(page, "Ledger"), "different database");
      await page.rowKey("Ledger", "Enter", { exact: true });
      await page.waitFor(
        `document.getElementById('tree').textContent.includes('Read from the database seen before')`,
      );
      assert.ok(
        (await footOf(page, "Ledger")).includes(ledgerNames.database.show.reason),
        "show reason not shown as given",
      );
    });

    it("row 1, identity changed: an opened object is labelled history and stale", async () => {
      await page.rowKey("Entries", "Enter", { exact: true });
      await page.waitFor(isOpen("Entries"));
      await page.waitFor(
        `document.getElementById('panel').textContent.includes('Read from the database seen before')`,
      );
      assert.match(await header(page), /earlier/);
      assert.ok(!(await page.eval(isRead)));
    });

    it("row 1 and row 2 in search: excluded, and the coverage line says so even with no results", async () => {
      await openSearch(page, "Entries");
      const paletteText = await page.text(".palette");
      assert.ok(paletteText.includes("Nothing found in what was searched."), "expected no results");
      const coverage = await page.text(".palette .coverage");
      assert.match(coverage, /Ledger on billing-dev \(a different database\)/);
      assert.match(coverage, /Shop on billing-dev \(not known yet\)/);
      await closePalette(page);
    });

    it("row 2, unknown: the core's reason and no structure", async () => {
      const shopNames = (await page.core("names", { profile: "p-billing", database: "p-billing/shop" }))
        .value;
      assert.equal(await rowWords(page, "Shop"), "not known yet");
      await page.rowKey("Shop", "Enter", { exact: true });
      await page.waitFor(
        `document.getElementById('tree').textContent.includes(${JSON.stringify(shopNames.database.show.reason)})`,
      );
      assert.equal(shopNames.objects, null, "core must not send names for an unknown database");
      const rowsAfterShop = await page.eval(
        `(() => { const rows = [...document.querySelectorAll('.trow')]; const i = rows.findIndex(r => r.querySelector('.name')?.textContent === 'Shop'); return rows[i + 1]?.className + '|' + rows[i + 2]?.className; })()`,
      );
      assert.ok(
        !/k-(schema|kind|obj)/.test(rowsAfterShop),
        "structure shown for an unknown database: " + rowsAfterShop,
      );
    });

    it("row 3, not connected: held names marked stale, read refused with the core's reason", async () => {
      const oldConnection = (await page.core("connections")).value.find((x) => x.profile.id === "p-old");
      const inventory = oldConnection.databases[0];
      assert.equal(await rowWords(page, "Inventory"), "stale");
      const foot = await footOf(page, "Inventory");
      assert.ok(foot.includes(inventory.read.reason), "read reason not shown as given: " + foot);
      await openSearch(page, "Bins");
      const hit = await page.text("#palette-list li");
      assert.ok(hit.includes("old-dev") && hit.includes("stale"), hit);
      await closePalette(page);
    });

    it("row 4, not ready: engine word and retry-only reason; a retry shows the engine's message", async () => {
      assert.equal(await rowWords(page, "Archive"), "recovering");
      assert.match(await footOf(page, "Archive"), /Retry only/);
      await command(page, "Read the names again", "Archive, billing-dev");
      await page.waitFor(
        `document.getElementById('tree-foot')?.textContent.includes('Not ready: the engine reports Archive as RECOVERING')`,
        5000,
        "engine message",
      );
    });

    it("row 5, blocked: word and retry-allowed reason; a retry shows the lock timeout", async () => {
      assert.equal(await rowWords(page, "Stock"), "blocked");
      assert.match(await footOf(page, "Stock"), /Retry allowed/);
      await command(page, "Read the names again", "Stock, billing-dev");
      await page.waitFor(
        `document.getElementById('tree-foot')?.textContent.includes('Timed out waiting for a lock')`,
        5000,
        "lock timeout",
      );
    });

    it("row 6, connected and online: no word, and the core's counts", async () => {
      const billingNames = (await page.core("names", { profile: "p-billing", database: "p-billing/billing" }))
        .value;
      assert.equal(await rowWords(page, "Billing"), "");
      const title = await rowTitle(page, "Billing");
      assert.ok(title.includes(billingNames.database.counts), title);
    });

    it("restricted coverage: counts say 'visible to this login', with no alarm", async () => {
      // Only the text on screen counts here; the core saying it proves nothing about the window.
      assert.equal(await rowWords(page, "Reporting"), "partial");
      assert.match(await rowTitle(page, "Reporting"), /visible to this login/);
    });

    it("mark read: no word in the tree, and the time above the page", async () => {
      await page.rowKey("Billing", "Enter", { exact: true });
      await page.waitFor(`document.getElementById('tree').textContent.includes('Customers')`);
      assert.equal(await rowWords(page, "Customers"), "");
      await page.rowKey("Customers", "Enter", { exact: true });
      await page.waitFor(`${isOpen("dbo.Customers")} && ${isRead}`, 6000);
      assert.match(await header(page), /billing-dev›Billing.*read \d\d:\d\d.*dbo\.Customers/);
    });

    it("mark stale: tree word, and the object keeps its earlier read with the core's reason", async () => {
      // Act: open the stale table.
      assert.equal(await rowWords(page, "Invoices"), "stale");
      await page.rowKey("Invoices", "Enter", { exact: true });
      await page.waitFor(
        `${isOpen("Invoices")} && document.querySelector('.structure') && ${isSettled}`,
        6000,
      );
      // Expect: the word on its tab, every reason the core gave, and the earlier read still shown.
      const invoices = (
        await page.core("object", {
          profile: "p-billing",
          key: (
            await page.core("names", { profile: "p-billing", database: "p-billing/billing" })
          ).value.objects.find((o) => o.object.name === "Invoices").object.key,
        })
      ).value;
      const panelText = await panel(page);
      assert.match(await header(page), /stale/);
      for (const reason of invoices.unit.mark.reasons)
        assert.ok(panelText.includes(reason), "reason " + reason);
      assert.ok(panelText.includes("Columns"), "earlier read kept");
    });

    it("mark partial: hidden definition, inaccessible foreign key end, reasons as given", async () => {
      // Set up: Reporting has two tables called Orders; the dbo one is partial.
      await page.rowKey("Reporting", "Enter", { exact: true });
      await page.waitFor(`document.getElementById('tree').textContent.includes('OldSales')`);
      const names = (await page.core("names", { profile: "p-live", database: "p-live/reporting" })).value;
      const key = names.objects.find((o) => o.object.name === "Orders" && o.object.schema === "dbo").object
        .key;
      const rows = await page.eval(
        `[...document.querySelectorAll('.trow')].filter(r => r.querySelector('.name')?.textContent === 'Orders').map(r => r.textContent)`,
      );
      assert.ok(
        rows.some((rowLine) => rowLine.includes("partial")),
        rows.join("\n"),
      );
      // Act: select it and open it by keyboard.
      await page.eval(
        `[...document.querySelectorAll('.trow')].filter(r => r.querySelector('.name')?.textContent === 'Orders').find(r => r.textContent.includes('partial')).click()`,
      );
      await page.eval(`document.getElementById('tree').focus()`);
      await page.press("Enter");
      await page.waitFor(
        `document.getElementById('panel').textContent.includes('hidden from this login') && ${isSettled}`,
        6000,
      );
      // Expect: the mark, every reason as given, the inaccessible end and the
      // restricted referenced-by count.
      const orders = (await page.core("object", { profile: "p-live", key })).value;
      const panelText = await panel(page);
      assert.match(await header(page), /partial/);
      assert.ok(orders.unit.mark.reasons.length > 0);
      for (const reason of orders.unit.mark.reasons)
        assert.ok(panelText.includes(reason), "reason " + reason);
      assert.ok(panelText.includes("a table this login cannot see"));
      assert.ok(panelText.includes("2 visible to this login"), "referenced-by wording");
    });

    it("mark inconsistent: on the row and on the tab", async () => {
      assert.equal(await rowWords(page, "Discounts"), "inconsistent");
      await page.rowKey("Discounts", "Enter", { exact: true });
      await page.waitFor(
        `${isOpen("Discounts")} && document.querySelector('.structure') && ${isSettled}`,
        6000,
      );
      assert.match(await header(page), /inconsistent/);
    });

    it("the explorer leaves constraints and table triggers to their table, and keeps database triggers", async () => {
      // Set up: what the core lists for Billing's dbo schema.
      const names = (await page.core("names", { profile: "p-billing", database: "p-billing/billing" })).value;
      const inDbo = names.objects.map((row) => row.object).filter((object) => object.schema === "dbo");
      const parts = inDbo.filter((object) => ["constraint", "trigger"].includes(object.key.class));
      assert.ok(parts.length > 10, "the core must list constraints, or this test proves nothing");
      // Expect: none of them is a row, and the schema counts only what it shows.
      // The filter opens everything it finds, so a row that were there would be found.
      await page.eval(`document.getElementById('filter').focus()`);
      for (const part of parts) {
        await page.eval(`document.getElementById('filter').select()`);
        await page.type(part.name);
        assert.match(await page.text(".explorer .no-rows"), /No name that is read/, part.name + " is a row");
      }
      await page.press("Escape");
      await page.findRow("Customers", { exact: true });
      const counts = await page.eval(
        `[...document.querySelectorAll('.trow.k-schema')].filter(r => r.querySelector('.name').textContent === 'dbo').map(r => r.querySelector('.more').textContent)`,
      );
      assert.ok(counts.includes(`${inDbo.length - parts.length}`), counts.join());
      // Expect: the database-level trigger is listed, outside every schema.
      await page.rowKey("Database triggers", "ArrowRight", { exact: true });
      assert.match(await rowTitle(page, "trg_NoDropTable"), /database trigger/);
    });

    it("search finds a constraint or trigger by name and opens its table", async () => {
      for (const [name, table] of [
        ["FK_OrderLines_Orders", "dbo.OrderLines"],
        ["trg_Orders_Audit", "dbo.Orders"],
        ["PK_Customers", "dbo.Customers"],
      ]) {
        await openSearch(page, name);
        await page.waitFor(
          `document.querySelector('#palette-list li[aria-selected=true]')?.textContent.includes(${JSON.stringify(name)})`,
          3000,
        );
        await page.press("Enter");
        await page.waitFor(
          `document.querySelector('.tab.on .tab-name')?.textContent === ${JSON.stringify(table)}`,
          6000,
          `${name} opens ${table}`,
        );
      }
      assert.ok(
        !(await page.text(".tabs")).includes("PK_Customers"),
        "a page was opened for the constraint itself",
      );
    });

    it("a constraint whose table cannot be determined says so and opens nothing", async () => {
      const before = await page.eval(`document.querySelectorAll('.tabs .tab').length`);
      await started.wire.change(
        "search",
        `(reply) => { for (const hit of reply.value.hits) hit.object.key.parent = ""; return reply; }`,
      );
      await started.wire.change(
        "names",
        `(reply) => { for (const row of reply.value.objects) row.object.key.parent &&= ""; return reply; }`,
      );
      await openSearch(page, "PK_Discounts");
      await page.press("Enter");
      await page.waitFor(
        `document.querySelector('.messages').textContent.includes('which table that is could not be determined')`,
        3000,
        "the message",
      );
      assert.equal(await page.eval(`document.querySelectorAll('.tabs .tab').length`), before);
      await started.wire.unchange("search");
      await started.wire.unchange("names");
      await page.press("Escape");
    });

    it("a constraint that is gone from the list opens nothing, also when its table's number is in use again", async () => {
      const before = await page.text(".tab.on .tab-name");
      const { objects } = (await page.core("names", { profile: "p-billing", database: "p-billing/billing" }))
        .value;
      const other = objects.find((row) => row.object.name === "Orders" && row.object.schema === "dbo").object;
      await started.wire.change(
        "search",
        `(reply) => { for (const hit of reply.value.hits) Object.assign(hit.object.key, { id: "1", parent: "${other.key.id}" }); return reply; }`,
      );
      await openSearch(page, "PK_Discounts");
      await page.press("Enter");
      await page.waitFor(
        `document.querySelector('.messages').textContent.includes('PK_Discounts is no longer there')`,
        3000,
        "the message",
      );
      assert.equal(await page.text(".tab.on .tab-name"), before);
      await started.wire.unchange("search");
      await page.press("Escape");
    });

    it("an object of which nothing is read says nothing, while its database says why the names are old", async () => {
      await page.core("disconnect", { profile: "p-billing" });
      await page.waitFor(`document.getElementById('tree').textContent.includes('not connected')`);
      const names = (await page.core("names", { profile: "p-billing", database: "p-billing/billing" })).value;
      const orderTotal = names.objects.find((row) => row.object.name === "fn_OrderTotal");
      assert.ok(
        orderTotal.state === "not-loaded" && orderTotal.mark.reasons.length > 0,
        "the core must give a reason, or this test proves nothing",
      );
      await page.waitFor(`document.getElementById('tree').textContent.includes('stale')`);
      await page.rowKey("Functions", "ArrowRight", { exact: true });
      assert.equal(await rowWords(page, "fn_OrderTotal"), "");
      assert.ok(
        await page.eval(
          `[...document.querySelectorAll('.trow')].find(r => r.textContent === 'fn_OrderTotal').classList.contains('old')`,
        ),
        "the name of an earlier time is not drawn as one",
      );
      assert.equal(await footOf(page, "fn_OrderTotal"), "");
      const billing = (await page.core("connections")).value
        .find((c) => c.profile.id === "p-billing")
        .databases.find((d) => d.name === "Billing");
      assert.equal(await rowWords(page, "Billing"), "stale");
      assert.ok((await footOf(page, "Billing")).includes(billing.read.reason), "the database must say why");
      await page.core("connect", { profile: "p-billing", password: "x" });
      await page.core("loadNames", { profile: "p-billing", database: "p-billing/billing" });
      await page.waitFor(`!document.querySelector('.trow.sel .word')`);
    });

    it("unit states failed and loading have their words, on the row", async () => {
      assert.equal(await rowWords(page, "Payments"), "read failed");
      assert.match(await rowWords(page, "Products"), /^reading…/);
    });

    it("a table found dropped when it is opened leaves the explorer, and its page says so", async () => {
      await page.rowKey("Shipments", "Enter", { exact: true });
      await page.waitFor(`document.querySelector('.tab.on .word')?.textContent === 'dropped'`, 6000);
      assert.match(await panel(page), /Dropped: absent from a read with full coverage/);
      assert.ok(await page.eval(`!!document.querySelector('.structure')`), "the earlier read is kept");
      assert.ok(!(await page.eval(isRead)));
      await page.waitFor(
        `![...document.querySelectorAll('.trow .name')].some(name => name.textContent === 'Shipments')`,
        3000,
        "the row gone",
      );
    });

    it("a table this login cannot see any more keeps its row, with the word", async () => {
      await page.rowKey("OldSales", "Enter", { exact: true });
      await page.waitFor(`document.querySelector('.tab.on .word')?.textContent === 'no longer listed'`, 6000);
      assert.equal(await rowWords(page, "OldSales"), "no longer listed");
    });

    it("no console errors and no content security policy violations", async () => {
      assert.deepEqual(page.cspViolations, []);
      assert.deepEqual(page.consoleErrors, []);
    });
  },
);

describe("U2: keyboard only: connect, find a table, open it, follow a foreign key", { skip }, () => {
  let started, page;
  before(async () => {
    started = await session();
    page = started.page;
  });
  after(async () => {
    await started?.stop();
  });

  /** Fails unless the focused element, or the explorer's selected row, is drawn as focused. */
  async function focusIsVisible(where) {
    const seen = await page.eval(`(() => {
      const drawn = (e) => { const s = getComputedStyle(e); return (s.outlineStyle !== 'none' && parseFloat(s.outlineWidth) > 0) || s.boxShadow !== 'none'; };
      const focused = document.activeElement;
      if (!focused || focused === document.body) return 'nothing has focus';
      const marked = focused.id === 'tree' ? focused.querySelector('.trow.sel') ?? focused : focused;
      return drawn(marked) ? '' : 'focus is not drawn on ' + (focused.id || focused.outerHTML.slice(0, 80));
    })()`);
    assert.equal(seen, "", where);
  }

  async function tabTo(id, shift = false) {
    for (let i = 0; i < 60; i++) {
      await focusIsVisible("on the way to " + id);
      if (await page.eval(`document.activeElement?.id === ${JSON.stringify(id)}`)) return;
      await page.press("Tab", shift ? ["Shift"] : []);
    }
    throw new Error("could not reach #" + id + " by Tab; focus is on " + (await page.focused()));
  }

  it("completes with visible focus at every stop", async () => {
    // Connect: the command palette, then the password field the form focuses.
    await page.press("1", ["Ctrl"]);
    await page.waitFor(`document.activeElement?.id === 'tree'`);
    await focusIsVisible("in the explorer");

    await command(page, "Connect…", "staging-copy, 127");
    await page.waitFor(`document.activeElement?.id === 'conn-password'`, 5000, "password field focused");
    await focusIsVisible("on the password field");
    await page.type("secret");
    await page.press("Enter");
    // Expect: nothing to settle; the new databases and their names are there.
    await page.waitFor(
      `!![...document.querySelectorAll('.trow')].find(r => r.textContent.includes('staging-copy')).querySelector('.dot')`,
      6000,
      "connected",
    );
    const staging = (await page.core("connections")).value.find((c) => c.profile.id === "p-staging");
    assert.deepEqual(
      staging.databases.map((d) => [d.name, d.identity, d.names.state]),
      [
        ["Crm", "matching", "read"],
        ["Ops", "matching", "read"],
      ],
    );
    assert.equal(await page.eval(`document.querySelectorAll('.different').length`), 0);

    // Find and open: search, open the hit.
    await openSearch(page, "Contacts");
    const hit = await page.text("#palette-list li[aria-selected=true]");
    assert.ok(hit.includes("staging-copy") && hit.includes("Crm"), hit);
    await focusIsVisible("in the search palette");
    await page.press("Enter");
    await page.waitFor(
      `${isOpen("dbo.Contacts")} && document.querySelector('.structure')`,
      6000,
      "Contacts open",
    );

    // Follow: Tab to the foreign key link and open its target, which shows the way back.
    await page.press("2", ["Ctrl"]);
    for (let i = 0; i < 60; i++) {
      if (
        await page.eval(
          `document.activeElement?.classList.contains('link') && document.activeElement.textContent.includes('dbo.Accounts')`,
        )
      )
        break;
      await page.press("Tab");
      await focusIsVisible("on the way to the foreign key");
    }
    assert.ok(
      await page.eval(`document.activeElement?.textContent.includes('dbo.Accounts')`),
      "foreign key link not reachable by Tab",
    );
    await page.press("Enter");
    await page.waitFor(
      `${isOpen("dbo.Accounts")} && document.querySelector('.structure')`,
      6000,
      "followed to Accounts",
    );
    assert.ok((await panel(page)).includes("dbo.Contacts (AccountId)"), "referenced by shows the way back");
  });
});

describe("X2 in the window: hostile names and definitions are text, with controls visible", { skip }, () => {
  let started, page;
  before(async () => {
    started = await session();
    page = started.page;
    await page.eval(`window.alert = () => { window.__pwned = true; }; window.__pwned = false;`);
  });
  after(async () => {
    await started?.stop();
  });

  const specials = String.raw`/[\u0000-\u0008\u000B-\u001F\u007F-\u009F\u061C\u200B-\u200F\u2028-\u202E\u2060-\u206F\uFEFF]/`;

  it("hostile object: nothing injected, escapes visible, no raw controls in text or titles", async () => {
    // Set up: open the hostile table, and expand the hostile database in the tree.
    await openSearch(page, "gpj");
    const hitIndex = await page.eval(
      `[...document.querySelectorAll('#palette-list li')].findIndex(x => x.textContent.includes('javascript'))`,
    );
    for (let i = 0; i < hitIndex; i++) await page.press("ArrowDown");
    await page.press("Enter");
    await page.waitFor(`document.querySelector('.structure') && ${isOpen("javascript")}`, 6000);
    await page.rowKey("Ops<img src=x onerror=alert(1)>", "ArrowRight", { exact: true });
    await page.waitFor(`document.getElementById('tree').textContent.includes('# Heading')`);

    // Expect: no script ran and no element came from data.
    assert.equal(await page.eval(`window.__pwned`), false);
    assert.equal(
      await page.eval(`document.querySelectorAll('img, iframe, object, embed, a[href]').length`),
      0,
    );
    assert.equal(await page.eval(`document.querySelectorAll('script').length`), 1);
    assert.equal(
      await page.eval(`document.querySelectorAll('b:not(.t-warn), strong').length`),
      0,
      "markup from data was rendered",
    );
    // Expect: markup and markdown are shown as text, and every control or
    // direction character is a visible escape, in text and in titles.
    const text = await page.eval(`document.body.innerText`);
    assert.ok(text.includes("<script>alert('x')</script>"), "HTML shown as text");
    assert.ok(
      text.includes("**bold**") && text.includes("[x](javascript:alert(1))"),
      "markdown shown as text",
    );
    assert.ok(
      text.includes("\\u202E") && text.includes("\\u0007") && text.includes("\\u0000"),
      "escapes visible",
    );
    assert.equal(
      await page.eval(`${specials}.test(document.body.innerText.replace(/[\\n\\t]/g, ''))`),
      false,
      "raw control or direction character in the page text",
    );
    assert.equal(
      await page.eval(
        `[...document.querySelectorAll('[title],[aria-label]')].some(e => ${specials}.test((e.getAttribute('title') || '') + (e.getAttribute('aria-label') || '')))`,
      ),
      false,
      "raw control in a title or label",
    );
    assert.equal(await page.eval(`${specials}.test(document.title)`), false);
  });

  it("hostile definition: shown as text in the source view with escapes", async () => {
    // Set up: find the hostile view by search and open its definition by keyboard.
    const names = (await page.core("names", { profile: "p-billing", database: "p-billing/hostile" })).value;
    const view = names.objects.find((o) => o.object.key.class === "view");
    assert.ok(view);
    await openSearch(page, "<script>");
    const hitIndex = await page.eval(
      `[...document.querySelectorAll('#palette-list li')].findIndex(x => x.textContent.includes('**bold**'))`,
    );
    assert.ok(hitIndex >= 0, "view not found by search");
    for (let i = 0; i < hitIndex; i++) await page.press("ArrowDown");
    await page.press("Enter");
    await page.waitFor(isOpen("**bold**"), 6000);
    await page.press("2", ["Ctrl"]);
    await pressButton(page, ".views button", "Definition");
    await page.waitFor(`document.querySelector('pre.code')`, 6000);
    // Expect: the definition as text, with escapes, and nothing injected.
    const code = await page.text("pre.code");
    assert.ok(code.includes("'<img src=x onerror=alert(3)>' AS html"));
    assert.ok(code.includes("\\u202Eevil comment") && code.includes("bell\\u0007 escape\\u001B[2J"));
    assert.equal(await page.eval(`document.querySelectorAll('img').length`), 0);
    assert.equal(await page.eval(`window.__pwned`), false);
  });

  it("a copied definition is the exact text, and the view says that it differs from what is shown", async () => {
    await page.eval(
      `Object.defineProperty(navigator, 'clipboard', { value: { writeText: async (text) => void (window.copied = text) } })`,
    );
    await page.eval(
      `[...document.querySelectorAll('.source-head button')].find(b => b.textContent === 'Copy all').click()`,
    );
    await page.waitFor(`typeof window.copied === 'string'`);
    const copied = await page.eval(`window.copied`);
    assert.ok(copied.includes("\u202Eevil comment") && copied.includes("bell\u0007"), JSON.stringify(copied));
    assert.match(await page.text(".source-head"), /shown as codes such as \\u202E/);
  });
});

describe("Layout: places are named in full and nothing that tells two things apart is cut", { skip }, () => {
  let started, page;
  before(async () => {
    started = await session();
    page = started.page;
    await page.rowKey("billing-dev", "Enter");
    await page.rowKey("live-main", "Enter");
  });
  after(async () => {
    await started?.stop();
  });

  it("two tables of one name in two databases are never side by side, and each place is named in full", async () => {
    // Set up: open Orders from Billing, then Orders from Reporting.
    await page.rowKey("Billing", "Enter", { exact: true });
    await page.waitFor(`document.getElementById('tree').textContent.includes('OrderLines')`);
    await page.rowKey("Orders", "Enter", { exact: true });
    await page.waitFor(isOpen("Orders"));
    await openSearch(page, "Orders");
    const n = await page.eval(
      `[...document.querySelectorAll('#palette-list li')].findIndex(x => x.textContent.includes('Reporting') && x.textContent.includes('dbo.Orders'))`,
    );
    for (let i = 0; i < n; i++) await page.press("ArrowDown");
    await page.press("Enter");
    await page.waitFor(`document.querySelectorAll('.place').length === 2`);

    // Expect: one tab here, and both places with connection, database, tag and what queries may do.
    assert.equal(await page.eval(`document.querySelectorAll('.tabs .tab').length`), 1);
    const places = await page.eval(
      `[...document.querySelectorAll('.place')].map(p => [p.textContent, p.getAttribute('aria-selected')])`,
    );
    assert.match(places[0][0], /billing-dev›Billingdevchanges allowed$/);
    assert.match(places[1][0], /live-main›Reportingliveread-only$/);
    assert.deepEqual(
      places.map((place) => place[1]),
      ["false", "true"],
    );
    const cut = await page.eval(
      `[...document.querySelectorAll('.place-name, .tab-name')].some(e => e.scrollWidth > e.clientWidth + 1)`,
    );
    assert.equal(cut, false, "part of a name is cut");
  });

  it("the tooltip of a connection names its host and port, or its file", async () => {
    for (const { profile } of (await page.core("connections")).value) {
      const title = await rowTitle(page, profile.label);
      assert.ok(title.includes(profile.file ? profile.file : `${profile.host}:${profile.port}`), title);
    }
  });

  it("the foot of the explorer gives the state of the selected row in full", async () => {
    // Act: find the view of Reporting with the filter, and move to it by keyboard.
    await page.eval(`document.getElementById('filter').focus()`);
    await page.type("vRevenue");
    await page.rowKey("vRevenue", null, { exact: true });
    await page.press("ArrowUp");
    await page.press("ArrowDown");
    // Expect: every reason the core gave, uncut.
    const names = (await page.core("names", { profile: "p-live", database: "p-live/reporting" })).value;
    const revenue = names.objects.find((o) => o.object.name === "vRevenue");
    assert.equal(await rowWords(page, "vRevenue"), "partial");
    assert.ok(revenue.mark.reasons.length > 0);
    const foot = await page.text("#tree-foot");
    for (const reason of revenue.mark.reasons) assert.ok(foot.includes(reason), "missing: " + reason);
    await page.eval(`document.getElementById('filter').focus()`);
    await page.press("Escape");
  });

  it("the explorer width changes by keyboard", async () => {
    const before = await page.eval(`document.querySelector('.explorer').getBoundingClientRect().width`);
    await page.eval(`document.getElementById('splitter').focus()`);
    await page.press("ArrowRight", ["Shift"]);
    const after = await page.eval(`document.querySelector('.explorer').getBoundingClientRect().width`);
    assert.equal(Math.round(after - before), 64);
    await page.press("ArrowLeft", ["Shift"]);
  });

  it("a drag of the explorer border that the system cancels is over", async () => {
    const width = () =>
      page.eval(`Math.round(document.querySelector('.explorer').getBoundingClientRect().width)`);
    const saved = () => page.eval(`Number(localStorage.getItem('troth.explorerWidth'))`);
    const before = await width();
    const y = 300;
    // Set up: a drag that moved the border 30 px, and then lost the pointer.
    await page.mouse("mousePressed", { x: before + 2, y });
    await page.mouse("mouseMoved", { x: before - 28, y });
    await page.waitFor(
      `Math.round(document.querySelector('.explorer').getBoundingClientRect().width) === ${before - 30}`,
    );
    assert.notEqual(await saved(), before - 30, "saved before the drag was over");
    await page.eval(`document.getElementById('splitter').releasePointerCapture(1)`);
    // Act: moves over the border after that, and then a whole new drag back.
    await page.mouse("mouseMoved", { x: before - 29, y });
    await page.mouse("mouseMoved", { x: before - 27, y });
    assert.equal(await width(), before - 30, "still dragging");
    await page.mouse("mouseReleased", { x: before - 27, y });
    await page.mouse("mousePressed", { x: before - 28, y });
    await page.mouse("mouseMoved", { x: before + 2, y });
    await page.mouse("mouseReleased", { x: before + 2, y });
    // Expect: only the new drag counted, and its result was saved.
    assert.equal(await width(), before);
    assert.equal(await saved(), before);
  });

  it("the object view fits beside the details panel without sideways scrolling", async () => {
    // Set up: Reporting dbo.Orders, with its keys, hidden default and inaccessible target, next to details.
    await page.press("2", ["Ctrl"]);
    await page.press("i", ["Ctrl"]);
    await page.waitFor(`document.querySelector('.details')`);
    await page.waitFor(`document.querySelector('.structure')`);
    await page.eval(`document.getElementById('splitter').focus()`);
    for (let i = 0; i < 3; i++) await page.press("ArrowRight", ["Shift"]);
    const width = await page.eval(`document.getElementById('panel').clientWidth`);
    assert.ok(width < 700, "object view is " + width + " px wide");
    // Expect: nothing sticks out to the right, and keys, targets and filters are inside.
    const overflow =
      await page.eval(`(() => { const p = document.getElementById('panel'); const right = p.getBoundingClientRect().left + p.clientLeft + p.clientWidth; // without the scrollbar
      return [...p.querySelectorAll('td')].filter(td => td.getBoundingClientRect().right > right + 0.5).map(td => td.textContent); })()`);
    assert.deepEqual(overflow, []);
    const text = await panel(page);
    for (const want of ["UQ_Orders_Number", "a table this login cannot see", "where ([ClosedAt] IS NULL)"])
      assert.ok(text.includes(want), want);
  });
});

describe("Object extras, warnings, a narrow page and the connection form", { skip }, () => {
  let started, page;
  before(async () => {
    started = await session();
    page = started.page;
    await page.rowKey("billing-dev", "Enter");
    await page.rowKey("Billing", "Enter", { exact: true });
    await page.waitFor(`document.getElementById('tree').textContent.includes('Customers')`);
    await page.rowKey("Sequences", "ArrowRight", { exact: true });
  });
  after(async () => {
    await started?.stop();
  });

  async function openRow(name) {
    await page.rowKey(name, "Enter", { exact: true });
    await page.waitFor(`${isOpen(name)} && document.querySelector('.structure')`, 6000, "open " + name);
  }

  it("a sequence shows its properties in the engine's words", async () => {
    await openRow("Seq_OrderNumber");
    const text = await panel(page);
    assert.ok(text.includes("Properties8"), text);
    assert.ok(text.includes("current value") && text.includes("18342") && text.includes("cycle"), text);
  });

  it("what a read found but cannot show is a visible block above the columns, and the mark is unchanged", async () => {
    // Act: open the temporal table.
    await openRow("Prices");
    const names = (await page.core("names", { profile: "p-billing", database: "p-billing/billing" })).value;
    const key = names.objects.find((o) => o.object.name === "Prices").object.key;
    const view = (await page.core("object", { profile: "p-billing", key })).value;

    // Expect: the heading, every line as given, placed before the columns.
    const block = await page.text(".not-shown");
    assert.ok(block.includes("Not shown"), block);
    for (const line of view.detail.notShown) assert.ok(block.includes(line), "missing: " + line);
    const order = await page.eval(`(() => { const all = [...document.querySelectorAll('.structure > *')];
      return [all.indexOf(document.querySelector('.not-shown')), all.findIndex(e => e.textContent.startsWith('Columns'))]; })()`);
    assert.ok(order[0] >= 0 && order[0] < order[1], "block is not above the columns: " + order);

    // Expect: the header shows the core's mark, nothing added for the block.
    assert.equal(view.unit.mark.kind, "read");
    assert.ok(await page.eval(isRead));
    assert.ok(!(await header(page)).includes("partial"));
  });

  it("warnings stand with what there is to look at, with escapes, and can be dismissed", async () => {
    const warnings = (await page.core("warnings")).value;
    await pressButton(page, "#look-at");
    await page.waitFor(`document.querySelector('.from-troth')`);
    const shown = await page.text(".from-troth");
    assert.ok(shown.includes(warnings[0]), shown);
    assert.ok(shown.includes("\\u202E") && shown.includes("\\u0007"), "escapes not visible: " + shown);
    assert.equal(
      await page.eval(`/[\u202E\u0007]/.test(document.querySelector('.from-troth').innerText)`),
      false,
      "raw control in the warnings",
    );
    await page.eval(`document.getElementById('dismiss-warnings').focus()`);
    await page.press("Enter");
    await page.waitFor(`!document.querySelector('.from-troth')`, 3000, "warnings dismissed");
    await page.press("w", ["Ctrl"]);
  });

  it("in a narrow window the place, the open tab and the views of the object stay in sight", async () => {
    // Set up: details open and the explorer widened, so the page is narrow.
    // Each step is waited for, as far as it takes from where the tests before
    // left the explorer.
    const detailsWereOpen = await page.eval(`!!document.querySelector('.details')`);
    if (!detailsWereOpen) await page.press("i", ["Ctrl"]);
    await page.waitFor(`document.querySelector('.details')`);
    await page.eval(`document.getElementById('splitter').focus()`);
    let steps = 0;
    while (steps < 12 && !(await page.eval(`document.getElementById('panel').clientWidth < 620`))) {
      const before = await page.eval(`document.getElementById('panel').clientWidth`);
      await page.press("ArrowRight", ["Shift"]);
      steps++;
      await page.waitFor(
        `document.getElementById('panel').clientWidth !== ${before}`,
        3000,
        "the explorer widens",
      );
    }
    await page.waitFor(`document.getElementById('panel').clientWidth < 620`, 3000, "a narrow page");
    // Expect: each ends inside the page's width, once the rows have been drawn for it.
    await page.waitFor(`(() => { const right = document.getElementById('panel').getBoundingClientRect().right + 1;
      return ['.place.here', '.tab.on', '.views', '.place-side'].filter(one => document.querySelector(one).getBoundingClientRect().right > right).length === 0; })()`);
    for (let i = 0; i < steps; i++) await page.press("ArrowLeft", ["Shift"]);
    if (!detailsWereOpen) await page.press("i", ["Ctrl"]);
  });

  it("the connection form explains its fields in text under them, and nothing is cut", async () => {
    await page.press("n", ["Ctrl"]);
    await page.waitFor(`document.querySelector('.connform .field-hint')`);
    const placeholders = await page.eval(
      `[...document.querySelectorAll('.connform [placeholder]')].map(e => e.getAttribute('placeholder'))`,
    );
    assert.deepEqual(placeholders, []);
    const hints = await page.eval(
      `[...document.querySelectorAll('.connform .field-hint')].map(e => e.textContent)`,
    );
    assert.ok(
      hints.some((h) => h.includes("cannot list databases")),
      hints.join(" | "),
    );
    assert.ok(
      hints.some((h) => h.includes("self-signed or expired")),
      "TLS explanation missing: " + hints.join(" | "),
    );
    const cut = await page.eval(
      `[...document.querySelectorAll('.connform select, .connform .field-hint')].filter(e => e.scrollWidth > e.clientWidth + 1).map(e => e.textContent.slice(0, 40))`,
    );
    assert.deepEqual(cut, []);
  });
});

describe("Large lists stay virtual", { skip }, () => {
  let started, page;
  before(async () => {
    started = await session();
    page = started.page;
  });
  after(async () => {
    await started?.stop();
  });

  it("loading, opening and filtering 15,000 objects never holds the window up", async () => {
    // Set up: the browser reports every piece of work that keeps the window busy for 50 ms or more.
    await page.eval(`(() => {
      window.longest = 0;
      const note = (list) => list.getEntries().forEach((e) => (window.longest = Math.max(window.longest, e.duration)));
      new PerformanceObserver(note).observe({ type: 'longtask' });
    })()`);
    // Act: the same things as a user with a large database.
    await page.rowKey("billing-dev", "Enter");
    await page.rowKey("Warehouse", "Enter", { exact: true });
    await page.waitFor(`document.getElementById('tree').textContent.includes('T0000')`, 10000);
    await page.eval(`document.querySelector('.explorer-head input').focus()`);
    await page.type("T00");
    await page.waitFor(`document.getElementById('tree').textContent.includes('T0001')`);
    await page.eval(`(() => {
      const filter = document.querySelector('.explorer-head input');
      filter.value = "";
      filter.dispatchEvent(new Event("input", { bubbles: true }));
    })()`);
    await new Promise((resolve) => setTimeout(resolve, 500));
    // Expect: well under what a person notices as a stop, also on a slow test machine.
    const longest = await page.eval(`window.longest`);
    assert.ok(longest < 200, `the window was busy for ${longest} ms at a stretch`);
    await page.rowKey("Warehouse", "ArrowLeft", { exact: true });
    await page.rowKey("billing-dev", "ArrowLeft");
  });

  it("5,000 tables render only the rows in view", async () => {
    await page.rowKey("billing-dev", "Enter");
    await page.rowKey("Warehouse", "Enter", { exact: true });
    await page.waitFor(`document.getElementById('tree').textContent.includes('T0000')`, 10000);
    for (const schema of ["etl", "stage", "mart"]) {
      await page.rowKey(schema, "ArrowRight", { exact: true });
      await page.press("ArrowRight"); // to its tables
      await page.press("ArrowRight"); // and opens them
    }
    const total = await page.eval(
      `document.querySelector('#tree .vspace').clientHeight / document.querySelector('#tree .vrow .trow').clientHeight`,
    );
    const rendered = await page.eval(`document.querySelectorAll('.trow').length`);
    assert.ok(total > 5000, "tree rows " + total);
    assert.ok(rendered < 200, "rendered rows " + rendered);
    const t0 = Date.now();
    await page.press("End");
    await page.waitFor(`[...document.querySelectorAll('.trow.sel')].length === 1`);
    assert.ok(Date.now() - t0 < 2000, "End took " + (Date.now() - t0) + " ms");
  });
});

describe("Content security and safe rendering (static)", () => {
  const dist = join(repo, "frontend", "dist");
  const src = join(repo, "frontend", "src");

  it("built index.html has a strict policy and no inline script or style", () => {
    const html = readFileSync(join(dist, "index.html"), "utf8");
    assert.match(
      html,
      /Content-Security-Policy" content="default-src 'none'; script-src 'self'; style-src 'self'/,
    );
    assert.doesNotMatch(html, /<script(?![^>]*\bsrc=)[^>]*>/, "inline script");
    assert.doesNotMatch(html, /<style|style=/, "inline style");
    assert.doesNotMatch(html, /unsafe-inline|unsafe-eval/);
  });

  it("no HTML insertion anywhere in the window's source", () => {
    const files = readdirSync(src, { recursive: true, withFileTypes: true }).filter((entry) =>
      entry.isFile(),
    );
    assert.ok(files.length > 30, "the source files were not found");
    for (const { parentPath, name: f } of files) {
      const text = readFileSync(join(parentPath, f), "utf8");
      for (const bad of [
        "dangerouslySetInnerHTML",
        "innerHTML",
        "outerHTML",
        "insertAdjacentHTML",
        "document.write",
        "new Function",
        "eval(",
      ]) {
        assert.ok(!text.includes(bad), `${f} uses ${bad}`);
      }
    }
  });

  it("the built bundle does not evaluate strings", () => {
    const js = readFileSync(join(dist, "assets", "app.js"), "utf8");
    assert.ok(!/\beval\(|new Function\(/.test(js), "bundle evaluates strings");
  });
});
