import { readFile, writeFile } from "node:fs/promises";
import { brotliCompressSync, gzipSync, zstdCompressSync } from "node:zlib";
import { build } from "esbuild";

const output = "web/static/js/main.mjs";
const original = await readFile(output, "utf8");
const banner = original.slice(0, original.indexOf("*/") + 2);
if (!banner.startsWith("/*") || !banner.includes("@licend")) {
    throw new Error("missing upstream JavaScript license banner");
}
await build({
    entryPoints: ["web/js/main.ts"],
    outfile: output,
    bundle: true,
    minify: true,
    sourcemap: true,
    target: "chrome66",
    banner: { js: banner },
});
const source = await readFile(output);
for (const [suffix, compress] of [
    ["gz", gzipSync],
    ["br", brotliCompressSync],
    ["zst", zstdCompressSync],
]) {
    await writeFile(`${output}.${suffix}`, compress(source));
}
