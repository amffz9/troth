// A server that presents another certificate than the remembered one (design
// §3.1), which every restart of a container without its own certificate causes.
// Accepting it must be one clear step, and must never accept a certificate the
// user has not seen.
import assert from "node:assert/strict";
import { after, before, describe, it } from "node:test";
import { command, pressButton, session, skip } from "./scene.mjs";

const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const acceptButton = `document.getElementById('accept-certificate')`;

describe("A changed server certificate", { skip }, () => {
  let started, page, wire, shown;
  before(async () => {
    started = await session();
    ({ page, wire } = started);
    const connections = (await page.core("connections")).value;
    shown = connections.find((c) => c.profile.id === "p-restarted").certificateChange;
  });
  after(async () => {
    await started?.stop();
  });

  it("the row says CERTIFICATE CHANGED with a Review action and no other", async () => {
    const row = await page.findRow("restarted-dev");
    assert.match(row, /⚠CERTIFICATE CHANGED/);
    const buttons = await page.eval(
      `[...[...document.querySelectorAll('.trow')].find(r => r.textContent.includes('restarted-dev')).querySelectorAll('button')].map(b => b.getAttribute('aria-label'))`,
    );
    assert.deepEqual(buttons, ["Review: changed certificate of restarted-dev"]);
  });

  it("Enter on the row opens the panel with both certificates in full, and sends nothing", async () => {
    await page.rowKey("restarted-dev", "Enter");
    await page.waitFor(`document.querySelector('.certificate-panel')`, 3000, "certificate panel");
    const text = (await page.text(".certificate-panel")).replace(/\s+/g, " ");
    assert.ok(text.includes("restarted-dev") && text.includes("127.0.0.1:1470"), text);
    assert.ok(
      text.includes(
        "This server presents a different certificate from the one remembered. No login was sent. SQL Server makes a new certificate each time it starts unless it has been given one, so this is expected after a restart. If you did not restart it, something else may be answering at this address.",
      ),
      text,
    );
    // Expect: the remembered one above the presented one, each uncut.
    assert.equal(await page.text("#cert-remembered"), shown.remembered);
    assert.equal(await page.text("#cert-presented"), shown.presented);
    const places = await page.eval(
      `['cert-remembered', 'cert-presented'].map(id => { const e = document.getElementById(id); const r = e.getBoundingClientRect(); return { left: r.left, top: r.top, cut: e.scrollWidth > e.clientWidth }; })`,
    );
    assert.ok(
      places[0].left === places[1].left && places[0].top < places[1].top && !places[0].cut && !places[1].cut,
      JSON.stringify(places),
    );
    await pause(300);
    assert.deepEqual([await wire.calls("acceptCertificate"), await wire.calls("connect")], [[], []]);
  });

  it("the command palette reviews it too, and Close leaves everything as it was", async () => {
    await pressButton(page, ".certificate-panel button", "Close");
    await page.waitFor(`!document.querySelector('.certificate-panel')`);
    await command(page, "Review the changed certificate of restarted-dev");
    await page.waitFor(`document.querySelector('.certificate-panel')`, 3000, "certificate panel");
    assert.equal((await wire.calls("acceptCertificate")).length, 0);
  });

  it("a certificate that changes again behind the panel must be looked at before it can be accepted", async () => {
    // Act: the server presents a third certificate while the panel is open.
    const third = "c".repeat(64);
    await wire.change(
      "connections",
      `(reply) => { const c = reply.value.find(c => c.profile.id === "p-restarted"); if (c.certificateChange) c.certificateChange.presented = ${JSON.stringify(third)}; return reply; }`,
    );
    await pressButton(page, ".explorer-head button", "Refresh");
    // Expect: the old value stays on screen, said to be old, and cannot be sent.
    await page.waitFor(`document.querySelector('.certificate-moved')`, 3000, "notice");
    assert.match(
      await page.text(".certificate-moved"),
      /presented another certificate since this one was shown/,
    );
    assert.equal(await page.text("#cert-presented"), shown.presented);
    assert.equal(await page.eval(`${acceptButton}.disabled`), true);
    await page.eval(`${acceptButton}.click()`);
    assert.equal((await wire.calls("acceptCertificate")).length, 0);

    // Act: look at the new one and accept that. The demo core never presented it, so it refuses.
    await pressButton(page, "#look-certificate");
    await page.waitFor(`document.getElementById('cert-presented').textContent === ${JSON.stringify(third)}`);
    await pressButton(page, "#accept-certificate");
    // Expect: exactly the value on screen was sent; the error is shown and nothing connects.
    await page.waitFor(
      `document.querySelector('.certificate-panel [role=alert]')?.textContent.includes('certificate changed since it was shown')`,
      3000,
      "refusal shown",
    );
    assert.deepEqual(await wire.calls("acceptCertificate"), [{ profile: "p-restarted", presented: third }]);
    assert.equal((await wire.calls("connect")).length, 0);
    await wire.unchange("connections");
  });

  it("Accept and connect sends the certificate on screen, connects, and still compares the databases", async () => {
    await pressButton(page, ".explorer-head button", "Refresh");
    await page.waitFor(`document.querySelector('.certificate-moved')`);
    await pressButton(page, "#look-certificate");
    await page.waitFor(
      `document.getElementById('cert-presented').textContent === ${JSON.stringify(shown.presented)}`,
    );
    await pressButton(page, "#accept-certificate");
    // Expect: the answer opens no page by itself. It says what there is to decide, and leads there.
    await page.waitFor(
      `document.querySelector('.messages').textContent.includes('Metrics is not the database seen before')`,
      5000,
      "the changed database of the new container",
    );
    assert.equal(await page.eval(`!!document.querySelector('.changed-databases')`), false);
    await pressButton(page, ".messages button", "Review");
    await page.waitFor(`document.querySelector('.changed-databases')`);
    assert.deepEqual((await wire.calls("acceptCertificate")).at(-1), {
      profile: "p-restarted",
      presented: shown.presented,
    });
    assert.equal((await wire.calls("connect")).length, 1);
    assert.match(await page.findRow("restarted-dev"), /●CONNECTED/);
    assert.match(await page.text(".changed-databases"), /1 database on this server/);
    // Expect: Tickets itself did not change.
    const databases = (await page.core("connections")).value.find(
      (c) => c.profile.id === "p-restarted",
    ).databases;
    assert.deepEqual(
      databases.map((d) => d.identity),
      ["matching", "changed"],
    );
  });

  it("a remote server whose certificate does not verify shows the reason and Retry, with nothing to accept", async () => {
    const row = await page.findRow("eu-main");
    assert.match(row, /⚠CERTIFICATE REFUSED/);
    assert.match(row, /The certificate is for old\.example\.com/);
    const buttons = await page.eval(
      `[...[...document.querySelectorAll('.trow')].find(r => r.textContent.includes('eu-main')).querySelectorAll('button')].map(b => b.getAttribute('aria-label'))`,
    );
    assert.deepEqual(buttons, ["Retry: eu-main"]);
    await page.rowKey("eu-main", "Enter");
    await pause(500);
    assert.equal(await page.eval(`!!document.querySelector('.certificate-panel')`), false);
    assert.equal(
      (await wire.calls("acceptCertificate")).length,
      2,
      "only the two accepts of the tests above",
    );
  });
});
