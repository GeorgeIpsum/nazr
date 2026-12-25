# Repository Security Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Lock down the public repository's supply chain, workflows, release path and contribution policy, and hand the owner an exact checklist of GitHub settings to apply.

**Architecture:** Nine implementer tasks change files in the tree, in an order that keeps CI green after every commit: lock the actions, harden the two workflows, add a workflow-lint job that must pass with no ignores, tighten dependency integrity per ecosystem, add secret scanning, then write the policy files. Task 10 is the lead's push. Task 11 changes no file: it is the owner's checklist of GitHub settings, each with a read-back command and a write command, ordered so that no setting is enabled before the tree satisfies it.

**Tech Stack:** GitHub Actions, `gh actions-lock` 0.5.1 (workflow dependency lockfile), zizmor 1.33.1, actionlint 1.7.12, gitleaks 8.30.1, pnpm 10.27.0, Go 1.26.12, govulncheck 1.11.0, Docker Buildx, Terraform 1.14.9, Dependabot.

**Spec:** None. This plan was written from the owner's request ("create a plan to secure the repo (actions lockfiles, zizmore, push protection/ branch protection, contribution guidelines, etc)") and a read-only survey of the repository and its GitHub settings made on 2026-12-25 at HEAD 7630a75. The decisions a spec would carry are in Global Constraints.

## Global Constraints

Decisions. "Owner" marks what the owner said; "author's call" marks a decision made in this plan that the owner can overrule before execution.

- **Actions are locked with the native workflow lockfile, `.github/workflows/actions.lock`** (owner: "actions lockfiles"). Consequence, verified by running the tool on a copy of these workflows: `gh actions-lock` rewrites every `uses:` to a full semver tag (`actions/checkout@v4.4.0`) and records the commit SHA in the lockfile. A 40-hex SHA in `uses:` that matches a release tag is rewritten to that tag. A SHA with no matching tag stays and raises the `sha-as-ref` warning, which fails the CI check because that check runs with `--fail-on-warning`. So `uses:` lines carry full tags and the lockfile carries the SHAs. GitHub's docs state that a locked workflow satisfies the "Require actions to be pinned to a full-length commit SHA" policy.
- **Actions stay on their current majors in this plan** (author's call). Cost, read on 2026-12-25: six of the locked actions declare `using: node20` at the locked tag (`actions/checkout` v4.4.0, `actions/setup-go` v5.6.0, `hashicorp/setup-terraform` v3.1.2, `docker/setup-buildx-action` v3.12.0, `docker/login-action` v3.7.0, `docker/metadata-action` v5.10.0). The runner already forces them onto Node 24 and prints a deprecation warning on every run. Open Dependabot pull request 19 bumps exactly these six to their current majors. It is rebased and merged first after the push (Task 11, housekeeping), not closed.
- **zizmor runs with `--persona pedantic` and no ignore entries** (author's call). The target workflows were drafted and audited before this plan was written: zero findings in the regular, pedantic and auditor personas, online and offline.
- **zizmor reports through annotations, not SARIF** (author's call), because code scanning is not configured. Task 11 says how to switch once it is.
- **The npm job uses trusted publishing (OIDC) and no token, and is off until the repository variable `NPM_PUBLISH` is `true`** (author's call). `@nazr/thumbmark` is not on the npm registry today (`npm view` returns 404) and the repository has no secrets.
- **No local hook framework** (author's call). Secret scanning runs in CI and through GitHub push protection.
- **No trust-policy exception** (author's call). The one package pnpm's `trustPolicy: no-downgrade` rejects today is `semver@6.3.1` (published 2023-07-10 without provenance). `semver@6.3.2` (published 2026-11-02 with provenance and a trusted publisher, dist-tag `latest-6`) replaces it in the lockfile in Task 5, so `trustPolicyExclude` is not used.
- **govulncheck is v1.11.0, the current release** (author's call). Adding it as a `tool` in `go.mod` raises several `golang.org/x` modules through its own requirements; Task 6 lists them. The alternative is v1.1.4 (2025-01-06), which also runs on Go 1.26 and raises nothing, at the price of a 23-month-old scanner.
- **Tool versions pinned in CI and in version-qualified commands:** actionlint 1.7.12, zizmor 1.33.1, gitleaks 8.30.1, govulncheck v1.11.0, Terraform 1.14.9, Node 26.15.1, Go 1.26.12, pnpm 10.27.0 (unchanged). A local Terraform of another 1.x patch at or above 1.9 is fine for the local `init` checks.
- **Never read, search, open or modify anything under `packages/jb`.** Pathspecs in this plan exclude it where a command would otherwise reach it.
- **Commits:** `type(scope): subject`, type one of `feat`, `fix`, `chore`, `docs`, `test`, scope one of `thumbmark`, `api`, `demo`, `widget`, `deploy`, `docs`, `ci`. The scope is always present. Commits must be signed (`commit.gpgsign` is already true locally). Stage only the files a task names; never `git add -A` (the working tree holds untracked files that are not part of this plan).
- **Implementers commit on `main` locally and do not push.** The lead pushes in Task 10 with the owner's go-ahead and watches the run.
- **Implementers change no GitHub setting and make no API call that writes.** Every write is in Task 11 and is the owner's.
- **Every task ends by running `pnpm lint:biome`.** Biome checks the YAML under `.github` and `pnpm-workspace.yaml`, and the Markdown at the repository root.
- **Text rules for every file written:** no em dashes, no "we", no consumer or customer names, no private deployment data.
- **Prerequisite for Tasks 9 and 10:** the plan `docs/superpowers/plans/2026-12-25-ja4plus-phase-0-remove-ja4h.md` is executed and committed on `main` first. Task 9 writes a contribution rule that is true only after that removal, and that plan, not this one, writes the README paragraph on FoxIO-licensed methods. Tasks 1 to 8 do not depend on it.
- **This plan file is committed by no task.** It records settings that are not applied yet (the "currently" notes in Task 11), so it stays untracked until gates A and B of Task 11 are done. The lead commits it after that, as `docs(docs): repository security plan`.

Considered and left out (author's calls; the owner can overrule any line before execution):

- **Dependency review on pull requests** (`actions/dependency-review-action`): `pnpm audit` and govulncheck already run on every pull request, and Dependabot alerts (Task 11, A3) cover the default branch. It is the closest neighbour to the request: one more job on `pull_request`, relocked like any other action.
- **Immutable releases:** the setting exists (`gh api repos/GeorgeIpsum/nazr/immutable-releases` reads `{"enabled":false}`), but it protects GitHub Release objects and the repository has none: a release here is a tag and an image. The `release-tags` ruleset (Task 11, B5) protects the tag. Turn it on (Settings > General > Releases > Enable release immutability) when Release objects are first published.
- **Signed tags:** no ruleset rule verifies a tag's signature. The release workflow requires the tagged commit to be on `main`, where commits must be signed.
- **Vulnerability scanning of the published image:** the image is `distroless/static` plus one Go binary. govulncheck covers the binary, and Dependabot proposes base image digests.
- **OpenSSF Scorecard:** it uploads SARIF, which needs code scanning (Task 11, B6). Revisit after B6.
- **A code of conduct:** not a security control.
- **Two-factor authentication:** an account setting, not a repository one. The owner confirms it at github.com/settings/security.

Verified facts the tasks rely on (all read on 2026-12-25):

| Action in use | Full tag | Commit the tag points to |
| --- | --- | --- |
| actions/checkout@v4 | v4.4.0 | 11d5960a326750d5838078e36cf38b85af677262 |
| pnpm/action-setup@v6 | v6.1.1 | 73e46992e05b19abd31f2f3c20e0e7370d762115 |
| actions/setup-node@v7 | v7.2.0 | 8fccf151e3ba8038c300f83b40c8fd1e94f9c5ce |
| actions/setup-go@v5 | v5.6.0 | 40f1582b2485089dde7abd97c1529aa768e1baff |
| actions/upload-artifact@v7 | v7.0.2 | cf430e030ddbb5b0abf93d22962f4752f3646cd9 |
| hashicorp/setup-terraform@v3 | v3.1.2 | b9cd54a3c349d3f38e8881555d616ced269862dd |
| terraform-linters/setup-tflint@v6 | v6.3.2 | 6ffdbaa3be476b3431f7275c26966ef32ff60337 |
| docker/setup-qemu-action@v4 | v4.4.0 | 99012661954931238ded8c8b007157a8430204e1 |
| docker/setup-buildx-action@v3 | v3.12.0 | 8d2750c68a42422c14e847fe6c8ac0403b4cbd6f |
| docker/login-action@v3 | v3.7.0 | c94ce9fb468520275223c153574b00df6fe4bcc9 |
| docker/metadata-action@v5 | v5.10.0 | c299e40c65443455700f0fdfc63efafe5b349051 |
| docker/build-push-action@v7 | v7.4.0 | c3c9e263c25d99ce0380d002d59b67737d91b0dc |
| zizmorcore/zizmor-action (new, Task 4) | v0.9.2 | 1b4550e929643b8b26a62303c6bd64814271a4f1 |
| github/gh-actions-lock (new, Task 4) | verify/v0.5.1 | 5fa07d19c267d19e29f4341f10fdf7f516375038 |
| actions/attest (new, Task 3) | v4.2.2 | 1e69f48acb82d1966a394da916b4c1698aa569d6 |

Each SHA was resolved with `gh api repos/OWNER/REPO/git/ref/tags/TAG` (annotated tags dereferenced through `git/tags/SHA`) and matches what `gh actions-lock` wrote in a trial run. To re-check one: `gh api repos/actions/checkout/git/ref/tags/v4.4.0 --jq .object`.

## Review Focus

Each line says whether a test pins it. Two cannot be tested before they happen, and the line says so.

- **A Dependabot pull request that bumps an action.** Expected: the pull request also changes `actions.lock`, and the `workflows` job passes. GitHub documents this: "When Dependabot bumps an action version, it regenerates the matching lockfile entry in the same pull request" (https://docs.github.com/en/actions/how-tos/administer/enforce-workflow-lockfiles). If a pull request arrives without the lockfile change, the `workflows` job fails and the recovery is `gh actions-lock --no-interactive` on that branch. The same relock refreshes transitive entries (`github/codeql-action` through `zizmor-action`). Pinned by Task 4 step 4 (a `uses:` changed without relocking must fail `--verify-local`). First live proof: pull request 19 after the push (Task 11, housekeeping).
- **A `v*` tag pushed on a commit that is not on `main`.** Expected: both release jobs stop before any login or publish. Pinned by Task 3 step 8.
- **A prerelease tag such as `v0.2.0-rc.1`.** Expected: the image is pushed under that tag and `latest` does not move. Not tested: only the runner evaluates the expression. Task 3 step 5 checks that the expression is present, and the first proof is the first prerelease tag (Task 11, C2).
- **A dependency version younger than three days** (a same-day security fix, or a Dependabot security update, which skips cooldown). Expected: resolution refuses it until someone adds it to `minimumReleaseAgeExclude`; `--frozen-lockfile` installs are unaffected. Pinned by Task 5 step 7 and documented in CONTRIBUTING.md by Task 9.
- **A new advisory unrelated to the change under review**, in a Go module the API calls or in a production npm dependency. Expected: the `go` or `ts` job goes red on every branch until the module, toolchain or package is bumped; no ignore mechanism is added. Documented only (CONTRIBUTING.md, Task 9); no test.

---

### Task 1: Lock every action and give Dependabot a cooldown

**Files:**
- Create: `.github/workflows/actions.lock` (generated, never edited by hand)
- Modify: `.github/workflows/ci.yml`, `.github/workflows/release.yml` (only the 33 `uses:` lines, rewritten by the tool)
- Modify: `.github/dependabot.yml`

**Interfaces:**
- Produces: `.github/workflows/actions.lock`; every later task that adds or changes a `uses:` line must rerun `gh actions-lock --no-interactive` and commit the lockfile with it.

- [ ] **Step 1: Confirm the tool and see the check fail**

Run: `gh extension list | grep actions-lock` (expect `github/gh-actions-lock v0.5.1`; if absent, `gh extension install github/gh-actions-lock`).
Run: `gh actions-lock --verify-local; echo "exit=$?"`
Expected: `2 of 2 workflows failed: 15 not-pinned` and `exit=1`.

- [ ] **Step 2: Generate the lockfile**

Run from the repository root: `gh actions-lock --no-interactive`
Expected: "Pinned 12 actions across 2 workflows" and one warning that `postgres:17.11-alpine` is not pinned by digest (fixed in Task 2).

- [ ] **Step 3: Check the result against the table in Global Constraints**

```bash
# every uses: is a full semver tag
grep -hE 'uses:' .github/workflows/*.yml | grep -vE '@v[0-9]+\.[0-9]+\.[0-9]+$'; echo "exit=$? (want 1, no output)"
# 12 dependencies, each with a 40-hex commit
grep -cE "commit: 'sha1-[0-9a-f]{40}'" .github/workflows/actions.lock   # want 12
gh actions-lock --verify; echo "exit=$?"                                # want 0
git diff --stat .github/workflows/ci.yml .github/workflows/release.yml # want 22 and 11 changed lines
```

Compare each `commit:` in the lockfile with the table. A mismatch means a tag moved since 2026-12-25: stop and report it instead of accepting the new SHA.

- [ ] **Step 4: Add `cooldown` to all six entries in `.github/dependabot.yml`**

Place it between `schedule:` and `groups:`. For `npm` and `gomod`:

```yaml
    cooldown:
      default-days: 7
      semver-major-days: 14
      semver-minor-days: 7
      semver-patch-days: 7
```

For `docker`, `docker-compose`, `github-actions` and `terraform` (these ecosystems do not support the `semver-*` keys): `default-days: 7` only.

- [ ] **Step 5: Verify**

Run: `uvx zizmor@1.33.1 --offline --no-progress --collect=dependabot .`
Expected: "No findings to report" (before step 4 it reports six `dependabot-cooldown` findings).
Run: `actionlint && pnpm lint:biome`
Expected: both exit 0.

- [ ] **Step 6: Commit**

```bash
git add .github/workflows/actions.lock .github/workflows/ci.yml .github/workflows/release.yml .github/dependabot.yml
git commit -m "chore(ci): lock actions with actions.lock and add dependabot cooldown"
```

---

### Task 2: Harden ci.yml

**Files:**
- Modify: `.github/workflows/ci.yml`

**Interfaces:**
- Produces: job `name:` values `ts`, `go`, `fixtures`, `compose`, `e2e`, `terraform`. These are the status check names Task 11 puts in the ruleset; they equal the job ids on purpose so the existing check names do not change.

Rules for every step of this task: keep the top-level `permissions: contents: read` and add no other permission; add no `${{ }}` expression inside any `run:` block (the file has none today).

- [ ] **Step 1: See the audit fail**

Run: `uvx zizmor@1.33.1 --offline --no-progress --persona pedantic .github/workflows/ci.yml; echo "exit=$?"`
Expected: non-zero, with `artipacked` (six checkouts), `unpinned-images` (two) and `anonymous-definition` findings.

- [ ] **Step 2: Checkout credentials**

Every `actions/checkout` step gets `with: persist-credentials: false`. No step pushes or fetches after checkout (the `fixtures` job only runs `git diff`).
Check: `grep -c 'persist-credentials: false' .github/workflows/ci.yml` prints 6.

- [ ] **Step 3: Job names, timeouts and concurrency**

- Every job gets `name:` equal to its id.
- `timeout-minutes`: `ts` 15, `go` 15, `fixtures` 10, `terraform` 15 (`compose` and `e2e` keep 20).
- Concurrency: `cancel-in-progress: ${{ github.event_name == 'pull_request' }}`, with a comment that every push to main runs to completion.

Check: `grep -cE '^    name: (ts|go|fixtures|compose|e2e|terraform)$' .github/workflows/ci.yml` prints 6, and `grep -c 'timeout-minutes:' .github/workflows/ci.yml` prints 6.

- [ ] **Step 4: Service image digest**

Both `postgres:17.11-alpine` service images become `postgres:17.11-alpine@sha256:<digest>`. Resolve the digest now with `docker buildx imagetools inspect postgres:17.11-alpine --format '{{json .Manifest.Digest}}'`. On 2026-12-25 it was `sha256:e5d2edd28b1f8d40a0a6c0c9cdc545b19b56a0d5d88f94bc11a97d970d4700d0`; use the command's output if it differs.
Check: `grep -cE 'postgres:17\.11-alpine@sha256:[0-9a-f]{64}' .github/workflows/ci.yml` prints 2, and `gh actions-lock --verify --fail-on-warning; echo "exit=$?"` prints `exit=0` (the image warning is gone).

- [ ] **Step 5: Terraform job**

`terraform_version: 1.14.9` (was `1.14.x`), and the init line becomes `terraform -chdir="$dir" init -backend=false -input=false -lockfile=readonly`.
Check:

```bash
for d in deploy/terraform/aws deploy/terraform/aws/examples/minimal deploy/terraform/aws/examples/existing-vpc; do
  terraform -chdir="$d" init -backend=false -input=false -lockfile=readonly >/dev/null && echo "ok $d"
done   # want three "ok" lines
```

- [ ] **Step 6: Verify the whole file**

```bash
uvx zizmor@1.33.1 --offline --no-progress --persona pedantic .github/workflows/ci.yml; echo "exit=$?"   # want 0, "No findings to report"
actionlint                                                                                             # want exit 0
grep -nE 'run:.*\$\{\{' .github/workflows/ci.yml; echo "exit=$? (want 1)"
git diff .github/workflows/ci.yml | grep -c '^[+-].*permissions'                                        # want 0
pnpm lint:biome
```

- [ ] **Step 7: Commit**

```bash
git add .github/workflows/ci.yml
git commit -m "chore(ci): harden ci workflow (credentials, timeouts, names, image digest)"
```

---

### Task 3: Harden the release workflow

**Files:**
- Modify: `.github/workflows/release.yml`
- Modify: `.github/workflows/actions.lock` (regenerated)
- Modify: `docs/deploy-compose.md` (verification command)

**Interfaces:**
- Consumes: `actions.lock` workflow from Task 1.
- Produces: both jobs reference `environment: release` (created by the owner in Task 11); the npm job is gated on the repository variable `NPM_PUBLISH`.

- [ ] **Step 1: See the audit fail**

Run: `uvx zizmor@1.33.1 --offline --no-progress --persona pedantic .github/workflows/release.yml; echo "exit=$?"`
Expected: non-zero, with `excessive-permissions`, `undocumented-permissions`, `cache-poisoning` (two), `artipacked` (two), `use-trusted-publishing`, `concurrency-limits`, `anonymous-definition` (two).

- [ ] **Step 2: Workflow header**

Replace the top-level `permissions` block and add concurrency:

```yaml
concurrency:
  group: release-${{ github.ref }}
  cancel-in-progress: false

permissions: {}
```

Check: `grep -c '^permissions: {}$' .github/workflows/release.yml` prints 1.

- [ ] **Step 3: `image` job identity and permissions**

`name: image`, `environment: release`, keep `timeout-minutes: 60`. Job permissions, each write scope with its reason as a trailing comment:

```yaml
    permissions:
      contents: read
      packages: write # push the image to ghcr.io
      id-token: write # Sigstore signing certificate for the attestation
      attestations: write # store the build provenance attestation
```

`artifact-metadata: write` is left out on purpose: it serves only artifact storage records, which exist for organization-owned repositories, and this repository belongs to a user account.
Check: `grep -c 'artifact-metadata' .github/workflows/release.yml` prints 0.

- [ ] **Step 4: `image` job checkout, ancestry gate and caches**

Checkout with `persist-credentials: false` and `fetch-depth: 0`, followed directly by:

```yaml
      - name: Tag is on main
        run: git merge-base --is-ancestor "$GITHUB_SHA" origin/main
```

`actions/setup-node`: remove `cache: pnpm`, add `package-manager-cache: false`. `docker/build-push-action`: delete `cache-from` and `cache-to`.
Check: `grep -nE 'cache-from|cache-to|cache: pnpm' .github/workflows/release.yml; echo "exit=$?"` prints only the npm job's `cache: pnpm` line (removed in step 6).

- [ ] **Step 5: `image` job tags, provenance and attestation**

`docker/metadata-action` tags:

```yaml
          tags: |
            type=raw,value=${{ github.ref_name }}
            type=raw,value=latest,enable=${{ !contains(github.ref_name, '-') }}
```

`docker/build-push-action`: add `id: build`, `provenance: mode=max`, `sbom: true`. New last step:

```yaml
      - uses: actions/attest@v4.2.2
        with:
          subject-name: ghcr.io/${{ github.repository_owner }}/nazr
          subject-digest: ${{ steps.build.outputs.digest }}
          push-to-registry: true
          # Storage records exist only for organization-owned repositories.
          create-storage-record: false
```

Check: `grep -c "enable=\${{ !contains(github.ref_name, '-') }}" .github/workflows/release.yml` prints 1. This proves the expression is present, not that it evaluates as intended (see Review Focus).

- [ ] **Step 6: Rewrite the `npm` job**

- `name: npm`, `if: vars.NPM_PUBLISH == 'true'` with the comment `# Off until the owner sets the repository variable NPM_PUBLISH to "true".`, `timeout-minutes: 20`, `environment: release`.
- `permissions: contents: read` and `id-token: write # npm trusted publishing (OIDC) and provenance`.
- Delete the job-level `env: NPM_TOKEN`, the `NODE_AUTH_TOKEN` env and the "Skip npm publish" step. No `secrets.` reference remains in the job.
- Steps, in this order, with nothing else:
  1. `actions/checkout` with the same options as the image job.
  2. "Tag is on main", the same step as the image job.
  3. `pnpm/action-setup`.
  4. `actions/setup-node`: keeps `node-version-file` and `registry-url`, loses `cache: pnpm`, gains `package-manager-cache: false`.
  5. `pnpm install --frozen-lockfile` (kept).
  6. `pnpm build --filter='!@nazr/api'` with its comment (kept: the package has no `prepack` script, so a pack without this build ships no `dist`).
  7. The publish step below. It packs with pnpm (which rewrites `workspace:` and `catalog:` specifiers) and publishes with the npm CLI bundled with Node 26, which performs the OIDC exchange:

```yaml
      - name: Publish @nazr/thumbmark
        run: |
          set -euo pipefail
          pnpm --filter @nazr/thumbmark pack --pack-destination "$RUNNER_TEMP/pack"
          npm publish "$RUNNER_TEMP"/pack/*.tgz --access public
```

- [ ] **Step 7: Relock and verify**

```bash
gh actions-lock --no-interactive                      # want: actions/attest@v4.2.2 (1e69f48) added
gh actions-lock --verify --fail-on-warning; echo "exit=$?"   # want 0
uvx zizmor@1.33.1 --offline --no-progress --persona pedantic .github/workflows; echo "exit=$?"   # want 0, "No findings to report"
actionlint                                            # want exit 0
grep -n 'secrets\.' .github/workflows/release.yml     # want exactly one line: password: ${{ secrets.GITHUB_TOKEN }}
grep -nE 'cache-from|cache-to|cache: pnpm' .github/workflows/release.yml; echo "exit=$? (want 1)"
grep -c 'pnpm install --frozen-lockfile' .github/workflows/release.yml   # want 2
# the tarball the publish step would upload contains the built bundle
p="$(mktemp -d)" && pnpm build --filter=@nazr/thumbmark && pnpm --filter @nazr/thumbmark pack --pack-destination "$p" \
  && tar -tzf "$p"/*.tgz | grep -c 'dist/thumbmark\.umd\.js$'          # want 1
```

- [ ] **Step 8: Prove the ancestry gate both ways**

```bash
git merge-base --is-ancestor 'v0.1.0^{commit}' origin/main; echo "exit=$?"                       # want 0
git merge-base --is-ancestor "$(git commit-tree 'HEAD^{tree}' -m probe </dev/null)" origin/main; echo "exit=$?"   # want 1
```

The second command creates one unreferenced commit object and changes no ref.

- [ ] **Step 9: Document verification in `docs/deploy-compose.md`**

After the paragraph that introduces `compose.ghcr.yml`, add one paragraph: releases after v0.1.0 carry a build provenance attestation, checked with

```bash
gh attestation verify oci://ghcr.io/georgeipsum/nazr:<tag> --repo GeorgeIpsum/nazr
```

and say that v0.1.0 predates attestations, and that pinning `NAZR_VERSION` to a release tag is the recommended setting.

- [ ] **Step 10: Commit**

```bash
pnpm lint:biome
git add .github/workflows/release.yml .github/workflows/actions.lock docs/deploy-compose.md
git commit -m "chore(ci): harden release workflow (least privilege, attestation, no caches, trusted publishing)"
```

---

### Task 4: Workflow lint job (actionlint, zizmor, lockfile verification)

**Files:**
- Create: `.github/zizmor.yml`
- Modify: `.github/workflows/ci.yml` (new job `workflows`)
- Modify: `.github/workflows/actions.lock` (regenerated)

**Interfaces:**
- Consumes: clean audits from Tasks 1 to 3.
- Produces: status check `workflows` (Task 11 requires it).

- [ ] **Step 1: Create `.github/zizmor.yml`**

zizmor discovers `.github/zizmor.yml` first. The file starts with no ignores:

```yaml
# zizmor configuration (https://docs.zizmor.sh/configuration/).
# CI runs the pedantic persona and fails on any finding. An ignore entry needs
# a comment above it giving the reason. Format:
#   rules:
#     <audit-id>:
#       ignore:
#         - <workflow file name>:<line>
rules: {}
```

- [ ] **Step 2: Add the `workflows` job to ci.yml**

```yaml
  workflows:
    name: workflows
    runs-on: ubuntu-latest
    timeout-minutes: 10
    steps:
      - uses: actions/checkout@v4.4.0
        with:
          persist-credentials: false
      - name: actionlint
        env:
          ACTIONLINT_VERSION: 1.7.12
          ACTIONLINT_SHA256: 8aca8db96f1b94770f1b0d72b6dddcb1ebb8123cb3712530b08cc387b349a3d8
        run: |
          set -euo pipefail
          file="actionlint_${ACTIONLINT_VERSION}_linux_amd64.tar.gz"
          curl -fsSLo "$RUNNER_TEMP/$file" "https://github.com/rhysd/actionlint/releases/download/v${ACTIONLINT_VERSION}/$file"
          echo "${ACTIONLINT_SHA256}  $RUNNER_TEMP/$file" | sha256sum -c -
          tar -xzf "$RUNNER_TEMP/$file" -C "$RUNNER_TEMP" actionlint
          "$RUNNER_TEMP/actionlint" -color
      - name: zizmor
        uses: zizmorcore/zizmor-action@v0.9.2
        with:
          version: 1.33.1
          persona: pedantic
          # Code scanning is not enabled: report through annotations, not SARIF.
          advanced-security: false
          annotations: true
      - name: actions.lock is in sync
        uses: github/gh-actions-lock@verify/v0.5.1
        with:
          args: --verify --fail-on-warning
```

The checksum is the `actionlint_1.7.12_linux_amd64.tar.gz` line of the release's `actionlint_1.7.12_checksums.txt`. The zizmor action audits `.` by default, which covers both workflows and `dependabot.yml`, and uses the job's read-only token for online audits.

- [ ] **Step 3: Relock and verify**

```bash
gh actions-lock --no-interactive    # want: zizmorcore/zizmor-action@v0.9.2 (1b4550e), github/gh-actions-lock@verify/v0.5.1 (5fa07d1),
                                    # and a transitive github/codeql-action entry via zizmor-action
gh actions-lock --verify --fail-on-warning; echo "exit=$?"                          # want 0
actionlint                                                                         # want exit 0
GH_TOKEN=$(gh auth token) uvx zizmor@1.33.1 --no-progress --persona pedantic .; echo "exit=$?"   # want 0, "No findings to report"
```

- [ ] **Step 4: Negative test for the lock check**

```bash
sed -i.bak 's|actions/upload-artifact@v7.0.2|actions/upload-artifact@v7.0.1|' .github/workflows/ci.yml
gh actions-lock --verify-local; echo "exit=$?"     # want non-zero
mv .github/workflows/ci.yml.bak .github/workflows/ci.yml
gh actions-lock --verify-local; echo "exit=$?"     # want 0
```

- [ ] **Step 5: Commit**

```bash
pnpm lint:biome
git add .github/zizmor.yml .github/workflows/ci.yml .github/workflows/actions.lock
git commit -m "chore(ci): lint workflows with actionlint, zizmor and the lockfile check"
```

---

### Task 5: pnpm supply-chain settings and JavaScript toolchain pins

**Files:**
- Modify: `pnpm-workspace.yaml`
- Modify: `packages/thumbmark/package.json` (one range)
- Modify: `pnpm-lock.yaml` (the rollup specifier and the `semver` 6.x entries)
- Modify: `.node-version`
- Modify: `.github/workflows/ci.yml` (one step in `ts`)

**Interfaces:**
- Produces: the `ts` job step named `No known high or critical advisories in production dependencies` (still under status check `ts`).
- Produces: the setting names Task 9 cites in CONTRIBUTING.md, exactly: `minimumReleaseAge`, `minimumReleaseAgeExclude`, `trustPolicy`, `blockExoticSubdeps`, `strictDepBuilds`, `allowBuilds`. `trustPolicyExclude` is not used.
- Produces: `.node-version` containing `26.15.1`.

- [ ] **Step 1: See strict builds fail**

Add only `strictDepBuilds: true` to `pnpm-workspace.yaml`, then run `rm -rf node_modules && pnpm install --frozen-lockfile`.
Expected: `ERR_PNPM_IGNORED_BUILDS  Ignored build scripts: @parcel/watcher@2.6.0, esbuild@0.25.12, esbuild@0.28.2`.

- [ ] **Step 2: Write the full settings block**

Append to `pnpm-workspace.yaml` after `catalog:` (the line from step 1 is part of it):

```yaml
# Supply-chain settings (https://pnpm.io/settings).
# Refuse versions published less than three days ago. For an urgent fix, list
# the exact package under minimumReleaseAgeExclude in the same change.
minimumReleaseAge: 4320
# Refuse a version whose publish trust level is lower than an earlier version's.
trustPolicy: no-downgrade
# Transitive dependencies may only come from the registry.
blockExoticSubdeps: true
# An unreviewed build script fails the install instead of being skipped.
strictDepBuilds: true
# Neither package needs its script here: both ship prebuilt binaries as optional dependencies.
allowBuilds:
  "@parcel/watcher": false
  esbuild: false
```

These two packages are already not built today (pnpm 10 skips dependency scripts by default), so the build output does not change.
Check: `rm -rf node_modules && pnpm install --frozen-lockfile; echo "exit=$?"` prints `exit=0` with no `ERR_PNPM_IGNORED_BUILDS`.

- [ ] **Step 3: Bound the rollup range and see the trust policy reject the lockfile**

In `packages/thumbmark/package.json` change `"rollup": ">=4.22.4"` to `"rollup": "^4.22.4"`, then run `pnpm install --lockfile-only`.
Expected: `ERR_PNPM_TRUST_DOWNGRADE  High-risk trust downgrade for "semver@6.3.1"`, reached through `@babel/core`. That was the only rejection in a trial on 2026-12-25. If a different package is rejected, stop and report it; do not add a `trustPolicyExclude` entry.

- [ ] **Step 4: Move the locked `semver` 6.x to 6.3.2**

`pnpm update` cannot do this, because it fails on the same check before it resolves. Use a temporary override:

1. Append to `pnpm-workspace.yaml`:

   ```yaml
   overrides:
     "semver@6.3.1": "6.3.2"
   ```

2. Run `pnpm install --lockfile-only` (want exit 0).
3. Delete those two lines from `pnpm-workspace.yaml`.
4. Run `pnpm install --lockfile-only` again (want exit 0). The lockfile keeps 6.3.2 because it satisfies `^6.3.1`.

Check:

```bash
grep -c '^overrides:' pnpm-workspace.yaml pnpm-lock.yaml               # want 0 for both
grep -c 'semver@6.3.1\|semver: 6.3.1' pnpm-lock.yaml                   # want 0
git diff pnpm-lock.yaml | grep '^[+-] ' | grep -v 'libc:' | wc -l      # want 14
```

The 14 lines are the rollup `specifier:` (`'>=4.22.4'` to `^4.22.4`), the `semver@6.3.2` key and `resolution:` under `packages:`, three `semver: 6.3.2` dependency lines, and the `semver@6.3.2` key under `snapshots:`, each as one removed and one added line. pnpm 10.27.0 may also add `libc:` metadata lines to some optional packages; those are expected. If any other `version:` or `resolution:` line changes, stop and report.

- [ ] **Step 5: Pin Node exactly**

Set the whole content of `.node-version` to `26.15.1` (the newest v26 on 2026-12-25; check with `curl -s https://nodejs.org/dist/index.json | jq -r '[.[]|select(.version|startswith("v26."))][0].version'`). Run `mise install` and confirm `node --version` prints `v26.15.1`.

- [ ] **Step 6: Add the audit step to the `ts` job**

Directly after `pnpm install --frozen-lockfile`:

```yaml
      - name: No known high or critical advisories in production dependencies
        run: pnpm audit --prod --audit-level high
```

Check: `pnpm audit --prod --audit-level high; echo "exit=$?"` prints "No known vulnerabilities found" and `exit=0`.

- [ ] **Step 7: Prove that a young version is refused**

The probe runs in a scratch directory with the repository's own `minimumReleaseAge` line and asks for a version published within the last two days. `renovate` is used only because it publishes several times a day.

```bash
d="$(mktemp -d)"
printf '{"name":"age-probe","private":true}\n' > "$d/package.json"
grep '^minimumReleaseAge:' pnpm-workspace.yaml > "$d/pnpm-workspace.yaml"
young=$(curl -s https://registry.npmjs.org/renovate | jq -r '.time | to_entries
  | map(select(.key != "created" and .key != "modified")) | max_by(.value)
  | select((now - (.value | sub("\\.[0-9]+Z$"; "Z") | fromdate)) < 172800) | .key')
echo "young=$young"
(cd "$d" && pnpm add --lockfile-only "renovate@$young"); echo "exit=$?"
```

Expected: `young=` is a version number, then `ERR_PNPM_NO_MATURE_MATCHING_VERSION  Version <young> (released ... ago) of renovate does not meet the minimumReleaseAge constraint` and `exit=1`. If `young=` is empty, no version was published in the last two days: rerun with `@aws-sdk/client-s3` in both places. Nothing in the repository changes.

- [ ] **Step 8: Verify**

```bash
rm -rf node_modules && pnpm install --frozen-lockfile; echo "exit=$?"   # want 0
pnpm config get minimumReleaseAge                                       # want 4320
pnpm build && pnpm test --filter='!@nazr/api'                           # want exit 0
actionlint && pnpm lint:biome
```

- [ ] **Step 9: Commit**

```bash
git add pnpm-workspace.yaml pnpm-lock.yaml packages/thumbmark/package.json .node-version .github/workflows/ci.yml
git commit -m "chore(ci): pnpm supply-chain settings, exact node version, prod audit"
```

---

### Task 6: Go module verification and govulncheck

**Files:**
- Modify: `apps/api/go.mod`, `apps/api/go.sum`, `go.work`, `go.work.sum` (if it changes)
- Modify: `.github/workflows/ci.yml` (job `go`)

**Interfaces:**
- Produces: Go version 1.26.12 in `go.mod`; Task 7 pins the build image to the same patch.
- Produces: `go tool govulncheck` (a `tool` directive in `apps/api/go.mod`), cited by Task 9's CONTRIBUTING.md.

- [ ] **Step 1: See govulncheck fail on the current tree**

Run in `apps/api`: `GOFLAGS= go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...; echo "exit=$?"`
Expected: `exit=1`, with `exit status 3` as the last line on stderr (`go run` reports a failing child as status 1; `go tool govulncheck` in step 5 and in CI returns 3 directly). On 2026-12-25 it reported 41 standard-library vulnerabilities (the module builds with go1.26.0). Once the toolchain is current, two called findings remain in `golang.org/x/net@v0.61.0` (GO-2026-7051, GO-2026-7052, fixed in v0.64.0).

- [ ] **Step 2: Raise the Go version**

```bash
cd apps/api
go mod edit -go=1.26.12
(cd ../.. && go work edit -go=1.26.12)
```

1.26.12 is the newest 1.26 patch (`curl -s 'https://go.dev/dl/?mode=json' | jq -r '.[].version'`). The `go` directive is used instead of a `toolchain` line because `actions/setup-go` reads the version from `go-version-file`.
Check: `go version` in `apps/api` prints `go1.26.12` (the toolchain is fetched on first use), and `grep -c '^go 1.26.12$' go.mod ../../go.work` prints 1 for both.

- [ ] **Step 3: Bump `golang.org/x/net` to the fixed version**

Run in `apps/api`: `go get golang.org/x/net@v0.64.0`
Check: `go list -m golang.org/x/net` prints `golang.org/x/net v0.64.0`.

- [ ] **Step 4: Add govulncheck as a tool and tidy**

```bash
cd apps/api
go get -tool golang.org/x/vuln/cmd/govulncheck@v1.11.0
GOWORK=off go mod tidy
```

Expected, from a trial on a scratch copy on 2026-12-25: govulncheck's own requirements raise `golang.org/x/crypto` to v0.61.0, `golang.org/x/net` to v0.65.0, `golang.org/x/sys` to v0.51.0, `golang.org/x/text` to v0.45.0, `golang.org/x/mod` to v0.44.0, `golang.org/x/sync` to v0.25.0 and `golang.org/x/tools` to v0.54.0, and add `golang.org/x/telemetry` and `golang.org/x/vuln v1.11.0` as indirect requirements. `go.mod` ends with one `tool ( ... )` block naming `golang.org/x/vuln/cmd/govulncheck` and `honnef.co/go/tools/cmd/staticcheck`. A different set of raised modules is not an error by itself (newer releases may exist); a lowered version is: stop and report it.

- [ ] **Step 5: Verify locally**

```bash
cd apps/api
go tool govulncheck ./...; echo "exit=$?"          # want 0, "No vulnerabilities found."
go mod verify                                      # want "all modules verified"
GOWORK=off go mod tidy -diff; echo "exit=$?"       # want 0, no output
GOFLAGS=-mod=readonly pnpm --filter @nazr/api lint # want exit 0
NAZR_TEST_REQUIRE_DB=1 go test -race ./...         # want PASS (needs Docker or NAZR_TEST_DATABASE_URL)
```

If govulncheck still reports a called vulnerability, bump the named module to its "Fixed in" version with `go get module@version` and rerun. Do not add an exclusion.

- [ ] **Step 6: Wire it into the `go` job**

Add `GOFLAGS: -mod=readonly` to the job's `env`. After the lint step add:

```yaml
      - name: Go modules are verified and tidy
        working-directory: apps/api
        env:
          GOWORK: "off"
        run: |
          go mod verify
          go mod tidy -diff
      - name: govulncheck
        working-directory: apps/api
        run: go tool govulncheck ./...
```

Check: `actionlint && uvx zizmor@1.33.1 --offline --no-progress --persona pedantic .github/workflows; echo "exit=$?"` prints `exit=0`.

- [ ] **Step 7: Commit**

```bash
pnpm lint:biome
git add apps/api/go.mod apps/api/go.sum go.work go.work.sum .github/workflows/ci.yml
git commit -m "chore(api): go 1.26.12, x/net fix, module verification and govulncheck in ci"
```

---

### Task 7: Container image digests

**Files:**
- Modify: `apps/api/Dockerfile` (lines 1, 4, 15)
- Modify: `deploy/compose/docker-compose.yml` (four `image:` lines)
- Modify: `docs/deploy-compose.md` (the sentence listing pinned tags)

**Interfaces:**
- Consumes: Go 1.26.12 from Task 6.
- Produces: a pinned `# syntax=` line that Dependabot does not update; Task 9 lists it among the versions bumped by hand.

- [ ] **Step 1: Resolve the digests**

```bash
for i in docker/dockerfile:1 golang:1.26.12 gcr.io/distroless/static:nonroot \
         alpine/openssl:3.5.9 postgres:17.11-alpine alpine/socat:1.8.1.3 redis:7.4.11-alpine; do
  echo "$i $(docker buildx imagetools inspect "$i" --format '{{json .Manifest.Digest}}')"
done
```

Values on 2026-12-25, for comparison only (floating tags move; use the command's output):
`docker/dockerfile:1` 572cebbc…f19183, `golang:1.26.12` 32e41162…d4b0f3, `distroless/static:nonroot` 8ce6dd87…a279b5, `alpine/openssl:3.5.9` b5d60ce9…653ed9, `postgres:17.11-alpine` e5d2edd2…4700d0, `alpine/socat:1.8.1.3` 9377a8c0…252908, `redis:7.4.11-alpine` d9436322…ed3193. The postgres digest must equal the one Task 2 wrote into ci.yml.

- [ ] **Step 2: Pin, keeping the tag for readability**

- Dockerfile line 1: `# syntax=docker/dockerfile:1@sha256:<digest>`
- Dockerfile line 4: `FROM --platform=$BUILDPLATFORM golang:1.26.12@sha256:<digest> AS build`
- Dockerfile line 15: `FROM gcr.io/distroless/static:nonroot@sha256:<digest>`
- The four compose images: `image: <name>:<tag>@sha256:<digest>`

Use the index (multi-platform) digest the command prints, not a per-platform one, because the release builds amd64 and arm64.

The `# syntax=` digest is pinned although Dependabot will not move it (author's call): Dependabot's Dockerfile parser reads `FROM` lines only (`docker/lib/dependabot/docker/file_parser.rb` in dependabot/dependabot-core, read on 2026-12-25). The digest is bumped by hand with the command in step 1.

- [ ] **Step 3: Update the docs sentence**

In `docs/deploy-compose.md`, the sentence "Images are pinned to specific tags (...)" becomes: images are pinned to a tag and a digest; Dependabot proposes updates; bump tag and digest together.

- [ ] **Step 4: Verify**

```bash
grep -cE '@sha256:[0-9a-f]{64}' apps/api/Dockerfile                    # want 3
grep -cE '@sha256:[0-9a-f]{64}' deploy/compose/docker-compose.yml      # want 4
docker compose -f deploy/compose/docker-compose.yml config -q; echo "exit=$?"   # want 0
docker build -t nazr:pin-check apps/api; echo "exit=$?"                # want 0
pnpm lint:biome
```

- [ ] **Step 5: Commit**

```bash
git add apps/api/Dockerfile deploy/compose/docker-compose.yml docs/deploy-compose.md
git commit -m "chore(deploy): pin build and compose images by digest"
```

---

### Task 8: Secret hygiene in the tree

**Files:**
- Create: `.gitleaks.toml`, `.gitleaksignore`
- Modify: `.gitignore`
- Modify: `deploy/compose/.env.example` (one comment)
- Modify: `.github/workflows/ci.yml` (new job `secrets`)

**Interfaces:**
- Produces: status check `secrets` (Task 11 requires it).

- [ ] **Step 1: Confirm `.gitignore` is clean, then see the scan fail without configuration**

Run: `git diff --quiet -- .gitignore; echo "exit=$?"`
Expected: `exit=0`. This task stages `.gitignore`, so the file must carry no uncommitted change when the task starts. On `exit=1`, stop and report to the lead; do not stage, revert or edit the pending change.

Run: `gitleaks git --no-banner --redact --log-opts="--all -- . :(exclude)packages/jb" .; echo "exit=$?"`
Expected: exit 1 with three findings, all reviewed as false positives: the RFC 7515 test key in `apps/api/internal/widgettoken/jws_test.go`, and two documentation lines in commit 3754a3b8 (`docs/configuration.md:95`, `docs/protocol.md:57`).

- [ ] **Step 2: Create `.gitleaks.toml`**

```toml
title = "nazr"

[extend]
useDefault = true

[[allowlists]]
description = "Not scanned by this job"
paths = ['''^packages/jb/''']

[[allowlists]]
description = "RFC 7515 appendix A test key, public by definition"
paths = ['''^apps/api/internal/widgettoken/jws_test\.go$''']
```

- [ ] **Step 3: Create `.gitleaksignore`** with the two historical fingerprints, each under a comment line giving the reason:

```
# empty NAZR_JA4DB_TOKEN= line in an env listing
3754a3b83bfcf470e7520b23a21274c54d20c2c5:docs/configuration.md:generic-api-key:95
# curl example with a $KEY placeholder
3754a3b83bfcf470e7520b23a21274c54d20c2c5:docs/protocol.md:curl-auth-header:57
```

- [ ] **Step 4: Extend `.gitignore`**

Append to the existing file, keeping every existing line:

```gitignore

# secrets and local state
*.tfvars
*.tfvars.json
*.tfplan
tfplan
*.pem
*.key
*.p12
*.pfx
.npmrc

# editors and OS
.DS_Store
.idea/
.vscode/
playwright-report/
```

- [ ] **Step 5: Comment the compose default**

In `deploy/compose/.env.example`, above the `NAZR_DATABASE_URL` line, add: `# nazr:nazr is the local compose default. Change the password for any reachable deployment.`

- [ ] **Step 6: Add the `secrets` job to ci.yml**

```yaml
  secrets:
    name: secrets
    runs-on: ubuntu-latest
    timeout-minutes: 10
    steps:
      - uses: actions/checkout@v4.4.0
        with:
          persist-credentials: false
          fetch-depth: 0
      - name: gitleaks
        env:
          GITLEAKS_VERSION: 8.30.1
          GITLEAKS_SHA256: 551f6fc83ea457d62a0d98237cbad105af8d557003051f41f3e7ca7b3f2470eb
        run: |
          set -euo pipefail
          file="gitleaks_${GITLEAKS_VERSION}_linux_x64.tar.gz"
          curl -fsSLo "$RUNNER_TEMP/$file" "https://github.com/gitleaks/gitleaks/releases/download/v${GITLEAKS_VERSION}/$file"
          echo "${GITLEAKS_SHA256}  $RUNNER_TEMP/$file" | sha256sum -c -
          tar -xzf "$RUNNER_TEMP/$file" -C "$RUNNER_TEMP" gitleaks
          "$RUNNER_TEMP/gitleaks" git --no-banner --redact .
```

gitleaks reads `.gitleaks.toml` and `.gitleaksignore` from the repository root. The checksum is the `gitleaks_8.30.1_linux_x64.tar.gz` line of the release's `gitleaks_8.30.1_checksums.txt`.

- [ ] **Step 7: Verify**

```bash
gitleaks git --no-banner --redact --log-opts="--all -- . :(exclude)packages/jb" .; echo "exit=$?"   # want 0, "no leaks found"
git check-ignore deploy/terraform/aws/terraform.tfvars key.pem .npmrc .vscode/settings.json .DS_Store | wc -l   # want 5
git ls-files -ci --exclude-standard -- . ':(exclude)packages/jb'; echo "(want no output above)"
git check-ignore -q deploy/compose/.env.example; echo "exit=$? (want 1: still tracked)"
actionlint && uvx zizmor@1.33.1 --offline --no-progress --persona pedantic .; gh actions-lock --verify --fail-on-warning; pnpm lint:biome
```

The new job adds a `uses:` line for an action that is already locked. If the lock check still reports a difference, run `gh actions-lock --no-interactive`, rerun the check, and add `.github/workflows/actions.lock` to the commit in step 8.

- [ ] **Step 8: Commit**

```bash
git add .gitleaks.toml .gitleaksignore .gitignore deploy/compose/.env.example .github/workflows/ci.yml
git commit -m "chore(ci): gitleaks job, wider gitignore for secrets and local state"
```

---

### Task 9: Policy files

**Files:**
- Create: `SECURITY.md`, `.github/CODEOWNERS`, `.github/PULL_REQUEST_TEMPLATE.md`, `.github/ISSUE_TEMPLATE/config.yml`
- Modify: `CONTRIBUTING.md` (every section except Fixtures and Syncing upstream is rewritten)
- Modify: `CLAUDE.md` (two comment strings in the Commands block), `README.md` (Licensing section, one sentence)

**Interfaces:**
- Consumes: tool versions and commands from Tasks 1 to 8; the setting names in Task 5's Interfaces block; the `# syntax=` pin from Task 7.
- Consumes: the tree left by the prerequisite plan named in Global Constraints (no `apps/api/internal/httpfp/ja4h.go`; one README paragraph on FoxIO-licensed methods).

- [ ] **Step 1: Check the prerequisite**

```bash
test ! -e apps/api/internal/httpfp/ja4h.go && echo gone                               # want "gone"
grep -c 'FoxIO-licensed methods are behind a build-time feature flag' README.md      # want 1
grep -c 'cookie-free' README.md                                                      # want 0
```

On any other result, stop and report to the lead. Do not write any file of this task, and do not touch that code or that README text here: this task would otherwise publish a rule the tree contradicts.

- [ ] **Step 2: `SECURITY.md`**

Sections and required content:
- **Supported versions:** the latest release tag and `main`.
- **Reporting:** privately, through `https://github.com/GeorgeIpsum/nazr/security/advisories/new` ("Report a vulnerability" on the Security tab). Do not open a public issue or pull request for a vulnerability.
- **What to expect:** acknowledgement within 7 days; the project has one maintainer; fixes ship in a new release and are credited unless the reporter declines.
- **Scope:** `apps/api`, `packages/thumbmark`, `packages/widget`, `deploy/`, the published container image and the release workflow. Out of scope: ways to evade or spoof fingerprinting that do not cross a security boundary (report those as ordinary issues), and findings that need a deployment configured against `docs/configuration.md`.
- **Verifying a release:** the `gh attestation verify` command from Task 3.

Check: `test -s SECURITY.md && grep -c 'security/advisories/new' SECURITY.md` prints 1.

- [ ] **Step 3: `CONTRIBUTING.md`: toolchain, commands and testing**

Keep the existing Fixtures and Syncing upstream sections as they are. Rewrite these sections with these exact facts:

- **Toolchain:** Node 26 (exact version in `.node-version`; `mise install` provides Node and pnpm), pnpm 10.27.0 (`packageManager` in `package.json`), Go 1.26 (exact version in `apps/api/go.mod`), Docker, Terraform >= 1.9 (CI uses 1.14.9) and tflint for `deploy/terraform` only.
- **Commands block:** the six commands of today's block. Only the `lint:biome` comment changes: `pnpm lint:biome      # Biome on workspace sources, root files and .github; docs/, deploy/ and packages/jb are excluded in biome.json`. Of the three bullets under the block, the two on `pnpm --filter` stay and the `pnpm smoke:compose` bullet is removed (Testing describes it).
- **Testing:**
  - Go tests start Postgres in Docker or use `NAZR_TEST_DATABASE_URL`; without either the store tests skip silently unless `NAZR_TEST_REQUIRE_DB=1` (CI sets it).
  - Demo e2e needs Postgres, refuses to run when something else holds port 5432 (`NAZR_E2E_DATABASE_URL` points it elsewhere), builds `apps/api/bin/nazr` only when missing (rebuild with `pnpm --filter @nazr/api build` after Go changes), and needs `pnpm build --filter=@nazr/widget` first.
  - Client e2e needs a fresh `pnpm --filter @nazr/thumbmark build`; CI runs only `e2e/obfuscated-umd.spec.ts` because the other specs call a live third-party API.
  - Compose smoke test: `pnpm smoke:compose` does not start the stack. Build the widget (`pnpm build --filter=@nazr/widget`, `pnpm --filter @nazr/api sync-widget`), start it with `docker compose -f deploy/compose/docker-compose.yml up -d --build`, then run `pnpm smoke:compose`. It runs 21 checks and then runs `down -v`, which deletes the stack's volumes, unless `KEEP=1`.

Check:

```bash
grep -c 'Node 22' CONTRIBUTING.md                         # want 0
grep -c 'widget' CONTRIBUTING.md                          # want >= 3
grep -c 'brings up the compose stack\|whole repo' CONTRIBUTING.md   # want 0
```

- [ ] **Step 4: `CONTRIBUTING.md`: dependencies, supply chain and secrets**

- **Dependencies and supply chain:**
  - Installs use `pnpm install --frozen-lockfile`. `pnpm-workspace.yaml` refuses versions younger than three days (`minimumReleaseAge`), trust downgrades (`trustPolicy`; there are no exceptions, and adding one needs the maintainer's agreement), non-registry transitive dependencies (`blockExoticSubdeps`) and unreviewed build scripts (`strictDepBuilds`). For an urgent fix, add the exact package to `minimumReleaseAgeExclude` in the same pull request and say why.
  - A new dependency with a build script must be added to `allowBuilds` with `true` or `false` and a reason.
  - CI runs `pnpm audit --prod --audit-level high`. When it fails on an advisory unrelated to your change, the fix is a bump of the affected package in its own commit (through an `overrides` entry with a comment when the package is transitive). If no fixed version exists, tell the maintainer; do not weaken the step in the same pull request.
  - Actions are locked in `.github/workflows/actions.lock`. After adding or changing any `uses:` line, run `gh actions-lock` (GitHub CLI extension `github/gh-actions-lock`) and commit the lockfile. Never edit it by hand. Dependabot regenerates the matching lockfile entry in its own pull requests; if one arrives without it, run `gh actions-lock` on that branch.
  - CI lints workflows with actionlint and zizmor (pedantic persona). An ignore goes in `.github/zizmor.yml` with a reason.
  - The Go job runs `go mod verify`, `go mod tidy -diff` and `go tool govulncheck ./...`. When govulncheck fails on an advisory unrelated to your change, the fix is a module or Go version bump in its own commit.
  - Versions Dependabot does not update, bumped by hand: `.node-version`; `packageManager` and `mise.toml` (keep both in step); the Go version in `apps/api/go.mod` and `go.work` together with the `golang` tag in `apps/api/Dockerfile`; the `# syntax=` digest on line 1 of `apps/api/Dockerfile`; govulncheck (`go get -tool golang.org/x/vuln/cmd/govulncheck@<version>` in `apps/api`); the Postgres service image digest in `ci.yml`; and the actionlint, zizmor, gitleaks and Terraform versions in `ci.yml`.
- **Secrets:** never commit credentials, `.env` files, keys, certificates, `*.tfvars` or state. CI runs gitleaks; a false positive goes in `.gitleaksignore` with a comment.

Check:

```bash
grep -c 'minimumReleaseAgeExclude' CONTRIBUTING.md        # want >= 1
grep -c 'trustPolicyExclude' CONTRIBUTING.md              # want 0
grep -c 'pnpm audit --prod --audit-level high' CONTRIBUTING.md   # want 1
grep -c '# syntax=' CONTRIBUTING.md                       # want 1
grep -c 'govulncheck@' CONTRIBUTING.md                    # want 1
```

- [ ] **Step 5: `CONTRIBUTING.md`: commits, pull requests and the two closed areas**

- **Commits:** `type(scope): subject`, types `feat`, `fix`, `chore`, `docs`, `test`, scopes `thumbmark`, `api`, `demo`, `widget`, `deploy`, `docs`, `ci`. Commits must be signed (GPG or SSH): `main` rejects unsigned commits.
- **Pull requests:** changes arrive as pull requests against `main`; all CI checks must pass; workflows from forks wait for the maintainer's approval before they run; changes are reviewed against the design spec in `docs/superpowers/`.
- **FoxIO-licensed methods**, this text exactly. Its third sentence is the rule sentence the prerequisite plan uses in every other document, word for word:

  > JA4, the TLS client fingerprint, is the only JA4+ method in the public build. Every other JA4+ method is a FoxIO-licensed method. FoxIO-licensed methods are behind a build-time feature flag and are not part of the public build without a usage or licensing agreement with FoxIO. Pull requests that add a FoxIO-licensed method to `main`, or a build tag, a setting, a stub or test vectors for one, are declined.

- **`packages/jb`**, this text exactly:

  > `packages/jb` is not open to contributions. Do not open pull requests that add, change or remove anything under it, and do not include it in repository-wide refactors or formatting changes.

- **Security:** one line pointing to `SECURITY.md`.
- **Licensing:** keep the current two sentences unchanged.

Check:

```bash
grep -c 'not part of the public build without a usage or licensing agreement with FoxIO' CONTRIBUTING.md   # want 1
grep -c 'packages/jb. is not open to contributions' CONTRIBUTING.md        # want 1
grep -c 'SECURITY.md' CONTRIBUTING.md                                      # want >= 1
grep -c -i 'ja4h\|ja4t' CONTRIBUTING.md                                    # want 0
```

- [ ] **Step 6: `README.md` Licensing section**

Add one sentence after the last paragraph of the section: vulnerability reports go through `SECURITY.md`, and contribution rules, including the one on FoxIO-licensed methods, are in `CONTRIBUTING.md` (link both). Do not restate the FoxIO rule here: the prerequisite plan wrote that paragraph.
Check: `grep -c 'SECURITY.md' README.md` prints 1, and `git grep -c -i 'ja4h' -- README.md` still prints `README.md:1`.

- [ ] **Step 7: `.github/CODEOWNERS`**

```
# One maintainer owns everything. Listed so code owner review can be required later.
* @GeorgeIpsum
```

- [ ] **Step 8: `.github/PULL_REQUEST_TEMPLATE.md`**

A one-line summary prompt and this checklist:
- `pnpm lint`, `pnpm lint:biome`, `pnpm typecheck` and `pnpm test` pass
- fixtures regenerated if client components, stringify or filtering changed
- stabilization rules mirrored in `packages/thumbmark/src/options.ts` and `apps/api/internal/fingerprint/rules.go`
- `gh actions-lock` rerun if a `uses:` line changed
- no FoxIO-licensed method (any JA4+ method other than JA4), and no build tag, setting, stub or test vector for one
- nothing under `packages/jb` touched
- no secrets, credentials or deployment data

- [ ] **Step 9: `.github/ISSUE_TEMPLATE/config.yml`**

```yaml
blank_issues_enabled: true
contact_links:
  - name: Report a security vulnerability
    url: https://github.com/GeorgeIpsum/nazr/security/advisories/new
    about: Report vulnerabilities privately. Do not open a public issue.
```

- [ ] **Step 10: `CLAUDE.md`, two strings only**

- `pnpm lint:biome      # Biome across the whole repo, including Markdown` becomes `pnpm lint:biome      # Biome on workspace sources, root files and .github (docs/, deploy/ and packages/jb are excluded)`
- `pnpm smoke:compose   # brings up the compose stack, runs 21 checks, tears down (KEEP=1 keeps it)` becomes `pnpm smoke:compose   # runs 21 checks against an already running compose stack, then down -v (KEEP=1 keeps it)`

- [ ] **Step 11: Verify**

```bash
for f in SECURITY.md .github/CODEOWNERS .github/PULL_REQUEST_TEMPLATE.md .github/ISSUE_TEMPLATE/config.yml; do test -s "$f" && echo "ok $f"; done   # want four "ok" lines
grep -c 'brings up the compose stack' CLAUDE.md                     # want 0
grep -c 'whole repo' CLAUDE.md                                      # want 0
git diff --stat CLAUDE.md                                           # want 2 insertions, 2 deletions
LC_ALL=C grep -n $'\xe2\x80\x94' SECURITY.md CONTRIBUTING.md .github/PULL_REQUEST_TEMPLATE.md; echo "exit=$? (want 1: no em dashes)"
pnpm lint:biome
```

- [ ] **Step 12: Commit**

```bash
git add SECURITY.md CONTRIBUTING.md README.md CLAUDE.md .github/CODEOWNERS .github/PULL_REQUEST_TEMPLATE.md .github/ISSUE_TEMPLATE/config.yml
git commit -m "docs(docs): security policy, contribution rules, codeowners and pull request template"
```

---

### Task 10: Push and watch CI

**Lead runs this; not run by an implementer.** It needs the owner's go-ahead and changes no file.

**Interfaces:**
- Consumes: the commits of Tasks 1 to 9 and of the prerequisite plan on local `main`; Task 11 gate A applied by the owner.
- Produces: a green CI run on `main` with eight jobs, which Task 11 gate B waits for.

- [ ] **Step 1: Refuse to push unless every precondition holds**

```bash
git branch --show-current                                                            # want main
test ! -e apps/api/internal/httpfp/ja4h.go && echo gone                               # want "gone"
grep -c 'FoxIO-licensed methods are behind a build-time feature flag' README.md      # want 1
grep -c 'cookie-free' README.md                                                      # want 0
gh api repos/GeorgeIpsum/nazr/private-vulnerability-reporting --jq .enabled          # want true (gate A1)
git status --short -- . ':(exclude)packages/jb' | grep -v '^??'; echo "exit=$? (want 1: nothing modified or staged)"
git log --oneline origin/main..main                                                  # read every line: only commits of the two plans
```

If any line differs, do not push. The second, third and fourth lines guard against publishing CONTRIBUTING.md's rule on FoxIO-licensed methods ahead of the removal it describes.

- [ ] **Step 2: Push `main` and watch the run for that commit**

```bash
sha="$(git rev-parse HEAD)"
git push origin main
run=""
for _ in $(seq 1 30); do
  run="$(gh run list --workflow CI --commit "$sha" --json databaseId --jq '.[0].databaseId')"
  [ -n "$run" ] && break
  sleep 5
done
gh run watch "$run" --exit-status
```

The run is selected by commit, so a previous run cannot be picked up while the new one is being registered.
Expected: all eight jobs succeed (`ts`, `go`, `fixtures`, `compose`, `e2e`, `terraform`, `workflows`, `secrets`). This run is the first proof of two things that cannot be tested locally: the runner accepting the lockfile, and `pnpm/action-setup`, `setup-node` and `setup-go` resolving the pinned versions. A failure in a job this plan added or changed is fixed before Task 11 gate B.

---

### Task 11: Owner checklist of GitHub settings

**Owner runs this; not run by the implementer.** No implementer or agent executes a write command in this task. Read-back commands are safe for anyone with read access. The repository is `GeorgeIpsum/nazr`, owned by a user account on the free plan; the commands need an admin token (`gh auth status`).

Each item: current state (read on 2026-12-25), read-back, write, and the settings path as an alternative.

**Gate A: before the Task 10 push** (SECURITY.md links to the private reporting form)

- [ ] **A1. Private vulnerability reporting** (currently `{"enabled":false}`)
  - Read: `gh api repos/GeorgeIpsum/nazr/private-vulnerability-reporting`
  - Write: `gh api -X PUT repos/GeorgeIpsum/nazr/private-vulnerability-reporting`
  - UI: Settings > Advanced Security > Private vulnerability reporting > Enable.

- [ ] **A2. Secret scanning and push protection** (both already enabled; confirm only)
  - Read: `gh api repos/GeorgeIpsum/nazr --jq .security_and_analysis` (want `secret_scanning` and `secret_scanning_push_protection` both `enabled`)
  - Generic patterns (the setting "Generic patterns" under Secret Protection; `secret_scanning_non_provider_patterns` in the API, currently `disabled`): not available here. GitHub's docs list it for organization-owned repositories on GitHub Team with GitHub Secret Protection enabled. No command is given; revisit only if the repository moves to an organization.
  - Validity checks (`secret_scanning_validity_checks`, currently `disabled`): the docs list the same repository types. Enable it only if the toggle is offered under Settings > Advanced Security > Secret Protection. The repository API has no field to set it.
  - Account level: github.com/settings/security_analysis > "Push protection for yourself".

- [ ] **A3. Dependabot alerts and security updates** (both currently off)
  - Read: `gh api -i repos/GeorgeIpsum/nazr/vulnerability-alerts | head -1` (204 is on, 404 is off) and `gh api repos/GeorgeIpsum/nazr/automated-security-fixes`
  - Write: `gh api -X PUT repos/GeorgeIpsum/nazr/vulnerability-alerts` then `gh api -X PUT repos/GeorgeIpsum/nazr/automated-security-fixes`
  - UI: Settings > Advanced Security > Dependabot alerts, Dependabot security updates.
  - Expect alerts for the 22 advisories `pnpm audit` reports in development dependencies; open Dependabot pull request 39 addresses part of them.

**Gate B: after the Task 10 push is green**

- [ ] **B1. Actions policy: allowed actions and required pinning** (currently `{"enabled":true,"allowed_actions":"all","sha_pinning_required":false}`)
  - Order matters: enabling this before `actions.lock` is on `main` rejects every run.
  - Read: `gh api repos/GeorgeIpsum/nazr/actions/permissions` and `gh api repos/GeorgeIpsum/nazr/actions/permissions/selected-actions`
  - Write:
    ```bash
    gh api -X PUT repos/GeorgeIpsum/nazr/actions/permissions -F enabled=true -f allowed_actions=selected -F sha_pinning_required=true
    gh api -X PUT repos/GeorgeIpsum/nazr/actions/permissions/selected-actions --input - <<'JSON'
    {"github_owned_allowed":true,"verified_allowed":false,"patterns_allowed":["pnpm/action-setup@*","hashicorp/setup-terraform@*","terraform-linters/setup-tflint@*","docker/setup-qemu-action@*","docker/setup-buildx-action@*","docker/login-action@*","docker/metadata-action@*","docker/build-push-action@*","zizmorcore/zizmor-action@*"]}
    JSON
    ```
  - UI: Settings > Actions > General > Actions permissions > "Allow GeorgeIpsum, and select non-GeorgeIpsum, actions and reusable workflows", tick "Allow actions created by GitHub", leave "Allow actions by Marketplace verified creators" unticked, and enable "Require actions to be pinned to a full-length commit SHA".
  - GitHub's docs say a tag-pinned allowlist entry such as `actions/checkout@v6` does not match a locked dependency and that a wildcard does; the entries above use `@*` for that reason. The same wildcards keep matching after pull request 19 bumps the majors.
  - Verify: `gh workflow run` is not available for these workflows, so re-run the latest CI run: `gh run rerun "$(gh run list --workflow CI --branch main --limit 1 --json databaseId --jq '.[0].databaseId')"` and watch it pass.
  - Rollback, if a job fails at startup with a policy error (then report which action was refused):
    ```bash
    gh api -X PUT repos/GeorgeIpsum/nazr/actions/permissions -F enabled=true -f allowed_actions=all -F sha_pinning_required=false
    ```

- [ ] **B2. Default token and approvals** (already at the safe values; confirm only)
  - Read: `gh api repos/GeorgeIpsum/nazr/actions/permissions/workflow` (want `{"default_workflow_permissions":"read","can_approve_pull_request_reviews":false}`)
  - Write, only if it differs: `gh api -X PUT repos/GeorgeIpsum/nazr/actions/permissions/workflow -f default_workflow_permissions=read -F can_approve_pull_request_reviews=false`

- [ ] **B3. Fork pull request approval** (currently `first_time_contributors`)
  - Read: `gh api repos/GeorgeIpsum/nazr/actions/permissions/fork-pr-contributor-approval`
  - Write: `gh api -X PUT repos/GeorgeIpsum/nazr/actions/permissions/fork-pr-contributor-approval -f approval_policy=all_external_contributors`
  - UI: Settings > Actions > General > "Approval for running fork pull request workflows from contributors" > "Require approval for all external contributors".

- [ ] **B4. Ruleset for `main`** (currently one ruleset, id 26271651: deletion, non_fast_forward, required_signatures, pull_request; the admin role bypasses all four on every push)

  Trade-off. A required pull request and required status checks both block a direct push, because a pushed commit has no pull request and no check results yet. A solo maintainer who pushes to `main` therefore needs a bypass for those two rules. No force push, no deletion and signed commits do not block a normal signed push and need no bypass.

  Recommendation: split the rules. Ruleset `main` keeps deletion, non_fast_forward and required_signatures with **no bypass**, so they bind the owner too. A second ruleset `main-pull-requests` holds pull_request and required_status_checks with the admin bypass kept, so direct pushes continue (each is logged as a bypass) while every pull request, Dependabot's included, needs eight green checks to merge. Cost: an unsigned commit can no longer be pushed to `main` by anyone, and a force push needs the ruleset edited first.

  - Read: `gh api repos/GeorgeIpsum/nazr/rulesets` and `gh api repos/GeorgeIpsum/nazr/rulesets/26271651 > main-ruleset.json`
  - Write, in this order so the pull request rule never lapses. Both bodies are built from the read-back, so no field is retyped:
    ```bash
    jq '{name: "main-pull-requests", target, enforcement, conditions,
         rules: ([.rules[] | select(.type == "pull_request")] + [{type: "required_status_checks", parameters: {
           strict_required_status_checks_policy: false, do_not_enforce_on_create: false,
           required_status_checks: (["ts","go","fixtures","compose","e2e","terraform","workflows","secrets"] | map({context: .}))}}]),
         bypass_actors}' main-ruleset.json | gh api -X POST repos/GeorgeIpsum/nazr/rulesets --input -

    jq '{name, target, enforcement, conditions,
         rules: [.rules[] | select(.type != "pull_request")], bypass_actors: []}' main-ruleset.json \
      | gh api -X PUT repos/GeorgeIpsum/nazr/rulesets/26271651 --input -
    ```
  - UI: Settings > Rules > Rulesets.
  - Verify: `gh api repos/GeorgeIpsum/nazr/rulesets --jq '.[] | {id, name, enforcement}'` lists both; a normal signed push to `main` still succeeds; `gh api repos/GeorgeIpsum/nazr/rulesets/rule-suites --jq '.[0] | {ref, result}'` shows the push.
  - Optional, once pull requests from others arrive: set `require_code_owner_review` to true in the pull_request rule (CODEOWNERS exists after Task 9).

- [ ] **B5. Tag ruleset for `v*`** (currently none; `v0.1.0` can be moved or deleted, and a moved tag re-runs the release)
  - Read: `gh api 'repos/GeorgeIpsum/nazr/rulesets?targets=tag'`
  - Write:
    ```bash
    gh api -X POST repos/GeorgeIpsum/nazr/rulesets --input - <<'JSON'
    {"name":"release-tags","target":"tag","enforcement":"active","conditions":{"ref_name":{"include":["refs/tags/v*"],"exclude":[]}},"rules":[{"type":"deletion"},{"type":"non_fast_forward"},{"type":"update"}],"bypass_actors":[]}
    JSON
    ```
  - Effect: new `v*` tags can still be pushed; an existing one cannot be moved or deleted by anyone until the ruleset is edited.
  - UI: Settings > Rules > Rulesets > New tag ruleset.

- [ ] **B6. Code scanning (CodeQL default setup)** (currently `not-configured`)
  - Read: `gh api repos/GeorgeIpsum/nazr/code-scanning/default-setup`
  - Write: `gh api -X PATCH repos/GeorgeIpsum/nazr/code-scanning/default-setup -f state=configured -f query_suite=default -f 'languages[]=actions' -f 'languages[]=go' -f 'languages[]=javascript-typescript'`
  - UI: Settings > Advanced Security > Code scanning > CodeQL analysis > Set up > Default.
  - Default setup scans the whole repository and cannot exclude a path. Decide first whether that is acceptable for every directory.
  - Follow-up for an implementer once this is on: in the `workflows` job set `advanced-security: true`, remove `annotations: true`, and give that job `permissions: contents: read` plus `security-events: write`; then add a `code_scanning` rule to `main-pull-requests` if wanted.

- [ ] **B7. "Require lockfile" policy (optional; do it last in gate B)** (currently no policy: `{"total_count":0,"policies":[]}`)
  - What it adds: B1's pinning rule is satisfied by the lockfile, but a workflow that is not in the lockfile and uses SHA pins also passes it. This policy blocks every workflow that is not onboarded to `actions.lock`, including one with no `uses:` line. The two are independent checks and a run must pass both.
  - There is no trial mode here: Evaluate mode is GitHub Enterprise Cloud only, so the policy goes straight to Active. Do it only after B1 has been verified green and `gh actions-lock --verify` exits 0 on `main`.
  - Read: `gh api repos/GeorgeIpsum/nazr/actions/policies`
  - Write:
    ```bash
    gh api -X POST repos/GeorgeIpsum/nazr/actions/policies --input - <<'JSON'
    {"name":"require-lockfile","enforcement":"active","rules":[{"type":"require_lockfile"}]}
    JSON
    ```
  - UI: Settings > Actions > Policies > new policy > Require lockfile > Active.
  - Not confirmed: the read endpoint answers for this repository, but the docs do not say whether a repository owned by a user account may create a policy. If the write is refused or the Policies page is not offered, skip this item; nothing else depends on it.
  - Verify: re-run the latest CI run as in B1. Also confirm that the next CodeQL default setup run (B6) and the next Dependabot update run still start: the docs do not say whether the policy reaches GitHub-managed workflows.
  - Rollback: `gh api -X DELETE repos/GeorgeIpsum/nazr/actions/policies/<id>`, with the `id` from the read.

**Gate C: before the next `v*` tag**

- [ ] **C1. Release environment** (currently no environments; `release.yml` references `release` after Task 3, and GitHub creates a missing environment unprotected on first use)
  - Read: `gh api repos/GeorgeIpsum/nazr/environments` and `gh api user --jq '{login, id}'` (want id 2670350)
  - Write:
    ```bash
    gh api -X PUT repos/GeorgeIpsum/nazr/environments/release --input - <<'JSON'
    {"prevent_self_review":false,"reviewers":[{"type":"User","id":2670350}],"deployment_branch_policy":{"protected_branches":false,"custom_branch_policies":true}}
    JSON
    gh api -X POST repos/GeorgeIpsum/nazr/environments/release/deployment-branch-policies -f name='v*' -f type=tag
    ```
  - UI: Settings > Environments > New environment "release" > Required reviewers; Deployment branches and tags > Selected branches and tags > add tag rule `v*`.
  - Effect: each release run waits for the owner's approval, and only `v*` tags can deploy to the environment. `prevent_self_review` stays false because there is one maintainer.
  - Verify: `gh api repos/GeorgeIpsum/nazr/environments/release --jq '{protection_rules, deployment_branch_policy}'`.

- [ ] **C2. After the next release, verify the attestation and the `latest` rule**
  - `gh attestation verify oci://ghcr.io/georgeipsum/nazr:<tag> --repo GeorgeIpsum/nazr` (want exit 0)
  - Package access, UI only: github.com/users/GeorgeIpsum/packages/container/nazr/settings > "Manage Actions access" lists only this repository.
  - First prerelease tag (a tag with a `-`, such as `v0.2.0-rc.1`): record `docker buildx imagetools inspect ghcr.io/georgeipsum/nazr:latest --format '{{json .Manifest.Digest}}'` before pushing the tag and again after the run. The two digests must be equal. This is the first proof that a prerelease does not move `latest`.

- [ ] **C3. npm publishing (only when the owner wants the package on npm)**
  - Decide the published licence first: `packages/thumbmark/package.json` says `MIT` while the README says the fork's additions are GPL-3.0.
  - `@nazr/thumbmark` does not exist on the registry. Look up the current trusted publisher procedure at https://docs.npmjs.com/trusted-publishers (whether a first manual publish is needed before a publisher can be attached); configure the publisher with repository `GeorgeIpsum/nazr`, workflow `release.yml`, environment `release`.
  - Then: `gh variable set NPM_PUBLISH --body true --repo GeorgeIpsum/nazr`. Read-back: `gh variable list --repo GeorgeIpsum/nazr`.

**Housekeeping the owner may want at the same time**

- [ ] **Pull request 19 first** (the six Node 20 actions, see Global Constraints). After the push, comment `@dependabot rebase` on it. Expected: the rebased pull request changes `.github/workflows/actions.lock` together with the six `uses:` lines, and `workflows` is green. If the lockfile is not in the diff, check the branch out, run `gh actions-lock --no-interactive`, commit `actions.lock` and push to that branch. Merge it once all eight checks pass.
- [ ] Open Dependabot pull requests 24 to 39 predate the cooldown, the pnpm settings and Go 1.26.12. Close or rebase them (`@dependabot rebase`) after the push. Pull request 38 (gomod group) overlaps the `golang.org/x` bumps of Task 6 and shrinks on rebase; pull request 36 (golang 1.27 image only) conflicts with the rule that `go.mod` and the image move together.
