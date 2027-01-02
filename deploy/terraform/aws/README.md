# nazr on AWS (Terraform)

Runs the nazr image on ECS Fargate behind an internet-facing **Network Load Balancer in TCP passthrough mode**, with RDS PostgreSQL 17, optional ElastiCache Redis, and a Let's Encrypt certificate issued through Route53 DNS-01 and stored in Secrets Manager.

The step-by-step guide (prerequisites, first key, renewal, costs) is [docs/deploy-aws.md](../../../docs/deploy-aws.md).

```
client ──TCP 443/80──▶ NLB (public subnets, cross-zone, client IP preserved)
                         │
                         ▼
             ECS Fargate tasks "nazr" (private subnets, container ports 8443/8080)
             terminate TLS themselves (JA4 + HTTP/2 fingerprints)
                 │                 │
                 ▼                 ▼
          RDS Postgres 17     ElastiCache Redis (optional)
```

## Layout

| Path | Contents |
| --- | --- |
| `main.tf`, `variables.tf`, `outputs.tf`, `versions.tf` | Root module; configures the `aws` (from `region`) and `acme` (from `acme_server_url`) providers |
| `modules/network` | VPC `10.0.0.0/16`, 2 public + 2 private subnets in two AZs, one NAT gateway, interface endpoints for ECR (api, dkr), Secrets Manager and CloudWatch Logs, S3 gateway endpoint. Skipped when `vpc_id` is set |
| `modules/database` | RDS PostgreSQL 17, a secret holding the composed `NAZR_DATABASE_URL` (`sslmode=require`), optional single-node ElastiCache Redis, one security group open only to the task security group |
| `modules/cert` | ACME account + certificate (Route53 DNS-01, `min_days_remaining = 30`), stored as two secrets (chain, key). Skipped when `certificate_pem` is set; the root then stores the given PEMs in the same two-secret shape |
| `modules/service` | Optional ECR repository, ECS cluster, CloudWatch log group (`log_retention_days`, 30 by default), IAM roles, Fargate task definition, service, NLB with TCP 443/80 listeners, Route53 `A` alias, security groups, optional EFS for `/data` |
| `examples/minimal` | Everything created by the module |
| `examples/existing-vpc` | Uses your VPC and subnets, with Redis enabled |
| `tests` | `terraform test` runs that plan against mocked providers: defaults, the container's secrets, the IAM statement and variable validation |

## Inputs

| Name | Default | Description |
| --- | --- | --- |
| `domain` | required | Hostname served, inside `route53_zone_id` |
| `route53_zone_id` | required | Hosted zone for the alias and DNS-01 |
| `region` | required | AWS region |
| `image_owner` | `georgeipsum` | GHCR owner for the default image `ghcr.io/georgeipsum/nazr`; must be lowercase. The package exists after the first `v*` release and starts private on GHCR (make it public once) |
| `image` | `""` → `ghcr.io/<image_owner>/nazr:latest` | Full reference used verbatim; a bare tag (no `/`) creates ECR repo `nazr` and uses `<account>.dkr.ecr.<region>.amazonaws.com/nazr:<tag>` |
| `cpu_architecture` | `ARM64` | `ARM64` (Graviton, cheaper) or `X86_64`; see the platform note below |
| `desired_count` | `2` | ECS tasks |
| `cpu` / `memory` | `512` / `1024` | Fargate task size |
| `db_instance_class` | `db.t4g.micro` | RDS class |
| `db_allocated_storage` | `20` | GiB |
| `db_multi_az` | `false` | RDS standby in a second AZ with automatic failover; about twice the instance cost. On an existing instance RDS makes the change in the next maintenance window: the module does not set `apply_immediately` |
| `db_deletion_protection` | `false` | RDS deletion protection. Turn it on for real data; turn it off again, with an apply, before `terraform destroy` |
| `db_backup_retention_days` | `7` | Days of automated RDS backups, 0 to 35; `0` turns them off. On an existing instance, turning backups on or off waits for the next maintenance window |
| `log_retention_days` | `30` | Days CloudWatch Logs keeps the task logs; one of the values CloudWatch accepts, `0` keeps them forever |
| `enable_redis` | `false` | Single-node ElastiCache Redis, sets `NAZR_REDIS_URL` |
| `redis_node_type` | `cache.t4g.micro` | |
| `maxmind_account_id` | `""` | GeoLite2 account; empty disables GeoLite2 |
| `maxmind_license_key` | `""` (sensitive) | Set together with the account ID |
| `admin_token` | `""` (sensitive) | `NAZR_ADMIN_TOKEN`; empty generates a 48-character token |
| `certificate_pem` / `private_key_pem` | `""` (sensitive) | Bring your own certificate (full chain) and skip ACME |
| `acme_email` | `""` | ACME contact; required unless a PEM is given |
| `acme_server_url` | Let's Encrypt production | Use the staging directory while testing |
| `vpc_id` | `null` | Existing VPC; skips the network module |
| `private_subnet_ids` | `[]` | With `vpc_id`: ≥ 2 subnets in two AZs, outbound via NAT |
| `public_subnet_ids` | `[]` | With `vpc_id`: ≥ 2 public subnets in two AZs for the NLB |
| `enable_efs_data` | `false` | Persistent `/data` on EFS (see below) |
| `data_dir` | `""` → `/data` with EFS, else `/tmp/nazr` | `NAZR_DATA_DIR` override |
| `health_check_protocol` | `HTTPS` | `HTTPS` (`GET /healthz` on container port 8443, expects 200) or `TCP` |
| `event_retention` | `2160h` | `NAZR_EVENT_RETENTION` |
| `cors_origins` | `*` | `NAZR_CORS_ORIGINS` |
| `task_ingress_cidrs` | `[]` | Empty: tasks admit 8443/8080 from the NLB security group. Non-empty: CIDR rules instead (fallback `["0.0.0.0/0", "::/0"]`) |
| `wait_for_steady_state` | `true` | `apply` waits (up to 20 min) for healthy tasks and fails on a crash-looping deployment |
| `extra_env` | `{}` | Extra plain `NAZR_*` environment; overrides module values. No secrets |
| `extra_secrets` | `{}` | Extra secret environment: variable name to a Secrets Manager secret ARN, optionally followed by `:<json-key>::`. See [Secret settings](#secret-settings) |
| `generate_ip_hash_salt` | `false` | Generate `NAZR_IP_HASH_SALT`, store it in Secrets Manager and inject it. Turn it on when creating a deployment; see [Secret settings](#secret-settings) before turning it on for one that has data |
| `tags` | `{}` | Added to every resource, plus `app = "nazr"` |

## Outputs

| Name | Description |
| --- | --- |
| `api_url` | `https://<domain>` |
| `nlb_dns_name` | NLB DNS name |
| `ecs_cluster_name` / `ecs_service_name` | For `aws ecs` commands |
| `ecr_repository_url` | Set only when `image` is a bare tag |
| `admin_token_secret_arn` | Secret holding the admin token (the value is never output) |
| `ip_hash_salt_secret_arn` | Secret holding the generated salt; empty unless `generate_ip_hash_salt` is true |
| `first_key_command` | `aws ecs execute-command ... /nazr keys create --label first` for the first running task |

## Container configuration

Environment: `NAZR_TLS_MODE=terminate`, `NAZR_DATA_DIR` (`/tmp/nazr`, or `/data` with EFS), `NAZR_EVENT_RETENTION`, `NAZR_CORS_ORIGINS`, `NAZR_METRICS_ADDR=127.0.0.1:9090` (metrics stay inside the task), `NAZR_REDIS_URL` when Redis is enabled (it carries no credential), then `extra_env`.

Secrets (Secrets Manager `valueFrom`): `NAZR_DATABASE_URL`, `NAZR_TLS_CERT_PEM`, `NAZR_TLS_KEY_PEM`, `NAZR_ADMIN_TOKEN`, `NAZR_MAXMIND_ACCOUNT_ID` / `NAZR_MAXMIND_LICENSE_KEY` (keys of one JSON secret) when MaxMind is configured, `NAZR_IP_HASH_SALT` when `generate_ip_hash_salt` is true, then `extra_secrets`. `NAZR_ACME_*` is not used: Terraform owns the certificate.

## Secret settings

`extra_env` values are plain text in the task definition, readable by anyone who can describe it. A setting that is a secret goes through `extra_secrets` instead: you create the Secrets Manager secret, and the module references it from the task definition and lets the task execution role read it (`secretsmanager:GetSecretValue` on exactly the listed secrets).

```hcl
extra_secrets = {
  NAZR_JA4DB_TOKEN = "arn:aws:secretsmanager:us-east-1:123456789012:secret:nazr/ja4db-AbCdEf"
}
```

- A value is the secret's full ARN, with its six-character suffix. Append `:<json-key>::` to inject one key of a JSON secret (`...:secret:nazr/settings-AbCdEf:ja4db_token::`). The two trailing colons are required: a key without them is rejected.
- The six secrets the module sets itself (`NAZR_DATABASE_URL`, `NAZR_TLS_CERT_PEM`, `NAZR_TLS_KEY_PEM`, `NAZR_ADMIN_TOKEN`, `NAZR_MAXMIND_ACCOUNT_ID`, `NAZR_MAXMIND_LICENSE_KEY`) are rejected here.
- A name that is also in `extra_env`, or among the module's plain variables, is delivered as the secret only: ECS refuses a task definition that has a name in both lists.
- The secret must use the AWS-managed Secrets Manager key. The execution role gets no `kms:Decrypt`, so a secret encrypted with a customer-managed key cannot be read. Parameter Store ARNs are not accepted.
- Tasks read a secret when they start. After changing a secret's value, roll the service with `aws ecs update-service ... --force-new-deployment`.

### The IP hash salt

`NAZR_IP_HASH_SALT` is the salt in `ip_identifier` and in every stored IP hash. It is empty unless you set it, and an unsalted hash of an IPv4 address can be reversed by trying all of them. `generate_ip_hash_salt = true` creates a random 48-character salt, stores it in a Secrets Manager secret (`ip_hash_salt_secret_arn`) and injects it. The value also sits in the Terraform state, like the admin token.

It is off by default because the salt must not change once a deployment has data: turning it on for a running deployment changes every `ip_identifier` and stops stored hashes from matching new ones, once. Turn it on in the first apply and leave it on. Turning it off again, or replacing the `random_password`, changes the identifiers a second time. To use a salt you already have, leave it off and put the secret's ARN in `extra_secrets` as `NAZR_IP_HASH_SALT`; setting both is rejected. So is turning it on while `extra_env` holds a `NAZR_IP_HASH_SALT`: the generated salt would take the place of the one in use.

### Privacy and widget settings

These are plain settings, so they go in `extra_env`:

```hcl
generate_ip_hash_salt = true
extra_env = {
  NAZR_STORE_IP      = "hash"                     # store only the salted hash of the client IP
  NAZR_WIDGET_ISSUER = "https://nazr.example.com" # the iss claim of widget tokens
}
```

- `NAZR_STORE_IP=hash` stores the salted hash in place of the address, in events and widget reports. Set a salt with it. Under `hash`, `siteverify` compares `remoteip` by its salted identifier, which is one more reason the salt must stay the same.
- `NAZR_WIDGET_ISSUER` is the `iss` claim of the [widget](../../../docs/widget.md)'s tokens. Unset, nazr derives it from each request's `Host` header. Set it to `https://<domain>` in production.
- The image must embed the widget, or the `/widget/v1/*` routes return 404: the released image does; for your own build see the ECR steps in [docs/deploy-aws.md](../../../docs/deploy-aws.md#prerequisites).
- The widget's signing keys and their HMAC secrets are stored in PostgreSQL, so whoever can read the database can mint tokens. See [the trust boundary](../../../docs/widget.md#trust-boundary-and-deployment).

All settings are in [docs/configuration.md](../../../docs/configuration.md).

## Ports

| Where | HTTPS | HTTP (308 redirect) |
| --- | --- | --- |
| NLB listener (clients) | TCP 443 | TCP 80 |
| Target group / container (`NAZR_LISTEN_ADDR`, `NAZR_HTTP_ADDR`) | 8443 | 8080 |
| Health check | 8443 (`/healthz` or TCP) | 8443 |

The image runs as uid 65532, and Fargate does not guarantee that a non-root process may bind ports below 1024, so the container listens on unprivileged ports and the NLB maps 443→8443 and 80→8080. The redirect uses the request's `Host` without a port, so clients are sent to `https://<domain>` on 443.

## Security groups and client IP preservation

The NLB is a pure TCP passthrough with `preserve_client_ip = true` on both target groups. nazr has to see the real client address and the raw TLS ClientHello, so nothing in front of it may proxy or terminate the connection. The consequence is that packets reach the task with the **client's** source IP, not the NLB's:

- **NLB SG**: ingress 443 and 80 from `0.0.0.0/0` and `::/0`; egress 8443 and 8080 only to the task SG (traffic and health checks).
- **Task SG**: ingress 8443 and 8080 from the NLB SG (`referenced_security_group_id`). A VPC-CIDR rule would block real clients, whose source addresses are on the internet, but NLB security groups are evaluated at the NLB's ENIs, so targets can reference the NLB SG regardless of client IP preservation ([AWS docs](https://docs.aws.amazon.com/elasticloadbalancing/latest/network/load-balancer-security-groups.html)). If that does not hold in an account or region, `wait_for_steady_state` surfaces it on the first apply (targets never turn healthy); set `task_ingress_cidrs = ["0.0.0.0/0", "::/0"]` to use CIDR rules instead, which is safe because the tasks run in private subnets with `assign_public_ip = false`: the only route in is through the NLB listeners. Egress is open (RDS, Redis, EFS, VPC endpoints, and MaxMind/list downloads via NAT).
- **Database SG**: 5432 (and 6379 with Redis) only from the task SG.
- **EFS SG** (with `enable_efs_data`): 2049 only from the task SG.
- **Endpoint SG** (network module): 443 from the VPC CIDR.

## Data directory

The image runs as uid/gid 65532. How Fargate initialises the image's `VOLUME /data` (and who owns it) is not something the module relies on: a root-owned mount there would make every MaxMind and IP-list download fail, the same bug the compose stack once had. So by default **nothing is mounted and `NAZR_DATA_DIR=/tmp/nazr`**. Distroless `/tmp` is mode 1777 in the container's writable layer, so the nonroot process can create the directory itself. The writable layer lives on the task's 21 GiB ephemeral storage and is lost when the task stops: each new task downloads MaxMind and the IP lists again, which counts against MaxMind's daily download limit (30 per account at the time of writing).

`enable_efs_data = true` mounts an EFS access point at `/data` instead (posix user 65532:65532, root directory created 65532:65532 `0755`, TLS in transit, IAM-authorized), with a mount target in each private subnet, and `NAZR_DATA_DIR` becomes `/data`. Downloads then survive restarts and are shared across tasks. `data_dir` overrides either default. See [docs/deploy-aws.md](../../../docs/deploy-aws.md#data-persistence-and-the-maxmind-limit).

## Operational notes

- **Certificate renewal**: `terraform apply` renews the ACME certificate within 30 days of expiry and writes new secret versions, but running tasks keep the certificate they started with. Roll them with `aws ecs update-service --cluster <cluster> --service <service> --force-new-deployment`.
- **Apply time**: with `wait_for_steady_state = true` (default) `terraform apply` waits until the new tasks pass health checks, up to the provider's 20-minute timeout, and fails if they never do. Expect applies that touch the service to take several minutes.
- **Platform**: tasks default to ARM64 (Graviton). That needs the multi-arch (`linux/amd64` + `linux/arm64`) image the release workflow publishes; for an amd64-only image set `cpu_architecture = "X86_64"`.

## Development checks

```bash
for d in deploy/terraform/aws deploy/terraform/aws/examples/minimal deploy/terraform/aws/examples/existing-vpc; do
  terraform -chdir=$d init -backend=false -input=false >/dev/null && terraform -chdir=$d validate
done
terraform -chdir=deploy/terraform/aws fmt -check -recursive
terraform -chdir=deploy/terraform/aws test
tflint --chdir=deploy/terraform/aws --init
tflint --chdir=deploy/terraform/aws --recursive --config "$PWD/deploy/terraform/aws/.tflint.hcl"
```

`terraform test` plans the root and the `database` and `service` modules against mocked providers (`tests/*.tftest.hcl`). It needs no AWS account and creates nothing, and it needs the `init` above, which also installs the modules the tests load. It checks what the configuration computes, not that AWS accepts it: only an apply shows that.

Pass `--config` with an absolute path: in `--recursive` mode tflint otherwise looks for `.tflint.hcl` in each module directory and silently skips the AWS ruleset there.
