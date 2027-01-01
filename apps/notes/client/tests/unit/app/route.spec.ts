import test from "node:test";
import assert from "node:assert/strict";
import { parseRoute, routeAddress, routeTitle, type Route } from "../../../src/app/route.js";

const at = (address: string) => new URL(address, "https://notes.example");

test("each view's address names that view again", () => {
  const routes: Route[] = [
    { scope: "all", query: "", noteId: null, writing: false },
    { scope: "inbox", query: "", noteId: null, writing: false },
    { scope: "all", query: "#house/garden größe & more", noteId: null, writing: false },
    { scope: "all", query: "", noteId: "01JDE2Q7K0000000000000000A", writing: false },
    { scope: "inbox", query: "plumber", noteId: "01JDE2Q7K0000000000000000A", writing: false },
    { scope: "tag:house/garden", query: "", noteId: null, writing: false },
    { scope: "tag:größe/2026", query: "roses", noteId: null, writing: false },
    { scope: "tag:house", query: "", noteId: "01JDE2Q7K0000000000000000A", writing: false },
    { scope: "inbox", query: "plumber", noteId: "01JDE2Q7K0000000000000000A", writing: true },
    { scope: "trash", query: "", noteId: null, writing: false },
    { scope: "trash", query: "hose", noteId: null, writing: false },
    { scope: "trash", query: "", noteId: "01JDE2Q7K0000000000000000A", writing: false },
  ];
  for (const route of routes) {
    const address = routeAddress(route);
    assert.deepEqual(parseRoute(at(address), { scope: route.scope, depth: 0 }), route, address);
  }
  assert.equal(routeAddress({ scope: "inbox", query: "a b", noteId: null, writing: false }), "/inbox?q=a+b");
  assert.equal(routeAddress({ scope: "inbox", query: "", noteId: "n1", writing: false }), "/notes/n1");
  assert.equal(routeAddress({ scope: "inbox", query: "", noteId: "n1", writing: true }), "/notes/n1/write");
  assert.equal(routeAddress({ scope: "tag:house/garden", query: "", noteId: null, writing: false }), "/tags/house/garden");
  assert.equal(routeAddress({ scope: "tag:größe", query: "", noteId: null, writing: false }), "/tags/gr%C3%B6%C3%9Fe");
});

test("a tag's address is read as the tag is written in notes", () => {
  assert.deepEqual(parseRoute(at("/tags/House/Garden"), null), { scope: "tag:house/garden", query: "", noteId: null, writing: false });
  assert.deepEqual(parseRoute(at("/tags/gr%C3%B6%C3%9Fe?q=x"), null), { scope: "tag:größe", query: "x", noteId: null, writing: false });
  // A note opened from a tag goes back to it.
  assert.equal(parseRoute(at("/notes/n1"), { scope: "tag:house", depth: 1 })?.scope, "tag:house");
  assert.equal(parseRoute(at("/notes/n1"), { scope: "tag:" as "all", depth: 1 })?.scope, "all");
});

test("the new note address opens in All notes", () => {
  assert.deepEqual(parseRoute(at("/new"), null), { scope: "all", query: "", noteId: null, writing: false });
});

test("a note's address opens in All notes unless history says otherwise", () => {
  assert.deepEqual(parseRoute(at("/notes/n1"), null), { scope: "all", query: "", noteId: "n1", writing: false });
  assert.equal(parseRoute(at("/notes/n1"), { scope: "inbox", depth: 2 })?.scope, "inbox");
  // The address's own scope wins over what history kept.
  assert.equal(parseRoute(at("/"), { scope: "inbox", depth: 1 })?.scope, "all");
});

test("other addresses are not the app's", () => {
  for (const path of ["/nothing", "/notes", "/notes/", "/notes/a/b", "/notes/a/write/b", "/notes//write", "/inbox/x", "/tags", "/tags/", "/tags/a//b", "/tags/a/", "/tags/%E0", "/trash/x"]) assert.equal(parseRoute(at(path), null), null, path);
});

test("the page title names the view", () => {
  assert.equal(routeTitle({ scope: "all", query: "", noteId: null, writing: false }, undefined), "A4 Notes");
  assert.equal(routeTitle({ scope: "inbox", query: "", noteId: null, writing: false }, undefined), "Inbox – A4 Notes");
  assert.equal(routeTitle({ scope: "all", query: " garden ", noteId: null, writing: false }, undefined), "“garden” – A4 Notes");
  assert.equal(routeTitle({ scope: "all", query: "garden", noteId: "n1", writing: false }, "Garden plans"), "Garden plans – A4 Notes");
  assert.equal(routeTitle({ scope: "all", query: "", noteId: "n1", writing: false }, undefined), "A4 Notes");
  assert.equal(routeTitle({ scope: "tag:house/garden", query: "", noteId: null, writing: false }, undefined), "#house/garden – A4 Notes");
  assert.equal(routeTitle({ scope: "tag:house", query: "roses", noteId: null, writing: false }, undefined), "“roses” in #house – A4 Notes");
  assert.equal(routeTitle({ scope: "trash", query: "", noteId: null, writing: false }, undefined), "Trash – A4 Notes");
  assert.equal(routeTitle({ scope: "trash", query: "hose", noteId: null, writing: false }, undefined), "“hose” in Trash – A4 Notes");
});
