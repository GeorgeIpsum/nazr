// The prepack step of @nazr/thumbmark. npm and pnpm run it before `pack` and
// before `publish`.
//
// It copies the GPL-3.0 text from the repository root into the package, so the
// repository keeps one copy of that text, and it stops the pack when a file
// the licences need is absent. The check is here because npm and pnpm skip a
// path in "files" (package.json) that does not exist and say nothing.
import { copyFileSync, existsSync, readFileSync } from "node:fs";
import { join, resolve } from "node:path";

const pkgDir = resolve(import.meta.dirname, "..");
const rootLicense = resolve(pkgDir, "../../LICENSE");

/** Files the tarball must carry besides the built ones. LICENSE is copied in below. */
const CHECKED_IN = ["LICENSE.upstream", "NOTICE", "UPSTREAM", "README.md"];
/** What "files" in package.json must name for the licence files to be packed. */
const LISTED = ["LICENSE", "LICENSE.upstream", "NOTICE", "UPSTREAM"];

const problems = [];
const text = (path) => (existsSync(path) ? readFileSync(path, "utf8") : null);

const pkg = JSON.parse(readFileSync(join(pkgDir, "package.json"), "utf8"));

for (const name of LISTED) {
    if (!(pkg.files ?? []).includes(name)) {
        problems.push(`"files" in package.json does not list ${name}`);
    }
}

for (const name of CHECKED_IN) {
    const body = text(join(pkgDir, name));
    if (body === null) problems.push(`${name} is missing`);
    else if (body.trim() === "") problems.push(`${name} is empty`);
}

const upstream = text(join(pkgDir, "LICENSE.upstream"));
if (upstream && !upstream.includes("Permission is hereby granted, free of charge")) {
    problems.push("LICENSE.upstream does not hold the MIT licence text");
}

const built = [pkg.main, pkg.module, pkg.types, pkg.unpkg];
const unbuilt = built.filter((file) => typeof file !== "string" || !existsSync(join(pkgDir, file)));
if (unbuilt.length > 0) {
    problems.push(
        `not built: ${unbuilt.join(", ")} (run "pnpm --filter @nazr/thumbmark build" first)`,
    );
}

const gpl = text(rootLicense);
if (gpl === null) {
    problems.push(`the repository's LICENSE is missing (${rootLicense})`);
} else if (
    !gpl.includes("GNU GENERAL PUBLIC LICENSE") ||
    !gpl.includes("Version 3, 29 June 2007")
) {
    problems.push(`${rootLicense} is not the GNU General Public License, version 3`);
}

if (problems.length > 0) {
    for (const problem of problems) console.error(`prepack: ${problem}`);
    console.error("prepack: @nazr/thumbmark was not packed");
    process.exit(1);
}

copyFileSync(rootLicense, join(pkgDir, "LICENSE"));
