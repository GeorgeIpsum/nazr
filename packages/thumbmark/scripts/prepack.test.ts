import { spawnSync } from "node:child_process";
import {
    copyFileSync,
    existsSync,
    mkdirSync,
    mkdtempSync,
    readFileSync,
    rmSync,
    writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";

const pkgRoot = resolve(__dirname, "..");
const manifest = readFileSync(join(pkgRoot, "package.json"), "utf8");
const pkg = JSON.parse(manifest);

describe("package.json licence metadata", () => {
    it("declares both licences in one SPDX expression", () => {
        expect(pkg.license).toBe("GPL-3.0-only AND MIT");
    });

    it("lists the licence files and no test file in the tarball", () => {
        for (const name of ["dist", "src", "LICENSE", "LICENSE.upstream", "NOTICE", "UPSTREAM"]) {
            expect(pkg.files).toContain(name);
        }
        expect(pkg.files).toContain("!src/**/*.test.ts");
    });

    it("runs the prepack check before every pack and publish", () => {
        expect(pkg.scripts.prepack).toBe("node scripts/prepack.mjs");
    });

    it("keeps the files that NOTICE and the tarball depend on checked in", () => {
        for (const name of ["LICENSE.upstream", "NOTICE", "UPSTREAM"]) {
            expect(existsSync(join(pkgRoot, name))).toBe(true);
        }
        expect(readFileSync(join(pkgRoot, "NOTICE"), "utf8")).toContain(pkg.license);
    });

    it("names in NOTICE the obfuscator version that writes its helper code into the UMD file", () => {
        // The version is pinned exactly: a new one changes the bundle, and
        // NOTICE section 4 has to be read against its licence again.
        const version = pkg.devDependencies["javascript-obfuscator"];

        expect(version).toMatch(/^\d+\.\d+\.\d+$/);
        expect(readFileSync(join(pkgRoot, "NOTICE"), "utf8")).toContain(
            `javascript-obfuscator ${version}`,
        );
    });
});

// prepack.mjs runs in a throwaway copy of the layout it expects: the package
// two directories below a repository root that holds LICENSE.
describe("prepack.mjs", () => {
    const GPL = "                    GNU GENERAL PUBLIC LICENSE\n   Version 3, 29 June 2007\n";
    let repo: string;
    let dir: string;

    const write = (path: string, body: string) => {
        mkdirSync(dirname(join(repo, path)), { recursive: true });
        writeFileSync(join(repo, path), body);
    };
    const run = () => {
        const result = spawnSync(process.execPath, [join(dir, "scripts/prepack.mjs")], {
            encoding: "utf8",
        });
        return { status: result.status, stderr: result.stderr };
    };

    beforeEach(() => {
        repo = mkdtempSync(join(tmpdir(), "prepack-"));
        dir = join(repo, "packages/thumbmark");
        write("LICENSE", GPL);
        write("packages/thumbmark/package.json", manifest);
        write(
            "packages/thumbmark/LICENSE.upstream",
            readFileSync(join(pkgRoot, "LICENSE.upstream")).toString(),
        );
        write("packages/thumbmark/NOTICE", "notice");
        write("packages/thumbmark/UPSTREAM", "v0.0.0\n");
        write("packages/thumbmark/README.md", "readme");
        for (const file of [pkg.main, pkg.module, pkg.types, pkg.unpkg]) {
            write(join("packages/thumbmark", file), "built");
        }
        mkdirSync(join(dir, "scripts"), { recursive: true });
        copyFileSync(join(__dirname, "prepack.mjs"), join(dir, "scripts/prepack.mjs"));
    });

    afterEach(() => {
        rmSync(repo, { recursive: true, force: true });
    });

    it("copies the repository's GPL-3.0 text into the package", () => {
        const { status, stderr } = run();

        expect(stderr).toBe("");
        expect(status).toBe(0);
        expect(readFileSync(join(dir, "LICENSE"), "utf8")).toBe(GPL);
    });

    it("replaces a stale copy left by an earlier pack", () => {
        write("packages/thumbmark/LICENSE", "stale");

        expect(run().status).toBe(0);
        expect(readFileSync(join(dir, "LICENSE"), "utf8")).toBe(GPL);
    });

    it.each(["LICENSE.upstream", "NOTICE", "UPSTREAM", "README.md"])(
        "fails and names %s when it is missing",
        (name) => {
            rmSync(join(dir, name));

            const { status, stderr } = run();

            expect(status).toBe(1);
            expect(stderr).toContain(`prepack: ${name} is missing`);
            expect(existsSync(join(dir, "LICENSE"))).toBe(false);
        },
    );

    it("fails when a licence file is empty", () => {
        write("packages/thumbmark/NOTICE", "\n");

        const { status, stderr } = run();

        expect(status).toBe(1);
        expect(stderr).toContain("prepack: NOTICE is empty");
    });

    it("fails when LICENSE.upstream does not hold the MIT text", () => {
        write("packages/thumbmark/LICENSE.upstream", "some other text");

        const { status, stderr } = run();

        expect(status).toBe(1);
        expect(stderr).toContain("LICENSE.upstream does not hold the MIT licence text");
    });

    it("fails when the repository has no LICENSE", () => {
        rmSync(join(repo, "LICENSE"));

        const { status, stderr } = run();

        expect(status).toBe(1);
        expect(stderr).toContain("the repository's LICENSE is missing");
        expect(existsSync(join(dir, "LICENSE"))).toBe(false);
    });

    it("fails when the repository's LICENSE is not GPL-3.0", () => {
        write("LICENSE", "MIT License\n");

        const { status, stderr } = run();

        expect(status).toBe(1);
        expect(stderr).toContain("is not the GNU General Public License, version 3");
        expect(existsSync(join(dir, "LICENSE"))).toBe(false);
    });

    it("fails when package.json stops listing a licence file", () => {
        const edited = JSON.parse(manifest);
        edited.files = edited.files.filter((name: string) => name !== "NOTICE");
        write("packages/thumbmark/package.json", JSON.stringify(edited));

        const { status, stderr } = run();

        expect(status).toBe(1);
        expect(stderr).toContain('"files" in package.json does not list NOTICE');
    });

    it("fails when the package is not built, and names every missing file", () => {
        rmSync(join(dir, "dist"), { recursive: true });

        const { status, stderr } = run();

        expect(status).toBe(1);
        for (const file of [pkg.main, pkg.module, pkg.types, pkg.unpkg]) {
            expect(stderr).toContain(file);
        }
        expect(stderr).toContain("prepack: @nazr/thumbmark was not packed");
    });
});
