import test from "node:test";
import assert from "node:assert/strict";
import { derive } from "../../../src/domain/derive.js";
import { readFixtures } from "../helpers/fixtures.js";

type Fixture = {
  cases: { name: string; text: string; expected: { title?: string; tags?: string[]; wordCount?: number } }[];
};

for (const { file, fixture } of readFixtures<Fixture>("derive-fixtures")) {
  for (const c of fixture.cases) {
    test(`derive fixture ${file}: ${c.name}`, () => {
      const got = derive(c.text);
      if (c.expected.title !== undefined) assert.equal(got.title, c.expected.title);
      if (c.expected.tags !== undefined) assert.deepEqual(got.tags, c.expected.tags);
      if (c.expected.wordCount !== undefined) assert.equal(got.wordCount, c.expected.wordCount);
    });
  }
}
