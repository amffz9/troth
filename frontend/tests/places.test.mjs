// Places, tabs, and the way back: what is open always stands under its own
// database, and the explorer marks it however it came to be open.
import { after, before, describe, it } from "node:test";
import assert from "node:assert/strict";
import {
  closePalette,
  command,
  expandBilling,
  isOpen,
  isSettled,
  openRow,
  openSearch,
  session,
  skip,
} from "./scene.mjs";

/** A fresh window before all tests of a group, closed after them. */
function eachFresh(use) {
  let started;
  before(async () => use((started = await session())));
  after(async () => started?.stop());
}

/** The full place of the row that the explorer marks as open. */
const openRowOf = (page) => page.eval(`document.querySelector('#tree .trow.is-open').title.split(',')[0]`);

const tabs = (page) =>
  page.eval(`[...document.querySelectorAll('.tabs .tab')].map(t =>
    (t.classList.contains('preview') ? '~' : '') + (t.classList.contains('on') ? '*' : '') + t.querySelector('.tab-name').textContent)`);

const here = (page) => page.text(".place.here");

/** Opens the first hit that stands in this database. */
async function openHit(page, query, database) {
  await openSearch(page, query);
  const at = await page.eval(
    `[...document.querySelectorAll('#palette-list li')].findIndex(hit => hit.textContent.includes(${JSON.stringify(database)}))`,
  );
  assert.ok(at >= 0, `no hit for ${query} in ${database}`);
  for (let i = 0; i < at; i++) await page.press("ArrowDown");
  await page.press("Enter");
}

describe("The explorer marks what is open", { skip }, () => {
  let page;
  eachFresh((started) => ({ page } = started));
  const marks = async (row, route) => {
    await page.waitFor(
      `document.querySelector('#tree .trow.is-open')?.querySelector('.name').textContent === ${JSON.stringify(row)}`,
      6000,
      `${row} marked after ${route}`,
    );
    // Expect: it is also the one row that is selected, and it is in sight.
    const selected = await page.eval(
      `[...document.querySelectorAll('#tree .trow[aria-selected=true] .name')].map(name => name.textContent)`,
    );
    assert.deepEqual(selected, [row], route);
    const isInSight = `(() => {
      const row = document.querySelector('#tree .trow.is-open').getBoundingClientRect();
      const tree = document.getElementById('tree').getBoundingClientRect();
      return row.top >= tree.top && row.bottom <= tree.bottom;
    })()`;
    await page.waitFor(isInSight, 1000, `${row} in sight after ${route}`);
  };

  it("opened from the explorer", async () => {
    await expandBilling(page);
    await openRow(page, "Orders");
    await marks("Orders", "Enter");
    assert.equal(await openRowOf(page), "billing-dev › Billing › dbo.Orders");
  });

  it("opened by a foreign key on the page", async () => {
    await page.eval(
      `[...document.querySelectorAll('.structure .link')].find(link => link.textContent.includes('dbo.Customers')).click()`,
    );
    await page.waitFor(isOpen("Customers"));
    await marks("Customers", "a foreign key");
  });

  it("opened by Back and by Forward", async () => {
    await page.press("ArrowLeft", ["Alt"]);
    await page.waitFor(isOpen("Orders"));
    await marks("Orders", "Back");
    await page.press("ArrowRight", ["Alt"]);
    await page.waitFor(isOpen("Customers"));
    await marks("Customers", "Forward");
  });

  it("opened by search in a database that was closed in the explorer", async () => {
    await openHit(page, "Customers", "Reporting");
    await page.waitFor(`document.querySelector('.place.here')?.textContent.includes('Reporting')`);
    await marks("Customers", "search");
    assert.equal(await openRowOf(page), "live-main › Reporting › dbo.Customers");
  });

  it("opened by going to another place, and by closing a tab", async () => {
    await page.eval(`document.querySelector('.place').click()`);
    await page.waitFor(`document.querySelector('.place.here')?.textContent.includes('Billing')`);
    await marks("Customers", "a place");
    assert.equal(await openRowOf(page), "billing-dev › Billing › dbo.Customers");
    await page.press("w", ["Ctrl"]);
    await page.waitFor(`document.querySelector('.place.here')?.textContent.includes('Reporting')`);
    await marks("Customers", "closing");
    assert.equal(await openRowOf(page), "live-main › Reporting › dbo.Customers");
  });

  it("on the closed row that it is in, once its database is closed", async () => {
    await page.rowKey("Reporting", "ArrowLeft", { exact: true });
    await page.press("ArrowLeft");
    await page.waitFor(`document.querySelector('#tree .trow.holds-open')`, 3000, "the sign on the database");
    assert.match(await page.text("#tree .trow.holds-open"), /Reporting/);
  });
});

describe("Tabs of a place", { skip }, () => {
  let page;
  eachFresh((started) => ({ page } = started));

  it("a preview makes room for the next one, and a kept tab stays", async () => {
    await expandBilling(page);
    await openRow(page, "Orders");
    assert.deepEqual(await tabs(page), ["~*dbo.Orders"]);
    await openRow(page, "Customers");
    assert.deepEqual(await tabs(page), ["~*dbo.Customers"]);
    await command(page, "Keep this tab");
    await openRow(page, "OrderLines");
    assert.deepEqual(await tabs(page), ["dbo.Customers", "~*dbo.OrderLines"]);
  });

  it("Ctrl+Enter opens one that stays", async () => {
    await page.rowKey("Orders", null, { exact: true });
    await page.press("Enter", ["Ctrl"]);
    await page.waitFor(isOpen("Orders"));
    assert.deepEqual(await tabs(page), ["dbo.Customers", "~dbo.OrderLines", "*dbo.Orders"]);
  });

  it("each place has its own preview, and only its own tabs are in sight", async () => {
    await openHit(page, "Customers", "Reporting");
    await page.waitFor(`document.querySelector('.place.here')?.textContent.includes('Reporting')`);
    assert.equal((await tabs(page)).length, 1);
    await page.eval(`document.querySelector('.place').click()`);
    await page.waitFor(`document.querySelector('.place.here')?.textContent.includes('Billing')`);
    // Expect: the tab used last there, and its preview is still there.
    assert.deepEqual(await tabs(page), ["dbo.Customers", "~dbo.OrderLines", "*dbo.Orders"]);
  });

  it("Ctrl+Tab goes to the tab used last, over all places, and back", async () => {
    assert.match(await here(page), /Billing/);
    await page.press("Tab", ["Ctrl"]);
    await page.waitFor(`document.querySelector('.place.here')?.textContent.includes('Reporting')`);
    await page.press("Tab", ["Ctrl"]);
    await page.waitFor(`document.querySelector('.place.here')?.textContent.includes('Billing')`);
    assert.ok(await page.eval(isOpen("Orders")));
  });

  it("Ctrl+PageDown goes along the row", async () => {
    await page.press("PageDown", ["Ctrl"]);
    await page.waitFor(isOpen("Customers"));
    await page.press("PageUp", ["Ctrl"]);
    await page.waitFor(isOpen("Orders"));
  });

  it("a closed tab comes back where it was, with the view it had", async () => {
    await command(page, "Show Generated DDL");
    await page.waitFor(`document.querySelector('pre.code')`);
    await page.press("w", ["Ctrl"]);
    await page.waitFor(`!${isOpen("Orders")}`);
    await page.press("t", ["Ctrl", "Shift"]);
    await page.waitFor(`${isOpen("Orders")} && document.querySelector('pre.code')`);
    assert.deepEqual(await tabs(page), ["dbo.Customers", "~dbo.OrderLines", "*dbo.Orders"]);
  });

  it("when the last one is closed the page offers what was open, by keyboard", async () => {
    for (let i = 0; i < 4; i++) await page.press("w", ["Ctrl"]);
    await page.waitFor(`!document.querySelector('.tabs .tab')`);
    assert.match(await page.text("#panel"), /New connection.*Reopen.*Used last/);
    // The links of "Used last" are in the order of use, the newest first.
    assert.match(await page.text("#panel ul li"), /dbo\.\w+ ?(billing-dev|live-main) ›/);
    await page.eval(`document.querySelector('#panel ul .link').focus()`);
    await page.press("Enter");
    await page.waitFor(`document.querySelector('.tabs .tab')`);
  });
});

describe("Back and Forward", { skip }, () => {
  let page, wire;
  eachFresh((started) => ({ page, wire } = started));

  it("walk over every page that was open, also one that a preview replaced", async () => {
    await expandBilling(page);
    for (const name of ["Orders", "Customers", "OrderLines"]) await openRow(page, name);
    await page.press("ArrowLeft", ["Alt"]);
    await page.waitFor(isOpen("Customers"));
    await page.press("ArrowLeft", ["Alt"]);
    await page.waitFor(isOpen("Orders"));
    assert.ok(await page.eval(`document.getElementById('back').disabled`), "there is nothing before Orders");
    await page.press("ArrowRight", ["Alt"]);
    await page.waitFor(isOpen("Customers"));
    // Expect: the buttons say where they lead.
    assert.match(await page.eval(`document.getElementById('back').title`), /Billing › dbo\.Orders/);
    assert.match(await page.eval(`document.getElementById('forward').title`), /Billing › dbo\.OrderLines/);
  });

  it("forget what was ahead once something else is opened", async () => {
    await openRow(page, "Prices");
    assert.ok(await page.eval(`document.getElementById('forward').disabled`));
    await page.press("ArrowLeft", ["Alt"]);
    await page.waitFor(isOpen("Customers"));
  });

  it("bring back how far a page was scrolled", async () => {
    const scrolled = `document.getElementById('panel').scrollTop`;
    await page.waitFor(`document.querySelector('.structure') && ${isSettled}`);
    await command(page, "Keep this tab");
    await page.waitFor(`document.querySelector('.tab.on:not(.preview)')`, 3000, "the tab is kept");
    // Set up: pages that are longer than the window.
    await page.eval(`(() => {
      const long = new CSSStyleSheet();
      long.replaceSync('#panel .page { padding-bottom: 2000px; }');
      document.adoptedStyleSheets = [long];
    })()`);
    await page.eval(`${scrolled} = 120`);
    await openRow(page, "Invoices");
    assert.equal(await page.eval(scrolled), 0);
    await page.press("ArrowLeft", ["Alt"]);
    await page.waitFor(`${isOpen("Customers")} && ${scrolled} === 120`);
  });

  it("do so too for a page that has to be read again", async () => {
    // Set up: a preview, which the next one replaces. The pages are still long.
    const scrolled = `document.getElementById('panel').scrollTop`;
    await openRow(page, "Orders");
    assert.ok(await page.eval(`!!document.querySelector('.tab.on.preview')`));
    await page.eval(`${scrolled} = 120`);
    await openRow(page, "Prices");

    // Act: go back, and away and back again before it has been read.
    await wire.hold("openObject");
    for (const [key, name] of [
      ["ArrowLeft", "Orders"],
      ["ArrowRight", "Prices"],
      ["ArrowLeft", "Orders"],
    ]) {
      await page.press(key, ["Alt"]);
      await page.waitFor(isOpen(name));
    }
    assert.equal(await page.eval(scrolled), 0);
    await wire.release("openObject");

    // Expect.
    await page.waitFor(`${isOpen("Orders")} && ${scrolled} === 120`);
  });
});

describe("The views of a table", { skip }, () => {
  let page;
  eachFresh((started) => ({ page } = started));

  it("are reached with the arrow keys", async () => {
    await expandBilling(page);
    await openRow(page, "Orders");
    await page.eval(`document.querySelector('.views [aria-checked=true]').focus()`);
    await page.press("ArrowRight");
    await page.waitFor(`document.querySelector('pre.code')`, 5000, "generated DDL");
    await page.press("ArrowRight");
    await page.waitFor(`document.querySelector('.neighbours')`, 5000, "neighbours");
    assert.match(await page.focused(), /Neighbours/);
  });

  it("neighbours are the foreign keys of both directions, and open by keyboard", async () => {
    const text = await page.text(".neighbours");
    for (const name of ["dbo.Customers", "dbo.OrderLines", "sales.Refunds"])
      assert.ok(text.includes(name), name);
    await page.eval(
      `[...document.querySelectorAll('button.neighbour')].find(b => b.textContent.includes('dbo.Customers')).focus()`,
    );
    await page.press("Enter");
    await page.waitFor(`${isOpen("Customers")} && document.querySelector('.neighbours')`);
  });

  it("find goes through the source, over the borders of its colours", async () => {
    await command(page, "Show Generated DDL");
    await page.waitFor(`document.querySelector('pre.code')`);
    await page.press("f", ["Ctrl"]);
    await page.waitFor(`document.activeElement.id === 'find'`);
    await page.type("create table [dbo]");
    await page.waitFor(`document.querySelector('.find [role=status]').textContent === '1 of 1'`);
    await page.waitFor(`[...CSS.highlights.get('found')][0]?.toString() === 'CREATE TABLE [dbo]'`);
    await page.press("Escape");
    await page.waitFor(`!document.getElementById('find')`);
    assert.match(await page.focused(), /pre/i);
    await closePalette(page); // Escape again does nothing here
  });
});
