// The order of the actions that a typed text means (the command palette).
import assert from "node:assert/strict";
import { test } from "node:test";
import { matching } from "../src/commandmatch.ts";

const all = [
  { label: "Connection settings…", where: "billing-dev" },
  { label: "Disconnect", where: "billing-dev" },
  { label: "New query", where: "Billing, billing-dev" },
  { label: "Next tab", where: "Troth" },
  { label: "Settings…", where: "Troth" },
  { label: "Connection settings…", where: "qa-box" },
];
const found = (query) => matching(all, query).map(({ label, where }) => `${label} / ${where}`);

test("nothing typed keeps every action in its order", () => {
  assert.deepEqual(matching(all, "  "), all);
});

test("a name that begins with the text comes before names that only contain it", () => {
  assert.deepEqual(found("settings"), [
    "Settings… / Troth",
    "Connection settings… / billing-dev",
    "Connection settings… / qa-box",
  ]);
});

test("things that fit equally well keep their order, and their actions stay together", () => {
  assert.deepEqual(found("n"), [
    "New query / Billing, billing-dev",
    "Next tab / Troth",
    "Settings… / Troth",
    "Connection settings… / billing-dev",
    "Disconnect / billing-dev",
    "Connection settings… / qa-box",
  ]);
});

test("words are found in what the action is about, after those found in the name", () => {
  assert.deepEqual(found("qa settings"), ["Connection settings… / qa-box"]);
  assert.deepEqual(found("billing"), [
    "Connection settings… / billing-dev",
    "Disconnect / billing-dev",
    "New query / Billing, billing-dev",
  ]);
});

test("the first letters of a name's words find it", () => {
  assert.deepEqual(found("nq"), ["New query / Billing, billing-dev"]);
  assert.deepEqual(found("zz"), []);
});
