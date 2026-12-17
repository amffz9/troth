// A server that presents another certificate than the remembered one (design
// §3.1), which every restart of a container without its own certificate causes.
// Accepting it must be one clear step, and must never accept a certificate the
// user has not seen.
import assert from "node:assert/strict";
import { after, before, describe, it } from "node:test";
import { command, footOf, pressButton, reloadList, rowWords, session, skip } from "./scene.mjs";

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

  /** The buttons under the explanation of the selected row. */
  const stepsOffered = () =>
    page.eval(`[...document.querySelectorAll('#tree-foot button')].map(b => b.getAttribute('aria-label'))`);

  it("the row says that the certificate changed, and the only step offered is to review it", async () => {
    assert.equal(await rowWords(page, "restarted-dev"), "certificate changed");
    assert.match(await footOf(page, "restarted-dev"), /certificate/);
    assert.deepEqual(await stepsOffered(), ["Review…: restarted-dev"]);
  });

  it("Enter on the row opens the page with both certificates in full, and sends nothing", async () => {
    await page.rowKey("restarted-dev", "Enter");
    await page.waitFor(`document.querySelector('.certificate')`, 3000, "certificate page");
    assert.match(await page.text(".place.here"), /restarted-dev/);
    const text = (await page.text(".certificate")).replace(/\s+/g, " ");
    for (const part of [
      "Did you restart the server at 127.0.0.1:1470?",
      "another certificate than the one that Troth remembers. No login was sent.",
      "If you did not restart it, something else may be answering at this address.",
    ])
      assert.ok(text.includes(part), part);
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

  it("the command palette reviews it too, and Not now leaves everything as it was", async () => {
    await pressButton(page, ".certificate button", "Not now");
    await page.waitFor(`!document.querySelector('.certificate')`);
    await command(page, "Review the changed certificate of restarted-dev");
    await page.waitFor(`document.querySelector('.certificate')`, 3000, "certificate page");
    assert.equal((await wire.calls("acceptCertificate")).length, 0);
  });

  it("a certificate that changes again behind the page must be looked at before it can be accepted", async () => {
    // Act: the server presents a third certificate while the page is open.
    const third = "c".repeat(64);
    await wire.change(
      "connections",
      `(reply) => { const c = reply.value.find(c => c.profile.id === "p-restarted"); if (c.certificateChange) c.certificateChange.presented = ${JSON.stringify(third)}; return reply; }`,
    );
    await reloadList(page);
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
    await pressButton(page, ".certificate-moved button", "Show the new certificate");
    await page.waitFor(`document.getElementById('cert-presented').textContent === ${JSON.stringify(third)}`);
    await pressButton(page, "#accept-certificate");
    // Expect: exactly the value on screen was sent; the error is shown and nothing connects.
    await page.waitFor(
      `document.querySelector('.panel [role=alert]')?.textContent.includes('certificate changed since it was shown')`,
      3000,
      "refusal shown",
    );
    assert.deepEqual(await wire.calls("acceptCertificate"), [{ profile: "p-restarted", presented: third }]);
    assert.equal((await wire.calls("connect")).length, 0);
    await wire.unchange("connections");
  });

  it("Accept and connect sends the certificate on screen, connects, and still compares the databases", async () => {
    await reloadList(page);
    await page.waitFor(`document.querySelector('.certificate-moved')`);
    await pressButton(page, ".certificate-moved button", "Show the new certificate");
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
    assert.equal(await page.eval(`!!document.querySelector('.different')`), false);
    await pressButton(page, ".messages button", "Review");
    await page.waitFor(`document.querySelector('.different')`);
    assert.deepEqual((await wire.calls("acceptCertificate")).at(-1), {
      profile: "p-restarted",
      presented: shown.presented,
    });
    assert.equal((await wire.calls("connect")).length, 1);
    assert.equal(await rowWords(page, "restarted-dev"), "", "connected");
    assert.equal(await rowWords(page, "Metrics"), "different database");
    assert.match(await page.text(".different"), /Another database answers to the name Metrics/);
    assert.ok(!(await page.text(".different")).includes("Accept all"), "there is only one");
    // Expect: Tickets itself did not change.
    const databases = (await page.core("connections")).value.find(
      (c) => c.profile.id === "p-restarted",
    ).databases;
    assert.deepEqual(
      databases.map((d) => d.identity),
      ["matching", "changed"],
    );
  });

  it("a remote server whose certificate does not verify shows the reason and another try, with nothing to accept", async () => {
    assert.equal(await rowWords(page, "eu-main"), "certificate refused");
    assert.match(await footOf(page, "eu-main"), /The certificate is for old\.example\.com/);
    assert.deepEqual(await stepsOffered(), ["Try again: eu-main"]);
    await page.rowKey("eu-main", "Enter");
    await pause(500);
    assert.equal(await page.eval(`!!document.querySelector('.certificate')`), false);
    assert.equal(
      (await wire.calls("acceptCertificate")).length,
      2,
      "only the two accepts of the tests above",
    );
  });
});
