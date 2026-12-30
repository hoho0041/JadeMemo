import { build } from "esbuild";
import { readFile, writeFile } from "node:fs/promises";

const outfile = "web/static/editor.js";
const result = await build({
  entryPoints: ["web/editor/editor.js"],
  bundle: true,
  format: "iife",
  target: "es2022",
  minify: true,
  legalComments: "inline",
  metafile: true,
  write: false,
  outfile,
});

const dependencies = new Set();
for (const [input, { bytesInOutput }] of Object.entries(result.metafile.outputs[outfile].inputs)) {
  const path = input.replaceAll("\\", "/");
  const index = path.lastIndexOf("node_modules/");
  if (index < 0 || !bytesInOutput) continue;
  const match = path.slice(index + "node_modules/".length).match(/^(@[^/]+\/[^/]+|[^/]+)/);
  if (match) dependencies.add(path.slice(0, index + "node_modules/".length) + match[0]);
}

const notices = await Promise.all([...dependencies].sort().map(async directory => {
  const license = await readFile(directory + "/LICENSE", "utf8");
  return directory.slice(directory.lastIndexOf("node_modules/") + "node_modules/".length) + "\n\n" + license.trim();
}));
const notice = "/*! Third-party licenses\n\n" + notices.join("\n\n---\n\n").replace(/\*\//g, "* /") + "\n*/\n";
await writeFile(outfile, notice + result.outputFiles[0].text);
