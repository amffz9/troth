// The page of a database and the page "What to look at": what is wrong, with
// the program's own reasons, and nothing left out that the explorer leaves out.
import { after, before, describe, it } from "node:test";
import assert from "node:assert/strict";
import { command, expandBilling, isOpen, pressButton, session, skip } from "./scene.mjs";

const BILLING = { profile: "p-billing", database: "p-billing/billing" };

describe("The page of a database", { skip }, () => {
  let started, page;
  before(async () => {
    started = await session();
    page = started.page;
    await expandBilling(page);
  });
  after(async () => started?.stop());

  it("opens from its row with Ctrl+Enter, and the row is marked", async () => {
    await page.rowKey("Billing", null, { exact: true });
    await page.press("Enter", ["Ctrl"]);
    await page.waitFor(`document.querySelector('.overview')`);
    assert.match(
      await page.eval(`document.querySelector('#tree .trow.is-open').title`),
      /^billing-dev › Billing/,
    );
    const { counts } = (await page.core("connections")).value[0].databases.find((d) => d.name === "Billing");
    assert.equal(await page.text(".overview .fact"), counts);
  });

  it("names every empty schema without claiming a count, and every kind that is not read", async () => {
    const names = (await page.core("names", BILLING)).value;
    const used = new Set(names.objects.map((row) => row.object.schema));
    const empty = names.schemas.map((schema) => schema.name).filter((name) => !used.has(name));
    assert.ok(empty.includes("sys") && empty.length >= 12);
    const text = await page.text(".contents");
    for (const name of empty) assert.ok(text.includes(name), "missing " + name);
    assert.ok(names.notRead.length > 0);
    for (const { kind, count } of names.notRead) assert.ok(text.includes(`${count} ${kind}`), kind);
    // Expect: the explorer itself has no row for them.
    assert.ok(!(await page.text("#tree")).includes("guest"));
  });

  it("says that a count is only what the login can see, where that is so", async () => {
    await command(page, "Open overview", "Reporting, live-main");
    await page.waitFor(`document.querySelector('.contents')?.textContent.includes('what the login can see')`);
    assert.match(await page.text(".contents"), /user-defined types \(could not be counted with this login\)/);
  });

  it("gives every reason the program has for a database that cannot be read, and the next step", async () => {
    await command(page, "Open overview", "Archive, billing-dev");
    await page.waitFor(`document.querySelector('.place.here')?.textContent.includes('Archive')`);
    const archive = (await page.core("connections")).value[0].databases.find((d) => d.name === "Archive");
    const band = await page.text(".panel .band");
    assert.match(band, /^recovering/);
    for (const reason of [archive.show.reason, archive.read.reason]) assert.ok(band.includes(reason), reason);
    assert.match(band, /Read the names again$/);
  });

  it("leads to what in it deserves a look, by keyboard", async () => {
    await command(page, "Open overview", "Billing, billing-dev");
    // What deserves a look is listed as it becomes known: wait for the row the keys are to reach.
    await page.waitFor(
      `document.querySelector('.overview [data-row] .link')?.textContent.includes('Discounts')`,
      8000,
      "Discounts first among what to look at",
    );
    await page.eval(`document.getElementById('panel').focus()`);
    await page.press("ArrowDown");
    await page.press("Enter");
    await page.waitFor(isOpen("Discounts"));
  });
});

describe("What to look at", { skip }, () => {
  let started, page, wire;
  before(async () => {
    started = await session();
    ({ page, wire } = started);
  });
  after(async () => started?.stop());

  const section = (title) =>
    page.eval(
      `[...document.querySelectorAll('.attention .section')].find(s => s.querySelector('h2').textContent.startsWith(${JSON.stringify(title)}))?.textContent ?? ""`,
    );

  it("is counted in the status line, which opens it", async () => {
    const count = Number((await page.text("#look-at")).match(/\d+/)[0]);
    await pressButton(page, "#look-at");
    await page.waitFor(`document.querySelector('.attention')`);
    const listed = await page.eval(
      `document.querySelectorAll('.attention [data-row]').length + document.querySelectorAll('.from-troth li').length`,
    );
    assert.equal(listed, count);
    assert.match(await page.text(".place.here"), /Troth/);
  });

  it("puts what waits for a decision first, and gives every reason in full", async () => {
    const connections = (await page.core("connections")).value;
    const decide = await section("Your decision");
    for (const name of ["Ledger", "Payroll", "restarted-dev"]) assert.ok(decide.includes(name), name);
    const broken = await section("Cannot be read");
    for (const label of ["old-dev", "qa-box", "ci-sql", "eu-main"]) {
      const connection = connections.find((c) => c.profile.label === label);
      assert.ok(broken.includes(connection.message), connection.message);
    }
    // A connection that nobody opened is no trouble.
    assert.ok(!broken.includes("staging-copy") && !decide.includes("staging-copy"));
  });

  it("one answer accepts all databases of a server that was made anew, with the evidence on screen", async () => {
    const databases = (await page.core("connections")).value[0].databases.filter((d) => d.difference);
    await pressButton(page, ".attention button", "Accept all 2 on billing-dev");
    await page.waitFor(`!document.querySelector('.attention').textContent.includes('Payroll')`, 5000);
    const [call] = await wire.calls("acceptDatabases");
    assert.deepEqual(
      call.items.map((item) => item.token),
      databases.map((d) => d.difference.token),
    );
  });

  it("the next step runs from its row, and the page stays where it is", async () => {
    await page.eval(
      `[...document.querySelectorAll('.attention button')].find(b => b.getAttribute('aria-label') === 'Try again: old-dev').focus()`,
    );
    const before = (await wire.calls("connect")).length;
    await page.press("Enter");
    await page.waitFor(`window.__wire.calls.filter(c => c.method === 'connect').length > ${before}`);
    await new Promise((resolve) => setTimeout(resolve, 700));
    assert.ok(await page.eval(`!!document.querySelector('.attention')`));
  });

  it("counts nothing while the program does not answer", async () => {
    await wire.offline(true);
    await page.core("disconnect", { profile: "p-billing" }); // an event ends the poll that still waits
    await page.waitFor(`document.querySelector('.lost-contact')`, 6000);
    assert.equal(await page.eval(`!!document.getElementById('look-at')`), false);
    await wire.offline(false);
    await page.waitFor(`document.getElementById('look-at')`, 8000);
  });
});
