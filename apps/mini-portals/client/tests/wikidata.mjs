// Plays Wikidata for the tests: two works with coordinates, whatever the
// question. At /search it plays Nominatim, which knows two churches.
import { createServer } from "node:http";

const works = [
  ["Q11", "Church of the Light", "Point(135.5372 34.8186)"],
  ["Q12", "Azuma House", "Point(135.4922 34.6137)"],
];
const bindings = works.flatMap(([id, label, coordinates]) => {
  const item = { value: `http://www.wikidata.org/entity/${id}` };
  return [{ item, label: { value: label }, labelLang: { value: "en" } }, { item, coordinates: { value: coordinates } }];
});

const places = {
  "Church of the Light": [
    { osm_type: "way", osm_id: 1, lat: "40.9413551", lon: "-124.1112832", name: "Church of the Light", display_name: "Church of the Light, California, United States" },
  ],
  "光の教会": [
    { osm_type: "way", osm_id: 2, lat: "34.8185226", lon: "135.5371091", name: "Ibaraki Kasugaoka Church", display_name: "Ibaraki Kasugaoka Church, Osaka Prefecture, Japan" },
  ],
};

// The names looked for so far, which /asked tells.
const asked = [];

createServer((request, response) => {
  const url = new URL(request.url, "http://localhost");
  if (url.pathname === "/asked") {
    response.end(JSON.stringify(asked));
    return;
  }
  if (url.pathname === "/search") {
    asked.push(url.searchParams.get("q"));
    response.setHeader("Content-Type", "application/json");
    response.end(JSON.stringify(places[url.searchParams.get("q")] ?? []));
    return;
  }
  response.setHeader("Content-Type", "application/sparql-results+json");
  response.end(JSON.stringify({ results: { bindings } }));
}).listen(8095, "localhost");
