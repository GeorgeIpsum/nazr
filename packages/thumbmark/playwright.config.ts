import { defineConfig } from "@playwright/test";

// e2e/live-api.spec.ts is the only spec that sends requests beyond the local
// testpage (to the hosted ThumbmarkJS API). It runs only on request, so that a
// plain `playwright test`, which is what CI runs, needs no network and no key.
const live = process.env.THUMBMARK_E2E_LIVE === "1";
const LIVE_SPEC = /live-api\.spec\.ts$/;
// headless.spec.ts and live-api.spec.ts stay on Chromium: they are upstream's
// suite, written for headless Chrome. On Firefox and WebKit one headless.spec.ts
// test fails because it expects the canvas component, which the stabilization
// rules (src/options.ts) drop for Firefox and Safari 17 and later.
const CHROMIUM_ONLY = [/headless\.spec\.ts$/, LIVE_SPEC];

export default defineConfig({
    testDir: "./e2e",
    timeout: 30000,
    use: {
        headless: true,
        baseURL: "file://" + process.cwd(),
    },
    projects: [
        {
            name: "chromium",
            use: { browserName: "chromium" },
            testIgnore: live ? [] : [LIVE_SPEC],
        },
        {
            name: "firefox",
            use: { browserName: "firefox" },
            testIgnore: CHROMIUM_ONLY,
        },
        {
            name: "webkit",
            use: { browserName: "webkit" },
            testIgnore: CHROMIUM_ONLY,
        },
    ],
    webServer: {
        command: "npx serve ./testpage -p 3333",
        port: 3333,
        reuseExistingServer: true,
    },
});
