import { cp, mkdir, readdir } from "node:fs/promises";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

// Self-host the VAD worklet, the Silero model and the ONNX Runtime wasm binaries.
// A CDN default would make the keyless demo depend on the internet and on a
// third party being up.

const root = join(dirname(fileURLToPath(import.meta.url)), "..");
const vadDist = join(root, "node_modules/@ricky0123/vad-web/dist");
const ortDist = join(root, "node_modules/onnxruntime-web/dist");

await mkdir(join(root, "public/vad"), { recursive: true });
await mkdir(join(root, "public/ort"), { recursive: true });

await cp(join(vadDist, "vad.worklet.bundle.min.js"), join(root, "public/vad/vad.worklet.bundle.min.js"));
await cp(join(vadDist, "silero_vad_v5.onnx"), join(root, "public/vad/silero_vad_v5.onnx"));

for (const file of await readdir(ortDist)) {
  if (file.startsWith("ort-wasm-") && (file.endsWith(".wasm") || file.endsWith(".mjs"))) {
    await cp(join(ortDist, file), join(root, "public/ort", file));
  }
}

console.log("vad assets: copied worklet, silero_vad_v5.onnx and ort wasm");
