// The connection form: the engine and what follows from it, ending a
// connection that is not used, and forgetting the texts of its queries.
import { after, before, describe, it } from "node:test";
import assert from "node:assert/strict";
import { command, expandBilling, pressButton, session, skip } from "./scene.mjs";
import { newQuery, write } from "./queryscene.mjs";

/** A fresh window before all tests of a group, closed after them. */
function eachFresh(use) {
  let started;
  before(async () => {
    started = await session();
    use(started);
  });
  after(async () => {
    const { consoleErrors } = started?.page ?? {};
    await started?.stop();
    assert.deepEqual(consoleErrors ?? [], []);
  });
}

const field = (id) => `document.getElementById(${JSON.stringify(id)})`;
const value = (page, id) => page.eval(`${field(id)}?.value`);
const exists = (page, id) => page.eval(`!!${field(id)}`);
const labelOf = (page, id) => page.eval(`document.querySelector('label[for=${id}]')?.textContent`);

/** Chooses an option of a select by its words, as a user would with the keyboard. */
async function choose(page, id, text) {
  await page.eval(`(() => {
    const select = ${field(id)};
    select.focus();
    select.selectedIndex = [...select.options].findIndex(o => o.textContent === ${JSON.stringify(text)});
    select.dispatchEvent(new Event('change', { bubbles: true }));
  })()`);
}

/** Puts text into a field as if typed: the field's own input event. */
async function typeInto(page, id, text) {
  await page.eval(`${field(id)}.focus()`);
  await page.eval(`${field(id)}.select()`);
  await page.type(text);
}

describe("The engine in the connection form", { skip }, () => {
  let page, wire;
  eachFresh((started) => ({ page, wire } = started));

  it("offers the engines the program lists, and the port follows until one is typed", async () => {
    await page.press("n", ["Ctrl"]);
    await page.waitFor(`${field("conn-engine")}?.options.length > 1`, 5000, "the engines");
    const listed = (await page.core("engines")).value.map((engine) => engine.name);
    assert.deepEqual(await page.eval(`[...${field("conn-engine")}.options].map(o => o.textContent)`), listed);
    assert.equal(await value(page, "conn-port"), "1433");

    if (process.platform === "win32") {
      await typeInto(page, "conn-password", "discard");
      await choose(page, "conn-windows-auth", "Windows authentication");
      await page.waitFor('!document.getElementById("conn-password")');
      assert.equal(await exists(page, "conn-login"), false);
      assert.equal(await exists(page, "conn-save-password"), false);
      await choose(page, "conn-windows-auth", "SQL login");
      await page.waitFor('!!document.getElementById("conn-password")');
      assert.equal(await value(page, "conn-password"), "");
    }
    await choose(page, "conn-engine", "PostgreSQL");
    await page.waitFor(`${field("conn-port")}.value === '5432'`, 2000, "the port of PostgreSQL");
    assert.equal(await labelOf(page, "conn-login"), "PostgreSQL login");

    // A port that was typed stays.
    await typeInto(page, "conn-port", "6000");
    await choose(page, "conn-engine", "MySQL or MariaDB");
    await page.waitFor(
      `document.querySelector('label[for=conn-login]')?.textContent === 'MySQL or MariaDB login'`,
    );
    assert.equal(await value(page, "conn-port"), "6000");
  });

  it("asks a file-based engine for a file only, with no address, login, password or certificate", async () => {
    await choose(page, "conn-engine", "SQLite");
    await page.waitFor(`!!${field("conn-file")}`, 2000, "the file field");
    for (const id of ["conn-address", "conn-port", "conn-login", "conn-password", "conn-save-password"])
      assert.equal(await exists(page, id), false, `${id} is shown`);
    assert.doesNotMatch(await page.text(".connform"), /Certificate|Login/);

    // There is no file dialog in a browser: the path is typed.
    await pressButton(page, "#conn-browse", "Browse");
    await page.waitFor(`document.activeElement?.id === 'conn-file'`, 3000, "the file field has the focus");
    assert.match(await page.text("body"), /There is no file dialog here/);

    // A path that depends on the folder Troth started in is refused at the field.
    await page.type("shop.db");
    await pressButton(page, ".connform .dock button", "Save only");
    await page.waitFor(`document.getElementById('hint-conn-file')?.getAttribute('role') === 'alert'`, 3000);
    assert.match(await page.text("#hint-conn-file"), /whole path/);

    await typeInto(page, "conn-file", "C:\\data\\shop.db");
    await pressButton(page, ".connform .dock button", "Save only");
    await page.waitFor(`document.getElementById('tree').textContent.includes('shop.db')`, 3000, "saved");
    const saved = (await page.core("connections")).value.find((c) => c.profile.label === "shop.db");
    assert.equal(saved.profile.engine, "sqlite");
    assert.equal(saved.profile.file, "C:\\data\\shop.db");
    assert.equal(saved.engine.fileBased, true);
    assert.equal(saved.needsPassword, false);

    // Connecting asks for no password.
    const connects = (await wire.calls("connect")).length;
    await pressButton(page, ".connform .dock button", "Connect");
    await page.waitFor(`window.__wire.calls.filter((c) => c.method === 'connect').length > ${connects}`);
    assert.equal((await wire.calls("connect")).at(-1).password, "");
    assert.equal(await exists(page, "conn-password"), false);
  });
});

describe("Connecting when Troth starts", { skip }, () => {
  let page;
  eachFresh((started) => ({ page } = started));

  it("is off at first, and is kept once chosen", async () => {
    await command(page, "Connection settings…", "staging-copy, 127");
    await page.waitFor(`${field("conn-label")}?.value === 'staging-copy'`);
    assert.equal(await page.eval(`${field("conn-at-start")}.checked`), false);
    assert.match(await page.text(".connform"), /The password has to be saved for this\./);
    await page.eval(`${field("conn-at-start")}.focus()`);
    await page.press(" ");
    await pressButton(page, ".connform .dock button", "Save only");
    await page.waitFor(`!document.querySelector('.connform .dock button[disabled]')`);
    const { value } = await page.core("connections");
    assert.equal(value.find((c) => c.profile.label === "staging-copy").profile.connectAtStart, true);
  });
});

describe("Disconnecting when idle", { skip }, () => {
  let page;
  eachFresh((started) => ({ page } = started));

  it("is off at first, says what stays, and keeps the minutes chosen", async () => {
    await command(page, "Connection settings…", "staging-copy, 127");
    await page.waitFor(`${field("conn-label")}?.value === 'staging-copy'`);
    assert.equal(await page.eval(`${field("conn-idle-on")}.checked`), false);
    assert.equal(await exists(page, "conn-idle"), false);
    assert.match(
      await page.text(".connform"),
      /never does while a query runs, a transaction is open or a changed row waits for a commit\. Saved credentials stay, and connecting again needs no password\./,
    );

    await page.eval(`${field("conn-idle-on")}.focus()`);
    await page.press(" ");
    await page.waitFor(`${field("conn-idle")}?.value === '30'`, 2000, "the minutes");
    await typeInto(page, "conn-idle", "15");
    await pressButton(page, ".connform .dock button", "Save only");
    await page.waitFor(`!document.querySelector('.connform .dock button[disabled]')`);
    const minutes = async () =>
      (await page.core("connections")).value.find((c) => c.profile.label === "staging-copy").profile
        .idleMinutes;
    await page.waitFor(`${field("conn-idle")}?.value === '15'`);
    assert.equal(await minutes(), 15);

    // Too long is refused, at the field.
    await typeInto(page, "conn-idle", "99999");
    await pressButton(page, ".connform .dock button", "Save only");
    await page.waitFor(`document.getElementById('hint-conn-idle')?.getAttribute('role') === 'alert'`, 3000);
    assert.equal(await minutes(), 15);

    // Off again.
    await page.eval(`${field("conn-idle-on")}.focus()`);
    await page.press(" ");
    await page.waitFor(`!${field("conn-idle")}`);
    await pressButton(page, ".connform .dock button", "Save only");
    await page.waitFor(`!document.querySelector('.connform .dock button[disabled]')`);
    await page.waitFor(`!document.getElementById('hint-conn-idle')`);
    assert.equal(await minutes(), undefined);
  });
});

describe("Forgetting the saved queries of a connection", { skip }, () => {
  let page, wire;
  eachFresh((started) => ({ page, wire } = started));

  const lastSaved = async () => (await wire.calls("saveQueries")).at(-1).saved;
  const savedTexts = async () => (await lastSaved()).queries.map((query) => query.text).sort();

  it("says how many texts, and leaves other connections' texts alone", async () => {
    // Set up: two texts of billing-dev, one of them in a closed tab, and one of live-main.
    await expandBilling(page);
    await newQuery(page, "Billing");
    await write(page, "SELECT 'billing closed'");
    await page.press("w", ["Ctrl"]);
    await newQuery(page, "Billing");
    await write(page, "SELECT 'billing open'");
    // A query of another place: the tabs of the place in sight are the only ones shown.
    await page.rowKey("live-main", "Enter");
    await page.rowKey("Scratch", null, { exact: true });
    await page.press("q", ["Ctrl"]);
    await page.waitFor(`document.activeElement?.id === 'sql-editor'`, 3000, "a query of Scratch");
    await write(page, "SELECT 'scratch open'");
    await page.waitFor(
      `JSON.stringify(window.__wire.calls.filter(c => c.method === 'saveQueries').at(-1)?.args ?? '').includes('scratch open')`,
      5000,
      "all three saved",
    );
    assert.deepEqual(await savedTexts(), [
      "SELECT 'billing closed'",
      "SELECT 'billing open'",
      "SELECT 'scratch open'",
    ]);

    // Act: the action from the list of actions asks in the form, without a dialog.
    await command(page, "Forget saved queries for this connection…", "billing-dev");
    await page.waitFor(
      `document.activeElement?.id === 'keep-queries'`,
      3000,
      "the safe answer has the focus",
    );
    assert.equal(await page.eval(`!!document.querySelector('[role=dialog], dialog')`), false);
    assert.match(
      await page.text(".forget-queries"),
      /Forget 2 query texts of billing-dev: 1 open tab, which closes and 1 closed one\. They cannot be opened again\. Texts of other connections stay\./,
    );
    await pressButton(page, "#forget-queries-now", "Forget them");

    // Expect: only live-main's text is kept, and billing-dev's tab is gone.
    await page.waitFor(
      `!JSON.stringify(window.__wire.calls.filter(c => c.method === 'saveQueries').at(-1)?.args ?? '').includes('billing')`,
      5000,
      "saved without billing-dev's texts",
    );
    assert.deepEqual(await savedTexts(), ["SELECT 'scratch open'"]);
    assert.equal(
      await page.eval(
        `[...document.querySelectorAll('.tabs .tab')].some(t => t.textContent.includes('Billing'))`,
      ),
      false,
    );
    assert.match(await page.text("body"), /2 query texts were forgotten/);
  });

  it("keeps no texts at all for a connection set so", async () => {
    await command(page, "Connection settings…", "live-main");
    await page.waitFor(`${field("conn-label")}?.value === 'live-main'`);
    await page.eval(`${field("conn-keep-queries")}.focus()`);
    await page.press(" ");
    await pressButton(page, ".connform .dock button", "Save");
    await page.waitFor(
      `!JSON.stringify(window.__wire.calls.filter(c => c.method === 'saveQueries').at(-1)?.args ?? '').includes('scratch open')`,
      5000,
      "saved without live-main's text",
    );
    assert.deepEqual((await lastSaved()).queries, []);
    const live = (await page.core("connections")).value.find((c) => c.profile.label === "live-main");
    assert.equal(live.profile.dontKeepQueries, true);
  });
});
describe("Explorer database selection", { skip }, () => {
  let page;
  eachFresh((started) => (page = started.page));
  it("hides deselected rows on save and keeps them available to reselect", async () => {
    await page.rowKey("billing-dev", "Enter");
    const rows = `[...document.querySelectorAll("#tree .k-db .name")].map(el=>el.textContent)`;
    await page.waitFor(rows + '.includes("Archive")');
    await command(page, "Choose databases…", "billing-dev");
    await page.waitFor(`document.activeElement?.id==="conn-only-named"`);
    await page.press(" ");
    await page.waitFor(`!!document.querySelector(".db-list")`);
    const toggle = async (name) =>
      page.eval(
        `[...document.querySelectorAll('.db-list label')].find(el=>el.textContent===` +
          JSON.stringify(name) +
          `).querySelector('input').click()`,
      );
    await toggle("Billing");
    await toggle("Archive");
    const save = () => pressButton(page, ".connform .dock .primary", "Save");
    await save();
    await page.waitFor(rows + ".length===2");
    await toggle("Archive");
    assert.equal(await page.eval(rows + ".length"), 2);
    await save();
    await page.waitFor(rows + ".length===1");
    assert.deepEqual(await page.eval(rows), ["Billing"]);
    await page.eval("document.querySelector('.db-filter input').focus()");
    await page.type("arch");
    await page.press("Enter");
    assert.equal(await page.eval(rows + ".length"), 1);
    await pressButton(page, ".db-tools button", "Select matches");
    await save();
    await page.waitFor(rows + '.includes("Archive")');
    assert.deepEqual(await page.eval(rows), ["Billing", "Archive"]);
    await pressButton(page, ".db-tools button", "Clear matches");
    await page.eval("document.getElementById('conn-show-unselected').click()");
    await save();
    await page.waitFor(rows + ".length>2");
  });
});
