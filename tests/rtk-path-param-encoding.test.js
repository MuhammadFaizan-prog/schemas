const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const ts = require("typescript");
const { generateEndpoints } = require("@rtk-query/codegen-openapi");

// Run a committed codegen config on a two-route spec and evaluate each generated URL template.
async function urls(configName, queryArg) {
  const src = fs.readFileSync(path.join(__dirname, "../typescript/rtk", configName), "utf8");
  const mod = { exports: {} };
  new Function("module", "exports", ts.transpileModule(src, { compilerOptions: { module: 1 } }).outputText)(mod, mod.exports);
  const op = (operationId, ...names) => ({ get: { operationId, responses: { 200: { description: "ok" } },
    parameters: names.map((name) => ({ name, in: "path", required: true, schema: { type: "string" } })) } });
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "rtk-path-encoding-"));
  const schemaFile = path.join(dir, "spec.json");
  fs.writeFileSync(schemaFile, JSON.stringify({ openapi: "3.0.0", info: { title: "t", version: "1" }, paths: {
    "/api/registry/models/{model}/components/{name}": op("getComponent", "model", "name"),
    "/api/academy/{type}/{slug}": op("getContent", "type", "slug") } }));
  try {
    const out = await generateEndpoints({ ...mod.exports.default, schemaFile, outputFile: undefined });
    return [...out.matchAll(/url: (`[^`]*`)/g)].map((m) => new Function("queryArg", `return ${m[1]};`)(queryArg));
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
}

const cases = [
  ["mesheryApi keeps '/' and '..' inside one path segment", "meshery-rtk-config.ts", { model: "istio-base", name: "x/../../../users/profile" }, 0, "/api/registry/models/istio-base/components/x%2F..%2F..%2F..%2Fusers%2Fprofile"],
  ["cloudApi keeps '?' and '#' out of the query string and fragment", "cloud-rtk-config.ts", { type: "learning-paths", slug: "intro?admin=1#x" }, 1, "/api/academy/learning-paths/intro%3Fadmin%3D1%23x"],
  ["reserved-word keys emitted as queryArg[\"type\"] are encoded too", "cloud-rtk-config.ts", { type: "a/b", slug: "s" }, 1, "/api/academy/a%2Fb/s"],
  ["plain path parameter values are unchanged", "meshery-rtk-config.ts", { model: "istio-base", name: "IstioOperator" }, 0, "/api/registry/models/istio-base/components/IstioOperator"],
];
for (const [name, config, args, index, expected] of cases) {
  test(name, async () => assert.equal((await urls(config, args))[index], expected));
}
