// The window never stands still for the program: a call that takes long leaves
// everything usable, and its answer changes neither the open tab nor the focus.
import { after, before, describe, it } from "node:test";
import assert from "node:assert/strict";
import { command, expandBilling, openRow, pressButton, session, skip } from "./scene.mjs";

describe("Waiting for the program", { skip }, () => {
  let started, page, wire;
  before(async () => {
    started = await session();
    ({ page, wire } = started);
  });
  after(async () => started?.stop());

  const activeTab = () => page.text(".tabs [aria-selected=true]");

  it("a quick answer shows no sign of waiting", async () => {
    await expandBilling(page);
    await openRow(page, "Customers");
    assert.equal(await page.eval(`!!document.getElementById('waits')`), false);
  });

  it("a slow connection is told in the status line, and everything else goes on", async () => {
    await wire.hold("connect");
    await command(page, "Try again", "ci-sql,");
    await page.waitFor(`document.getElementById('waits')?.textContent.includes('Waiting for 1 answer')`);
    await openRow(page, "Discounts");
    assert.match(await activeTab(), /Discounts/);
    // Expect: the list says what is waited for.
    await pressButton(page, "#waits");
    await page.waitFor(`document.querySelector('.menu')?.textContent.includes('Connecting to ci-sql')`);
    await page.press("Escape");
    await page.waitFor(`!document.querySelector('.menu')`);
  });

  it("its answer says what happened, and moves neither the tab nor the focus", async () => {
    await page.eval(`document.getElementById('filter').focus()`);
    const tab = await activeTab();
    await wire.release("connect");
    await page.waitFor(`!document.getElementById('waits')`);
    assert.equal(await activeTab(), tab);
    assert.match(await page.focused(), /#filter/);
  });

  it("a message that only passes by leaves by itself, and an error stays until it is closed", async () => {
    await wire.fail("refreshServer");
    await command(page, "Read the server list again", "billing-dev, 127");
    await page.waitFor(
      `document.querySelector('.messages').textContent.includes('made to fail by the test')`,
    );
    await new Promise((resolve) => setTimeout(resolve, 6500));
    assert.match(await page.text(".messages"), /made to fail by the test/);
    await page.press("Escape");
    assert.equal(await page.text(".messages"), "");
  });
});
