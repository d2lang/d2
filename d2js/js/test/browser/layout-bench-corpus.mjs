// Shared, fixed inputs for native and packed-browser layout benchmarks.
import { readFileSync } from "node:fs";

const file = (name) => readFileSync(new URL("../../../../" + name, import.meta.url), "utf8");
const nodes = (count) => Array.from({ length: count }, (_, i) => "n" + i);
const chain = (count) => nodes(count).join(" -> ");

// Match BenchmarkLayoutLatency's nested-services input for native profiling.
const services = [];
for (let i = 0; i < 20; i++) {
  const service = "zone" + Math.floor(i / 4) + ".service" + i;
  services.push(service + " -> zone" + Math.floor((i + 1) / 4) + ".service" + (i + 1));
  services.push(service + " -> data.db" + (i % 3));
}

export const corpus = {
  "chain-10": chain(10),
  "flat-dag": "source -> a -> merge -> out\nsource -> b -> merge\na -> retry -> out\nb -> log",
  "cycle-12": chain(12) + " -> n0\nn2 -> n7\nn10 -> n4",
  "binary-tree-31": nodes(31)
    .slice(1)
    .map((n, i) => "n" + Math.floor(i / 2) + " -> " + n)
    .join("\n"),
  "nested-services": services.join("\n"),
  "shared-source": file("d2layouts/d2talalayout/testdata/shared-source.d2"),
  "shared-target": file("d2layouts/d2talalayout/testdata/shared-target.d2"),
  flipt: file("docs/examples/flipt/input.d2"),
  twitter: file("docs/examples/twitter/in.d2"),
  "japan-grid": file("docs/examples/japan-grid/japan.d2"),
  "chain-100": chain(100),
  "disconnected-120": Array.from({ length: 24 }, (_, i) => {
    const n = (role) => role + i;
    return [
      n("start") + " -> " + n("x") + " -> " + n("join") + " -> " + n("end"),
      n("start") + " -> " + n("y") + " -> " + n("join"),
    ].join("\n");
  }).join("\n"),
};
