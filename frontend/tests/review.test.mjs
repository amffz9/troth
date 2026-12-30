import assert from "node:assert/strict";
import { test } from "node:test";
import { draftOf, profileOf } from "../src/connectionDraft.ts";
import { newDraft, changeOf } from "../src/changedraft.ts";
import { selectStatement, tableName, identifier } from "../src/sqlnames.ts";

test("dialect names escape delimiters and qualify only supported parts", () => {
  for (const [engine, delimiter] of [
    ["postgres", '"'],
    ["sqlite", '"'],
    ["mysql", "`"],
    ["sqlserver", "]"],
  ]) {
    const start = delimiter === "]" ? "[" : delimiter;
    const name = "a" + delimiter + "b";
    const escaped = start + "a" + delimiter.repeat(2) + "b" + delimiter;
    assert.equal(identifier(name, engine), escaped);
    const table = tableName("db", "s", name, engine);
    assert.equal(table, (engine === "sqlserver" ? "[db]." : "") + start + "s" + delimiter + "." + escaped);
    assert.equal(selectStatement(table, [{ name }], engine), "SELECT " + escaped + "\nFROM " + table + ";");
  }
});

test("TLS follows the address unless a name was explicitly saved", () => {
  for (const [tlsName, explicitTLSName, expected] of [
    ["old", false, ""],
    ["old", true, "old"],
    ["alias", false, "alias"],
  ]) {
    const draft = draftOf({ host: "old", tlsName, explicitTLSName, label: "test", tag: "dev" });
    draft.host = "new";
    assert.equal(profileOf(draft).tlsName, expected);
  }
});

test("renaming a chosen column preserves the primary key in the plan", () => {
  const draft = newDraft("create-table");
  const column = draft.columns[0];
  column.name = "id";
  draft.primaryKey = [column];
  column.name = "Id";
  assert.deepEqual(changeOf(draft).createTable.primaryKey, ["Id"]);
});
import { command, expandBilling, openRow, session, skip } from "./scene.mjs";
import { newQuery, run, tabs, write } from "./queryscene.mjs";

async function windowFor(t) {
  const started = await session();
  t.after(async () => {
    await started.stop();
    assert.deepEqual(started.page.consoleErrors, []);
  });
  return started;
}

test("a missing address is reported at Address before saving", { skip }, async (t) => {
  const { page, wire } = await windowFor(t);
  await page.press("n", ["Ctrl"]);
  await page.waitFor("document.activeElement.id==='conn-address'");
  await page.press("a", ["Ctrl"]);
  await page.press("Backspace");
  await page.eval("document.querySelector('.connform button[type=submit]').click()");
  await page.waitFor("document.querySelector('#conn-address[aria-invalid=true]')");
  assert.equal(await page.eval("!!document.querySelector('#conn-label[aria-invalid=true]')"), false);
  assert.deepEqual(await wire.calls("saveConnection"), []);
});

test("a second preview leaves a pending run open", { skip }, async (t) => {
  const { page, wire } = await windowFor(t);
  await expandBilling(page);
  await wire.hold("runQuery");
  await page.rowKey("Customers", null, { exact: true });
  await page.press("Enter", ["Alt"]);
  await wire.waitForHeld();
  await page.rowKey("Orders", null, { exact: true });
  await page.press("Enter", ["Alt"]);
  await wire.waitForHeld(2);
  assert.deepEqual(await tabs(page), ["Rows of dbo.Customers", "~Rows of dbo.Orders"]);
  assert.deepEqual(await wire.calls("closeQuery"), []);
  await wire.releaseNewestFirst();
});

test("losing contact while comparing databases leaves the palette usable", { skip }, async (t) => {
  const { page, wire } = await windowFor(t);
  await command(page, "What to look at");
  await page.waitFor("document.querySelector('.to-decide')");
  await wire.offline(true);
  await page.core("disconnect", { profile: "p-billing" });
  await page.waitFor("document.querySelector('.lost-contact')", 6000);
  await page.press("F1");
  await page.waitFor("document.querySelector('.palette')");
  await wire.offline(false);
});

test("preview preserves untouched NULL and text, then survives a pending edit", { skip }, async (t) => {
  const { page, wire } = await windowFor(t);
  await expandBilling(page);
  await wire.change("queryRows", (reply) => {
    if (reply.value?.rows?.length) {
      reply.value.rows[0][1] = "unchanged";
      reply.value.rows[0][2] = null;
    }
  });
  await page.rowKey("Customers", null, { exact: true });
  await page.press("Enter", ["Alt"]);
  await page.waitFor(
    "document.querySelector('.result-grid td .no-value') && document.querySelector('.run-end')",
  );
  await page.eval("document.getElementById('result-grid').focus()");
  await page.press("Home", ["Ctrl"]);
  await page.press("ArrowRight");
  for (const isNull of [false, true]) {
    if (isNull) await page.press("ArrowRight");
    await page.press("F2");
    await page.waitFor("document.activeElement.id==='cell-field'");
    assert.equal(await page.eval("document.activeElement.value===''"), isNull);
    await page.press("Enter");
  }
  assert.deepEqual(await wire.calls("editRow"), []);
  await wire.hold("editRow");
  await page.press("F2");
  await page.waitFor("document.activeElement.id==='cell-field'");
  await page.type("updated@example.org");
  await page.press("Enter");
  await wire.waitForHeld();
  await page.rowKey("Orders", null, { exact: true });
  await page.press("Enter", ["Alt"]);
  await page.waitFor("document.querySelectorAll('.tabs .tab').length===2");
  assert.deepEqual(await tabs(page), ["Rows of dbo.Customers", "~Rows of dbo.Orders"]);
  assert.deepEqual(await wire.calls("closeQuery"), []);
  await wire.releaseNewestFirst();
});

test("loaded-row tools retain original row identities", { skip }, async (t) => {
  const { page, wire } = await windowFor(t);
  await expandBilling(page);
  await wire.change("queryRows", (reply) => {
    // Only in the first page: the rows further down are searched too.
    if (reply.value?.rows?.[0]?.[0] === "1001") reply.value.rows[2][1] = "unique  value";
  });
  await page.rowKey("Customers", null, { exact: true });
  await page.press("Enter", ["Alt"]);
  await page.waitFor(
    "document.querySelector('.run-end') && document.querySelector('.result-grid').textContent.includes('unique  value')",
  );
  await page.eval("document.getElementById('result-grid').focus()");
  await page.press("f", ["Ctrl"]);
  await page.waitFor("document.activeElement.id==='result-find'");
  await page.type("unique");
  await page.press("Enter");
  await page.waitFor("document.getElementById('marked-cell').textContent==='unique  value'");
  await page.eval(
    "[...document.querySelectorAll('.grid-tools button')].find(b=>b.textContent==='Filter').click()",
  );
  await page.waitFor("document.querySelector('.result-grid').getAttribute('aria-rowcount')==='2'");
  assert.equal(await page.text(".result-grid tbody th"), "3");
  await page.eval("document.querySelector('[aria-label=\"View marked value\"]').click()");
  await page.waitFor("document.querySelector('.value-view').textContent.includes('unique  value')");
});

test("sort, inspect, and copy use display order without changing the query", { skip }, async (t) => {
  const { page, wire } = await windowFor(t);
  await expandBilling(page);
  await page.eval("navigator.clipboard.writeText=async text=>void(window.__copied=text);undefined");
  await page.rowKey("Customers", null, { exact: true });
  await page.press("Enter", ["Alt"]);
  await page.waitFor(
    "document.querySelector('.run-end') && document.querySelector('#marked-cell')?.textContent==='1001'",
  );
  const click = (selector) => page.eval(`document.querySelector(${JSON.stringify(selector)}).click()`);
  await click('[aria-label="Expand results"]');
  await page.waitFor("document.querySelector('.query-top').clientHeight===0");
  await click(".column-sort");
  await page.waitFor("document.querySelector('[aria-sort=ascending]')");
  await click(".column-sort");
  await page.waitFor("document.querySelector('[aria-sort=descending]')");
  const first = Number(await page.text("#marked-cell"));
  assert.ok(first > 1001);
  await click('[aria-label="View marked value"]');
  await page.waitFor("document.querySelector('.row-inspector')");
  assert.equal(Number(await page.text(".value-view pre")), first);
  await click('[aria-label="Next row"]');
  await page.waitFor(`document.querySelector('#marked-cell').textContent==='${first - 1}'`);
  await click(".result-scope .link");
  await page.waitFor("window.__copied");
  const lines = (await page.eval("window.__copied")).split("\r\n");
  assert.equal(Number(lines[1].split("\t")[0]), first);
  assert.equal(Number(lines[2].split("\t")[0]), first - 1);
  await click(".column-sort");
  await page.waitFor("!document.querySelector('.result-scope')");
  await click('[aria-label="Restore SQL editor"]');
  await page.waitFor("document.querySelector('.query-top').clientHeight>0");
  assert.equal((await wire.calls("runQuery")).length, 1);
  assert.deepEqual(await wire.calls("editRow"), []);
});

test("cursor execution uses only the statement under the cursor", { skip }, async (t) => {
  const { page, wire } = await windowFor(t);
  await expandBilling(page);
  await newQuery(page);
  await write(page, "SELECT 'a;b'; SELECT 42");
  await page.press("Enter", ["Ctrl", "Alt"]);
  await page.waitFor("document.querySelector('.result-grid td')");
  const [{ input }] = await wire.calls("runQuery");
  assert.equal(input.text.slice(input.from, input.to), "SELECT 42");
});
test("pages held out of sight are fetched again after a row changes", { skip }, async (t) => {
  const { page, wire } = await windowFor(t);
  await expandBilling(page);
  await page.rowKey("Customers", null, { exact: true });
  await page.press("Enter", ["Alt"]);
  await page.waitFor("document.querySelector('.run-end') && document.querySelector('#marked-cell')");
  await page.eval("document.getElementById('result-grid').focus()");
  await page.press("End", ["Ctrl"]);
  const froms = async () => (await wire.calls("queryRows")).map((args) => args.rows.from);
  await page.waitFor("window.__wire.calls.some(c => c.method === 'queryRows' && c.args.rows.from > 0)");
  const last = Math.max(...(await froms()));
  await page.press("Home", ["Ctrl"]);
  await page.press("ArrowRight");
  const before = (await froms()).length;
  await page.press("F2");
  await page.waitFor("document.activeElement.id==='cell-field'");
  await page.type("changed@example.org");
  await page.press("Enter");
  await page.waitFor("window.__wire.calls.some(c => c.method === 'editRow')");
  // The last page is far out of sight, and find, filter and sort still need it.
  await page.waitFor(
    `window.__wire.calls.filter(c => c.method === 'queryRows').slice(${before}).some(c => c.args.rows.from === ${last})`,
  );
});
test("a value the program refuses stays in its field", { skip }, async (t) => {
  const { page, wire } = await windowFor(t);
  await expandBilling(page);
  await page.rowKey("Customers", null, { exact: true });
  await page.press("Enter", ["Alt"]);
  await page.waitFor("document.querySelector('.run-end') && document.querySelector('#marked-cell')");
  await page.eval("document.getElementById('result-grid').focus()");
  await page.press("Home", ["Ctrl"]);
  await page.press("ArrowRight");
  const before = await page.text("#marked-cell");
  await wire.fail("editRow");
  await page.press("F2");
  await page.waitFor("document.activeElement.id==='cell-field'");
  await page.type("refused@example.org");
  await page.press("Enter");
  await page.waitFor("window.__wire.calls.some(c => c.method === 'editRow')");
  // The field opens again with what was typed, so it can be corrected and not typed anew.
  await page.waitFor(
    "document.activeElement.id==='cell-field' && document.activeElement.value==='refused@example.org'",
  );
  await page.press("Escape");
  await page.waitFor("document.activeElement.id!=='cell-field'");
  assert.equal(await page.text("#marked-cell"), before);
});

test("a title that names a table goes once the query is about something else", { skip }, async (t) => {
  const { page } = await windowFor(t);
  await expandBilling(page);
  await page.rowKey("Orders", null, { exact: true });
  await page.press("Enter", ["Alt"]);
  await page.waitFor("document.querySelector('.run-end')?.textContent");
  const title = () => page.text(".tabs .tab.on");
  await run(page, "SELECT * FROM dbo.Orders WHERE 1 = 1;");
  assert.match(await title(), /Rows of dbo\.Orders/);
  await run(page, "SELECT COUNT(*) AS n FROM dbo.Customers;");
  assert.match(await title(), /Query \d/);
});

test("Back passes over a connection form that was closed", { skip }, async (t) => {
  const { page } = await windowFor(t);
  const isFormOpen = "!!document.querySelector('#panel .connection-form, #panel form')";
  await expandBilling(page);
  await openRow(page, "Orders");
  await page.press("n", ["Ctrl"]);
  await page.waitFor(isFormOpen);
  await page.press("w", ["Ctrl"]);
  await page.waitFor(`!${isFormOpen}`);
  await page.press("ArrowLeft", ["Alt"]);
  await new Promise((resolve) => setTimeout(resolve, 300));
  assert.equal(await page.eval(isFormOpen), false);
});
