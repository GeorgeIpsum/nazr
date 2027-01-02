import { expect, test } from "@playwright/test";

// These tests send requests to a live third-party API: the hosted ThumbmarkJS
// endpoint the client defaults to, or the one named by API_ENDPOINT and
// SANDBOX_API_KEY. They were split from headless.spec.ts so that every other
// spec in this directory touches only the local testpage. playwright.config.ts
// leaves this file out unless THUMBMARK_E2E_LIVE=1, and CI never sets it.
test.describe("ThumbmarkJS live API tests", () => {
    test("should not include metadata in thumbmark when not provided", async ({ page }) => {
        await page.goto("http://localhost:3333/index.html");

        const result = await page.evaluate(async () => {
            // @ts-expect-error
            const thumbmark = new ThumbmarkJS.Thumbmark({
                api_key: "test-key",
            });
            const data = await thumbmark.get();
            return {
                thumbmark: data.thumbmark,
                hasMetadata: "metadata" in data,
            };
        });

        expect(result.thumbmark).toBeDefined();
        expect(result.hasMetadata).toBe(false);
    });

    test("should return api_unauthorized error with invalid API key", async ({ page }) => {
        await page.goto("http://localhost:3333/index.html");

        const result = await page.evaluate(async () => {
            // @ts-expect-error
            const thumbmark = new ThumbmarkJS.Thumbmark({
                api_key: "fake-invalid-key",
                cache_api_call: false,
            });
            const data = await thumbmark.get();
            return {
                thumbmark: data.thumbmark,
                error: data.error,
            };
        });

        expect(result.error).toBeDefined();
        expect(result.error).toEqual(
            expect.arrayContaining([expect.objectContaining({ type: "api_unauthorized" })]),
        );
    });

    test("should work E2E with sandbox API", async ({ page }) => {
        await page.goto("http://localhost:3333/index.html");

        const result = await page.evaluate(
            async (apiConfig) => {
                // @ts-expect-error
                const thumbmark = new ThumbmarkJS.Thumbmark({
                    api_endpoint: apiConfig.endpoint,
                    api_key: apiConfig.key,
                    cache_api_call: false,
                });

                const data = await thumbmark.get();
                return {
                    thumbmark: data.thumbmark,
                    visitorId: data.visitorId,
                };
            },
            {
                endpoint: process.env.API_ENDPOINT || "",
                key: process.env.SANDBOX_API_KEY || "",
            },
        );

        // Verify API call works with environment variables from .env file
        expect(result.thumbmark).toBeDefined();
        expect(result.thumbmark).not.toBe("");
        expect(result.thumbmark).toMatch(/^[a-f0-9]{32}$/); // Valid thumbmark format
    });
});
