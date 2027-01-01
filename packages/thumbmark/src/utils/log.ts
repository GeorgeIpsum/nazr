import type { componentInterface } from "../factory";
import type { ThumbmarkError } from "../functions";
import type { optionsInterface } from "../options";
import { resolveLogEndpoint } from "./endpoints";
import { getVersion } from "./version";

// ===================== Logging (Internal) =====================

/**
 * Logs thumbmark data to remote logging endpoint (only once per session)
 * You can disable this by setting options.logging to false.
 * Options are sent without credentials or customer metadata (api_key, metadata),
 * and without nazr's canvas_probe and nonce.
 * @internal
 */
export async function logThumbmarkData(
    thisHash: string,
    thumbmarkData: componentInterface,
    options: optionsInterface,
    errors: ThumbmarkError[] = [],
): Promise<void> {
    const url = resolveLogEndpoint(options);

    sessionStorage.setItem("_tmjs_l", "1");

    // Never send the API key or the integrator's metadata to the log endpoint
    // (as upstream), nor the canvas probe's draw callback and dimensions
    // (mirrors api.ts), nor the nonce: a per-page correlation value the log
    // has no use for.
    const {
        api_key: _omitApiKey,
        metadata: _omitMetadata,
        canvas_probe: _omitCanvasProbe,
        nonce: _omitNonce,
        ...loggableOptions
    } = options;

    const payload = {
        thumbmark: thisHash,
        components: thumbmarkData,
        experimental: null,
        version: getVersion(),
        options: loggableOptions,
        path: window?.location?.pathname,
        ...(errors.length > 0 && { errors }),
    };

    try {
        await fetch(url, {
            method: "POST",
            headers: {
                "Content-Type": "application/json",
            },
            body: JSON.stringify(payload),
        });
    } catch {
        /* do nothing */
    }
}
