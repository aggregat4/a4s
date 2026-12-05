import test from "node:test";
import assert from "node:assert/strict";
import { parseRoute, routeAddress, routeTitle, type Route } from "../../../src/app/route.js";

const at = (address: string) => new URL(address, "https://notes.example");

test("each view's address names that view again", () => {
  const routes: Route[] = [
    { scope: "all", query: "", noteId: null },
    { scope: "inbox", query: "", noteId: null },
    { scope: "all", query: "#house/garden größe & more", noteId: null },
    { scope: "all", query: "", noteId: "01JDE2Q7K0000000000000000A" },
    { scope: "inbox", query: "plumber", noteId: "01JDE2Q7K0000000000000000A" },
  ];
  for (const route of routes) {
    const address = routeAddress(route);
    assert.deepEqual(parseRoute(at(address), { scope: route.scope, depth: 0 }), route, address);
  }
  assert.equal(routeAddress({ scope: "inbox", query: "a b", noteId: null }), "/inbox?q=a+b");
  assert.equal(routeAddress({ scope: "inbox", query: "", noteId: "n1" }), "/notes/n1");
});

test("a note's address opens in All notes unless history says otherwise", () => {
  assert.deepEqual(parseRoute(at("/notes/n1"), null), { scope: "all", query: "", noteId: "n1" });
  assert.equal(parseRoute(at("/notes/n1"), { scope: "inbox", depth: 2 })?.scope, "inbox");
  // The address's own scope wins over what history kept.
  assert.equal(parseRoute(at("/"), { scope: "inbox", depth: 1 })?.scope, "all");
});

test("other addresses are not the app's", () => {
  for (const path of ["/nothing", "/notes", "/notes/", "/notes/a/b", "/inbox/x"]) assert.equal(parseRoute(at(path), null), null, path);
});

test("the page title names the view", () => {
  assert.equal(routeTitle({ scope: "all", query: "", noteId: null }, undefined), "A4 Notes");
  assert.equal(routeTitle({ scope: "inbox", query: "", noteId: null }, undefined), "Inbox – A4 Notes");
  assert.equal(routeTitle({ scope: "all", query: " garden ", noteId: null }, undefined), "“garden” – A4 Notes");
  assert.equal(routeTitle({ scope: "all", query: "garden", noteId: "n1" }, "Garden plans"), "Garden plans – A4 Notes");
  assert.equal(routeTitle({ scope: "all", query: "", noteId: "n1" }, undefined), "A4 Notes");
});
