// AI assistants (MCP) in the settings: off at first, turned on and off by
// keyboard, databases shared one by one (also from a database's menu), and the
// assistants that are connected, which the user can end. The demo has Billing
// approved and one made-up assistant that connects whenever MCP is on.
import { after, before, describe, it } from "node:test";
import assert from "node:assert/strict";
import { command, pressButton, session, skip } from "./scene.mjs";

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
    // Expect: its two calls, counted, and the last tool it used.
    await page.waitFor(
      `document.querySelector('.assistants-sessions tbody tr td.number')?.textContent === '2'`,
      5000,
      "two calls",
    );
    assert.match((await sessions())[0], /search/);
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
    await page.eval(`(() => {
      const select = document.getElementById('mcp-approve');
      select.selectedIndex = [...select.options].findIndex(o => o.textContent === 'billing-dev / Audit');
      select.dispatchEvent(new Event('change', { bubbles: true }));
    })()`);
    await page.waitFor(`!document.getElementById('mcp-approve-button').disabled`);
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
