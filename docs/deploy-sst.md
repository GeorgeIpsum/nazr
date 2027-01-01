# Deploying with SST or Pulumi

nazr ships as a container image, `ghcr.io/georgeipsum/nazr`. This page shows how to run that image from an [SST](https://sst.dev) v3 app on AWS, and the same deployment in plain [Pulumi](https://www.pulumi.com). There is no nazr package for either: the page is the integration.

The result matches the [Terraform module](deploy-aws.md): ECS Fargate tasks behind a Network Load Balancer with TCP listeners, so nazr terminates TLS itself and sees the client's own handshake. [Why that matters](deploy-aws.md#why-an-nlb-in-tcp-passthrough-mode) is in the AWS guide.

The snippets are typechecked against SST 3.19 and 4.17 and against `@pulumi/aws` 7. They are not deployed by nazr's CI, so read the first deployment's output with care.

## Prerequisites

- An SST v3 app with `home: "aws"`, or a Pulumi program for AWS.
- A hostname in a Route 53 zone the app can write to. The examples use `fp.example.com`.
- A certificate and private key for that hostname, in PEM. See [Certificates](#certificates).
- A released image tag. The examples use `v0.3.0`. Do not deploy `latest`: pin a version, or a digest (`ghcr.io/georgeipsum/nazr@sha256:...`), and verify it with `gh attestation verify oci://ghcr.io/georgeipsum/nazr:v0.3.0 --owner GeorgeIpsum`.

## SST

Add the `aws` provider to the app if it is not there (`sst add aws`), then put this in `run()` of `sst.config.ts`:

```ts
const domain = "fp.example.com";
const image = "ghcr.io/georgeipsum/nazr:v0.3.0";

const vpc = new sst.aws.Vpc("Vpc", { nat: "managed" });
const database = new sst.aws.Postgres("NazrDatabase", { vpc });
const cluster = new sst.aws.Cluster("Cluster", { vpc });

// Set once per stage: sst secret set NazrTlsCert "$(cat fullchain.pem)", and so on.
const tlsCert = new sst.Secret("NazrTlsCert");
const tlsKey = new sst.Secret("NazrTlsKey");
const adminToken = new sst.Secret("NazrAdminToken");
const ipHashSalt = new sst.Secret("NazrIpHashSalt");

// nazr reads its secrets from the environment. Hold them in Secrets Manager
// so the task definition carries references and no values.
const secret = (name: string, value: $util.Input<string>) => {
  const s = new aws.secretsmanager.Secret(name);
  new aws.secretsmanager.SecretVersion(`${name}Version`, { secretId: s.id, secretString: value });
  return s.arn;
};
const databaseUrl = $interpolate`postgres://${database.username}:${database.password.apply(
  encodeURIComponent,
)}@${database.host}:${database.port}/${database.database}?sslmode=require`;

const nazr = new sst.aws.Service("Nazr", {
  cluster,
  image,
  architecture: "arm64",
  cpu: "0.5 vCPU",
  memory: "1 GB",
  scaling: { min: 2, max: 2 },
  dev: false,
  environment: {
    NAZR_TLS_MODE: "terminate",
    NAZR_LISTEN_ADDR: ":8443",
    NAZR_HTTP_ADDR: ":8080",
    NAZR_DATA_DIR: "/tmp/nazr",
    NAZR_CORS_ORIGINS: "https://www.example.com",
  },
  ssm: {
    NAZR_DATABASE_URL: secret("NazrDatabaseUrl", databaseUrl),
    NAZR_TLS_CERT_PEM: secret("NazrTlsCertPem", tlsCert.value),
    NAZR_TLS_KEY_PEM: secret("NazrTlsKeyPem", tlsKey.value),
    NAZR_ADMIN_TOKEN: secret("NazrAdminTokenValue", adminToken.value),
    NAZR_IP_HASH_SALT: secret("NazrIpHashSaltValue", ipHashSalt.value),
  },
  loadBalancer: {
    domain,
    // tcp makes this a Network Load Balancer that passes TLS through to nazr.
    ports: [
      { listen: "443/tcp", forward: "8443/tcp" },
      { listen: "80/tcp", forward: "8080/tcp" },
    ],
  },
  transform: {
    // Off by default for IP targets behind a TCP listener.
    target: { preserveClientIp: "true" },
  },
});

// With client addresses preserved, packets reach the task from the client's
// own address, which the VPC's default group does not admit.
for (const port of [8443, 8080]) {
  new aws.vpc.SecurityGroupIngressRule(`NazrFromLoadBalancer${port}`, {
    securityGroupId: vpc.securityGroups.apply((groups) => groups[0]),
    referencedSecurityGroupId: nazr.nodes.loadBalancer.securityGroups.apply((groups) => groups[0]),
    ipProtocol: "tcp",
    fromPort: port,
    toPort: port,
  });
}
```

Set the four secrets once per stage, then deploy:

```bash
sst secret set NazrTlsCert "$(cat fullchain.pem)"
sst secret set NazrTlsKey "$(cat privkey.pem)"
sst secret set NazrAdminToken "$(openssl rand -hex 32)"
sst secret set NazrIpHashSalt "$(openssl rand -hex 32)"
sst deploy
```

What each part is for:

| Part | Why |
| --- | --- |
| `image` | The published image. SST does not build anything |
| `architecture: "arm64"` | The image is built for `linux/arm64` and `linux/amd64`; arm64 costs less on Fargate |
| `dev: false` | Without it `sst dev` does not deploy the service, and the security group rules below fail because there is no load balancer |
| `NAZR_LISTEN_ADDR`, `NAZR_HTTP_ADDR` | The image runs as a non-root user, so nazr listens on 8443 and 8080 and the load balancer maps 443 and 80 to them |
| `NAZR_DATA_DIR` | A writable directory for downloaded IP lists. `/tmp/nazr` is lost when a task stops; see [Data persistence](deploy-aws.md#data-persistence-and-the-maxmind-limit) |
| `ssm` | Loads each Secrets Manager secret into the container as an environment variable. The task definition holds the reference and not the value |
| `listen: "443/tcp"` | A `tcp` listener makes SST create a Network Load Balancer that passes the connection through |
| `transform.target` | Turns on client IP preservation, which is off by default for this kind of target |
| the ingress rules | Let the load balancer's traffic reach the tasks once client addresses are preserved |

**Do not use `http`, `https` or `tls` in `listen` or `forward`.** With any of them the load balancer terminates TLS in front of nazr. Nothing fails: nazr still answers, but every JA4 and HTTP/2 fingerprint then describes the load balancer and not the visitor.

Two side effects of the `domain` setting: SST creates the Route 53 alias for the load balancer, and it also issues an ACM certificate for the name. Nothing uses that certificate, because the listeners are `tcp`.

Every other setting is in [configuration.md](configuration.md). Add non-secret ones to `environment` and secret ones to `ssm`.

### Redis

With more than one task, add Redis so the rate limiter and key cache are shared:

```ts
const redis = new sst.aws.Redis("NazrRedis", { vpc });
const redisPassword = $output(redis.password).apply((p) => encodeURIComponent(p ?? ""));
const redisUrl = $interpolate`rediss://${redis.username}:${redisPassword}@${redis.host}:${redis.port}`;
```

and add `NAZR_REDIS_URL: secret("NazrRedisUrl", redisUrl)` to `ssm`. The scheme is `rediss` because SST's Redis component requires encryption in transit.

## Certificates

nazr terminates TLS, so it needs the certificate and its key as PEM. The ACM certificate that SST issues for a `domain` stays in ACM and is not available to the task.

- **A PEM pair as secrets** (the example above). Issue the certificate however you already do, store the full chain and the key with `sst secret set`, and redeploy to roll the tasks when you renew. This works with any number of tasks.
- **nazr's built-in ACME.** Set `NAZR_ACME_DOMAINS` and `NAZR_ACME_EMAIL` and leave the two PEM secrets out. nazr answers the HTTP-01 challenge on port 80, which the load balancer already forwards. The certificate cache (`NAZR_ACME_DIR`) must be on a persistent volume, or each new task requests a new certificate and runs into Let's Encrypt's rate limits. Use it with one task and a mounted volume, not with the two-task example above.

## Client addresses

nazr reads the client's address from the socket. Two settings make that work behind the load balancer, and both are in the example:

- **Client IP preservation on the target group.** SST registers tasks as IP targets, and for IP targets behind a TCP listener AWS leaves preservation off. Without it every visitor has the load balancer's address.
- **A security group rule from the load balancer to the tasks.** SST puts tasks in the VPC's default security group, which admits traffic from inside the VPC only. With preservation on, packets arrive from the client's address, so the example adds a rule that references the load balancer's security group. AWS evaluates that reference at the load balancer, so it holds whether or not addresses are preserved ([NLB security groups](https://docs.aws.amazon.com/elasticloadbalancing/latest/network/load-balancer-security-groups.html)).

If the targets never turn healthy after the first deployment, this rule is the first thing to check. The fallback is the same as in the [AWS guide](deploy-aws.md#security-groups-and-client-ips): admit `0.0.0.0/0` on 8443 and 8080, which is still not reachable from the internet because the tasks have no public address.

An IPv6 client that reaches an IPv4 target always appears with the load balancer's address. That is a property of the load balancer and not of this setup.

## The first API key

The admin API creates keys. Read the token back from your own secret store, then:

```bash
curl -sS -X POST https://fp.example.com/admin/keys \
  -H "authorization: Bearer $NAZR_ADMIN_TOKEN" \
  -H "content-type: application/json" \
  -d '{"label": "site", "allowed_origins": ["https://www.example.com"]}'
```

The response carries the key once. The request and response are described in [protocol.md](protocol.md#admin-api).

## Health checks and logs

- The image has no shell, so do not set a container health command (`health` on the service). The load balancer's TCP health check on port 8443 decides whether a task receives traffic.
- `GET /healthz` answers 200 when the process is alive and `GET /readyz` reports the store, if you want an HTTPS check instead.
- Logs go to the CloudWatch log group SST creates for the service. They include one line per request, the [request log](operations.md#logs) (`NAZR_ACCESS_LOG`, on by default). Under the Amazon ECS default delivery mode (`non-blocking`) a request never waits for the log, and lines can be dropped when the buffer is full.

## Behind a CDN instead (proxied mode)

If the app already serves everything through CloudFront and nazr must sit behind it, run nazr in proxied mode. The edge then terminates TLS, nazr takes the JA4 from a header the edge adds, and **nazr captures no HTTP/2 fingerprint**. Read [Behind a CDN](deploy-proxied.md) first: it covers what is lost, the origin request policy, the origin secret, and the fact that the `cloudfront` preset is provisional.

What changes in the SST example:

- Leave out the two TLS secrets and the `transform.target` block.
- Replace the `environment` block's first three lines with the proxied settings, and add the edge secret to `ssm`:

```ts
environment: {
  NAZR_TLS_MODE: "proxied",
  NAZR_LISTEN_ADDR: ":8080",
  NAZR_PROXY_PRESET: "cloudfront",
  NAZR_PROXY_SECRET_HEADER: "x-origin-verify",
  NAZR_DATA_DIR: "/tmp/nazr",
},
```

- Use one `http` listener in front of port 8080, or a `tcp` one, and make the CDN the only caller that can reach it. With an `http` listener, point the load balancer's health check at `/healthz`. The [Reachability](deploy-proxied.md#reachability) section says how, and what a direct caller gets.
- On the distribution, add the origin request policy and the custom origin header as [the guide describes](deploy-proxied.md#the-origin-request-policy). SST's CDN components do not set those for you; use `transform` on the component or the `aws.cloudfront` resources.

## Plain Pulumi

The same terminate-mode deployment with `@pulumi/aws`, in TypeScript. It assumes a VPC with public and private subnets and a Postgres database that the tasks can reach, and takes them as stack configuration:

```ts
import * as aws from "@pulumi/aws";
import * as pulumi from "@pulumi/pulumi";

const config = new pulumi.Config();
const domain = config.require("domain"); // fp.example.com
const zoneId = config.require("zoneId"); // the Route 53 zone that holds it
const vpcId = config.require("vpcId");
const publicSubnetIds = config.requireObject<string[]>("publicSubnetIds");
const privateSubnetIds = config.requireObject<string[]>("privateSubnetIds");
const image = "ghcr.io/georgeipsum/nazr:v0.3.0";

// One Secrets Manager secret per secret setting.
const secret = (name: string, value: pulumi.Input<string>) => {
  const s = new aws.secretsmanager.Secret(name);
  new aws.secretsmanager.SecretVersion(`${name}-version`, { secretId: s.id, secretString: value });
  return s.arn;
};
const secrets = {
  NAZR_DATABASE_URL: secret("nazr-database-url", config.requireSecret("databaseUrl")),
  NAZR_TLS_CERT_PEM: secret("nazr-tls-cert", config.requireSecret("tlsCertPem")),
  NAZR_TLS_KEY_PEM: secret("nazr-tls-key", config.requireSecret("tlsKeyPem")),
  NAZR_ADMIN_TOKEN: secret("nazr-admin-token", config.requireSecret("adminToken")),
  NAZR_IP_HASH_SALT: secret("nazr-ip-hash-salt", config.requireSecret("ipHashSalt")),
};

// Security groups: the internet reaches the load balancer, and only the load
// balancer reaches the tasks.
const lbGroup = new aws.ec2.SecurityGroup("nazr-lb", { vpcId });
const taskGroup = new aws.ec2.SecurityGroup("nazr-task", { vpcId });
for (const port of [443, 80]) {
  new aws.vpc.SecurityGroupIngressRule(`nazr-lb-${port}`, {
    securityGroupId: lbGroup.id,
    cidrIpv4: "0.0.0.0/0",
    ipProtocol: "tcp",
    fromPort: port,
    toPort: port,
  });
}
for (const [name, group] of Object.entries({ lb: lbGroup, task: taskGroup })) {
  new aws.vpc.SecurityGroupEgressRule(`nazr-${name}-out`, {
    securityGroupId: group.id,
    cidrIpv4: "0.0.0.0/0",
    ipProtocol: "-1",
  });
}

// A Network Load Balancer with TCP listeners: TLS passes through to nazr.
const lb = new aws.lb.LoadBalancer("nazr", {
  loadBalancerType: "network",
  subnets: publicSubnetIds,
  securityGroups: [lbGroup.id],
  enableCrossZoneLoadBalancing: true,
});
const ports = { https: { listen: 443, container: 8443 }, http: { listen: 80, container: 8080 } };
const targets = Object.entries(ports).map(([name, p]) => {
  new aws.vpc.SecurityGroupIngressRule(`nazr-task-${name}`, {
    securityGroupId: taskGroup.id,
    referencedSecurityGroupId: lbGroup.id,
    ipProtocol: "tcp",
    fromPort: p.container,
    toPort: p.container,
  });
  const group = new aws.lb.TargetGroup(`nazr-${name}`, {
    vpcId,
    port: p.container,
    protocol: "TCP",
    targetType: "ip",
    preserveClientIp: "true",
    deregistrationDelay: 30,
    // Both groups probe the TLS port: the HTTP port only redirects.
    healthCheck: { protocol: "HTTPS", port: "8443", path: "/healthz", matcher: "200" },
  });
  const listener = new aws.lb.Listener(`nazr-${name}`, {
    loadBalancerArn: lb.arn,
    port: p.listen,
    protocol: "TCP",
    defaultActions: [{ type: "forward", targetGroupArn: group.arn }],
  });
  return { containerPort: p.container, group, listener };
});

// The task: the execution role may read the secrets, the container gets them as environment.
const assumeRole = aws.iam.getPolicyDocumentOutput({
  statements: [{ actions: ["sts:AssumeRole"], principals: [{ type: "Service", identifiers: ["ecs-tasks.amazonaws.com"] }] }],
}).json;
const executionRole = new aws.iam.Role("nazr-execution", { assumeRolePolicy: assumeRole });
new aws.iam.RolePolicyAttachment("nazr-execution", {
  role: executionRole.name,
  policyArn: "arn:aws:iam::aws:policy/service-role/AmazonECSTaskExecutionRolePolicy",
});
new aws.iam.RolePolicy("nazr-execution-secrets", {
  role: executionRole.id,
  policy: aws.iam.getPolicyDocumentOutput({
    statements: [{ actions: ["secretsmanager:GetSecretValue"], resources: Object.values(secrets) }],
  }).json,
});
const taskRole = new aws.iam.Role("nazr-task", { assumeRolePolicy: assumeRole });
const logs = new aws.cloudwatch.LogGroup("nazr", { retentionInDays: 30 });
const region = aws.getRegionOutput().region;

const cluster = new aws.ecs.Cluster("nazr");
const task = new aws.ecs.TaskDefinition("nazr", {
  family: "nazr",
  requiresCompatibilities: ["FARGATE"],
  networkMode: "awsvpc",
  cpu: "512",
  memory: "1024",
  runtimePlatform: { cpuArchitecture: "ARM64", operatingSystemFamily: "LINUX" },
  executionRoleArn: executionRole.arn,
  taskRoleArn: taskRole.arn,
  containerDefinitions: pulumi.jsonStringify([
    {
      name: "nazr",
      image,
      essential: true,
      command: ["serve"],
      portMappings: targets.map((t) => ({ containerPort: t.containerPort, protocol: "tcp" })),
      environment: Object.entries({
        NAZR_TLS_MODE: "terminate",
        NAZR_LISTEN_ADDR: ":8443",
        NAZR_HTTP_ADDR: ":8080",
        NAZR_DATA_DIR: "/tmp/nazr",
        NAZR_CORS_ORIGINS: "https://www.example.com",
      }).map(([name, value]) => ({ name, value })),
      secrets: Object.entries(secrets).map(([name, valueFrom]) => ({ name, valueFrom })),
      logConfiguration: {
        logDriver: "awslogs",
        options: { "awslogs-group": logs.name, "awslogs-region": region, "awslogs-stream-prefix": "nazr" },
      },
    },
  ]),
});

new aws.ecs.Service(
  "nazr",
  {
    cluster: cluster.arn,
    taskDefinition: task.arn,
    desiredCount: 2,
    launchType: "FARGATE",
    networkConfiguration: { subnets: privateSubnetIds, securityGroups: [taskGroup.id] },
    loadBalancers: targets.map((t) => ({
      targetGroupArn: t.group.arn,
      containerName: "nazr",
      containerPort: t.containerPort,
    })),
  },
  { dependsOn: targets.map((t) => t.listener) },
);

new aws.route53.Record("nazr", {
  zoneId,
  name: domain,
  type: "A",
  aliases: [{ name: lb.dnsName, zoneId: lb.zoneId, evaluateTargetHealth: true }],
});

export const url = `https://${domain}`;
```

```bash
pulumi config set domain fp.example.com
pulumi config set zoneId Z0123456789ABCDEFGHIJ
pulumi config set vpcId vpc-0123456789abcdef0
pulumi config set --path 'publicSubnetIds[0]' subnet-0123456789abcdef0
pulumi config set --path 'privateSubnetIds[0]' subnet-0fedcba9876543210
pulumi config set --secret databaseUrl 'postgres://nazr:<password>@<host>:5432/nazr?sslmode=require'
pulumi config set --secret tlsCertPem "$(cat fullchain.pem)"
pulumi config set --secret tlsKeyPem "$(cat privkey.pem)"
pulumi config set --secret adminToken "$(openssl rand -hex 32)"
pulumi config set --secret ipHashSalt "$(openssl rand -hex 32)"
pulumi up
```

Notes on what the program leaves to you:

- The private subnets need a route out (a NAT gateway or VPC endpoints) so tasks can pull the image from `ghcr.io` and refresh their IP lists.
- The database's security group must admit the task security group on its port.
- The target groups probe `https://<task>:8443/healthz`, as the Terraform module does. The load balancer does not validate the certificate for a health check.

## See also

- [AWS with Terraform](deploy-aws.md): the same deployment as a module, with costs and teardown.
- [Behind a CDN](deploy-proxied.md): proxied mode.
- [Configuration](configuration.md): every `NAZR_*` setting.
