// Editors in the settings: requests that wait for the user, shown as a strip
// wherever the user is; approving with a database and further ones;
// dismissing; an approved folder's aliases, files and changed rules; removing
// it; and what an editor asks the window to show. The demo has an approved
// C:\work\billing-site whose rule file changed, PhpStorm asking for
// C:\work\shop, and VS Code asking for one file of C:\work\reports.
import { after, before, describe, it } from "node:test";
import assert from "node:assert/strict";
import { command, header, pressButton, session, skip } from "./scene.mjs";
import { textIn } from "./queryscene.mjs";

describe("Editors waiting for approval and approved folders", { skip }, () => {
  let started, page;
  before(async () => {
    started = await session();
    page = started.page;
  });
  after(async () => started?.stop());

  const notice = () => page.eval(`document.querySelector('.editor-notice')?.textContent ?? ''`);
  const requests = () =>
    page.eval(`[...document.querySelectorAll('.editors-request .editors-ask')].map(e => e.textContent)`);
  const grant = (folder) =>
    `[...document.querySelectorAll('.editors-grant')].find(g => g.querySelector('.editors-folder').textContent === ${JSON.stringify(folder)})`;
  const grantText = (folder) => page.eval(`${grant(folder)}?.textContent ?? ''`);
  /** Chooses an option by its text in a select element, as the keyboard would. */
  const choose = (selector, text) =>
    page.eval(`(() => {
      const select = ${selector};
      select.focus();
      select.selectedIndex = [...select.options].findIndex(o => o.textContent === ${JSON.stringify(text)});
      select.dispatchEvent(new Event('change', { bubbles: true }));
    })()`);

  it("says wherever the user is that editors wait, and puts that away until later", async () => {
    await page.waitFor(`!!document.querySelector('.editor-notice')`, 5000, "the notice");
    assert.match(await notice(), /2 editor requests wait for your approval\./);
    // It takes no focus and blocks nothing: the explorer still answers.
    assert.notEqual(
      await page.eval(`document.activeElement?.closest('.editor-notice') ? 'notice' : ''`),
      "notice",
    );
    await pressButton(page, ".editor-notice .btn", "Later");
    await page.waitFor(`!document.querySelector('.editor-notice')`, 3000, "the notice put away");
  });

  it("lists the requests in the settings, a file's as such", async () => {
    await command(page, "Editors…");
    await page.waitFor(`document.querySelectorAll('.editors-request').length === 2`, 5000, "two requests");
    assert.deepEqual(await requests(), [
      "PhpStorm wants to use Troth for C:\\work\\shop.",
      "Visual Studio Code wants a database for monthly/totals.sql in C:\\work\\reports.",
    ]);
    assert.match(
      await page.text(".editors-request:nth-child(2)"),
      /Approving also approves the folder, with the same database for its other files\./,
    );
  });

  it("approves a folder for a database chosen by the user, with a further one", async () => {
    const first = `document.querySelectorAll('.editors-request')[0]`;
    await choose(`${first}.querySelector('select[id$=-connection]')`, "shop-dev");
    await choose(`${first}.querySelector('select[id$=-database]')`, "Billing");
    await page.waitFor(`!!${first}.querySelector('.editors-also')`, 3000, "further databases");
    await page.eval(`(() => {
      const box = [...${first}.querySelectorAll('.editors-also label')].find(l => l.textContent.includes('Archive')).querySelector('input');
      box.focus();
    })()`);
    await page.press(" ");
    await page.waitFor(
      `[...${first}.querySelectorAll('.editors-also input')].some(i => i.checked)`,
      3000,
      "Archive chosen",
    );
    await pressButton(page, ".editors-request:first-child .btn.primary", "Approve");
    await page.waitFor(`!!${grant("C:\\work\\shop")}`, 5000, "the folder approved");
    assert.match(await grantText("C:\\work\\shop"), /Folder defaultshop-dev › Billing, also Archive/);
    assert.match(
      await page.text(".messages"),
      /C:\\work\\shop gets names from shop-dev › Billing, also Archive\./,
    );
    assert.deepEqual(await requests(), [
      "Visual Studio Code wants a database for monthly/totals.sql in C:\\work\\reports.",
    ]);
  });

  it("searches a connection's many databases and ticks or clears all that the search shows", async () => {
    const request = `document.querySelector('.editors-request')`;
    const status = () =>
      page.eval(`${request}.querySelector('.editors-also-tools [role=status]')?.textContent ?? ''`);
    const shown = () => page.eval(`${request}.querySelectorAll('.editors-also-list input').length`);
    const search = async (text) => {
      await page.eval(
        `(() => { const box = ${request}.querySelector('input[id$=-also-search]'); box.focus(); box.select(); })()`,
      );
      await (text ? page.type(text) : page.press("Backspace"));
    };
    await choose(`${request}.querySelector('select[id$=-connection]')`, "fleet-dev");
    // fleet-dev has 300 databases: one is the folder's own, 299 are further ones.
    await page.waitFor(`!!${request}.querySelector('.editors-also-tools')`, 5000, "the search");
    assert.equal(await shown(), 299);
    assert.equal(await status(), "0 of 299 ticked");

    await search("tenant_02");
    await page.waitFor(
      `${request}.querySelectorAll('.editors-also-list input').length === 10`,
      3000,
      "ten found",
    );
    await pressButton(page, ".editors-request .editors-also-tools .btn", "Tick all shown");
    await page.waitFor(
      `${request}.querySelectorAll('.editors-also-list input:checked').length === 10`,
      3000,
      "ten ticked",
    );
    assert.equal(await status(), "10 of 299 ticked, 10 shown");

    // What is ticked stays ticked when the search no longer shows it.
    await search("tenant_021");
    await page.waitFor(
      `${request}.querySelectorAll('.editors-also-list input').length === 1`,
      3000,
      "one found",
    );
    await pressButton(page, ".editors-request .editors-also-tools .btn", "Clear all shown");
    await search("");
    await page.waitFor(
      `${request}.querySelectorAll('.editors-also-list input').length === 299`,
      3000,
      "all shown again",
    );
    assert.equal(await status(), "9 of 299 ticked");
    await choose(`${request}.querySelector('select[id$=-connection]')`, "shop-dev");
  });

  it("changes an approved folder's databases in place, and only on Save", async () => {
    const shop = "C:\\work\\shop";
    const change = `${grant(shop)}.querySelector('.editors-change')`;
    const press = (label) =>
      page.eval(
        `[...${grant(shop)}.querySelectorAll('.btn')].find(b => b.textContent === '${label}').click()`,
      );
    await press("Change…");
    await page.waitFor(`!!${change}`, 3000, "the choice");
    await choose(`${change}.querySelector('select[id$=-database]')`, "Reports");
    await press("Cancel");
    await page.waitFor(`!${change}`, 3000, "the choice put away");
    assert.match(await grantText(shop), /shop-dev › Billing, also Archive/);

    await press("Change…");
    await choose(`${change}.querySelector('select[id$=-database]')`, "Reports");
    await press("Save");
    await page.waitFor(
      `${grant(shop)}.textContent.includes('shop-dev › Reports, also Archive')`,
      5000,
      "the folder changed",
    );
    assert.ok(await page.eval(`!${change}`));
  });

  it("keeps ticked databases as a group and ticks them again from it", async () => {
    const request = `document.querySelector('.editors-request')`;
    const ticked = () =>
      page.eval(
        `[...${request}.querySelectorAll('.editors-also-list label')].filter(l => l.querySelector('input').checked).map(l => l.textContent.trim())`,
      );
    const tick = (name) =>
      page.eval(
        `[...${request}.querySelectorAll('.editors-also-list label')].find(l => l.textContent.trim() === '${name}').querySelector('input').click()`,
      );
    await choose(`${request}.querySelector('select[id$=-database]')`, "Billing");
    await tick("Archive");
    await page.waitFor(`${request}.querySelectorAll('.editors-also-list input:checked').length === 1`);
    await page.eval(`${request}.querySelector('input[id$=-group-name]').focus()`);
    await page.type("Billing and its archive");
    await pressButton(page, ".editors-request .editors-groups .btn", "Save as group");
    await page.waitFor(`!!${request}.querySelector('select[id$=-group]')`, 3000, "the group");
    await tick("Archive");
    await page.waitFor(`!${request}.querySelector('.editors-also-list input:checked')`);

    // From the other database of the group, its first one is the further one.
    await choose(`${request}.querySelector('select[id$=-database]')`, "Archive");
    await choose(`${request}.querySelector('select[id$=-group]')`, "Choose…");
    await choose(`${request}.querySelector('select[id$=-group]')`, "Billing and its archive");
    await page.waitFor(`!!${request}.querySelector('.editors-also-list input:checked')`, 3000, "ticks");
    assert.deepEqual(await ticked(), ["Billing"]);

    await pressButton(page, ".editors-request .editors-groups .btn", "Delete group");
    await page.waitFor(`!${request}.querySelector('select[id$=-group]')`, 3000, "no group");
    assert.deepEqual(await ticked(), ["Billing"], "deleting a group unticks nothing");
  });

  it("dismisses a request, and then nothing waits", async () => {
    await pressButton(page, ".editors-request .btn", "Dismiss");
    await page.waitFor(`!document.querySelector('.editors-request')`, 5000, "no request");
    assert.match(await page.text(".editors"), /No editor is waiting\./);
    assert.equal(await notice(), "");
  });

  it("shows changed rules with what they change, and accepts them", async () => {
    await command(page, "Editors…");
    const site = "C:\\work\\billing-site";
    await page.waitFor(`!!${grant(site)}?.querySelector('.editors-changed')`, 5000, "the changed rules");
    const text = await grantText(site);
    assert.match(text, /Rules changed — review/);
    assert.match(text, /They change: archive\/\*\*, alias archive\./);
    assert.match(text, /line 5 archive\/\*\* → archive/);
    await pressButton(page, ".editors-changed .btn", "Accept the new rules");
    await page.waitFor(`!${grant(site)}.querySelector('.editors-changed')`, 5000, "the rules accepted");
    // The new rule names an alias that has no database yet.
    assert.match(await grantText(site), /archive: no database yet/);
  });

  it("binds and clears aliases and files' own databases", async () => {
    const site = "C:\\work\\billing-site";
    const form = (kind) =>
      `${grant(site)}.querySelector('[id^=${kind}-][id$=-name]').closest('.editors-bind')`;
    await page.eval(`${form("alias")}.querySelector('input').focus()`);
    await page.type("archive");
    await choose(`${form("alias")}.querySelector('select[id$=-database]')`, "Archive");
    await pressButton(page, ".editors-bind .btn", "Bind the alias");
    await page.waitFor(
      `${grant(site)}.textContent.includes('archive: shop-dev › Archive')`,
      5000,
      "alias bound",
    );
    await pressButton(page, `.editors-bindings .btn[aria-label='Clear: alias billing']`, "Clear");
    await page.waitFor(`!${grant(site)}.textContent.includes('billing: shop-dev')`, 5000, "alias cleared");

    assert.match(await grantText(site), /reports\/old-orders\.sql: shop-dev › Archive/);
    await pressButton(page, `.editors-bindings .btn[aria-label='Clear: reports/old-orders.sql']`, "Clear");
    await page.waitFor(`!${grant(site)}.textContent.includes('old-orders')`, 5000, "file cleared");
    // A folder is shown as one, and changes and clears the same way.
    assert.match(await grantText(site), /tools\/archive\/: shop-dev › Archive/);
    await pressButton(page, `.editors-bindings .btn[aria-label='Clear: tools/archive/']`, "Clear");
    await page.waitFor(`!${grant(site)}.textContent.includes('tools/archive')`, 5000, "folder cleared");
    await page.eval(`${form("file")}.querySelector('input').focus()`);
    await page.type("reports/daily.sql");
    await choose(`${form("file")}.querySelector('select[id$=-database]')`, "Reports");
    await pressButton(page, ".editors-bind .btn", "Set the file's database");
    await page.waitFor(
      `${grant(site)}.textContent.includes('reports/daily.sql: shop-dev › Reports')`,
      5000,
      "file set",
    );
  });

  it("removes a folder only after saying what that does", async () => {
    const site = "C:\\work\\billing-site";
    await pressButton(page, ".editors-grant .btn", "Remove…");
    await page.waitFor(`!!document.querySelector('.editors-confirm')`, 3000, "the confirmation");
    assert.match(await page.text(".editors-confirm"), /Editors lose the names of/);
    await pressButton(page, ".editors-confirm .btn", "Keep it");
    await page.waitFor(`!document.querySelector('.editors-confirm')`);
    assert.ok(await page.eval(`!!${grant(site)}`));
    await pressButton(
      page,
      `.editors-grant .btn[aria-label='Remove…: ${site.replaceAll("\\", "\\\\")}']`,
      "Remove…",
    );
    await pressButton(page, ".editors-confirm .btn.primary", "Remove");
    await page.waitFor(`!${grant(site)}`, 5000, "the folder removed");
    assert.match(await page.text(".messages"), /Editors no longer get names for C:\\work\\billing-site\./);
  });

  it("shows the object an editor asks for, and a statement without running it", async () => {
    const { wire } = started;
    const open = (what) =>
      wire.change(
        "events",
        `(batch) => {
          if (batch.reset || window.__editorOpened === ${JSON.stringify(what.kind)}) return batch;
          window.__editorOpened = ${JSON.stringify(what.kind)};
          return { ...batch, events: [...(batch.events ?? []), { seq: batch.seq, event: { profile: "" }, editorOpen: ${JSON.stringify(what)} }] };
        }`,
      );
    const where = {
      root: "local:c:/work/shop",
      client: "PhpStorm",
      profile: "p-shop",
      database: "p-shop/billing",
    };
    await open({ kind: "object", ...where, schema: "dbo", name: "Orders" });
    await page.core("loadNames", { profile: "p-shop", database: "p-shop/billing" }); // an event, so the poll answers
    await page.waitFor(
      `document.querySelector('.tabs .tab.on')?.textContent.includes('Orders') && document.querySelector('.place.here')?.textContent.includes('Billing')`,
      8000,
      "Orders of Billing open",
    );
    assert.match(await header(page), /Orders/);

    await open({
      kind: "preview",
      ...where,
      preview: { text: "SELECT Id FROM dbo.Orders", file: "src/Repo.php", complete: true, reasons: [] },
    });
    await page.core("loadNames", { profile: "p-shop", database: "p-shop/billing" });
    await page.waitFor(
      `document.querySelector('.tabs .tab.on')?.textContent.includes('Query')`,
      8000,
      "a query tab",
    );
    assert.match(
      await page.text(".messages"),
      /PhpStorm sent this statement from src\/Repo\.php\. Nothing was run\./,
    );
    assert.equal(await textIn(page), "SELECT Id FROM dbo.Orders");
    assert.deepEqual(await wire.calls("runQuery"), [], "the window ran the statement");
    await wire.unchange("events");
  });
});
