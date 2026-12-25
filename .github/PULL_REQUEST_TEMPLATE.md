<!-- One-line summary of the change -->

## Checklist

- [ ] `pnpm lint`, `pnpm lint:biome`, `pnpm typecheck` and `pnpm test` pass
- [ ] Fixtures regenerated if client components, stringify or filtering changed
- [ ] Stabilization rules mirrored in `packages/thumbmark/src/options.ts` and `apps/api/internal/fingerprint/rules.go`
- [ ] `gh actions-lock` rerun if a `uses:` line changed
- [ ] No FoxIO-licensed method (any JA4+ method other than JA4), and no build tag, setting, stub or test vector for one
- [ ] Nothing under `packages/jb` touched
- [ ] No secrets, credentials or deployment data
