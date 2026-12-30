// What stays in place while a list scrolls covers what scrolls under it, also
// under the pointer: the colour of a hovered row is see-through, so it has to
// lie on the solid one and not replace it.
import { after, before, describe, it } from "node:test";
import { expandBilling, session, skip } from "./scene.mjs";
import { newQuery, run } from "./queryscene.mjs";

/** Expression: the middle of an element, to point at. */
const middleOf = (selector) =>
  `(() => { const box = document.querySelector(${JSON.stringify(selector)}).getBoundingClientRect(); return { x: box.x + box.width / 2, y: box.y + box.height / 2 }; })()`;

/** Moves the pointer onto an element, again if that has moved meanwhile. */
async function pointAt(page, selector) {
  for (let attempt = 1; attempt <= 10; attempt++) {
    await page.mouse("mouseMoved", await page.waitFor(middleOf(selector)));
    if (await page.eval(`!!document.querySelector(${JSON.stringify(selector + ":hover")})`)) return;
    await new Promise((resolve) => setTimeout(resolve, 100));
  }
  throw new Error("the pointer does not get onto " + selector);
}

/** Expression: whether the pointer is on the element and a solid colour lies behind it. */
const isSolid = (selector) =>
  `(() => { const element = document.querySelector(${JSON.stringify(selector)});
    const alpha = getComputedStyle(element).backgroundColor.split(/[,/]/)[3];
    return element.matches(":hover, :hover *") && (alpha === undefined || parseFloat(alpha) === 1); })()`;

describe("what stays in place while a list scrolls", { skip }, () => {
  let started, page;
  before(async () => {
    started = await session();
    page = started.page;
  });
  after(async () => started?.stop());

  it("covers the rows under it in the explorer while the pointer is on it", async () => {
    await expandBilling(page);
    // Again until it is so: the explorer may not be drawn in full yet.
    await page.waitFor(
      `(document.getElementById('tree').scrollTop = 130, document.querySelectorAll('.vstuck .trow').length >= 3)`,
      3000,
      "rows kept at the top",
    );
    const row = ".vstuck > :last-child .trow";
    await pointAt(page, row);
    await page.waitFor(isSolid(row), 3000, "a hovered row that hides the rows under it");
  });

  it("covers the cells under the row numbers of a result while the pointer is on the row", async () => {
    await newQuery(page);
    await run(page, "SELECT * FROM dbo.Orders");
    await page.waitFor(`!!document.querySelector('.result-grid tbody tr td')`, 8000, "rows of the result");
    await page.eval(`document.querySelector('.result-grid').scrollLeft = 77, 0`);
    const cell = ".result-grid tbody th[scope=row]";
    await pointAt(page, cell);
    await page.waitFor(isSolid(cell), 3000, "a hovered row number that hides the cells under it");
  });
});
