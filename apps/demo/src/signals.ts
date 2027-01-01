export interface SplitSignals {
  /** Boolean signals, drawn as on or off chips. */
  flags: [string, boolean][];
  /** Every other value that is not null or undefined, drawn as a key and value row. */
  values: [string, string][];
}

/**
 * Splits `info.signals` for display. Only a boolean is an on or off signal:
 * a string such as `declared_bot_name` drawn as a chip would read as a
 * switched-off signal. `null` and `undefined` mean "not determined" and are
 * left out.
 */
export function splitSignals(signals: Record<string, unknown> | null | undefined): SplitSignals {
  const out: SplitSignals = { flags: [], values: [] };
  for (const [key, value] of Object.entries(signals ?? {})) {
    if (typeof value === "boolean") out.flags.push([key, value]);
    else if (value !== null && value !== undefined) {
      out.values.push([key, typeof value === "string" ? value : JSON.stringify(value)]);
    }
  }
  return out;
}
