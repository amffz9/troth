// Rebuilds the window from frontend/src into a temporary folder and compares
// the result with the committed frontend/dist, byte for byte. The built files
// are minified and cannot be reviewed; this check shows that they are exactly
// what the reviewed source produces. Exit status 1 when anything differs.
//
// Usage (from frontend/): npm run check:dist
import { spawnSync } from "node:child_process";
import { mkdtempSync, readdirSync, readFileSync, rmSync, statSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, relative } from "node:path";
import { fileURLToPath } from "node:url";

const frontend = join(dirname(fileURLToPath(import.meta.url)), "..");
const committed = join(frontend, "dist");
const rebuilt = mkdtempSync(join(tmpdir(), "troth-dist-"));

try {
  buildInto(rebuilt);
  const differences = compareFolders(committed, rebuilt);
  if (differences.length) {
    console.error("frontend/dist does not match a fresh build of frontend/src:");
    for (const line of differences) console.error("  " + line);
    console.error("Run `npm run build` and commit frontend/dist.");
    process.exitCode = 1;
  } else {
    console.log("frontend/dist matches a fresh build of frontend/src.");
  }
} finally {
  rmSync(rebuilt, { recursive: true, force: true });
}

function buildInto(outDir) {
  const typeCheck = spawnSync(
    process.execPath,
    [join(frontend, "node_modules", "typescript", "bin", "tsc"), "--noEmit"],
    { cwd: frontend, stdio: "inherit" },
  );
  if (typeCheck.status !== 0) throw new Error("the TypeScript check failed");
  const vite = join(frontend, "node_modules", "vite", "bin", "vite.js");
  const build = spawnSync(
    process.execPath,
    [vite, "build", "--outDir", outDir, "--emptyOutDir", "--logLevel", "warn"],
    { cwd: frontend, stdio: "inherit" },
  );
  if (build.status !== 0) throw new Error("the build failed");
}

/** Lists files that are missing, extra or different between two folders. */
function compareFolders(expectedDir, actualDir) {
  const expected = listFiles(expectedDir);
  const actual = listFiles(actualDir);
  const differences = [];
  for (const file of expected) {
    if (!actual.includes(file)) differences.push(`${file}: in dist, not produced by the build`);
    else if (!readFileSync(join(expectedDir, file)).equals(readFileSync(join(actualDir, file))))
      differences.push(`${file}: differs`);
  }
  for (const file of actual)
    if (!expected.includes(file)) differences.push(`${file}: produced by the build, missing from dist`);
  return differences;
}

function listFiles(root, dir = root) {
  return readdirSync(dir).flatMap((name) => {
    const path = join(dir, name);
    return statSync(path).isDirectory()
      ? listFiles(root, path)
      : [relative(root, path).replaceAll("\\", "/")];
  });
}
