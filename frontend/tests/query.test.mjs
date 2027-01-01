// Queries: writing one, its suggestions, running it, its results, what happens
// to changes, and that no text is lost.
import { after, before, describe, it } from "node:test";
import assert from "node:assert/strict";
import { command, expandBilling, pressButton, requestToClose, session, skip } from "./scene.mjs";
import { installInPage, wireInto } from "./wire.mjs";
import {
  cells,
  editor,
  editorHasFocus,
  newQuery,
  resultTabs,
  run,
  suggestions,
  tabs,
  textIn,
  waitForSuggestion,
  write,
} from "./queryscene.mjs";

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

  it("says why a name is not among them", async () => {
    await page.press("i", ["Ctrl"]);
    await page.waitFor(`document.querySelector('#details h2')?.textContent === 'Why these suggestions'`);
    await write(page, "SELECT * FROM dbo.Customers AS c WHERE EXISTS (SELECT ");
    await page.waitFor(
      `document.getElementById('details').textContent.includes('They belong to the outer query')`,
    );
    await write(page, "SELECT * FROM ");
    await page.waitFor(`document.getElementById('details').textContent.includes('Expected at the cursor')`);
    await page.waitFor(`!document.getElementById('details').textContent.includes('outer query')`);
    await page.press("i", ["Ctrl"]);
    await page.waitFor(`!document.getElementById('details')`);
  });

  it("writes a * out as the names of its columns", async () => {
    const written = /^SELECT Id(, \w+)+ FROM dbo\.Orders$/;
    const noStar = `!${editor(".cm-content")}.textContent.includes('*')`;
    // With Alt+Enter, from anywhere on the line of the *.
    await write(page, "SELECT * FROM dbo.Orders");
    await page.press("Enter", ["Alt"]);
    await page.waitFor(noStar, 3000, "the * is written out");
    assert.match(await textIn(page), written);
    // As the one suggestion right after the *, when the list is asked for.
    await write(page, "SELECT * FROM dbo.Orders");
    await page.press("Home");
    for (let i = 0; i < "SELECT *".length; i++) await page.press("ArrowRight");
    await page.press(" ", ["Ctrl"]);
    await waitForSuggestion(page, "*");
    assert.deepEqual(await suggestions(page), ["**"]);
    await new Promise((resolve) => setTimeout(resolve, 150)); // it takes no key at once after it opens
    await page.press("Tab");
    await page.waitFor(noStar, 3000, "the suggestion is taken");
    assert.match(await textIn(page), written);
    // A * that multiplies stays, and Troth says so.
    await write(page, "SELECT Id * 2 FROM dbo.Orders");
    await page.press("Enter", ["Alt"]);
    await page.waitFor(`document.querySelector('.messages')?.textContent.includes('No * was written out')`);
    assert.equal(await textIn(page), "SELECT Id * 2 FROM dbo.Orders");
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
    await page.waitFor("document.querySelector('.run-end')", 5000, "a finished preview can be reused");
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

  it("filters all rows that were read, however far somebody scrolled", async () => {
    const filtered = async () => {
      await page.eval(`document.getElementById('result-grid').focus()`);
      await page.press("f", ["Ctrl"]);
      await page.waitFor(`document.activeElement?.id === 'result-find'`);
      assert.match(await page.text(".grid-tools [role=status]"), /^Searches the first 500 rows/);
      await page.type("1");
      await pressButton(page, ".grid-tools .btn", "Filter");
      await page.waitFor(`document.querySelector('.result-scope strong')`);
      const words = await page.text(".result-scope strong");
      await pressButton(page, ".result-scope .link", "Reset view");
      return words;
    };
    await run(page, "SELECT * FROM dbo.Customers  ");
    const before = await filtered(); // only the first rows have been in sight
    assert.match(before, / of 500 rows$/);
    await page.press("End", ["Ctrl"]);
    await page.waitFor(`document.querySelector('tr[aria-rowindex="501"] td')?.textContent`);
    assert.equal(await filtered(), before);
  });

  it("says when the results are no longer of the text, and which SQL they are of", async () => {
    assert.doesNotMatch(await page.text(".query-output"), /before your edit/);
    await write(page, "SELECT 1 AS other;");
    await page.waitFor(
      `document.querySelector('.query-output').textContent.includes('from the SQL before your edit')`,
    );
    assert.match(await page.text(".result-foot"), /Run the earlier SQL for 2,500/);
    const count = await page.eval(`document.querySelectorAll('.tabs .tab').length`);
    await pressButton(page, ".result-scope .link", "Open that SQL");
    await page.waitFor(`document.querySelectorAll('.tabs .tab').length === ${count + 1}`);
    await page.waitFor(`${editor(".cm-content")}?.textContent.includes('dbo.Customers')`);
    await page.press("w", ["Ctrl"]);
    await page.waitFor(`document.querySelectorAll('.tabs .tab').length === ${count}`);
    await run(page, "SELECT * FROM dbo.Customers");
    await page.waitFor(`!document.querySelector('.query-output').textContent.includes('before your edit')`);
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
  let page, wire, demo;
  eachFresh((started) => ({ page, wire, demo } = started));
  const openTransaction = async () => {
    await run(page, "UPDATE dbo.Customers SET Name = 'x' WHERE Id = 1");
    await page.waitFor(`document.querySelector('.query-transaction')`);
  };

  it("are kept only once somebody commits them", async () => {
    await newQuery(page);
    await openTransaction();
    assert.match(await page.text(".query-transaction"), /1 row changed/); // by its key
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

  it("are not thrown away by closing the window either", async () => {
    // Set up.
    await openTransaction();
    await requestToClose(page);

    // Expect: a question, and nothing closes until it is answered.
    await page.waitFor(`document.activeElement?.id === 'safe-answer'`);
    assert.match(await page.text(".question"), /a transaction is open.*rolls it back/s);
    assert.deepEqual(await wire.calls("closeWindow"), []);
    await pressButton(page, ".question .btn", "Roll back and close");
    await page.waitFor(`window.__wire.calls.some(call => call.method === 'closeWindow')`);
    // As Troth comes, it goes on when its window closes.
    assert.deepEqual(await wire.calls("closeWindow"), [{ ends: false }]);
    await wire.unchange("events");
    await pressButton(page, "#query-rollback");
    await page.waitFor(`!document.querySelector('.query-transaction')`);
  });

  it("and what was just typed is saved before the window closes", async () => {
    const closed = `window.__wire.calls.findLastIndex(call => call.method === 'closeWindow')`;
    const before = await page.eval(closed);
    await write(page, "SELECT 'typed last'");
    await requestToClose(page);
    // The first time, the page says that Troth keeps running, and holds the window for that.
    await page.waitFor(`document.querySelector('.question')?.textContent.includes('keeps running')`);
    assert.equal((await wire.calls("holdWindow")).length, 1);
    assert.equal(await page.eval(closed), before);
    // A choice that cannot be saved keeps the window, which says so.
    await wire.fail("setStaysRunning");
    await pressButton(page, ".question .btn", "Quit now and always");
    await page.waitFor(`document.body.textContent.includes('made to fail by the test')`);
    assert.equal(await page.eval(closed), before);
    await wire.unchange("events");
    await requestToClose(page);
    await page.waitFor(`document.querySelector('.question')?.textContent.includes('keeps running')`);
    await pressButton(page, ".question .btn", "Keep Troth running");
    await page.waitFor(`${closed} > ${before}`);
    const saved = `window.__wire.calls.findLastIndex(call =>
      call.method === 'saveQueries' && JSON.stringify(call.args).includes('typed last'))`;
    assert.ok(await page.eval(`${saved} >= 0 && ${saved} < ${closed}`));
    await wire.unchange("events");

    // The second time it just closes.
    const again = await page.eval(closed);
    await requestToClose(page);
    await page.waitFor(`${closed} > ${again}`);
    assert.equal((await wire.calls("holdWindow")).length, 2);
    await wire.unchange("events");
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

  it("are not forgotten when the window is loaded anew", async () => {
    // Set up: two open transactions. After loading, only the last tab is on show.
    for (let i = 0; i < 2; i++) {
      await newQuery(page);
      await openTransaction();
    }
    await page.goto(demo.url);
    await page.waitFor(`document.querySelector('.query-transaction')`);
    wire = await wireInto(page);

    // Expect: the question is about both.
    await requestToClose(page);
    await page.waitFor(`document.activeElement?.id === 'safe-answer'`);
    assert.match(await page.text(".question"), /Query \d+, Query \d+: a transaction is open/);
    await page.press("Escape");
  });
});

describe("A change of structure made in a query", { skip }, () => {
  let page;
  eachFresh((started) => ({ page } = started));

  it("is offered in suggestions once committed, without a refresh", async () => {
    await newQuery(page);
    await run(page, "ALTER TABLE dbo.Customers ADD Nickname nvarchar(50)");
    await page.waitFor(`document.querySelector('.query-transaction')`);
    await pressButton(page, "#query-commit");
    await page.waitFor(`!document.querySelector('.query-transaction')`);
    await write(page, "SELECT * FROM dbo.Customers AS c WHERE c.");
    await waitForSuggestion(page, "Nickname");
  });
});

describe("Unreadable query history", { skip }, () => {
  let page, demo;
  eachFresh((started) => ({ page, demo } = started));

  it("keeps open transactions reachable without writing over history", async () => {
    await newQuery(page);
    await run(page, "UPDATE dbo.Orders SET Total = 1");
    await page.waitFor("document.querySelector('.query-transaction')");
    await page.send("Page.addScriptToEvaluateOnNewDocument", {
      source: `(${installInPage})(); window.__wire.failures.savedQueries = 1;`,
    });
    await page.goto(demo.url);
    await page.waitFor("document.querySelector('.query-transaction')");
    await page.waitFor("document.body.textContent.includes('Query saving is paused')");
    await write(page, "SELECT 'leave this in memory'");
    await new Promise((resolve) => setTimeout(resolve, 1000));
    assert.equal(await page.eval("window.__wire.calls.some(call => call.method === 'saveQueries')"), false);
  });
});

describe("A query in a read-only database", { skip }, () => {
  let page;
  eachFresh((started) => ({ page } = started));

  it("warns about a writable login and runs reads without an approval prompt", async () => {
    await command(page, "New query", "Billing, billing-dev");
    await page.waitFor(`document.getElementById('sql-editor')`);
    await run(page, "SELECT 1 AS one");
    // The database becomes read-only while the query is open.
    await command(page, "Queries: Read-only, for Billing only");
    await page.waitFor("document.querySelector('.query-right')?.textContent.includes('Login can write')");
    assert.equal(await page.eval("document.getElementById('query-run').disabled"), false);
    await run(page, "SELECT 2 AS two");
    assert.match(await page.text(".query-bar"), /Login can write/);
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
