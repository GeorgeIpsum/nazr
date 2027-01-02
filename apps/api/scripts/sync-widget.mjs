// Copies the built @nazr/widget (dist/) into internal/widgetassets/assets/,
// which go:embed bakes into the binary. Without a built widget it clears the
// destination, warns and exits 0: the binary still builds, embeds no widget,
// and its widget routes return 404. A stale sync is never embedded.
//
// It also copies the licence files of the npm packages that the widget
// bundles into internal/widgetassets/licenses/ (git-ignored, not embedded).
// The Dockerfile puts them in the image under /licenses/npm and refuses to
// build an image that embeds a widget without them. A bundled package with
// no licence file fails the sync.
import {
  cpSync,
  existsSync,
  mkdirSync,
  readdirSync,
  readFileSync,
  realpathSync,
  rmSync,
} from "node:fs";
import { basename, dirname, join, resolve, sep } from "node:path";
import { fileURLToPath } from "node:url";

const api = join(dirname(fileURLToPath(import.meta.url)), "..");
const widget = join(api, "node_modules", "@nazr", "widget");
const src = join(widget, "dist");
const dest = join(api, "internal", "widgetassets", "assets");
const licenses = join(api, "internal", "widgetassets", "licenses");

// Clear stale output (old content-hashed bundles) but keep .gitkeep.
for (const name of readdirSync(dest)) {
  if (name !== ".gitkeep") rmSync(join(dest, name), { recursive: true, force: true });
}
rmSync(licenses, { recursive: true, force: true });

if (!existsSync(src)) {
  console.warn(
    `sync-widget: ${src} not found; cleared ${dest}. The next Go build embeds no widget and ` +
      "its /widget/v1/ routes return 404. Run `pnpm build --filter=@nazr/widget` and sync again to include it.",
  );
  process.exit(0);
}

// The widget build (packages/widget/scripts/build.mjs) bundles with esbuild,
// which inlines every package the sources import. Those are the widget's
// runtime "dependencies" and, through them, theirs. Workspace packages
// (@nazr/thumbmark) are walked for their own dependencies but not copied:
// the repository's LICENSE and NOTICE and packages/thumbmark/LICENSE.upstream
// cover them, and the Dockerfile copies those from the tree.
//
// A workspace package reaches the widget as its own pre-built bundle
// (@nazr/thumbmark: dist/thumbmark.esm.js, made by Rollup, which inlines what
// the sources import; every package it uses is a devDependency). So the
// bundle's source map is read as well: a source under node_modules names a
// package whose code is in the bundle. Without a source map the sync fails,
// because nothing else says what the bundle holds.
const LICENSE_FILE = /^(licen[sc]e|copying|unlicense|notice)/i;
const seen = new Set();
const copied = [];

// Finds a dependency the way Node and esbuild do: in node_modules beside the
// package, then in node_modules of each directory above it. pnpm puts the
// dependencies of a registry package beside it
// (.pnpm/<name>@<version>/node_modules/<dep>), not under it.
function resolveDep(from, dep) {
  for (let dir = from; ; dir = dirname(dir)) {
    if (basename(dir) !== "node_modules") {
      const candidate = join(dir, "node_modules", dep);
      if (existsSync(join(candidate, "package.json"))) return candidate;
    }
    if (dirname(dir) === dir) return null;
  }
}

function fail(message) {
  console.error(`sync-widget: ${message}`);
  process.exit(1);
}

// Collects the packages named by the source map of a workspace package's
// bundle (the file its "exports", "module" or "main" points the widget at).
function collectFromSourceMap(real, pkg) {
  const entry = pkg.exports?.["."]?.import ?? pkg.module ?? pkg.main;
  if (typeof entry !== "string") {
    fail(
      `${pkg.name} names no bundle in its package.json, so what it adds to the widget is unknown`,
    );
  }
  const map = join(real, `${entry}.map`);
  if (!existsSync(map)) {
    fail(
      `${map} not found: without the source map of ${pkg.name}'s bundle, the packages inside it are unknown. Build ${pkg.name} again`,
    );
  }
  const { sources = [], sourceRoot = "" } = JSON.parse(readFileSync(map, "utf8"));
  for (const source of sources) {
    const file = resolve(dirname(map), sourceRoot, source);
    const parts = file.split(sep);
    const at = parts.lastIndexOf("node_modules");
    if (at === -1) {
      // The package's own source. Anything else (a module a bundler plugin
      // made up, say) has no file, and no licence can be found for it.
      if (existsSync(file) && file.startsWith(real + sep)) continue;
      fail(
        `the source map of ${pkg.name} names ${JSON.stringify(source)}, which is neither a file of the package nor under node_modules`,
      );
    }
    const scoped = parts[at + 1]?.startsWith("@");
    const dir = parts.slice(0, at + (scoped ? 3 : 2)).join(sep);
    if (!existsSync(join(dir, "package.json"))) {
      fail(`the source map of ${pkg.name} names ${source}, but ${dir} is not an installed package`);
    }
    collect(dir);
  }
}

function collect(pkgDir, root = false) {
  const real = realpathSync(pkgDir);
  if (seen.has(real)) return;
  seen.add(real);
  const pkg = JSON.parse(readFileSync(join(real, "package.json"), "utf8"));
  const external = real.split(/[\\/]/).includes("node_modules");
  if (!external && !root) collectFromSourceMap(real, pkg);
  if (external) {
    const files = readdirSync(real).filter((name) => LICENSE_FILE.test(name));
    if (!files.some((name) => !/^notice/i.test(name))) {
      fail(
        `${pkg.name}@${pkg.version} is bundled into the widget but has no licence file in ${real}`,
      );
    }
    const out = join(licenses, `${pkg.name}@${pkg.version}`);
    mkdirSync(out, { recursive: true });
    for (const name of files) cpSync(join(real, name), join(out, name), { recursive: true });
    copied.push(`${pkg.name}@${pkg.version}`);
  }
  for (const dep of Object.keys(pkg.dependencies ?? {})) {
    const depDir = resolveDep(real, dep);
    if (!depDir) {
      fail(
        `${dep}, a dependency of ${pkg.name}, is not installed (looked in node_modules from ${real} upwards)`,
      );
    }
    collect(depDir);
  }
  // An optional dependency is bundled when it is installed and imported.
  for (const dep of Object.keys(pkg.optionalDependencies ?? {})) {
    const depDir = resolveDep(real, dep);
    if (depDir) collect(depDir);
  }
}

mkdirSync(licenses, { recursive: true });
collect(widget, true);

cpSync(src, dest, { recursive: true });
console.log(`sync-widget: copied ${readdirSync(src).length} files into ${dest}`);
console.log(
  `sync-widget: copied the licence files of ${copied.length} bundled npm package(s) into ${licenses}: ${copied.sort().join(", ") || "none"}`,
);
