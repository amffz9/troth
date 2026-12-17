// Queries: writing one, its suggestions, running it, its results, what happens
// to changes, and that no text is lost.
import { after, before, describe, it } from "node:test";
import assert from "node:assert/strict";
import { command, expandBilling, pressButton, session, skip } from "./scene.mjs";

const editor = (selector) =>
  `document.getElementById('sql-editor').shadowRoot.querySelector(${JSON.stringify(selector)})`;

const textIn = (page) =>
  page.eval(
    `[...${editor(".cm-content")}.querySelectorAll('.cm-line')].map(line => line.textContent).join('\\n')`,
  );

/** The suggestions that are shown, the marked one with a star. */
const suggestions = (page) =>
  page.eval(`[...(${editor(".cm-tooltip-autocomplete")}?.querySelectorAll('li[role=option]') ?? [])].map(option =>
    (option.hasAttribute('aria-selected') ? '*' : '') + option.querySelector('.cm-completionLabel').textContent)`);

const waitForSuggestion = async (page, label) =>
  page.waitFor(
    `[...(${editor(".cm-tooltip-autocomplete")}?.querySelectorAll('li[role=option]') ?? [])].some(option => option.querySelector('.cm-completionLabel').textContent === ${JSON.stringify(label)})`,
    4000,
    `suggestion ${label} (there are: ${await suggestions(page)})`,
  );

const tabs = (page) =>
  page.eval(`[...document.querySelectorAll('.tabs .tab')].map(tab =>
    (tab.classList.contains('preview') ? '~' : '') + tab.querySelector('.tab-name').textContent)`);

const editorHasFocus = (page) =>
  page.waitFor(`document.activeElement?.id === 'sql-editor'`, 3000, "focus in the text");

/** Opens a query for a database from its row in the explorer. */
async function newQuery(page, database = "Billing") {
  const before = (await tabs(page)).length;
  await page.rowKey(database, null, { exact: true });
  await page.press("q", ["Ctrl"]);
  await page.waitFor(`document.querySelectorAll('.tabs .tab').length !== ${before} || ${before} === 0`);
  await editorHasFocus(page);
}

/** Replaces the whole text, without taking a suggestion. */
async function write(page, text) {
  await page.press("2", ["Ctrl"]); // the focus may be in the results
  await editorHasFocus(page);
  await page.press("a", ["Ctrl"]);
  await page.type(text);
}

const lastRun = `Number(document.querySelector('.run-end')?.dataset.run ?? 0)`;

/** Runs the text of the open query, and waits until that run has ended. */
async function run(page, text) {
  if (text !== undefined) await write(page, text);
  const before = await page.eval(lastRun);
  await page.press("Enter", ["Ctrl"]);
  await page.waitFor(
    `${lastRun} > ${before} && document.querySelector('.run-end').textContent`,
    8000,
    "the end of the run",
  );
}

const resultTabs = (page) =>
  page.eval(
    `[...document.querySelectorAll('.result-choices button')].map(b => b.textContent.replace(/\\s+/g, ' ').trim())`,
  );

const cells = (page, row) =>
  page.eval(
    `[...document.querySelector('.result-grid tr[aria-rowindex="${row + 1}"]').querySelectorAll('td')].map(cell => cell.textContent)`,
  );

/** A fresh window before all tests of a group, closed after them. */
function eachFresh(use) {
  let started;
  before(async () => {
    started = await session();
    await expandBilling(started.page);
    use(started);
  });
  after(async () => {
    const { consoleErrors, cspViolations } = started?.page ?? {};
    await started?.stop();
    assert.deepEqual([consoleErrors, cspViolations], [[], []]);
  });
}

describe("Suggestions", { skip }, () => {
  let page;
  eachFresh((started) => ({ page } = started));

  it("offers tables after FROM, and columns by the alias that AS gives", async () => {
    await newQuery(page);
    await page.type("SELECT * FROM ");
    await waitForSuggestion(page, "dbo.Customers");
    await page.type("Cust");
    await waitForSuggestion(page, "dbo.Customers");
    await page.waitFor(`${editor(".cm-tooltip-autocomplete")}.querySelectorAll('li').length <= 3`);
    await new Promise((resolve) => setTimeout(resolve, 150)); // it takes no key at once after it opens
    await page.press("Tab");
    await page.type(" AS c WHERE c.");
    await waitForSuggestion(page, "Email");
    assert.equal(await textIn(page), "SELECT * FROM dbo.Customers AS c WHERE c.");
  });

  it("marks the letters that were typed, and says what a table has", async () => {
    await write(page, "SELECT * FROM Ord");
    await waitForSuggestion(page, "dbo.Orders");
    assert.equal(await page.eval(`${editor(".cm-completionMatchedText")}.textContent`), "Ord");
    await page.waitFor(`${editor(".cm-completionInfo")}?.textContent.includes('Columns:')`);
    await page.press("Escape");
    await page.waitFor(`!${editor(".cm-tooltip-autocomplete")}`);
  });

  it("offers nothing while a name is made up, or inside a comment", async () => {
    for (const text of ["SELECT Id AS Cust", "-- FROM Cust", "SELECT 'Cust"]) {
      await write(page, text);
      await new Promise((resolve) => setTimeout(resolve, 400));
      assert.deepEqual(await suggestions(page), [], text);
    }
  });

  it("gives way to Enter once a name is complete", async () => {
    await write(page, "SELECT * FROM dbo.Customers");
    await new Promise((resolve) => setTimeout(resolve, 400));
    await page.press("Enter");
    await page.type("WHERE 1 = 1");
    assert.equal(await textIn(page), "SELECT * FROM dbo.Customers\nWHERE 1 = 1");
  });

  it("writes names in full when that is wanted", async () => {
    await command(page, "Write names as Database.schema.Table");
    await page.press("2", ["Ctrl"]);
    await editorHasFocus(page);
    await write(page, "SELECT * FROM Cust");
    await page.waitFor(`${editor(".cm-tooltip-autocomplete")}?.textContent.includes('Customers')`);
    await new Promise((resolve) => setTimeout(resolve, 150));
    await page.press("Tab");
    assert.equal(await textIn(page), "SELECT * FROM Billing.dbo.Customers");
    await command(page, "Write names as Database.schema.Table");
  });
});

describe("A query and its results", { skip }, () => {
  let page, wire;
  eachFresh((started) => ({ page, wire } = started));

  it("shows the first rows of a table with one key, in a preview", async () => {
    await page.rowKey("Customers", null, { exact: true });
    await page.press("Enter", ["Alt"]);
    await page.waitFor(`document.querySelectorAll('.result-grid td').length > 20`);
    assert.deepEqual(await tabs(page), ["~Rows of dbo.Customers"]);
    assert.equal(await textIn(page), "SELECT *\nFROM [dbo].[Customers];\n");
    assert.match((await resultTabs(page))[0], /^Result 500\+ rows$/);
    // Expect: the table is still the marked row of the explorer.
    assert.equal(await page.eval(`document.querySelector('#tree .trow.sel .name').textContent`), "Customers");

    await page.rowKey("Orders", null, { exact: true });
    await page.press("Enter", ["Alt"]);
    await page.waitFor(`document.querySelector('.tab.on .tab-name').textContent === 'Rows of dbo.Orders'`);
    assert.deepEqual(await tabs(page), ["~Rows of dbo.Orders"], "the next one takes its place");
  });

  it("keeps the preview once somebody writes in it", async () => {
    await editorHasFocus(page);
    await page.type("-- mine");
    await page.waitFor(`!document.querySelector('.tab.on.preview')`);
    await page.rowKey("Customers", null, { exact: true });
    await page.press("Enter", ["Alt"]);
    await page.waitFor(`document.querySelectorAll('.tabs .tab').length === 2`);
    assert.deepEqual(await tabs(page), ["Rows of dbo.Orders", "~Rows of dbo.Customers"]);
  });

  it("tells no value, an empty text and the word NULL apart", async () => {
    await newQuery(page);
    await run(page, "SELECT '' AS a, 'NULL' AS b, NULL AS c, '  x' AS d");
    const look = await page.eval(
      `[...document.querySelectorAll('.result-grid tr[aria-rowindex="2"] td')].map(cell => [cell.textContent, !!cell.querySelector('.no-value')])`,
    );
    assert.deepEqual(look.slice(0, 2), [
      ["empty text", true],
      ["NULL", false],
    ]);
    await page.eval(`document.getElementById('result-grid').focus()`);
    await page.press("ArrowRight");
    await page.waitFor(`document.querySelector('.marked-value')?.textContent.includes('4 characters')`);
  });

  it("walks to the last row, which is fetched on the way", async () => {
    await run(page, "SELECT * FROM dbo.Customers");
    await page.waitFor(`document.getElementById('result-grid')`);
    await page.eval(`document.getElementById('result-grid').focus()`);
    await page.press("End", ["Ctrl"]);
    await page.waitFor(`document.querySelector('tr[aria-rowindex="501"] td')?.textContent`);
    const [id] = await cells(page, 500);
    assert.equal(id, "1500");
    // Expect: the marked value is in sight, below the heading.
    const isInSight = await page.eval(`(() => {
      const cell = document.getElementById('marked-cell').getBoundingClientRect();
      const grid = document.getElementById('result-grid').getBoundingClientRect();
      return cell.bottom <= grid.bottom && cell.top >= grid.top + 26 && cell.right <= grid.right + 1; })()`);
    assert.ok(isInSight);
    // Expect: only the rows in sight are in the page.
    assert.ok((await page.eval(`document.querySelectorAll('.result-grid tbody tr').length`)) < 80);
  });

  it("says that more rows exist, and gets them when asked", async () => {
    assert.match(await page.text(".result-foot"), /More rows exist\. These are the first 500\./);
    await pressButton(page, ".result-foot .btn", "Run again for 2,500");
    await page.waitFor(`document.querySelector('.result-choices')?.textContent.includes('1240 rows')`);
    assert.doesNotMatch(await page.text(".query-output"), /More rows exist/);
  });

  it("runs only what is selected, and says so on the button", async () => {
    await page.press("2", ["Ctrl"]);
    await editorHasFocus(page);
    await write(page, "SELECT 1 AS one;\nSELECT 2 AS two;");
    assert.doesNotMatch(await page.text("#query-run"), /selection/);
    await page.press("Home", ["Shift"]);
    await page.waitFor(`document.getElementById('query-run').textContent.includes('selection')`);
    await page.press("Enter", ["Ctrl"]);
    await page.waitFor(`document.querySelector('.result-grid thead')?.textContent.includes('two')`);
    await page.waitFor(`document.querySelector('.run-end')?.textContent`);
    assert.equal((await resultTabs(page)).filter((name) => name.startsWith("Result")).length, 1);
  });

  it("underlines an error in the text, until the text changes", async () => {
    await run(page, "SELECT 1;\nSELECT * FROM dbo.Nowhere;");
    await page.waitFor(
      `document.querySelector('.run-messages .is-error') || document.querySelector('.result-choices .t-bad')`,
    );
    await page.eval(`[...document.querySelectorAll('.result-choices button')].at(-1).click()`);
    await page.waitFor(`document.querySelector('.run-messages .is-error')`);
    assert.match(await page.text(".run-messages"), /Line 2/);
    await page.waitFor(`!!${editor(".sql-error")}`);
    await pressButton(page, ".run-messages .link", "Line 2");
    await editorHasFocus(page);
    await page.type("x");
    await page.waitFor(`!${editor(".sql-error")}`);
  });

  it("fetches nothing but the query when the query changes", async () => {
    const asked = async () => (await wire.calls("connections")).length;
    await new Promise((resolve) => setTimeout(resolve, 500));
    const before = await asked();
    await run(page, "SELECT 1 AS one");
    await new Promise((resolve) => setTimeout(resolve, 300));
    assert.equal(await asked(), before);
  });

  it("can be stopped, and says how that ended", async () => {
    await write(page, "WAITFOR DELAY '00:01:00'");
    await page.press("Enter", ["Ctrl"]);
    await page.waitFor(`document.getElementById('query-run').textContent.includes('Stop')`);
    await page.waitFor(`document.querySelector('.query-output .wait')`);
    await pressButton(page, "#query-run");
    await page.waitFor(`document.querySelector('.run-end')?.textContent.includes('Cancelled')`);
  });
});

describe("Changes", { skip }, () => {
  let page;
  eachFresh((started) => ({ page } = started));
  const openTransaction = async () => {
    await run(page, "UPDATE dbo.Customers SET Name = 'x' WHERE Id = 1");
    await page.waitFor(`document.querySelector('.query-transaction')`);
  };

  it("are kept only once somebody commits them", async () => {
    await newQuery(page);
    await openTransaction();
    assert.match(await page.text(".query-transaction"), /7 rows changed/);
    assert.ok(await page.eval(`document.getElementById('query-mode').disabled`));
    await pressButton(page, "#query-commit");
    await page.waitFor(`!document.querySelector('.query-transaction')`);
    await editorHasFocus(page); // a second Enter must not run or commit anything again
  });

  it("are not thrown away by closing the tab without a word", async () => {
    await openTransaction();
    await page.press("w", ["Ctrl"]);
    await page.waitFor(`document.activeElement?.id === 'safe-answer'`);
    assert.match(await page.text(".question"), /a transaction is open.*rolls it back/s);
    await page.press("Enter");
    await page.waitFor(`!document.querySelector('.question')`);
    assert.equal((await tabs(page)).length, 1);
    await editorHasFocus(page);
    await page.press("Backspace", ["Ctrl", "Shift"]);
    await page.waitFor(`!document.querySelector('.query-transaction')`);
  });

  it("can each be kept at once, when that is chosen", async () => {
    await pressButton(page, "#query-mode");
    await page.waitFor(`document.querySelector('.menu')`);
    await page.press("ArrowDown");
    await page.press("Enter");
    await page.waitFor(
      `document.getElementById('query-mode').textContent.includes('Keep each change at once')`,
    );
    await run(page, "UPDATE dbo.Customers SET Name = 'y' WHERE Id = 1");
    assert.equal(await page.eval(`!!document.querySelector('.query-transaction')`), false);
  });

  it("are asked about before a text that makes them runs a second time", async () => {
    await run(page, "DELETE FROM dbo.Orders WHERE Id = 1; SELECT * FROM dbo.Customers");
    await page.waitFor(`document.querySelector('.result-foot .btn')`);
    await pressButton(page, ".result-foot .btn", "Run again");
    await page.waitFor(`document.querySelector('.question')?.textContent.includes('second time')`);
    await page.waitFor(`document.activeElement?.id === 'safe-answer'`);
    await page.press("Escape");
    await page.waitFor(`!document.querySelector('.question')`);
  });
});

describe("A query on a live database", { skip }, () => {
  let page;
  eachFresh((started) => ({ page } = started));

  it("says why it may not run, and sends nothing until that is allowed", async () => {
    await command(page, "New query", "Billing, billing-dev");
    await page.waitFor(`document.getElementById('sql-editor')`);
    await run(page, "SELECT 1 AS one");
    // The same connection becomes live while the query is open.
    await command(page, "Environment: live, for Billing only");
    await page.waitFor(
      `document.querySelector('.query-right')?.textContent.includes('can change data here')`,
    );
    assert.ok(await page.eval(`document.getElementById('query-run').disabled`));
    assert.match(await page.text("#query-run"), /Run on live/);

    await pressButton(page, ".query-bar .btn", "Allow for this session");
    await page.waitFor(`document.querySelector('.allow-question')`);
    await pressButton(page, "#do-not-allow");
    await page.waitFor(`!document.querySelector('.allow-question')`);
    assert.ok(await page.eval(`document.getElementById('query-run').disabled`));

    await pressButton(page, ".query-bar .btn", "Allow for this session");
    await page.waitFor(`document.querySelector('.allow-question')`);
    await pressButton(page, ".allow-question .btn", "Allow until I disconnect");
    await page.waitFor(`!document.getElementById('query-run').disabled`);
    assert.match(await page.text(".query-bar"), /server permits writes/);
  });

  it("never sends a statement that changes something", async () => {
    await page.press("2", ["Ctrl"]);
    await editorHasFocus(page);
    await run(page, "DELETE FROM dbo.Customers");
    await page.waitFor(`document.querySelector('.run-messages .is-error')`);
    assert.match(await page.text(".run-messages"), /Nothing was sent to the server/);
  });
});

describe("The text of a query", { skip }, () => {
  let page, demo;
  eachFresh((started) => ({ page, demo } = started));

  it("stays with its tab, with the cursor and what can be undone", async () => {
    await newQuery(page);
    await page.type("SELECT 1");
    await newQuery(page);
    await page.type("SELECT 2");
    await page.press("PageUp", ["Ctrl"]);
    await editorHasFocus(page);
    assert.equal(await textIn(page), "SELECT 1");
    await page.type("1");
    assert.equal(await textIn(page), "SELECT 11");
    await page.press("z", ["Ctrl"]);
    assert.notEqual(await textIn(page), "SELECT 11");
    await write(page, "SELECT 11");
  });

  it("comes back with a closed tab", async () => {
    await page.press("w", ["Ctrl"]);
    await page.waitFor(`document.querySelectorAll('.tabs .tab').length === 1`);
    await page.press("t", ["Ctrl", "Shift"]);
    await page.waitFor(`document.querySelectorAll('.tabs .tab').length === 2`);
    await editorHasFocus(page);
    assert.equal(await textIn(page), "SELECT 11");
    await run(page);
    assert.match((await resultTabs(page))[0], /1 row/);
  });

  it("is there again after the window was loaded anew", async () => {
    await page.press("w", ["Ctrl"]);
    await new Promise((resolve) => setTimeout(resolve, 900)); // it is saved after a moment
    await page.goto(demo.url);
    await page.waitFor(`document.querySelectorAll('.tabs .tab').length === 1`);
    assert.equal(await textIn(page), "SELECT 2");
    // Expect: the closed one is in the menu, and opens from there.
    await command(page, "Closed queries: SELECT 11");
    await page.waitFor(`document.querySelectorAll('.tabs .tab').length === 2`);
    assert.equal(await textIn(page), "SELECT 11");
  });

  it("outlives its connection, and asks for another place", async () => {
    await page.core("deleteConnection", { profile: "p-billing" }).catch(() => {});
    await page.waitFor(`!document.querySelector('.tabs .tab')`);
    await command(page, "Closed queries: SELECT 11");
    await page.waitFor(`document.querySelector('.palette')?.textContent.includes('Open Query 1 in')`);
    await page.press("Escape");
    assert.equal(await page.eval(`document.querySelectorAll('.tabs .tab').length`), 0);
  });

  it("can be left by keyboard: Tab indents, and after Escape it leaves", async () => {
    await page.rowKey("fleet-dev", "Enter");
    await command(page, "New query…", "fleet-dev,");
    await page.waitFor(`document.querySelector('.palette-head')?.textContent.includes('New query in')`);
    await page.waitFor(`document.querySelector('#palette-list [aria-selected=true]')`);
    await page.press("Enter"); // the first of its databases
    await editorHasFocus(page);
    await page.press("Tab");
    assert.equal(await textIn(page), "    ");
    await page.press("Escape");
    await page.press("Tab");
    await page.waitFor(`document.activeElement?.id !== 'sql-editor'`);
  });
});
