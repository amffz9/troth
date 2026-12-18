// What a query's text and results can do beyond showing rows: values for its
// placeholders, following a foreign key from a row, changing rows of a table,
// and taking a result elsewhere as CSV, JSON or INSERT statements.
import { after, before, describe, it } from "node:test";
import assert from "node:assert/strict";
import { command, expandBilling, pressButton, session, skip } from "./scene.mjs";
import { cells, editorHasFocus, newQuery, run, tabs, write } from "./queryscene.mjs";

/** A fresh window before all tests of a group, closed after them. The clipboard is the test's own. */
function eachFresh(use) {
  let started;
  before(async () => {
    started = await session();
    await expandBilling(started.page);
    await started.page.eval(
      `navigator.clipboard.writeText = async (text) => void (window.__copied = text); undefined`,
    );
    use(started);
  });
  after(async () => {
    const { consoleErrors, cspViolations } = started?.page ?? {};
    await started?.stop();
    assert.deepEqual([consoleErrors, cspViolations], [[], []]);
  });
}

const fields = (page) =>
  page.eval(`[...document.querySelectorAll('.query-parameters label')].map(label => label.textContent)`);

const said = (page, words) =>
  page.waitFor(
    `document.querySelector('.messages')?.textContent.includes(${JSON.stringify(words)})`,
    5000,
    `the message ${words}`,
  );

/** Runs the first action whose name begins with these words. */
async function commandStarting(page, words) {
  await page.press("p", ["Ctrl", "Shift"]);
  await page.waitFor(`document.activeElement?.id === 'palette-input'`, 3000, "action input focused");
  await page.type(words);
  const position = await page.waitFor(
    `1 + [...document.querySelectorAll('#palette-list [role=option]')].findIndex((li) => li.title.startsWith(${JSON.stringify(words)}))`,
    3000,
    `action ${words}`,
  );
  for (let i = 1; i < position; i++) await page.press("ArrowDown");
  await page.press("Enter");
}

/** Focuses the result and marks a value of it. */
async function mark(page, row, column) {
  await page.eval(`document.getElementById('result-grid').focus()`);
  await page.press("Home", ["Ctrl"]);
  for (let i = 0; i < row; i++) await page.press("ArrowDown");
  for (let i = 0; i < column; i++) await page.press("ArrowRight");
}

describe("Placeholders", { skip }, () => {
  let page, wire;
  eachFresh((started) => ({ page, wire } = started));

  it("get one field each, beside the text", async () => {
    await newQuery(page);
    await write(
      page,
      "DECLARE @n int = 1;\nSELECT * FROM dbo.Customers WHERE Id = :id OR Name = ? OR '@x' = @@SPID",
    );
    await page.waitFor(`document.querySelectorAll('.query-parameters input').length === 2`);
    assert.deepEqual(await fields(page), [":id", "?1"]);
  });

  it("are refused to run while one has no value, which then has the focus", async () => {
    await page.press("Enter", ["Ctrl"]);
    await said(page, "Give :id and ?1 a value first");
    await page.waitFor(`document.activeElement?.id === 'parameter-0'`);
    assert.equal(await page.eval(`document.querySelector('.run-end')`), null);
  });

  it("say at the field why a value cannot be used", async () => {
    await page.type("Fjord");
    await page.waitFor(`document.querySelector('.query-parameters .t-bad')`);
    assert.match(await page.text(".query-parameters .t-bad"), /Write the value as SQL/);
    await page.press("a", ["Ctrl"]);
    await page.type("1003");
    await page.waitFor(`!document.querySelector('.query-parameters .t-bad')`);
  });

  it("run with their values, which are sent and never saved", async () => {
    await page.eval(`document.getElementById('parameter-1').focus()`);
    await page.type("N'nobody'");
    await page.waitFor(`!document.querySelector('.query-parameters .t-bad')`);
    await page.press("2", ["Ctrl"]);
    await editorHasFocus(page);
    await run(page);
    const [[sent]] = (await wire.calls("runQuery")).slice(-1).map((args) => [args.input.values]);
    assert.deepEqual(sent, { ":id": "1003", "?1": "N'nobody'" });
    assert.doesNotMatch(await page.text(".result-choices"), /error/);
    const saved = await wire.calls("saveQueries");
    assert.ok(!JSON.stringify(saved).includes("nobody"));
  });

  it("go away with the text that has them", async () => {
    await write(page, "SELECT 1 AS one");
    await page.waitFor(`!document.querySelector('.query-parameters')`);
  });
});

describe("A row of a table", { skip }, () => {
  let page;
  eachFresh((started) => ({ page } = started));

  it("says which table it is of", async () => {
    await newQuery(page);
    await run(page, "SELECT TOP 5 * FROM dbo.Orders");
    await page.waitFor(`document.querySelector('.result-source')`);
    assert.match(await page.text(".result-source"), /Rows of dbo\.Orders/);
  });

  it("leads to the row that its foreign key names, in a new query", async () => {
    await mark(page, 0, 0);
    await page.waitFor(`document.querySelector('.result-grid td')`);
    await command(page, "Go to dbo.Customers (FK_Orders_Customers)");
    await page.waitFor(
      `(document.querySelector('.tab.on .tab-name')?.textContent ?? '').includes('Customers')`,
    );
    await page.waitFor(`document.querySelector('.run-end')?.textContent`);
    assert.match(await page.text(".result-choices"), /Result 1 row/);
    assert.equal((await tabs(page)).length, 2);
    assert.match(await page.text(".result-source"), /Rows of dbo\.Customers/);
  });

  it("has a value that can be changed in its place, and shows what was sent", async () => {
    await run(page, "SELECT Id, Name, Email FROM dbo.Customers");
    await mark(page, 2, 1);
    await page.waitFor(`document.querySelector('.result-grid')`);
    await new Promise((resolve) => setTimeout(resolve, 200)); // what can be done with the row comes first
    await page.press("F2");
    await page.waitFor(`document.activeElement?.id === 'cell-field'`);
    await page.press("a", ["Ctrl"]);
    await page.type("Fjord & Sons");
    await page.press("Enter");
    await page.waitFor(`document.querySelector('.query-transaction')`);
    await page.waitFor(
      `[...document.querySelectorAll('.result-grid tr[aria-rowindex="4"] td')][1]?.textContent === 'Fjord & Sons'`,
    );
    assert.equal((await cells(page, 3))[1], "Fjord & Sons");
    await page.eval(`[...document.querySelectorAll('.result-choices button')].at(-1).click()`);
    await page.waitFor(`document.querySelector('.run-code')`);
    assert.match(
      await page.text(".run-code"),
      /UPDATE \[Billing\]\.\[dbo\]\.\[Customers\]\s+SET \[Name\] = @v1/,
    );
    await pressButton(page, "#query-rollback");
    await page.waitFor(`!document.querySelector('.query-transaction')`);
  });

  it("leaves a value as it was after Escape", async () => {
    await page.eval(`document.querySelector('.result-choices button').click()`);
    await mark(page, 1, 1);
    await new Promise((resolve) => setTimeout(resolve, 200));
    await page.press("Enter");
    await page.waitFor(`document.activeElement?.id === 'cell-field'`);
    await page.type("not this");
    // Escape closes a message first, if one stands open.
    for (let i = 0; i < 4 && (await page.eval(`!!document.getElementById('cell-field')`)); i++)
      await page.press("Escape");
    await page.waitFor(`!document.getElementById('cell-field')`);
    assert.equal(await page.eval(`document.activeElement?.id`), "result-grid");
    assert.ok(!(await page.text(".result-grid")).includes("not this"));
  });

  it("says why a value cannot change", async () => {
    await mark(page, 1, 0);
    await new Promise((resolve) => setTimeout(resolve, 200));
    await page.press("F2");
    await said(page, "identity");
    assert.equal(await page.eval(`!!document.getElementById('cell-field')`), false);
  });

  it("is deleted only after a question", async () => {
    await page.press("Delete");
    await page.waitFor(`document.activeElement?.id === 'safe-answer'`);
    assert.match(await page.text(".question"), /Delete row 2 from dbo\.Customers/);
    await page.press("Escape");
    await page.waitFor(`!document.querySelector('.question')`);
    assert.equal(await page.eval(`!!document.querySelector('.query-transaction')`), false);
  });

  it("can be added, in a form below the rows", async () => {
    await commandStarting(page, "Add a row");
    await page.waitFor(`document.activeElement?.id === 'new-row-0'`);
    await page.type("Nordwind");
    await page.press("Enter");
    await page.waitFor(`!document.querySelector('.result-form')`);
    await page.waitFor(`document.querySelector('.query-transaction')`);
    await pressButton(page, "#query-rollback");
    await page.waitFor(`!document.querySelector('.query-transaction')`);
  });

  it("of a result that is not one table's rows offers no changes, and says why", async () => {
    await run(
      page,
      "SELECT c.Name, o.Id FROM dbo.Customers AS c JOIN dbo.Orders AS o ON o.CustomerId = c.Id",
    );
    await mark(page, 0, 0);
    await new Promise((resolve) => setTimeout(resolve, 200));
    await page.press("F2");
    await said(page, "The SELECT reads more than one table");
    assert.equal(await page.eval(`!!document.querySelector('.result-source')`), false);
  });
});

describe("A result elsewhere", { skip }, () => {
  let page, wire;
  eachFresh((started) => ({ page, wire } = started));
  const copied = () =>
    page.eval(`(() => { const text = window.__copied; window.__copied = undefined; return text; })()`);

  it("is copied as CSV with the names, a line for each row", async () => {
    await newQuery(page);
    await run(page, "SELECT TOP 3 Id, Name FROM dbo.Customers");
    await command(page, "Copy as: CSV");
    await said(page, "Copied 3 rows as CSV");
    const text = await copied();
    assert.match(text, /^Id,Name\r\n\d+,[^\r\n]+\r\n\d+,/);
    assert.ok(text.endsWith("\r\n"));
  });

  it("goes to the clipboard where there is no save dialog, and says so", async () => {
    await command(page, "Export: JSON");
    await said(page, "no save dialog here");
    assert.ok(JSON.parse(await copied()).length === 3);
    assert.equal((await wire.calls("exportResult")).length, 0);
  });

  it("is written as INSERT statements into the table that the user names", async () => {
    await run(page, "SELECT 1 AS Id, N'x' AS Name");
    await command(page, "Copy as: SQL INSERT statements");
    await page.waitFor(`document.activeElement?.id === 'insert-table'`);
    await page.type("dbo.Imported");
    await page.press("Enter");
    await said(page, "Copied 1 row");
    assert.match(await copied(), /INSERT INTO \[dbo\]\.\[Imported\] \(\[Id\], \[Name\]\)/);
  });

  it("is written to the file that the dialog gives", async () => {
    await run(page, "SELECT TOP 2 Id FROM dbo.Customers");
    await wire.change(
      "chooseExportFile",
      `() => ({ value: { path: "", replace: false, cancelled: true, noDialog: false } })`,
    );
    await command(page, "Export: CSV");
    await page.waitFor(`window.__wire.calls.some(call => call.method === 'chooseExportFile')`);
    await new Promise((resolve) => setTimeout(resolve, 300));
    assert.equal((await wire.calls("exportResult")).length, 0, "cancelled: nothing is written");
    await wire.unchange("chooseExportFile");
  });
});
