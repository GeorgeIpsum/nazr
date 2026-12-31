# Deployment guide for SST v3 and Pulumi: design

Status: implemented on `main` in commit 7011808 as [deploy-sst.md](../../deploy-sst.md), after v0.3.0; not yet in a tagged release. Written as a draft for the owner, 2026-12-30.

## Intent

nazr has two deployment methods today: Compose and a Terraform module for AWS. A team whose infrastructure is an SST v3 app, or plain Pulumi, has no guidance for adding nazr to it. The owner's ruling: what is needed is documentation on how to pull the published image and run it from SST or Pulumi. No new packaging.

## Goals

- One page, `docs/deploy-sst.md`, that a reader can follow to add nazr to an existing SST v3 app on AWS, with the same result as the Terraform module: nazr terminates TLS itself behind a Network Load Balancer in TCP passthrough, so JA4 and HTTP/2 capture work.
- The same deployment in plain Pulumi (TypeScript), for readers without SST.
- A short section for the other shape: nazr in proxied mode behind a CDN the app already has.

## Non-goals

- No SST component, Pulumi package, or code under `deploy/`.
- No change to the Terraform module, the Compose files, the image or the API.
- No cloud other than AWS.
- No CI job that deploys or typechecks the page's snippets.

## Anti-goals

- A snippet that silently puts a TLS-terminating load balancer in front of nazr in terminate mode. That loses the fingerprints without any error.
- Secrets written as plain environment values in the examples.
- An example pinned to `:latest`.

## Approaches considered

1. **Terminate mode only.** Mirrors the Terraform module. Leaves a reader whose app sits behind CloudFront without a path.
2. **Proxied mode only.** No certificate to manage, but it rests on the `cloudfront` preset, which is provisional until tested on a real distribution, and nazr captures no HTTP/2 fingerprint there.
3. **Terminate mode as the walkthrough, with a short proxied section.** Chosen by the owner. The proxied section gives the SST wiring only and links to `docs/deploy-proxied.md` for the settings and their caveats.

## The page

`docs/deploy-sst.md`, in the voice and structure of `docs/deploy-aws.md`: short sentences, runnable snippets, tables for settings.

1. **What you get and why a Network Load Balancer.** Two sentences and a link to the explanation in `docs/deploy-aws.md`.
2. **Prerequisites.** An SST v3 app on AWS, a hostname in a Route 53 zone the app can use, a certificate and key for that hostname (or the ACME option below), the image `ghcr.io/georgeipsum/nazr:<version>`.
3. **SST v3.** One `sst.config.ts` fragment using `sst.aws.Vpc`, `sst.aws.Postgres`, optional `sst.aws.Redis`, `sst.aws.Cluster` and `sst.aws.Service`:
   - `image` is the published image at a version tag, with a note on pinning by digest.
   - `loadBalancer.ports` listens on `443/tcp` and `80/tcp` and forwards to the container's TLS and HTTP ports. A callout says that an `http`, `https` or `tls` listener there would terminate TLS in front of nazr.
   - Non-secret settings go in `environment`. Secrets (`NAZR_DATABASE_URL`, `NAZR_TLS_CERT_PEM`, `NAZR_TLS_KEY_PEM`, `NAZR_ADMIN_TOKEN`, `NAZR_IP_HASH_SALT`) come from Secrets Manager through the service's `ssm` argument.
   - The database URL is composed from the Postgres component's outputs with `sslmode=require`.
4. **Certificates.** Two options, as in the AWS guide: a PEM pair held in Secrets Manager (the default in the example, and the one that works with more than one task), or nazr's built-in ACME, which needs a persistent directory and suits a single task.
5. **Client addresses.** nazr must see the client's address on the socket. The page states what SST's load balancer does about client IP preservation and how to set it if it is off. The builder verifies this against SST's documentation and source before writing the sentence; if it cannot be verified, the page says so and gives the setting to check.
6. **First API key, health checks, data directory.** Short pointers to the matching sections of `docs/deploy-aws.md`, plus what differs under SST (the image has no shell, so no container health command; the load balancer's TCP health check is used).
7. **Behind a CDN instead (proxied mode).** The same `Service` behind the app's CDN, with `NAZR_TLS_MODE=proxied`, the preset and the edge secret. It links to `docs/deploy-proxied.md` for the settings, the origin request policy and the provisional status. It says plainly that nazr captures no HTTP/2 fingerprint in this shape.
8. **Plain Pulumi.** The terminate-mode deployment with `@pulumi/aws` resources: task definition, ECS service, Network Load Balancer with TCP listeners, target group with client IP preservation on, security groups, the secrets. It reuses the settings table from section 3.
9. **What this page has not been tested against.** One sentence: the snippets are typechecked against the SST and Pulumi types but are not deployed by nazr's CI.

Links: a Deploy item in `README.md`, and a "see also" line in `docs/deploy-aws.md`.

## Constraints

- No file names a consumer of nazr or records deployment data.
- No FoxIO-licensed method other than JA4 is named.
- Every statement about SST or Pulumi behaviour is checked against their current documentation while writing. A statement that cannot be checked is marked as unverified in the page.
- Examples use placeholder hostnames and no real secret values.

## Verification

- The snippets are typechecked in a throwaway project outside the repository, against the current `sst` and `@pulumi/aws` types.
- Every setting named in the page exists in `docs/configuration.md`, and every relative link resolves.
- `pnpm lint:biome` passes for the README change.
- Not done: a deployment to an AWS account.

## Left to the builder

- The exact layout of the snippets and how much of the Pulumi version is shown inline against described in prose.
- Whether optional Redis is shown in the main fragment or as a variation below it.
