// nazr: the cache check of getApiPromise. The sync to upstream v1.14.0 took
// upstream's refactor of it (getServedFromCache, isApiServedFromCache) without
// the upstream tests that exercise it, which belong to a feature the fork
// refuses. These hold the order the refactor must keep: the in-memory result,
// then a valid localStorage entry, then a request in flight, and none of them
// when caching is off.
import { defaultOptions, type OptionsAfterDefaults } from "../options";
import { setCache } from "../utils/cache";

const cached = {
    ...defaultOptions,
    api_key: "k",
    cache_api_call: true,
    cache_lifetime_in_ms: 0,
} as OptionsAfterDefaults;

describe("getApiPromise cache check", () => {
    let fetchMock: jest.Mock;
    const originalFetch = global.fetch;

    const answer = (thumbmark: string) => ({
        ok: true,
        status: 200,
        json: async () => ({ thumbmark, info: {} }),
    });

    beforeEach(() => {
        localStorage.clear();
        fetchMock = jest.fn(() => Promise.resolve(answer("from-api")));
        global.fetch = fetchMock as unknown as typeof fetch;
    });

    afterEach(() => {
        localStorage.clear();
        global.fetch = originalFetch;
    });

    test("serves the second call from the in-memory result", async () => {
        await jest.isolateModulesAsync(async () => {
            const api = await import("./api");

            expect(api.isApiServedFromCache(cached)).toBe(false);
            const first = await api.getApiPromise(cached, {});
            expect(api.isApiServedFromCache(cached)).toBe(true);
            fetchMock.mockImplementation(() => Promise.resolve(answer("second")));
            const second = await api.getApiPromise(cached, {});

            expect(fetchMock).toHaveBeenCalledTimes(1);
            expect(first?.thumbmark).toBe("from-api");
            expect(second?.thumbmark).toBe("from-api");
        });
    });

    test("serves a valid localStorage entry without a request", async () => {
        await jest.isolateModulesAsync(async () => {
            const api = await import("./api");
            setCache(cached, {
                apiResponseExpiry: Date.now() + 60_000,
                apiResponse: { thumbmark: "from-storage", info: {} },
            });

            expect(api.isApiServedFromCache(cached)).toBe(true);
            const result = await api.getApiPromise(cached, {});

            expect(fetchMock).not.toHaveBeenCalled();
            expect(result?.thumbmark).toBe("from-storage");
        });
    });

    test("does not serve an expired localStorage entry", async () => {
        await jest.isolateModulesAsync(async () => {
            const api = await import("./api");
            setCache(cached, {
                apiResponseExpiry: Date.now() - 1,
                apiResponse: { thumbmark: "stale", info: {} },
            });

            expect(api.isApiServedFromCache(cached)).toBe(false);
            const result = await api.getApiPromise(cached, {});

            expect(fetchMock).toHaveBeenCalledTimes(1);
            expect(result?.thumbmark).toBe("from-api");
        });
    });

    test("prefers the in-memory result to a localStorage entry", async () => {
        await jest.isolateModulesAsync(async () => {
            const api = await import("./api");
            await api.getApiPromise(cached, {});
            setCache(cached, {
                apiResponseExpiry: Date.now() + 60_000,
                apiResponse: { thumbmark: "from-storage", info: {} },
            });

            const result = await api.getApiPromise(cached, {});

            expect(fetchMock).toHaveBeenCalledTimes(1);
            expect(result?.thumbmark).toBe("from-api");
        });
    });

    test("shares a request that is in flight", async () => {
        await jest.isolateModulesAsync(async () => {
            const api = await import("./api");
            let release: (value: unknown) => void = () => {};
            fetchMock.mockImplementation(
                () =>
                    new Promise((resolve) => {
                        release = resolve;
                    }),
            );

            expect(api.isApiServedFromCache(cached)).toBe(false);
            const first = api.getApiPromise(cached, {});
            expect(api.isApiServedFromCache(cached)).toBe(true);
            const second = api.getApiPromise(cached, {});
            release(answer("shared"));

            expect((await first)?.thumbmark).toBe("shared");
            expect((await second)?.thumbmark).toBe("shared");
            expect(fetchMock).toHaveBeenCalledTimes(1);
        });
    });

    test("serves nothing from a cache when cache_api_call is off", async () => {
        await jest.isolateModulesAsync(async () => {
            const api = await import("./api");
            const uncached = { ...cached, cache_api_call: false };
            setCache(uncached, {
                apiResponseExpiry: Date.now() + 60_000,
                apiResponse: { thumbmark: "from-storage", info: {} },
            });

            const first = await api.getApiPromise(uncached, {});
            expect(api.isApiServedFromCache(uncached)).toBe(false);
            const second = await api.getApiPromise(uncached, {});

            expect(fetchMock).toHaveBeenCalledTimes(2);
            expect(first?.thumbmark).toBe("from-api");
            expect(second?.thumbmark).toBe("from-api");
        });
    });
});
