// The written record of the fork's base: UPSTREAM, the two NOTICE files,
// UPSTREAM.exclude and the package README must agree with each other and with
// the tree. A sync changes all of them (design spec
// docs/superpowers/specs/2026-12-31-thumbmarkjs-upstream-sync-design.md,
// section 12.1, step 8).
import { spawnSync } from "node:child_process";
import { existsSync, readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative, resolve } from "node:path";

const pkgRoot = resolve(__dirname, "..");
const repoRoot = resolve(pkgRoot, "../..");
const read = (...parts: string[]) => readFileSync(join(...parts), "utf8");

const upstream = read(pkgRoot, "UPSTREAM");
const tag = upstream.trim();
const notice = read(pkgRoot, "NOTICE");

/** The indented file list that follows `heading` in the package NOTICE. */
function noticeList(heading: string): string[] {
    const start = notice.indexOf(heading);
    expect(start).toBeGreaterThan(-1);
    const lines = notice.slice(start + heading.length).split("\n");
    const out: string[] = [];
    for (const line of lines.slice(1)) {
        if (line.trim() === "") break;
        out.push(line.trim());
    }
    return out;
}

function files(dir: string): string[] {
    return readdirSync(dir).flatMap((name) => {
        const path = join(dir, name);
        return statSync(path).isDirectory() ? files(path) : [path];
    });
}

function excludedNames(): string[] {
    return read(pkgRoot, "UPSTREAM.exclude")
        .split("\n")
        .map((line) => line.replace(/#.*$/, "").trim())
        .filter((line) => line !== "");
}

describe("the record of the upstream base", () => {
    it("keeps UPSTREAM as one line holding one tag", () => {
        expect(upstream).toMatch(/^v\d+\.\d+\.\d+\n$/);
    });

    it("names the tag of UPSTREAM in the package NOTICE and README", () => {
        expect(notice).toContain(`the one named in the file UPSTREAM (${tag})`);
        expect(read(pkgRoot, "README.md")).toContain(
            `[ThumbmarkJS](https://github.com/thumbmarkjs/thumbmarkjs) ${tag} `,
        );
    });

    it("names the tag of UPSTREAM in the repository NOTICE, and no other ThumbmarkJS tag", () => {
        const root = read(repoRoot, "NOTICE");
        const start = root.indexOf("2.1 ThumbmarkJS");
        const section = root.slice(start, root.indexOf("\n2.2 ", start));

        expect(start).toBeGreaterThan(-1);
        expect(section).toContain(`packages/thumbmark/UPSTREAM (${tag})`);
        expect([...new Set(section.match(/\bv\d+\.\d+\.\d+\b/g))]).toEqual([tag]);
    });

    it("lists in NOTICE only files that exist, and none twice", () => {
        const added = noticeList("- files added by nazr:");
        const changed = noticeList("- nazr's changes to these upstream files:");

        expect(added.length).toBeGreaterThan(0);
        expect(changed.length).toBeGreaterThan(0);
        for (const name of [...added, ...changed]) {
            expect(name).toMatch(/^src\/.+\.ts$/);
            expect(existsSync(join(pkgRoot, name))).toBe(true);
        }
        expect(new Set([...added, ...changed]).size).toBe(added.length + changed.length);
    });

    it("lists every file nazr added to src/ in NOTICE", () => {
        // What UPSTREAM.exclude names as added and the tree holds is a file
        // upstream never had, so NOTICE must give it to nazr.
        const added = noticeList("- files added by nazr:");
        const excluded = excludedNames();
        const packed = files(join(pkgRoot, "src"))
            .map((path) => relative(pkgRoot, path))
            .filter((name) => !name.endsWith(".test.ts"));
        const fromExcludes = packed.filter((name) =>
            name.split("/").some((part) => excluded.includes(part)),
        );

        expect(fromExcludes.sort()).toEqual(
            added.filter((name) => fromExcludes.includes(name)).sort(),
        );
    });

    it("says in NOTICE which upstream files the fork leaves out", () => {
        expect(notice).toContain("the removal of upstream's src/utils/experimental.ts");
        expect(notice).toMatch(
            /src\/utils\/observations\.ts \(in upstream from v1\.13\.0\) is not\s+included/,
        );
    });

    it("gives every name in UPSTREAM.exclude a reason", () => {
        const lines = read(pkgRoot, "UPSTREAM.exclude")
            .split("\n")
            .filter((line) => line.trim() !== "" && !line.trim().startsWith("#"));

        expect(lines.length).toBeGreaterThan(0);
        for (const line of lines) {
            expect(line).toMatch(/^\S+\s+# \S.+$/);
        }
    });

    it("reads UPSTREAM.exclude in the shell scripts as this test does", () => {
        const run = spawnSync(
            "bash",
            [
                "-c",
                'source "$1" && upstream_excludes && upstream_tag',
                "bash",
                "scripts/upstream-lib.sh",
            ],
            { cwd: pkgRoot, encoding: "utf8" },
        );

        expect(run.status).toBe(0);
        expect(run.stdout.trim().split("\n")).toEqual([...excludedNames(), tag]);
    });

    it("does not pack UPSTREAM.exclude or the scripts", () => {
        const pkg = JSON.parse(read(pkgRoot, "package.json"));

        expect(pkg.files).not.toContain("UPSTREAM.exclude");
        expect(pkg.files).not.toContain("scripts");
        expect(pkg.scripts["upstream:diff"]).toBe("bash scripts/upstream-diff.sh");
        expect(pkg.scripts["upstream:range"]).toBe("bash scripts/upstream-range.sh");
    });
});
