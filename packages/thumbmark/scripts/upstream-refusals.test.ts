// The guard for upstream changes the fork refuses (design spec
// docs/superpowers/specs/2026-12-31-thumbmarkjs-upstream-sync-design.md,
// section 7.4). Upstream's environment observations merge into the fork
// without a conflict, so a sync that only resolves conflicts would ship
// them. These tests fail when a refused hunk comes back.
//
// This file is under scripts/ and not src/ so that the word it looks for
// appears in no file under src/.
import { existsSync, readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative, resolve } from "node:path";
import { getThumbmark } from "../src/functions";
import { getApiPromise } from "../src/functions/api";
import * as entry from "../src/index";
import { defaultOptions } from "../src/options";
import { logThumbmarkData } from "../src/utils/log";

const pkgRoot = resolve(__dirname, "..");
const srcRoot = join(pkgRoot, "src");

function sourceFiles(dir: string): string[] {
    return readdirSync(dir).flatMap((name) => {
        const path = join(dir, name);
        return statSync(path).isDirectory() ? sourceFiles(path) : [path];
    });
}

/** The names UPSTREAM.exclude lists, without comments and reasons. */
function excludedNames(): string[] {
    return readFileSync(join(pkgRoot, "UPSTREAM.exclude"), "utf8")
        .split("\n")
        .map((line) => line.replace(/#.*$/, "").trim())
        .filter((line) => line !== "");
}

describe("refused upstream changes stay out of the fork", () => {
    let fetchMock: jest.Mock;
    const originalFetch = global.fetch;

    const bodies = (): Record<string, unknown>[] =>
        fetchMock.mock.calls.map(([, init]) => JSON.parse(init.body));

    beforeEach(() => {
        sessionStorage.clear();
        localStorage.clear();
        fetchMock = jest.fn(() =>
            Promise.resolve({
                ok: true,
                status: 200,
                json: async () => ({ thumbmark: "api-hash", info: {} }),
            }),
        );
        global.fetch = fetchMock as unknown as typeof fetch;
    });

    afterEach(() => {
        jest.restoreAllMocks();
        global.fetch = originalFetch;
    });

    it("has no source file that mentions observations", () => {
        const hits = sourceFiles(srcRoot)
            .filter((path) => /observations/i.test(readFileSync(path, "utf8")))
            .map((path) => relative(pkgRoot, path));

        expect(hits).toEqual([]);
    });

    it("has neither of the refused upstream source files", () => {
        for (const name of ["src/utils/observations.ts", "src/utils/experimental.ts"]) {
            expect(existsSync(join(pkgRoot, name))).toBe(false);
        }
    });

    it("records each refused file in UPSTREAM.exclude", () => {
        expect(excludedNames()).toEqual(
            expect.arrayContaining([
                "observations.ts",
                "observations.test.ts",
                "experimental.ts",
                "experimental.test.ts",
            ]),
        );
    });

    it("does not export isApiServedFromCache from the package entry", () => {
        expect(Object.keys(entry)).not.toContain("isApiServedFromCache");
    });

    it("builds an API request body with no observations key", async () => {
        await getApiPromise(
            { ...defaultOptions, api_key: "k", cache_api_call: false, nonce: "n1" },
            { screen: { width: 100 } },
            "probe-hash",
        );

        expect(fetchMock).toHaveBeenCalledTimes(1);
        const [body] = bodies();
        expect(body).not.toHaveProperty("observations");
        expect(Object.keys(body).sort()).toEqual([
            "canvas_probe",
            "clientHash",
            "components",
            "nonce",
            "options",
            "path",
            "version",
        ]);
    });

    it("builds a log payload with no observations key", async () => {
        await logThumbmarkData("abc123", { screen: { width: 100 } }, defaultOptions);

        expect(fetchMock).toHaveBeenCalledTimes(1);
        const [body] = bodies();
        expect(body).not.toHaveProperty("observations");
    });

    it("sends no observations from getThumbmark, with the API call and the sampled log both made", async () => {
        // 0 is below the sampling threshold, so this run is logged.
        jest.spyOn(Math, "random").mockReturnValue(0);
        const append = jest.spyOn(document.body, "appendChild");

        const result = await getThumbmark({
            ...defaultOptions,
            api_key: "k",
            api_endpoint: "https://self.example",
            cache_api_call: false,
            logging: true,
        });
        await new Promise((r) => setTimeout(r, 0));

        expect(result.thumbmark).toBe("api-hash");
        const urls = fetchMock.mock.calls.map(([url]) => url);
        expect(urls).toEqual(
            expect.arrayContaining(["https://self.example/thumbmark", "https://self.example/log"]),
        );
        for (const body of bodies()) {
            expect(body).not.toHaveProperty("observations");
            expect(JSON.stringify(body)).not.toMatch(
                /observations|adBaitBlocked|automationGlobals/,
            );
        }
        // Upstream's content-blocker probe appends advertising-named bait
        // elements to the host page. Nothing the fork appends is one.
        for (const [node] of append.mock.calls) {
            expect((node as Element).outerHTML ?? "").not.toMatch(/ad-banner|ad-slot|sponsored-ad/);
        }
    });
});
