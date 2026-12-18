// How the parts of the model that differ by engine are written in the window:
// a routine's arguments and the database of a foreign key's far end.
import assert from "node:assert/strict";
import { after, before, describe, it } from "node:test";
import { argumentsOf } from "../src/text.ts";
import { expandBilling, openRow, session, skip } from "./scene.mjs";

describe("Engine-shaped names (no browser)", () => {
  it("a routine's identity arguments follow its name, and nothing else's signature does", () => {
    assert.equal(argumentsOf({ class: "function", signature: "x integer" }), "(x integer)");
    assert.equal(argumentsOf({ class: "procedure", signature: "" }), "");
    // MySQL keeps a constraint's type in the signature; that is no argument list.
    assert.equal(argumentsOf({ class: "constraint", signature: "UNIQUE" }), "");
  });
});

describe("A foreign key into another database", { skip }, () => {
  let started;
  before(async () => {
    started = await session();
  });
  after(async () => {
    await started?.stop();
  });

  it("names that database beside its table", async () => {
    const { page } = started;
    await expandBilling(page);
    await openRow(page, "Customers");
    const text = await page.text("#panel");
    assert.match(text, /in another database, not loaded Reference\.ref\.Regions/);
  });
});
