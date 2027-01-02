// Plays Wikidata for the tests: two works with coordinates, whatever the
// question.
import { createServer } from "node:http";

const works = [
  ["Q11", "Church of the Light", "Point(135.5372 34.8186)"],
  ["Q12", "Azuma House", "Point(135.4922 34.6137)"],
];
const bindings = works.flatMap(([id, label, coordinates]) => {
  const item = { value: `http://www.wikidata.org/entity/${id}` };
  return [{ item, label: { value: label }, labelLang: { value: "en" } }, { item, coordinates: { value: coordinates } }];
});

createServer((_, response) => {
  response.setHeader("Content-Type", "application/sparql-results+json");
  response.end(JSON.stringify({ results: { bindings } }));
}).listen(8095, "localhost");
