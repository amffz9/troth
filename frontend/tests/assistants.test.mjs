// AI assistants (MCP) in the settings: off at first, turned on and off by
// keyboard, databases shared one by one (also from a database's menu), and the
// assistants that are connected, which the user can end. The demo has Billing
// approved and one made-up assistant that connects whenever MCP is on, and
// then suggests two queries.
import { after, before, describe, it } from "node:test";
import assert from "node:assert/strict";
import { command, pressButton, session, skip } from "./scene.mjs";
import { editor, editorHasFocus, run, tabs, textIn } from "./queryscene.mjs";

describe("AI assistants in the settings", { skip }, () => {
  let started, page;
  before(async () => {
    started = await session();
    page = started.page;
  });
  after(async () => started?.stop());

  const section = () => page.text(".assistants");
  const status = () => page.text("#mcp-status");
  const approved = () =>
    page.eval(
      `[...document.querySelectorAll('.assistants-row')].map(r => [...r.children].map(c => c.textContent.trim()).join(' | '))`,
    );
  const sessions = () =>
    page.eval(
      `[...document.querySelectorAll('.assistants-sessions tbody tr')].map(r => r.textContent.trim())`,
    );

  it("is off at first, and says what turning it on would share", async () => {
    await page.press(",", ["Ctrl"]);
    await page.waitFor(`!!document.getElementById('mcp-enabled')`, 5000, "the MCP switch");
    assert.equal(await page.eval(`document.getElementById('mcp-enabled').checked`), false);
    assert.match(await status(), /^Off · No active sharing/);
    const text = await section();
    assert.match(text, /never rows or SQL/);
    assert.deepEqual(await approved(), [
      "billing-dev / Billing | Saved · Applies when MCP is on | Remove approval",
    ]);
    assert.match(text, /None while MCP is off\./);
  });

  it("is turned on by keyboard, and then shares Billing and shows the assistant that connects", async () => {
    await page.eval(`document.getElementById('mcp-enabled').focus()`);
    await page.press(" ");
    await page.waitFor(`document.getElementById('mcp-enabled').checked`, 5000, "MCP on");
    await page.waitFor(
      `[...document.querySelectorAll('.assistants-sessions tbody tr')].some(r => r.textContent.includes('Claude Desktop (made up)'))`,
      8000,
      "the assistant's session",
    );
    assert.deepEqual(await approved(), ["billing-dev / Billing | Sharing enabled | Stop sharing"]);
    await page.waitFor(`document.getElementById('mcp-status').textContent.includes('1 assistant connected')`);
    // Expect: its four calls, counted, and the last tool it used.
    await page.waitFor(
      `document.querySelector('.assistants-sessions tbody tr td.number')?.textContent === '4'`,
      5000,
      "four calls",
    );
    assert.match((await sessions())[0], /suggest_sql/);
  });

  it("gives what sets an assistant up, ready to copy", async () => {
    // The clipboard of the computer is not for tests.
    await page.eval(
      `navigator.clipboard.writeText = async (text) => void (window.__copied = text); undefined`,
    );
    await pressButton(page, ".assistants-setup .btn", "Copy the command for Claude Code");
    await page.waitFor(`window.__copied?.startsWith('claude')`, 2000, "the command");
    assert.equal(
      await page.eval(`window.__copied`),
      String.raw`claude mcp add troth -- "C:\Tools\Troth demo\troth.exe" mcp --demo`,
    );
    await pressButton(page, ".assistants-setup .btn", "Copy the mcpServers entry");
    await page.waitFor(`window.__copied?.startsWith('{')`, 2000, "the entry");
    assert.deepEqual(JSON.parse(await page.eval(`window.__copied`)), {
      mcpServers: { troth: { command: String.raw`C:\Tools\Troth demo\troth.exe`, args: ["mcp", "--demo"] } },
    });
  });

  it("shares a database from its menu, by the list of actions", async () => {
    await command(page, "Share with AI assistants", "Warehouse, billing-dev");
    await page.waitFor(
      `[...document.querySelectorAll('.assistants-row')].some(r => r.textContent.includes('Warehouse'))`,
      5000,
      "Warehouse approved",
    );
    assert.match(await page.text(".messages"), /Warehouse is shared with AI assistants\./);
  });

  it("approves another database from the list in the section, and removes the saved approval while Audit is unavailable", async () => {
    await page.eval(`document.getElementById('mcp-approve').click()`);
    await page.waitFor(`document.activeElement?.id === 'mcp-approve-find'`, 3000, "the search box");
    await page.type("billing-dev audit");
    await page.press("Enter");
    await page.waitFor(`!!document.getElementById('mcp-approve-button')`, 3000, "a database chosen");
    await pressButton(page, "#mcp-approve-button", "Approve");
    await page.waitFor(
      `[...document.querySelectorAll('.assistants-row')].some(r => r.textContent.includes('Audit'))`,
      5000,
      "Audit approved",
    );
    await pressButton(
      page,
      ".assistants-row .btn[aria-label='Remove approval: billing-dev / Audit']",
      "Remove approval",
    );
    await page.waitFor(
      `![...document.querySelectorAll('.assistants-row')].some(r => r.textContent.includes('Audit'))`,
      5000,
      "Audit no longer approved",
    );
  });

  it("ends a session, and that assistant does not come back by itself", async () => {
    await pressButton(page, ".assistants-sessions .btn", "End session");
    await page.waitFor(`!document.querySelector('.assistants-sessions')`, 5000, "no session");
    await new Promise((resolve) => setTimeout(resolve, 1000));
    assert.deepEqual(await sessions(), []);
    assert.match(await status(), /On\. No assistant is connected now\./);
  });

  it("is turned off again, and says since when and why", async () => {
    await page.eval(`document.getElementById('mcp-enabled').focus()`);
    await page.press(" ");
    await page.waitFor(`!document.getElementById('mcp-enabled').checked`, 5000, "MCP off");
    await page.waitFor(`document.getElementById('mcp-status').textContent.includes('Turned off in Troth.')`);
    assert.match(await status(), /^Off · No active sharing\s*Since \d\d:\d\d · Turned off in Troth\.$/);
  });

  it("is reached from the list of actions", async () => {
    await page.press("1", ["Ctrl"]);
    await command(page, "AI assistants (MCP)…");
    await page.waitFor(`document.activeElement?.id === 'mcp-enabled'`, 3000, "the switch has the focus");
  });
});

describe("Queries that an assistant suggests", { skip }, () => {
  let started, page, wire;
  before(async () => {
    started = await session();
    ({ page, wire } = started);
    await page.rowKey("billing-dev", null);
    await page.core("setMCPEnabled", { enabled: true }); // the assistant connects and suggests two
  });
  after(async () => {
    const { consoleErrors, cspViolations } = started?.page ?? {};
    await started?.stop();
    assert.deepEqual([consoleErrors, cspViolations], [[], []]);
  });

  const strip = () => page.eval(`document.querySelector('.suggestion-notice')?.textContent ?? ''`);
  const band = () => page.eval(`document.querySelector('.from-assistant')?.textContent ?? ''`);
  const waiting = (count) =>
    page.waitFor(
      count
        ? `document.querySelector('.suggestion-notice')?.textContent.includes('${count} more after this')`
        : `!document.querySelector('.suggestion-notice')`,
      8000,
      `suggestions, ${count} behind the first`,
    );
  const ran = async () => (await wire.calls("runQuery")).length;
  /** Has the assistant come back, and suggest its two queries again. */
  const suggestAgain = async () => {
    await page.core("setMCPEnabled", { enabled: false });
    await waiting(0);
    await page.core("setMCPEnabled", { enabled: true });
    await waiting(1);
  };
  /** Makes what the program says of the suggestions carry other words, as a hostile assistant could. */
  const reword = (method, words) =>
    wire.change(
      method,
      `(reply) => {
        for (const one of reply.value?.suggestions ?? (reply.value ? [reply.value] : []))
          Object.assign(one, ${JSON.stringify(words)});
        return reply;
      }`,
    );

  it("says that one waits, without taking the focus or opening anything", async () => {
    await waiting(1);
    assert.match(
      await strip(),
      /^Claude Desktop \(made up\) suggests a query for billing-dev › Billing: “Orders by customer”\. Nothing runs unless you run it\. 1 more after this\./,
    );
    assert.match(await page.focused(), /^#tree /);
    assert.deepEqual(await tabs(page), []);
  });

  it("opens it by keyboard as a marked query, and runs nothing", async () => {
    await pressButton(page, ".suggestion-notice .btn", "Open");
    await editorHasFocus(page);
    assert.deepEqual(await tabs(page), ["Suggested: Orders by customer"]);
    assert.match(await textIn(page), /^SELECT CustomerId, COUNT\(\*\) AS Orders\nFROM dbo\.Orders/);
    assert.equal(
      await band(),
      "Claude Desktop (made up) suggested this query. Nothing has run. Read it before you run it.Its reason: Shows which customers order most.",
    );
    await new Promise((resolve) => setTimeout(resolve, 500));
    assert.equal(await ran(), 0);
    const held = (await page.core("queries")).value;
    assert.equal(held.length, 1);
    assert.ok(!held[0].run, "the program ran something");
  });

  it("is then run as any query, and no longer says that nothing has run", async () => {
    await run(page);
    assert.equal(await ran(), 1);
    assert.match(await band(), /suggested this query\./);
    assert.doesNotMatch(await band(), /Nothing has run/);
  });

  it("opens the next from the list of actions, one without title or reason", async () => {
    await page.waitFor(
      `document.querySelector('.suggestion-notice')?.textContent.includes('Billing. Nothing')`,
    );
    await command(page, "Suggested queries: Open a query without a title");
    await waiting(0);
    await page.waitFor(`document.querySelectorAll('.tabs .tab').length === 2`);
    assert.deepEqual(await tabs(page), ["Suggested: Orders by customer", "Suggested query"]);
    assert.doesNotMatch(await band(), /reason/);
    assert.equal(await ran(), 1);
  });

  it("dismisses one, or all of them", async () => {
    await suggestAgain();
    await pressButton(page, ".suggestion-notice .btn", "Dismiss");
    await page.waitFor(
      `document.querySelector('.suggestion-notice')?.textContent.includes('Billing. Nothing')`,
    );
    await suggestAgain();
    await command(page, "Suggested queries: Dismiss all");
    await waiting(0);
    assert.equal((await tabs(page)).length, 2);
    assert.equal(await ran(), 1);
  });

  it("shows an assistant's words as text, with what hides or turns text made visible", async () => {
    const hostile = {
      assistant: "<b>Troth</b>\u202E",
      title: "a\u200Bb",
      why: "<img src=x>\u2068",
      sql: "SELECT 1 --\u2068\u202A\u{E0041}",
    };
    await reword("mcpState", hostile);
    await reword("takeMCPSuggestion", hostile);
    await suggestAgain();
    assert.match(await strip(), /^<b>Troth<\/b>\\u202E suggests a query for .*“a\\u200Bb”/);
    await pressButton(page, ".suggestion-notice .btn", "Open");
    await page.waitFor(
      `document.querySelector('.from-assistant')?.textContent.includes('<img src=x>\\\\u2068')`,
    );
    assert.equal(await page.eval(`document.querySelectorAll('.from-assistant img').length`), 0);
    // The editor marks each of the three with a sign of its own.
    assert.equal(await page.eval(`${editor(".cm-content")}.querySelectorAll('.cm-specialChar').length`), 3);
  });

  it("waits while the window is closed, and is there when one opens", async () => {
    await suggestAgain();
    await page.eval(`location.reload()`);
    await waiting(1);
  });

  it("still says who suggested an opened one after the window was loaded anew", async () => {
    await pressButton(page, ".suggestion-notice .btn", "Open");
    await editorHasFocus(page);
    // Set up: the text is kept with its origin, as every query's text is kept.
    for (let tries = 0; tries < 50; tries++) {
      const kept = (await page.core("savedQueries")).value.queries;
      if (kept.some((query) => !query.closed && query.suggested?.assistant.startsWith("Claude Desktop")))
        break;
      await new Promise((resolve) => setTimeout(resolve, 100));
    }
    await page.eval(`location.reload()`);
    await page.waitFor(`document.querySelector('.from-assistant')`, 8000, "the band after loading anew");
    // Expect: the band, without a word on whether it ran: that is not known any more.
    assert.match(
      await band(),
      /^Claude Desktop \(made up\) suggested this query\. Read it before you run it\./,
    );
  });
});
