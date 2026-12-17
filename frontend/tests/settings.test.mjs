// The window's own settings: what they change, and that they are still there
// after a restart.
import { after, before, describe, it } from "node:test";
import assert from "node:assert/strict";
import { command, session, skip } from "./scene.mjs";

describe("The theme", { skip }, () => {
  let started, page;
  before(async () => {
    started = await session();
    page = started.page;
  });
  after(async () => started?.stop());

  /** Light or dark, judged by what is drawn and not by what is set. */
  const drawn = () =>
    page.eval(`(() => {
      const [red, green, blue] = getComputedStyle(document.getElementById('panel')).backgroundColor.match(/\\d+/g).map(Number);
      return red + green + blue > 380 ? 'light' : 'dark';
    })()`);
  const reload = async () => {
    await page.goto(started.demo.url);
    await page.waitFor(`document.querySelectorAll('.trow').length >= 8`);
  };

  it("follows the system until one is chosen", async () => {
    await page.theme(false);
    assert.equal(await drawn(), "light");
    await page.theme(true);
    assert.equal(await drawn(), "dark");
  });

  it("stays as chosen, whatever the system does, also after a restart", async () => {
    await page.theme(false);
    await command(page, "Theme: dark");
    await page.waitFor(`document.documentElement.dataset.theme === 'dark'`);
    assert.equal(await drawn(), "dark");
    await reload();
    assert.equal(await drawn(), "dark");
    await page.theme(true);
    await command(page, "Theme: light");
    await page.waitFor(`document.documentElement.dataset.theme === 'light'`);
    assert.equal(await drawn(), "light");
  });

  it("follows the system again when that is chosen", async () => {
    await command(page, "Theme: same as the system");
    await page.waitFor(`!document.documentElement.dataset.theme`);
    assert.equal(await drawn(), "dark");
    await page.theme(false);
    assert.equal(await drawn(), "light");
  });

  it("ignores stored settings that nobody can choose", async () => {
    await page.eval(`localStorage.setItem('troth.settings', '{"theme":"<b>","density":7,"showDev":"yes"}')`);
    await reload();
    assert.equal(await page.eval(`document.documentElement.dataset.theme ?? ''`), "");
    assert.equal(await page.eval(`document.querySelector('.trow').offsetHeight`), 24);
  });
});
