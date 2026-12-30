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
  /** The picker whose button says what it is for, such as "alias billing". */
  const picker = (about) =>
    `[...document.querySelectorAll('.picker')].find(p => p.querySelector('.picker-button').ariaLabel.startsWith(${JSON.stringify(`Database for ${about}:`)}))`;
  const chosen = (about) => page.eval(`${picker(about)}.querySelector('.picker-button').textContent`);
  const openPicker = async (about) => {
    await page.eval(`${picker(about)}.querySelector('.picker-button').click()`);
    await page.waitFor(`document.activeElement?.classList.contains('picker-search')`, 3000, "the search box");
  };
  /** Opens a picker, types a part of a name and presses Enter. */
  const pick = async (about, typed) => {
    await openPicker(about);
    await page.type(typed);
    await page.press("Enter");
  };
  const press = (scope, label) =>
    page.eval(`[...${scope}.querySelectorAll('.btn')].find(b => b.textContent === '${label}').click()`);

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

  it("approves a folder for a database found by typing, with a further one", async () => {
    const shop = "C:\\work\\shop";
    await pick(shop, "shop-dev bil");
    await page.waitFor(`!${picker(shop)}.querySelector('.picker-panel')`, 3000, "the list closed");
    assert.match(await chosen(shop), /shop-dev › Billing/);
    await openPicker(shop);
    await page.eval(`${picker(shop)}.querySelector('.editors-also summary').click()`);
    await page.eval(
      `[...${picker(shop)}.querySelectorAll('.editors-also label')].find(l => l.textContent.includes('Archive')).querySelector('input').focus()`,
    );
    await page.press(" ");
    await page.waitFor(
      `${picker(shop)}.querySelector('.editors-also input:checked')`,
      3000,
      "Archive ticked",
    );
    // Escape closes the list and gives the focus back to its button.
    await page.press("Escape");
    await page.waitFor(`document.activeElement === ${picker(shop)}.querySelector('.picker-button')`);

    await pressButton(page, ".editors-request:first-child .btn.primary", "Approve");
    await page.waitFor(`!!${grant(shop)}`, 5000, "the folder approved");
    assert.match(await grantText(shop), /shop-dev › Billing, also Archive/);
    assert.match(await grantText(shop), /Gets names/);
    assert.match(
      await page.text(".messages"),
      /C:\\work\\shop gets names from shop-dev › Billing, also Archive\./,
    );
    assert.deepEqual(await requests(), [
      "Visual Studio Code wants a database for monthly/totals.sql in C:\\work\\reports.",
    ]);
  });

  it("does not say that a folder gets names while its connection is closed", async () => {
    const shop = "C:\\work\\shop";
    await page.core("disconnect", { profile: "p-shop" });
    await page.waitFor(`${grant(shop)}.textContent.includes('Approved, but shop-dev is not connected')`);
    assert.doesNotMatch(await grantText(shop), /Gets names/);
    await pressButton(page, ".editors-state .btn", "Connect");
    await page.waitFor(`${grant(shop)}.textContent.includes('Gets names')`, 8000, "names again");
  });

  const reports = "C:\\work\\reports";
  const alsoOf = (about, rest) => `${picker(about)}.querySelector${rest}`;

  it("lists only some of many databases, finds the others, and goes through them by keyboard", async () => {
    await openPicker(reports);
    // Two databases of the same name are told apart by their connection.
    assert.match(
      await page.eval(`${picker(reports)}.querySelector('.picker-row').ariaLabel`),
      /^\S.*, \S.*$/,
    );
    const rows = () => page.eval(`${picker(reports)}.querySelectorAll('.picker-row').length`);
    assert.ok((await rows()) <= 60, "too many rows at once");
    assert.match(await page.eval(`${picker(reports)}.textContent`), /\d+ more\. Type a part of the name/);
    await page.type("fleet tenant_02");
    await page.waitFor(`${picker(reports)}.querySelectorAll('.picker-row').length === 10`, 3000, "ten found");
    await page.press("ArrowDown");
    await page.press("ArrowDown");
    assert.equal(await page.eval(`document.activeElement.textContent`), "Tenant_021");
    await page.press("Enter");
    await page.waitFor(`!${picker(reports)}.querySelector('.picker-panel')`);
    assert.match(await chosen(reports), /fleet-dev › Tenant_021/);
  });

  it("offers to open a connection that is not open, and does not list databases for it", async () => {
    await openPicker(reports);
    await page.type("qa-box");
    await page.waitFor(`${picker(reports)}.querySelectorAll('.picker-connection').length === 1`);
    assert.match(await page.eval(`${picker(reports)}.querySelector('.picker-list').textContent`), /not open/);
    assert.equal(await page.eval(`${picker(reports)}.querySelectorAll('.picker-row').length`), 0);
    await page.press("Escape");
  });

  it("searches the further databases and ticks or clears all that the search shows", async () => {
    await openPicker(reports);
    await page.eval(`${alsoOf(reports, "('.editors-also summary')")}.click()`);
    const status = () => page.eval(alsoOf(reports, "('.editors-also-tools [role=status]')") + ".textContent");
    const shown = (count) =>
      page.waitFor(
        `${alsoOf(reports, "All('.editors-also-list input')")}.length === ${count}`,
        3000,
        `${count} shown`,
      );
    const search = async (text) => {
      await page.eval(
        `(() => { const box = ${alsoOf(reports, "('input[id$=-also-search]')")}; box.focus(); box.select(); })()`,
      );
      await (text ? page.type(text) : page.press("Backspace"));
    };
    await shown(299); // fleet-dev has 300: one is the folder's own
    assert.equal(await status(), "0 of 299 ticked");
    await search("tenant_03");
    await shown(10);
    await press(alsoOf(reports, "('.editors-also')"), "Tick all shown");
    await page.waitFor(
      `${alsoOf(reports, "All('.editors-also-list input:checked')")}.length === 10`,
      3000,
      "ten ticked",
    );
    assert.equal(await status(), "10 of 299 ticked, 10 shown");
    // What is ticked stays ticked when the search no longer shows it.
    await search("tenant_031");
    await shown(1);
    await press(alsoOf(reports, "('.editors-also')"), "Clear all shown");
    await search("");
    await shown(299);
    assert.equal(await status(), "9 of 299 ticked");
    await press(picker(reports), "Done");
  });

  it("changes an approved folder at once, keeps two quick ticks, and takes a change back", async () => {
    const shop = "C:\\work\\shop";
    await pick(shop, "shop-dev reports");
    await page.waitFor(
      `${grant(shop)}.textContent.includes('shop-dev › Reports, also Archive')`,
      5000,
      "the folder changed",
    );
    await page.waitFor(`document.querySelector('.messages')?.textContent.includes('Reports')`);
    await press("document.querySelector('.messages')", "Undo");
    await page.waitFor(
      `${grant(shop)}.textContent.includes('shop-dev › Billing, also Archive')`,
      5000,
      "the change taken back",
    );
    await openPicker(shop);
    const boxes = alsoOf(shop, "All('.editors-also-list input')");
    await page.eval(`${alsoOf(shop, "('.editors-also summary')")}.click()`);
    // Untick Archive and tick it and Reports again without waiting for an answer.
    await page.eval(`${boxes}[0].click()`);
    await page.eval(`${boxes}[0].click()`);
    await page.eval(`${boxes}[1].click()`);
    await page.press("Escape");
    await page.waitFor(
      `${grant(shop)}.textContent.includes('shop-dev › Billing, also Archive, Reports')`,
      5000,
      "both ticks kept",
    );
  });

  it("keeps ticked databases as a group and ticks them again from it", async () => {
    await pick(reports, "shop-dev billing");
    await openPicker(reports);
    await page.eval(`${alsoOf(reports, "('.editors-also summary')")}.click()`);
    const list = alsoOf(reports, "('.editors-also-list')");
    const tick = (name) =>
      page.eval(
        `[...${list}.querySelectorAll('label')].find(l => l.textContent.trim() === '${name}').querySelector('input').click()`,
      );
    const ticked = () =>
      page.eval(
        `[...${list}.querySelectorAll('label')].filter(l => l.querySelector('input').checked).map(l => l.textContent.trim())`,
      );
    await tick("Archive");
    await page.waitFor(`!!${alsoOf(reports, "('input[id$=-group-name]')")}`, 3000, "a name for the group");
    await page.eval(`${alsoOf(reports, "('input[id$=-group-name]')")}.focus()`);
    await page.type("Billing and its archive");
    await press(picker(reports), "Save as group");
    await page.waitFor(`!!${alsoOf(reports, "('select[id$=-group]')")}`, 3000, "the group");
    await tick("Archive");
    await page.waitFor(`!${list}.querySelector('input:checked')`);
    const groups = alsoOf(reports, "('select[id$=-group]')");
    await choose(groups, "Choose…");
    await choose(groups, "Billing and its archive");
    await page.waitFor(`!!${list}.querySelector('input:checked')`, 3000, "ticks");
    assert.deepEqual(await ticked(), ["Archive"]);
    await press(picker(reports), "Delete group");
    await page.waitFor(`!${groups}`, 3000, "no group");
    assert.deepEqual(await ticked(), ["Archive"], "deleting a group unticks nothing");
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
    assert.match(await grantText(site), /archive\/\*\*team rule, alias archive: no database yet/);
  });

  const site = "C:\\work\\billing-site";
  const siteSays = (text, what) =>
    page.waitFor(`${grant(site)}.textContent.includes(${JSON.stringify(text)})`, 5000, what);
  const siteLost = (text, what) =>
    page.waitFor(`!${grant(site)}.textContent.includes(${JSON.stringify(text)})`, 5000, what);

  it("gives aliases a database and takes it away", async () => {
    await pick("alias archive", "shop-dev archive");
    await siteLost("no database yet", "alias bound");
    assert.match(await chosen("alias archive"), /shop-dev › Archive/);
    await pressButton(page, `.editors-row .btn[aria-label='Clear: alias billing']`, "Clear");
    await siteSays("alias billing: no database yet", "alias cleared");
  });

  it("shows files and folders as a tree, adds one, and takes choices away", async () => {
    assert.match(await grantText(site), /reports\/old-orders\.sql.*shop-dev › Archive/);
    await siteSays("tools/archive/not there now", "the folder that is gone marked");
    const add = async (path, hint, database) => {
      await press(grant(site), "Add a file or folder…");
      await page.eval(`${grant(site)}.querySelector('.editors-add input').focus()`);
      await page.type(path);
      await siteSays(hint, "what the path means");
      await pick(path, database);
    };
    await add("reports", "Everything in the folder reports", "shop-dev reports");
    // The file now stands below its folder, without the folder's name.
    await page.waitFor(
      `[...${grant(site)}.querySelectorAll('.editors-row')].some(r => r.style.getPropertyValue('--depth') === '2' && r.textContent.startsWith('old-orders.sql'))`,
      5000,
      "the file below its folder",
    );
    await add("daily.sql", "Only the file daily.sql", "shop-dev archive");
    assert.match(await chosen("daily.sql"), /shop-dev › Archive/);
    for (const path of ["reports/old-orders.sql", "tools/archive/", "reports/"])
      await pressButton(page, `.editors-row .btn[aria-label='Clear: ${path}']`, "Clear");
    await siteLost("tools/archive", "the choices taken away");
    await siteLost("old-orders", "the choices taken away");
  });

  it("offers further databases in the editor's menu, and removes them", async () => {
    await page.eval(`${grant(site)}.querySelector('.editors-menu summary').click()`);
    await page.eval(`${grant(site)}.querySelector('.editors-menu .picker-button').click()`);
    await page.waitFor(`document.activeElement?.classList.contains('picker-search')`);
    await page.type("notebook");
    await page.press("Enter");
    await page.waitFor(`!!${grant(site)}.querySelector('.editors-chips li')`, 5000, "the database offered");
    assert.match(await page.eval(`${grant(site)}.querySelector('.editors-chips').textContent`), /notebook ›/);
    await press(`${grant(site)}.querySelector('.editors-chips')`, "Remove");
    await page.waitFor(`!${grant(site)}.querySelector('.editors-chips li')`, 5000, "no longer offered");
  });

  it("removes a folder only after saying what that does", async () => {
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
    // It comes with every batch, as when the program never hears that it was taken.
    const open = (what) =>
      wire.change(
        "events",
        `(batch) => {
          return { ...batch, opens: [{ id: ${what.kind.length}, open: ${JSON.stringify(what)} }] };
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
