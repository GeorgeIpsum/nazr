import { execFileSync } from "node:child_process";
import {
    chmodSync,
    copyFileSync,
    existsSync,
    mkdirSync,
    mkdtempSync,
    readFileSync,
    rmSync,
    utimesSync,
    writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { delimiter, join } from "node:path";

// make-testpage.sh runs in a throwaway copy of the package layout, with a stub
// `pnpm` first on PATH that records each call and writes a marked dist/.
describe("make-testpage.sh", () => {
    const script = join(__dirname, "make-testpage.sh");
    let pkg: string;
    let calls: string;
    let env: NodeJS.ProcessEnv;

    const at = (path: string, seconds: number) => {
        const t = new Date(Date.UTC(2026, 0, 1, 0, 0, seconds));
        utimesSync(join(pkg, path), t, t);
    };
    const write = (path: string, body: string, seconds: number) => {
        writeFileSync(join(pkg, path), body);
        at(path, seconds);
    };
    const run = () =>
        execFileSync("bash", [join(pkg, "scripts/make-testpage.sh")], {
            env,
            stdio: ["ignore", "pipe", "pipe"],
        });
    const builds = () => (existsSync(calls) ? readFileSync(calls, "utf8").trim().split("\n") : []);
    const served = () => readFileSync(join(pkg, "testpage/dist/thumbmark.umd.js"), "utf8");

    beforeEach(() => {
        pkg = mkdtempSync(join(tmpdir(), "make-testpage-"));
        calls = join(pkg, "pnpm-calls");
        for (const d of ["scripts", "src/utils", "dist", "bin"]) {
            mkdirSync(join(pkg, d), { recursive: true });
        }
        copyFileSync(script, join(pkg, "scripts/make-testpage.sh"));
        // Every build input is older (t=10) than the bundle (t=20).
        write("src/index.ts", "", 10);
        write("src/utils/hash.ts", "", 10);
        write("rollup.config.mjs", "", 10);
        write("scripts/obfuscate.mjs", "", 10);
        write("package.json", "{}", 10);
        write("tsconfig.json", "{}", 10);
        write("dist/thumbmark.umd.js", "old umd", 20);
        write("dist/thumbmark.esm.js", "old esm", 20);
        writeFileSync(
            join(pkg, "bin/pnpm"),
            [
                "#!/usr/bin/env bash",
                `echo "$*" >> "${calls}"`,
                "mkdir -p dist",
                "echo 'built umd' > dist/thumbmark.umd.js",
                "echo 'built esm' > dist/thumbmark.esm.js",
                "",
            ].join("\n"),
        );
        chmodSync(join(pkg, "bin/pnpm"), 0o755);
        env = { ...process.env, PATH: `${join(pkg, "bin")}${delimiter}${process.env.PATH}` };
    });

    afterEach(() => {
        rmSync(pkg, { recursive: true, force: true });
    });

    it("copies an up-to-date dist without building", () => {
        run();
        expect(builds()).toEqual([]);
        expect(served()).toBe("old umd");
        expect(readFileSync(join(pkg, "testpage/thumbmark.umd.js"), "utf8")).toBe("old umd");
        expect(readFileSync(join(pkg, "testpage/dist/thumbmark.esm.js"), "utf8")).toBe("old esm");
        expect(readFileSync(join(pkg, "testpage/index.html"), "utf8")).toContain(
            '<script src="/dist/thumbmark.umd.js"></script>',
        );
        expect(readFileSync(join(pkg, "testpage/csp.html"), "utf8")).toContain("script-src 'self'");
    });

    it("builds when the bundle is missing", () => {
        rmSync(join(pkg, "dist/thumbmark.umd.js"));
        run();
        expect(builds()).toEqual(["build"]);
        expect(served()).toBe("built umd\n");
    });

    it("builds when the ESM build is missing", () => {
        rmSync(join(pkg, "dist/thumbmark.esm.js"));
        run();
        expect(builds()).toEqual(["build"]);
    });

    it.each([
        "src/index.ts",
        "src/utils/hash.ts",
        "rollup.config.mjs",
        "scripts/obfuscate.mjs",
        "package.json",
        "tsconfig.json",
    ])("rebuilds when %s is newer than the bundle", (input) => {
        at(input, 30);
        run();
        expect(builds()).toEqual(["build"]);
        expect(served()).toBe("built umd\n");
    });

    it("does not rebuild a second time once the bundle is newer again", () => {
        at("src/index.ts", 30);
        run();
        run();
        expect(builds()).toEqual(["build"]);
    });
});
