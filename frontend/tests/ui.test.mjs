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
  openSearch,
  panel,
  pressButton,
  rowText,
  session,
  skip,
} from "./scene.mjs";

describe(
  "U1: every row of 6.2 and mark of 6.3 is shown with its word, glyph and the core's reason",
  { skip },
  () => {
    let started, page;
    before(async () => {
      started = await session();
      page = started.page;
      await page.rowKey("billing-dev", "Enter");
      await page.rowKey("live-main", "Enter");
      await page.rowKey("old-dev", "Enter");
    });
    after(async () => {
      await started?.stop();
    });

    it("the transport states have their word", async () => {
      const treeText = await page.text("#tree");
      for (const word of [
        "● CONNECTED",
        "◌ CONNECTING",
        "○ DISCONNECTED",
        "⚠ NO ENGINE",
        "✕ LOGIN REFUSED",
        "✕ UNREACHABLE",
      ]) {
        assert.ok(treeText.replaceAll(" ", "").includes(word.replaceAll(" ", "")), `tree lacks ${word}`);
      }
    });

    it("row 1, identity changed: tree word, refusal reason as given, history label", async () => {
      const ledgerNames = (await page.core("names", { profile: "p-billing", database: "p-billing/ledger" }))
        .value;
      assert.ok((await rowText(page, "Ledger")).includes("⚠IDENTITY CHANGED"));
      await page.rowKey("Ledger", "Enter", { exact: true });
      await page.waitFor(`document.getElementById('tree').textContent.includes('HISTORY: earlier data')`);
      assert.ok(
        (await page.text("#tree")).includes(ledgerNames.database.show.reason),
        "show reason not shown as given",
      );
    });

    it("row 1, identity changed: an opened object is labelled history and stale", async () => {
      await page.rowKey("Entries", "Enter", { exact: true });
      await page.waitFor(`document.querySelector('.objpanel .ohead')?.textContent.includes('Entries')`);
      await page.waitFor(`document.getElementById('panel').textContent.includes('HISTORY')`);
      assert.match(await header(page), /⚠STALE/);
    });

    it("row 1, cannot verify: tree word", async () => {
      assert.ok((await rowText(page, "Reports")).includes("⚠CANNOT VERIFY"));
    });

    it("row 1 and row 2 in search: excluded, and the coverage line says so even with no results", async () => {
      await openSearch(page, "Entries");
      const paletteText = await page.text(".palette");
      assert.ok(paletteText.includes("No results."), "expected no results");
      const coverage = await page.text(".palette .coverage");
      assert.match(coverage, /Ledger on billing-dev \(identity changed\)/);
      assert.match(coverage, /Shop on billing-dev \(not approved\)/);
      await closePalette(page);
    });

    it("row 2, not approved: evidence only, with the core's reason and no structure", async () => {
      const shopNames = (await page.core("names", { profile: "p-billing", database: "p-billing/shop" }))
        .value;
      assert.ok((await rowText(page, "Shop")).includes("◇NOT APPROVED"));
      await page.rowKey("Shop", "Enter", { exact: true });
      await page.waitFor(
        `document.getElementById('tree').textContent.includes(${JSON.stringify(shopNames.database.show.reason)})`,
      );
      assert.equal(shopNames.objects, null, "core must not send names for an unapproved database");
      const rowsAfterShop = await page.eval(
        `(() => { const rows = [...document.querySelectorAll('.trow')]; const i = rows.findIndex(r => r.querySelector('.name')?.textContent === 'Shop'); return rows[i + 1]?.className + '|' + rows[i + 2]?.className; })()`,
      );
      assert.ok(
        !rowsAfterShop.includes("k-schema") && !rowsAfterShop.includes("k-obj"),
        "structure shown for an unapproved database: " + rowsAfterShop,
      );
    });

    it("row 3, not connected: held names marked stale, read refused with the core's reason", async () => {
      const oldConnection = (await page.core("connections")).value.find((x) => x.profile.id === "p-old");
      const inventory = oldConnection.databases[0];
      const row = await rowText(page, "Inventory");
      assert.ok(row.includes("⚠STALE"), row);
      assert.ok(row.includes(inventory.read.reason), "read reason not shown as given: " + row);
      await openSearch(page, "Bins");
      const hit = await page.text(".palette .hits li");
      assert.ok(hit.includes("old-dev") && hit.includes("⚠STALE"), hit);
      await closePalette(page);
    });

    it("row 4, not ready: engine word and retry-only reason; a retry shows the engine's message", async () => {
      const row = await rowText(page, "Archive");
      assert.ok(row.includes("⚠NOT READY") && row.includes("RECOVERING") && row.includes("Retry only"), row);
      await command(page, "Load names: Archive on billing-dev");
      await page.waitFor(
        `document.getElementById('tree').textContent.includes('Not ready: the engine reports Archive as RECOVERING')`,
        5000,
        "engine message",
      );
    });

    it("row 5, blocked: word and retry-allowed reason; a retry shows the lock timeout", async () => {
      const row = await rowText(page, "Stock");
      assert.ok(row.includes("⚠BLOCKED") && row.includes("Retry allowed"), row);
      await command(page, "Load names: Stock on billing-dev");
      await page.waitFor(
        `document.getElementById('tree').textContent.includes('Timed out waiting for a lock')`,
        5000,
        "lock timeout",
      );
    });

    it("row 6, connected, approved, online: read time and the core's counts; context bar shows label, database, environment", async () => {
      const billingNames = (await page.core("names", { profile: "p-billing", database: "p-billing/billing" }))
        .value;
      const row = await rowText(page, "Billing");
      assert.match(row, /◷read \d\d:\d\d/);
      assert.ok(row.includes(billingNames.database.counts), row);
      await page.rowKey("Billing", null, { exact: true });
      await page.waitFor(`document.querySelector('.ctx').textContent.includes('Billing')`);
      const contextBar = await page.text(".ctx");
      assert.ok(
        contextBar.includes("billing-dev") && contextBar.includes("Billing") && contextBar.includes("DEV"),
        contextBar,
      );
    });

    it("restricted coverage: counts say 'visible to this login', with no alarm", async () => {
      // Only the text on screen counts here; the core saying it proves nothing about the window.
      const row = await rowText(page, "Reporting");
      assert.ok(row.includes("visible to this login"), row);
      // No alarm: the context bar says it in the quiet tone, not as a state word.
      await page.rowKey("Reporting", null, { exact: true });
      await page.waitFor(`document.querySelector('.ctx .where')?.textContent.includes('Reporting')`);
      const tones = await page.eval(
        `[...document.querySelectorAll('.ctx .where > *')].filter(e => e.textContent.includes('visible to this login')).map(e => e.className)`,
      );
      assert.deepEqual(tones, ["quiet"]);
    });

    it("mark read: tree and object header", async () => {
      await page.rowKey("Billing", "Enter", { exact: true });
      await page.waitFor(`document.getElementById('tree').textContent.includes('Customers')`);
      assert.match(await rowText(page, "Customers"), /◷read \d\d:\d\d/);
      await page.rowKey("Customers", "Enter", { exact: true });
      await page.waitFor(
        `document.querySelector('.objpanel .ohead')?.textContent.includes('dbo.Customers') && !document.querySelector('.objpanel .ohead').textContent.includes('◌')`,
        6000,
      );
      assert.match(await header(page), /◷read \d\d:\d\d:\d\d/);
    });

    it("mark stale: tree word, and the object keeps its earlier read with the core's reason", async () => {
      // Act: open the stale table.
      assert.ok((await rowText(page, "Invoices")).includes("⚠STALE"));
      await page.rowKey("Invoices", "Enter", { exact: true });
      await page.waitFor(
        `document.querySelector('.objpanel .ohead')?.textContent.includes('Invoices') && !document.querySelector('.objpanel .ohead').textContent.includes('reading')`,
        6000,
      );
      // Expect: the banner, every reason the core gave, and the earlier read still shown.
      const invoices = (
        await page.core("object", {
          profile: "p-billing",
          key: (
            await page.core("names", { profile: "p-billing", database: "p-billing/billing" })
          ).value.objects.find((o) => o.object.name === "Invoices").object.key,
        })
      ).value;
      const panelText = await panel(page);
      assert.ok(panelText.includes("⚠ STALE"), "banner");
      for (const reason of invoices.unit.mark.reasons)
        assert.ok(panelText.includes(reason), "reason " + reason);
      assert.ok(panelText.includes("COLUMNS"), "earlier read kept");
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
        rows.some((rowLine) => rowLine.includes("⚠PARTIAL")),
        rows.join("\n"),
      );
      // Act: select it and open it by keyboard.
      await page.eval(
        `[...document.querySelectorAll('.trow')].filter(r => r.querySelector('.name')?.textContent === 'Orders').find(r => r.textContent.includes('PARTIAL')).click()`,
      );
      await page.eval(`document.getElementById('tree').focus()`);
      await page.press("Enter");
      await page.waitFor(
        `document.getElementById('panel').textContent.includes('HIDDEN (no permission)')`,
        6000,
      );
      // Expect: the mark, every reason as given, the inaccessible end and the
      // restricted referenced-by count.
      const orders = (await page.core("object", { profile: "p-live", key })).value;
      const panelText = await panel(page);
      assert.ok(panelText.includes("⚠ PARTIAL"));
      assert.ok(orders.unit.mark.reasons.length > 0);
      for (const reason of orders.unit.mark.reasons)
        assert.ok(panelText.includes(reason), "reason " + reason);
      assert.ok(panelText.includes("a table this login cannot see"));
      assert.ok(panelText.includes("2 visible to this login"), "referenced-by wording");
    });

    it("mark inconsistent: tree word and object banner", async () => {
      assert.ok((await rowText(page, "Discounts")).includes("✕INCONSISTENT"));
      await page.rowKey("Discounts", "Enter", { exact: true });
      await page.waitFor(
        `document.querySelector('.objpanel .ohead')?.textContent.includes('Discounts') && document.getElementById('panel').textContent.includes('INCONSISTENT')`,
        6000,
      );
      assert.ok((await panel(page)).includes("✕ INCONSISTENT"));
    });

    it("the explorer leaves constraints and table triggers to their table, and keeps database triggers", async () => {
      // Set up: what the core lists for Billing's dbo schema.
      const names = (await page.core("names", { profile: "p-billing", database: "p-billing/billing" })).value;
      const inDbo = names.objects.map((row) => row.object).filter((object) => object.schema === "dbo");
      const parts = inDbo.filter((object) => ["constraint", "trigger"].includes(object.key.class));
      assert.ok(parts.length > 10, "the core must list constraints, or this test proves nothing");
      // Expect: none of them is a row, and the schema counts only what it shows.
      await page.findRow("Customers", { exact: true });
      const explorer = await page.text("#tree");
      for (const part of parts) assert.ok(!explorer.includes(part.name), part.name + " is a row");
      const counts = await page.eval(
        `[...document.querySelectorAll('.trow.k-schema')].filter(r => r.querySelector('.name').textContent === 'dbo').map(r => r.querySelector('.note').textContent)`,
      );
      assert.ok(counts.includes(`${inDbo.length - parts.length} objects`), counts.join());
      // Expect: the database-level trigger is listed, outside every schema.
      await page.rowKey("database triggers", "ArrowRight", { exact: true });
      assert.match(await rowText(page, "trg_NoDropTable"), /database trigger/);
    });

    it("search finds a constraint or trigger by name and opens its table", async () => {
      for (const [name, table] of [
        ["FK_OrderLines_Orders", "dbo.OrderLines"],
        ["trg_Orders_Audit", "dbo.Orders"],
        ["PK_Customers", "dbo.Customers"],
      ]) {
        await openSearch(page, name);
        await page.waitFor(
          `document.querySelector('.palette .hits li.sel')?.textContent.includes(${JSON.stringify(name)})`,
          3000,
        );
        await page.press("Enter");
        await page.waitFor(
          `document.querySelector('.objpanel .ohead .qual')?.textContent === ${JSON.stringify(table)}`,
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
        `(reply) => { for (const hit of reply.value.hits) { hit.object.key.parent = ""; hit.object.key.id = "1"; } return reply; }`,
      );
      await openSearch(page, "PK_Discounts");
      await page.press("Enter");
      await page.waitFor(
        `document.querySelector('.status').textContent.includes('which table that is could not be determined')`,
        3000,
        "notice",
      );
      assert.equal(await page.eval(`document.querySelectorAll('.tabs .tab').length`), before);
      await started.wire.unchange("search");
      await page.press("Escape");
    });

    it("empty schemas are one line that does not claim they have 0 objects, in full by keyboard", async () => {
      const names = (await page.core("names", { profile: "p-billing", database: "p-billing/billing" })).value;
      const used = new Set(names.objects.map((row) => row.object.schema));
      const empty = names.schemas.map((schema) => schema.name).filter((name) => !used.has(name));
      assert.ok(empty.includes("sys") && empty.length >= 12);
      // Act: move onto the line by keyboard.
      await page.findRow("no user objects listed in: guest");
      assert.ok(
        !(await page.text("#tree")).includes(" 0 objects") &&
          !(await page.text("#tree")).includes("sys0 objects"),
      );
      await page.rowKey("no user objects listed in: guest", "ArrowDown");
      await page.press("ArrowUp");
      // Expect: the status line names every one of them.
      const status = await page.text("#row-status");
      assert.ok(status.includes(`(${empty.length} schemas)`), status);
      for (const name of empty) assert.ok(status.includes(name), "missing " + name);
    });

    it("a row that holds nothing shows 'not loaded' alone, while its database says why the names are old", async () => {
      await page.core("disconnect", { profile: "p-billing" });
      await page.waitFor(`document.getElementById('tree').textContent.includes('DISCONNECTED')`);
      const names = (await page.core("names", { profile: "p-billing", database: "p-billing/billing" })).value;
      const orderLines = names.objects.find((row) => row.object.name === "fn_OrderTotal");
      assert.ok(
        orderLines.state === "not-loaded" && orderLines.mark.reasons.length > 0,
        "the core must give a reason, or this test proves nothing",
      );
      await page.waitFor(
        `[...document.querySelectorAll('.trow')].some(r => r.textContent.includes('⚠STALE'))`,
      );
      assert.equal(await rowText(page, "fn_OrderTotal"), "fn_OrderTotalfunction·not loaded");
      await page.rowKey("fn_OrderTotal", null, { exact: true });
      assert.equal(await page.text("#row-status"), "dbo.fn_OrderTotal · function · ·not loaded");
      const billing = (await page.core("connections")).value
        .find((c) => c.profile.id === "p-billing")
        .databases.find((d) => d.name === "Billing");
      assert.ok(
        (await rowText(page, "Billing")).includes(billing.read.reason),
        "the database row must say why",
      );
      await page.core("connect", { profile: "p-billing", password: "x" });
      await page.core("loadNames", { profile: "p-billing", database: "p-billing/billing" });
      await page.waitFor(`document.getElementById('tree').textContent.includes('◷read')`);
    });

    it("unit states failed, loading, dropped and no longer listed have their words", async () => {
      assert.ok((await rowText(page, "Payments")).includes("✕FAILED"));
      assert.ok((await rowText(page, "Products")).includes("◌loading"));
      assert.ok((await rowText(page, "Shipments")).includes("✕DROPPED"));
      assert.ok((await rowText(page, "OldSales")).includes("?NO LONGER LISTED"));
    });

    it("one connection is counted as one", async () => {
      await started.wire.change("connections", `(reply) => ({ ...reply, value: reply.value.slice(0, 1) })`);
      await pressButton(page, ".explorer-head button", "Refresh");
      await page.waitFor(
        `document.querySelector('.explorer-foot').textContent.startsWith('1 connection ·')`,
        3000,
        "1 connection",
      );
    });

    it("no console errors and no content security policy violations", async () => {
      assert.deepEqual(page.cspViolations, []);
      assert.deepEqual(page.consoleErrors, []);
    });
  },
);

describe("U2: keyboard only: connect, approve, find a table, open it, follow a foreign key", { skip }, () => {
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

    await command(page, "Connect staging-copy");
    await page.waitFor(`document.activeElement?.id === 'conn-password'`, 5000, "password field focused");
    await focusIsVisible("on the password field");
    await page.type("secret");
    await page.press("Enter");
    await page.waitFor(`document.querySelectorAll('.approval tr.arow').length === 2`, 6000, "approval panel");

    // Approve: select the new databases, give them an environment, approve.
    await tabTo("selall-new");
    await page.press("Enter");
    await page.waitFor(
      `[...document.querySelectorAll('.approval input[type=checkbox]')].filter(c => c.checked).length === 2`,
    );

    await tabTo("bulk-env");
    await page.press("ArrowDown");
    await page.press("ArrowDown");
    assert.equal(await page.eval(`document.getElementById('bulk-env').value`), "staging");
    await tabTo("bulk-apply");
    await page.press("Enter");
    await tabTo("approve-selected", true);
    await page.press("Enter");
    await page.waitFor(
      `document.querySelector('.approval')?.textContent.includes('UNCHANGED (2)')`,
      6000,
      "approved",
    );
    // Expect: the core now holds both as matching, with the environment chosen.
    const connections = (await page.core("connections")).value;
    const staging = connections.find((c) => c.profile.id === "p-staging");
    assert.deepEqual(
      staging.databases.map((d) => [d.identity, d.environment]),
      [
        ["matching", "staging"],
        ["matching", "staging"],
      ],
    );

    // Find and open: load names, search, open the hit.
    await command(page, "Load names: Crm on staging-copy");
    await page.waitFor(
      `document.getElementById('tree').textContent.includes('Contacts')`,
      6000,
      "names loaded",
    );

    await openSearch(page, "Contacts");
    const hit = await page.text(".palette .hits li.sel");
    assert.ok(hit.includes("staging-copy") && hit.includes("Crm"), hit);
    await focusIsVisible("in the search palette");
    await page.press("Enter");
    await page.waitFor(
      `document.querySelector('.objpanel .ohead')?.textContent.includes('dbo.Contacts') && document.querySelector('.objpanel .cols')`,
      6000,
      "Contacts open",
    );

    // Follow: Tab to the foreign key link and open its target, which shows the way back.
    await page.press("2", ["Ctrl"]);
    for (let i = 0; i < 60; i++) {
      if (
        await page.eval(
          `document.activeElement?.classList.contains('link') && document.activeElement.textContent.includes('dbo.Accounts(Id)')`,
        )
      )
        break;
      await page.press("Tab");
      await focusIsVisible("on the way to the foreign key");
    }
    assert.ok(
      await page.eval(`document.activeElement?.textContent.includes('dbo.Accounts(Id)')`),
      "foreign key link not reachable by Tab",
    );
    await page.press("Enter");
    await page.waitFor(
      `document.querySelector('.objpanel .ohead')?.textContent.includes('dbo.Accounts') && document.querySelector('.objpanel .cols')`,
      6000,
      "followed to Accounts",
    );
    assert.ok((await panel(page)).includes("dbo.Contacts(AccountId)"), "referenced by shows the way back");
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
      `[...document.querySelectorAll('.palette .hits li')].findIndex(x => x.textContent.includes('javascript'))`,
    );
    for (let i = 0; i < hitIndex; i++) await page.press("ArrowDown");
    await page.press("Enter");
    await page.waitFor(
      `document.querySelector('.objpanel .cols') && document.querySelector('.objpanel .ohead').textContent.includes('javascript')`,
      6000,
    );
    await page.rowKey("billing-dev", "Enter");
    await page.rowKey("Ops<img src=x onerror=alert(1)>", "Enter", { exact: true });
    await page.waitFor(`document.getElementById('tree').textContent.includes('# Heading')`);

    // Expect: no script ran and no element came from data.
    assert.equal(await page.eval(`window.__pwned`), false);
    assert.equal(
      await page.eval(`document.querySelectorAll('img, iframe, object, embed, a[href]').length`),
      0,
    );
    assert.equal(await page.eval(`document.querySelectorAll('script').length`), 1);
    assert.equal(
      await page.eval(`document.querySelectorAll('b, strong:not(.banner strong)').length`),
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
    // Set up: find the hostile view by search and open its Source tab by keyboard.
    const names = (await page.core("names", { profile: "p-billing", database: "p-billing/hostile" })).value;
    const view = names.objects.find((o) => o.object.key.class === "view");
    assert.ok(view);
    await openSearch(page, "<script>");
    const hitIndex = await page.eval(
      `[...document.querySelectorAll('.palette .hits li')].findIndex(x => x.textContent.includes('**bold**'))`,
    );
    assert.ok(hitIndex >= 0, "view not found by search");
    for (let i = 0; i < hitIndex; i++) await page.press("ArrowDown");
    await page.press("Enter");
    await page.waitFor(`document.querySelector('.objpanel .ohead')?.textContent.includes('**bold**')`, 6000);
    await page.press("2", ["Ctrl"]);
    await page.waitFor(`document.querySelector('.objpanel [role=tab][aria-selected=false]')`);
    await page.eval(
      `[...document.querySelectorAll('.objpanel [role=tab]')].find(t => t.textContent.includes('Source')).focus()`,
    );
    await page.press("Enter");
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
      `[...document.querySelectorAll('.source-head button')].find(b => b.textContent === 'Copy').click()`,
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

  it("two tabs for dbo.Orders in different databases differ and name their databases", async () => {
    // Set up: open Orders from Billing, then Orders from Reporting.
    await page.rowKey("Billing", "Enter", { exact: true });
    await page.waitFor(`document.getElementById('tree').textContent.includes('OrderLines')`);
    await page.eval(
      `[...document.querySelectorAll('.trow')].find(r => r.querySelector('.name')?.textContent === 'Orders').click()`,
    );
    await page.eval(`document.getElementById('tree').focus()`);
    await page.press("Enter");
    await page.waitFor(`document.querySelectorAll('.tabs .tab').length === 1`);
    await openSearch(page, "Orders");
    const n = await page.eval(
      `[...document.querySelectorAll('.palette .hits li')].findIndex(x => x.textContent.includes('Reporting') && x.textContent.includes('dbo.Orders'))`,
    );
    for (let i = 0; i < n; i++) await page.press("ArrowDown");
    await page.press("Enter");
    await page.waitFor(`document.querySelectorAll('.tabs .tab').length === 2`);

    // Expect: the visible tab texts differ, and each names its connection and database.
    const tabs = await page.eval(
      `[...document.querySelectorAll('.tabs [role=tab]')].map(t => t.innerText.replace(/\\s+/g, ' '))`,
    );
    assert.notEqual(tabs[0], tabs[1]);
    assert.ok(
      tabs[0].includes("billing-dev") && tabs[0].includes("Billing") && tabs[0].includes("dbo.Orders"),
      tabs[0],
    );
    assert.ok(
      tabs[1].includes("live-main") && tabs[1].includes("Reporting") && tabs[1].includes("LIVE"),
      tabs[1],
    );
    const cut = await page.eval(
      `[...document.querySelectorAll('.tabs [role=tab] *')].some(e => e.scrollWidth > e.clientWidth + 1)`,
    );
    assert.equal(cut, false, "part of a tab title is cut");
  });

  it("host and port of every connection are readable in full at the default width", async () => {
    await page.eval(`document.getElementById('tree').scrollTop = 0`);
    const cut = await page.eval(`[...document.querySelectorAll('.trow.k-conn')].filter(r => {
      const addr = r.querySelector('.addr').getBoundingClientRect(), note = r.querySelector('.note').getBoundingClientRect();
      return addr.right > note.right + 0.5; }).map(r => r.querySelector('.addr').textContent)`);
    assert.deepEqual(cut, []);
  });

  it("the full state text of the focused row is in the status line", async () => {
    // Act: move to OldSales by keyboard.
    await page.rowKey("Reporting", "Enter", { exact: true });
    await page.waitFor(`document.getElementById('tree').textContent.includes('OldSales')`);
    await page.rowKey("OldSales", null, { exact: true });
    await page.press("ArrowDown");
    await page.press("ArrowUp");
    // Expect: every reason the core gave, uncut.
    const names = (await page.core("names", { profile: "p-live", database: "p-live/reporting" })).value;
    const oldSales = names.objects.find((o) => o.object.name === "OldSales");
    const status = await page.text("#row-status");
    assert.ok(status.includes("?NO LONGER LISTED"), status);
    for (const reason of oldSales.mark.reasons) assert.ok(status.includes(reason), "missing: " + reason);
  });

  it("the explorer width changes by keyboard", async () => {
    const before = await page.eval(`document.querySelector('.explorer').getBoundingClientRect().width`);
    await page.eval(`document.getElementById('splitter').focus()`);
    await page.press("ArrowRight", ["Shift"]);
    const after = await page.eval(`document.querySelector('.explorer').getBoundingClientRect().width`);
    assert.equal(Math.round(after - before), 64);
    await page.press("ArrowLeft", ["Shift"]);
  });

  it("the object view fits beside the details panel without sideways scrolling", async () => {
    // Set up: Reporting dbo.Orders, with its keys, hidden default and inaccessible target, next to details.
    await page.press("2", ["Ctrl"]);
    await page.press("i", ["Ctrl"]);
    await page.waitFor(`document.querySelector('.details')`);
    await page.waitFor(`document.querySelector('.objpanel .cols')`);
    const width = await page.eval(`document.getElementById('panel').clientWidth`);
    assert.ok(width < 700, "object view is " + width + " px wide");
    // Expect: nothing sticks out to the right, and keys, targets and filters are inside.
    const overflow =
      await page.eval(`(() => { const p = document.getElementById('panel'); const right = p.getBoundingClientRect().left + p.clientLeft + p.clientWidth; // without the scrollbar
      return [...p.querySelectorAll('td')].filter(td => td.getBoundingClientRect().right > right + 0.5).map(td => td.textContent); })()`);
    assert.deepEqual(overflow, []);
    const text = await panel(page);
    for (const want of ["UQ_Orders_Number", "a table this login cannot see", "WHERE ([ClosedAt] IS NULL)"])
      assert.ok(text.includes(want), want);
  });

  it("an approval row that cannot be approved shows the core's reason", async () => {
    const view = (await page.core("approval", { profile: "p-billing" })).value;
    const reports = view.rows.find((r) => r.group === "cannot-verify");
    assert.ok(!reports.canApprove && reports.reason);
    await command(page, "Review databases on billing-dev");
    await page.waitFor(
      `document.querySelector('.approval')?.textContent.includes(${JSON.stringify(reports.reason)})`,
      5000,
      "reason shown",
    );
  });
});

describe("Object extras, warnings, a narrow object header and the connection form", { skip }, () => {
  let started, page;
  before(async () => {
    started = await session();
    page = started.page;
    await page.rowKey("billing-dev", "Enter");
    await page.rowKey("Billing", "Enter", { exact: true });
    await page.waitFor(`document.getElementById('tree').textContent.includes('Seq_OrderNumber')`);
  });
  after(async () => {
    await started?.stop();
  });

  async function openRow(name) {
    await page.rowKey(name, "Enter", { exact: true });
    await page.waitFor(
      `document.querySelector('.objpanel .ohead')?.textContent.includes(${JSON.stringify(name)}) && document.querySelector('.objpanel .structure')`,
      6000,
      "open " + name,
    );
  }

  it("a sequence shows its properties in the engine's words", async () => {
    await openRow("Seq_OrderNumber");
    const text = await panel(page);
    assert.ok(text.includes("PROPERTIES (8)"), text);
    assert.ok(text.includes("current value") && text.includes("18342") && text.includes("cycle"), text);
  });

  it("what a read found but cannot show is a visible block above the columns, and the mark is unchanged", async () => {
    // Act: open the temporal table.
    await openRow("Prices");
    const names = (await page.core("names", { profile: "p-billing", database: "p-billing/billing" })).value;
    const key = names.objects.find((o) => o.object.name === "Prices").object.key;
    const view = (await page.core("object", { profile: "p-billing", key })).value;

    // Expect: the heading, every line as given, placed before COLUMNS.
    const block = await page.text(".not-shown");
    assert.ok(block.includes("Not shown in this version"), block);
    for (const line of view.detail.notShown) assert.ok(block.includes(line), "missing: " + line);
    const order = await page.eval(`(() => { const all = [...document.querySelectorAll('.structure > *')];
      return [all.indexOf(document.querySelector('.not-shown')), all.findIndex(e => e.textContent.startsWith('COLUMNS'))]; })()`);
    assert.ok(order[0] >= 0 && order[0] < order[1], "block is not above the columns: " + order);

    // Expect: the header shows the core's mark, nothing added for the block.
    assert.equal(view.unit.mark.kind, "read");
    assert.match(await header(page), /◷read \d\d:\d\d:\d\d/);
    assert.ok(!(await header(page)).includes("PARTIAL"));
  });

  it("warnings show under the top bar with escapes, and can be dismissed", async () => {
    const warnings = (await page.core("warnings")).value;
    const strip = await page.text(".warnings");
    assert.ok(strip.includes(warnings[0]), strip);
    assert.ok(strip.includes("\\u202E") && strip.includes("\\u0007"), "escapes not visible: " + strip);
    assert.equal(
      await page.eval(`/[\u202E\u0007]/.test(document.querySelector('.warnings').innerText)`),
      false,
      "raw control in the strip",
    );
    await page.eval(`document.getElementById('dismiss-warnings').focus()`);
    await page.press("Enter");
    await page.waitFor(`!document.querySelector('.warnings li')`, 3000, "strip dismissed");
  });

  it("at about 560 pixels the object header keeps Details and Refresh on its first row", async () => {
    // Set up: details open and the explorer widened, so the object view is narrow.
    await page.press("i", ["Ctrl"]);
    await page.waitFor(`document.querySelector('.details')`);
    await page.eval(`document.getElementById('splitter').focus()`);
    for (let i = 0; i < 3; i++) await page.press("ArrowRight", ["Shift"]);
    const width = await page.eval(`document.getElementById('panel').clientWidth`);
    assert.ok(width < 620, "object view is " + width + " px wide");

    // Expect: the buttons sit level with the first item of the header.
    const tops = await page.eval(`(() => { const h = document.querySelector('.objpanel .ohead');
      return [h.querySelector('.ohead-main > *').getBoundingClientRect().top, h.querySelector('.ohead-actions').getBoundingClientRect().top]; })()`);
    assert.ok(Math.abs(tops[0] - tops[1]) < 8, "buttons moved to another row: " + tops);
    for (let i = 0; i < 3; i++) await page.press("ArrowLeft", ["Shift"]);
    await page.press("i", ["Ctrl"]);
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
    for (const sch of ["etl", "stage", "mart"]) await page.rowKey(sch, "ArrowRight", { exact: true });
    const total = await page.eval(
      `parseInt(document.querySelector('.explorer-foot').textContent.split('·')[1])`,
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

describe("Reading every object after the names", { skip }, () => {
  let started, page;
  const treeText = () => page.eval(`document.getElementById('tree').textContent`);
  const progress = async () =>
    (await page.core("names", { profile: "p-billing", database: "p-billing/warehouse" })).value.database
      .introspection;
  before(async () => {
    started = await session();
    page = started.page;
    await page.rowKey("billing-dev", "Enter");
    await page.rowKey("Warehouse", "Enter");
  });
  after(async () => {
    await started?.stop();
  });

  it("the database says how far it is, and can be stopped and continued", async () => {
    await page.waitFor(
      `/Reading structure: [\\d,]+ of 15,040 objects read/.test(document.getElementById('tree').textContent)`,
      8000,
      "progress",
    );
    await page.click(`.trow button[aria-label^="Stop"]`);
    await page.waitFor(
      `document.getElementById('tree').textContent.includes('objects read. Stopped.')`,
      5000,
      "stopped",
    );
    const stopped = await progress();
    assert.ok(!stopped.running && stopped.current < stopped.total, JSON.stringify(stopped));

    await page.rowKey("objects read. Stopped.", "Enter"); // the row does what its button does
    await page.waitFor(
      `!document.getElementById('tree').textContent.includes('objects read')`,
      15000,
      "everything read",
    );
    const finished = await progress();
    assert.equal(finished.current, finished.total);
    assert.ok(!(await treeText()).includes("Read the rest"));
  });
});
