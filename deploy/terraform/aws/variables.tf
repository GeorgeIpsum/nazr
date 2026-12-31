variable "domain" {
  description = "Hostname the API is served on (e.g. nazr.example.com). Must live in var.route53_zone_id."
  type        = string
}

variable "route53_zone_id" {
  description = "ID of the Route53 hosted zone for var.domain. Used for the A alias and the ACME DNS-01 challenge."
  type        = string
}

variable "region" {
  description = "AWS region to deploy into."
  type        = string
}

variable "image_owner" {
  description = "GHCR owner used to compose the default image (ghcr.io/<owner>/nazr:latest) when var.image is empty. Forks change only this. Lowercase: OCI references reject uppercase."
  type        = string
  default     = "georgeipsum"

  validation {
    condition     = lower(var.image_owner) == var.image_owner
    error_message = "image_owner must be lowercase (OCI image references reject uppercase); GHCR lowercases the owner on push."
  }
}

variable "image" {
  description = "Container image. A full reference (containing '/') is used verbatim; a bare tag (e.g. \"v1.0.0\") creates an ECR repository named nazr and uses <account>.dkr.ecr.<region>.amazonaws.com/nazr:<tag>. Empty means ghcr.io/<image_owner>/nazr:latest."
  type        = string
  default     = ""
}

variable "cpu_architecture" {
  description = "Fargate CPU architecture: ARM64 (Graviton, about 20% cheaper) or X86_64. The image must be published for it."
  type        = string
  default     = "ARM64"

  validation {
    condition     = contains(["ARM64", "X86_64"], var.cpu_architecture)
    error_message = "cpu_architecture must be ARM64 or X86_64."
  }
}

variable "desired_count" {
  description = "Number of ECS tasks."
  type        = number
  default     = 2
}

variable "cpu" {
  description = "Fargate task CPU units."
  type        = number
  default     = 512
}

variable "memory" {
  description = "Fargate task memory (MiB)."
  type        = number
  default     = 1024
}

variable "db_instance_class" {
  description = "RDS instance class for PostgreSQL 17."
  type        = string
  default     = "db.t4g.micro"
}

variable "db_allocated_storage" {
  description = "RDS allocated storage (GiB)."
  type        = number
  default     = 20
}

variable "db_multi_az" {
  description = "Run RDS with a standby in a second AZ (automatic failover, about twice the instance cost). Changing it does not replace the instance; RDS makes the change in the next maintenance window, because the module does not set apply_immediately."
  type        = bool
  default     = false
}

variable "db_deletion_protection" {
  description = "RDS deletion protection. Off by default so an evaluation stack can be destroyed; turn it on for anything holding real data, and off again (with an apply) before a destroy."
  type        = bool
  default     = false
}

variable "db_backup_retention_days" {
  description = "Days RDS keeps automated backups (0 to 35). 0 turns automated backups off."
  type        = number
  default     = 7

  validation {
    condition     = var.db_backup_retention_days >= 0 && var.db_backup_retention_days <= 35 && floor(var.db_backup_retention_days) == var.db_backup_retention_days
    error_message = "db_backup_retention_days must be a whole number from 0 to 35."
  }
}

variable "log_retention_days" {
  description = "Days CloudWatch Logs keeps the task logs. One of the values CloudWatch accepts; 0 keeps them forever."
  type        = number
  default     = 30

  validation {
    condition     = contains([0, 1, 3, 5, 7, 14, 30, 60, 90, 120, 150, 180, 365, 400, 545, 731, 1096, 1827, 2192, 2557, 2922, 3288, 3653], var.log_retention_days)
    error_message = "log_retention_days must be 0 (never expire) or one of 1, 3, 5, 7, 14, 30, 60, 90, 120, 150, 180, 365, 400, 545, 731, 1096, 1827, 2192, 2557, 2922, 3288, 3653."
  }
}

variable "enable_redis" {
  description = "Create a single-node ElastiCache Redis and set NAZR_REDIS_URL (shared rate limiter and key cache across tasks)."
  type        = bool
  default     = false
}

variable "redis_node_type" {
  description = "ElastiCache node type when enable_redis is true."
  type        = string
  default     = "cache.t4g.micro"
}

variable "maxmind_account_id" {
  description = "MaxMind account ID for GeoLite2 downloads. Empty disables GeoLite2."
  type        = string
  default     = ""
}

variable "maxmind_license_key" {
  description = "MaxMind license key. Required when maxmind_account_id is set."
  type        = string
  default     = ""
  sensitive   = true

  validation {
    condition     = (var.maxmind_account_id == "") == (var.maxmind_license_key == "")
    error_message = "Set both maxmind_account_id and maxmind_license_key, or neither."
  }
}

variable "admin_token" {
  description = "Bearer token for /admin/keys. Empty generates a random 48-character token (read it from the admin_token_secret_arn secret)."
  type        = string
  default     = ""
  sensitive   = true
}

variable "certificate_pem" {
  description = "Optional PEM certificate (full chain). When set, ACME is skipped and this certificate is stored in Secrets Manager instead."
  type        = string
  default     = ""
  sensitive   = true
}

variable "private_key_pem" {
  description = "PEM private key for certificate_pem."
  type        = string
  default     = ""
  sensitive   = true

  validation {
    condition     = (var.certificate_pem == "") == (var.private_key_pem == "")
    error_message = "Set both certificate_pem and private_key_pem, or neither."
  }
}

variable "acme_email" {
  description = "Contact email for the ACME account. Required unless certificate_pem is set."
  type        = string
  default     = ""

  validation {
    condition     = var.acme_email != "" || var.certificate_pem != ""
    error_message = "acme_email is required when certificate_pem is not provided."
  }
}

variable "acme_server_url" {
  description = "ACME directory URL. Use https://acme-staging-v02.api.letsencrypt.org/directory for testing."
  type        = string
  default     = "https://acme-v02.api.letsencrypt.org/directory"
}

variable "vpc_id" {
  description = "Existing VPC ID. When null, the network module creates a VPC (10.0.0.0/16, two AZs, one NAT gateway)."
  type        = string
  default     = null
}

variable "private_subnet_ids" {
  description = "Private subnets (outbound internet via NAT) for tasks, RDS and Redis, in at least two AZs. Required with vpc_id."
  type        = list(string)
  default     = []

  validation {
    condition     = var.vpc_id == null || length(var.private_subnet_ids) >= 2
    error_message = "private_subnet_ids needs at least two subnets (two AZs) when vpc_id is set."
  }
}

variable "public_subnet_ids" {
  description = "Public subnets for the internet-facing NLB, in at least two AZs. Required with vpc_id."
  type        = list(string)
  default     = []

  validation {
    condition     = var.vpc_id == null || length(var.public_subnet_ids) >= 2
    error_message = "public_subnet_ids needs at least two subnets (two AZs) when vpc_id is set."
  }
}

variable "enable_efs_data" {
  description = "Mount an EFS access point (uid/gid 65532) at /data so MaxMind and IP-list downloads survive task restarts. Default keeps /data on the task's ephemeral storage."
  type        = bool
  default     = false
}

variable "data_dir" {
  description = "NAZR_DATA_DIR. Empty means /data when enable_efs_data is true (EFS access point owned by 65532), otherwise /tmp/nazr on the task's ephemeral storage."
  type        = string
  default     = ""
}

variable "health_check_protocol" {
  description = "NLB target health check: HTTPS (GET /healthz on container port 8443, expects 200) or TCP (connect to 8443)."
  type        = string
  default     = "HTTPS"

  validation {
    condition     = contains(["HTTPS", "TCP"], var.health_check_protocol)
    error_message = "health_check_protocol must be HTTPS or TCP."
  }
}

variable "task_ingress_cidrs" {
  description = "Escape hatch for the task security group. Empty (default): the task group admits 8443/8080 only from the NLB security group. Non-empty: CIDR rules for 8443/8080 from these ranges instead (e.g. [\"0.0.0.0/0\", \"::/0\"] if referencing the NLB group does not pass client-IP-preserved traffic in your account or region)."
  type        = list(string)
  default     = []

  validation {
    condition     = alltrue([for c in var.task_ingress_cidrs : can(cidrhost(c, 0))])
    error_message = "task_ingress_cidrs entries must be CIDR blocks, e.g. 0.0.0.0/0 or ::/0."
  }
}

variable "wait_for_steady_state" {
  description = "Make terraform apply wait (up to 20 minutes) until the ECS service is steady, so a crash-looping deployment fails the apply."
  type        = bool
  default     = true
}

variable "event_retention" {
  description = "NAZR_EVENT_RETENTION: events older than this are pruned (Go duration, 0 keeps forever)."
  type        = string
  default     = "2160h"
}

variable "cors_origins" {
  description = "NAZR_CORS_ORIGINS: comma-separated global CORS origins."
  type        = string
  default     = "*"
}

variable "extra_env" {
  description = "Extra plain environment variables for the container (e.g. { NAZR_LOG_LEVEL = \"debug\" }). Overrides the module's own values on conflict. Do not put secrets here."
  type        = map(string)
  default     = {}
}

variable "extra_secrets" {
  description = "Extra secret environment variables for the container: variable name to a Secrets Manager secret ARN, optionally followed by :<json-key>:: to pick one key of a JSON secret (e.g. { NAZR_JA4DB_TOKEN = \"arn:aws:secretsmanager:us-east-1:123456789012:secret:nazr/ja4db-AbCdEf\" }). The task execution role is allowed to read exactly these secrets. A name also present in extra_env or among the module's plain variables is delivered as the secret only. Secrets encrypted with a customer-managed KMS key are not supported."
  type        = map(string)
  default     = {}

  validation {
    # Seven colon-separated fields, or ten: ECS takes the three trailing fields
    # (json key, version stage, version id) all together or not at all. One
    # regex, so the check does not depend on && skipping an out-of-range index
    # (Terraform before 1.12 evaluates both sides).
    condition = alltrue([
      for arn in values(var.extra_secrets) : can(regex("^arn:[^:]+:secretsmanager:[^:]+:[^:]+:secret:[^:]+(:[^:]*:[^:]*:[^:]*)?$", arn))
    ])
    error_message = "extra_secrets values must be Secrets Manager secret ARNs (arn:<partition>:secretsmanager:<region>:<account>:secret:<name>), optionally followed by :<json-key>:: (all three colons)."
  }

  validation {
    condition = length(setintersection(keys(var.extra_secrets), [
      "NAZR_DATABASE_URL", "NAZR_TLS_CERT_PEM", "NAZR_TLS_KEY_PEM", "NAZR_ADMIN_TOKEN",
      "NAZR_MAXMIND_ACCOUNT_ID", "NAZR_MAXMIND_LICENSE_KEY",
    ])) == 0
    error_message = "extra_secrets cannot set NAZR_DATABASE_URL, NAZR_TLS_CERT_PEM, NAZR_TLS_KEY_PEM, NAZR_ADMIN_TOKEN, NAZR_MAXMIND_ACCOUNT_ID or NAZR_MAXMIND_LICENSE_KEY: the module sets them itself."
  }
}

variable "generate_ip_hash_salt" {
  description = "Generate a random NAZR_IP_HASH_SALT, keep it in a Secrets Manager secret and inject it. Off by default because the salt is part of every ip_identifier and stored IP hash: turning it on for a deployment that already has data changes all of them once. Turn it on when creating a deployment and leave it on. To supply your own salt, leave this off and use extra_secrets. Rejected while NAZR_IP_HASH_SALT is in extra_secrets or extra_env."
  type        = bool
  default     = false

  validation {
    condition     = !(var.generate_ip_hash_salt && contains(keys(var.extra_secrets), "NAZR_IP_HASH_SALT"))
    error_message = "Set generate_ip_hash_salt or put NAZR_IP_HASH_SALT in extra_secrets, not both."
  }

  # A generated salt would be delivered in place of the plain one (a name that
  # is a secret is dropped from the plain environment), which would change the
  # salt of a running deployment without a word.
  validation {
    condition     = !(var.generate_ip_hash_salt && contains(keys(var.extra_env), "NAZR_IP_HASH_SALT"))
    error_message = "extra_env already sets NAZR_IP_HASH_SALT, and generate_ip_hash_salt would replace it with a new salt, changing every ip_identifier. To keep that salt, leave generate_ip_hash_salt off (and move the salt to a secret in extra_secrets); to replace it, remove it from extra_env first."
  }
}

variable "tags" {
  description = "Tags added to every resource (app = \"nazr\" is always added)."
  type        = map(string)
  default     = {}
}
