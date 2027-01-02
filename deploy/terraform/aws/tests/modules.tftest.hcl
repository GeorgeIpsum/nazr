# The database and service modules planned on their own against mocked
# providers, so the assertions can read their resources. See root.tftest.hcl
# for what these runs can and cannot show.

# The mocked policy documents render as an empty JSON object: the provider
# checks at plan time that a role's trust policy is JSON. Assertions read a
# document's statements, never its rendered JSON.
mock_provider "aws" {
  mock_data "aws_iam_policy_document" {
    defaults = {
      json = "{}"
    }
  }
}
mock_provider "random" {}

run "database_defaults" {
  command = plan

  module {
    source = "./modules/database"
  }

  variables {
    name                  = "nazr-test"
    vpc_id                = "vpc-0123456789abcdef0"
    subnet_ids            = ["subnet-0aaaaaaaaaaaaaaa1", "subnet-0aaaaaaaaaaaaaaa2"]
    client_security_group = "sg-0123456789abcdef0"
  }

  assert {
    condition     = aws_db_instance.this.multi_az == false && aws_db_instance.this.deletion_protection == false && aws_db_instance.this.backup_retention_period == 7
    error_message = "With no settings the instance must be single-AZ, unprotected and keep 7 days of backups, as before."
  }
}

run "database_production_settings" {
  command = plan

  module {
    source = "./modules/database"
  }

  variables {
    name                  = "nazr-test"
    vpc_id                = "vpc-0123456789abcdef0"
    subnet_ids            = ["subnet-0aaaaaaaaaaaaaaa1", "subnet-0aaaaaaaaaaaaaaa2"]
    client_security_group = "sg-0123456789abcdef0"
    multi_az              = true
    deletion_protection   = true
    backup_retention_days = 14
  }

  assert {
    condition     = aws_db_instance.this.multi_az == true && aws_db_instance.this.deletion_protection == true && aws_db_instance.this.backup_retention_period == 14
    error_message = "multi_az, deletion_protection and backup_retention_days must reach the instance."
  }
}

run "service_defaults" {
  command = plan

  module {
    source = "./modules/service"
  }

  variables {
    name                    = "nazr-test"
    region                  = "us-east-1"
    domain                  = "nazr.example.com"
    route53_zone_id         = "Z0123456789ABC"
    vpc_id                  = "vpc-0123456789abcdef0"
    public_subnet_ids       = ["subnet-0bbbbbbbbbbbbbbb1", "subnet-0bbbbbbbbbbbbbbb2"]
    private_subnet_ids      = ["subnet-0aaaaaaaaaaaaaaa1", "subnet-0aaaaaaaaaaaaaaa2"]
    account_id              = "123456789012"
    image                   = "ghcr.io/example/nazr:v1.0.0"
    database_url_secret_arn = "arn:aws:secretsmanager:us-east-1:123456789012:secret:nazr-test/database-url-AbCdEf"
    tls_cert_secret_arn     = "arn:aws:secretsmanager:us-east-1:123456789012:secret:nazr-test/tls-cert-AbCdEf"
    tls_key_secret_arn      = "arn:aws:secretsmanager:us-east-1:123456789012:secret:nazr-test/tls-key-AbCdEf"
    admin_token_secret_arn  = "arn:aws:secretsmanager:us-east-1:123456789012:secret:nazr-test/admin-token-AbCdEf"
  }

  assert {
    condition     = aws_cloudwatch_log_group.this.retention_in_days == 30
    error_message = "The log group must keep 30 days by default."
  }

  assert {
    condition = [for s in jsondecode(aws_ecs_task_definition.this.container_definitions)[0].secrets : s.name] == [
      "NAZR_DATABASE_URL", "NAZR_TLS_CERT_PEM", "NAZR_TLS_KEY_PEM", "NAZR_ADMIN_TOKEN",
    ]
    error_message = "With no extra secrets the container must get exactly the four secrets it got before."
  }

  assert {
    condition     = length(data.aws_iam_policy_document.execution_secrets.statement[0].resources) == 4
    error_message = "With no extra secrets the execution role must read exactly the four module secrets."
  }
}

run "service_extra_secrets" {
  command = plan

  module {
    source = "./modules/service"
  }

  variables {
    name                    = "nazr-test"
    region                  = "us-east-1"
    domain                  = "nazr.example.com"
    route53_zone_id         = "Z0123456789ABC"
    vpc_id                  = "vpc-0123456789abcdef0"
    public_subnet_ids       = ["subnet-0bbbbbbbbbbbbbbb1", "subnet-0bbbbbbbbbbbbbbb2"]
    private_subnet_ids      = ["subnet-0aaaaaaaaaaaaaaa1", "subnet-0aaaaaaaaaaaaaaa2"]
    account_id              = "123456789012"
    image                   = "ghcr.io/example/nazr:v1.0.0"
    database_url_secret_arn = "arn:aws:secretsmanager:us-east-1:123456789012:secret:nazr-test/database-url-AbCdEf"
    tls_cert_secret_arn     = "arn:aws:secretsmanager:us-east-1:123456789012:secret:nazr-test/tls-cert-AbCdEf"
    tls_key_secret_arn      = "arn:aws:secretsmanager:us-east-1:123456789012:secret:nazr-test/tls-key-AbCdEf"
    admin_token_secret_arn  = "arn:aws:secretsmanager:us-east-1:123456789012:secret:nazr-test/admin-token-AbCdEf"
    log_retention_days      = 90

    extra_env = {
      NAZR_STORE_IP     = "hash"
      NAZR_CORS_ORIGINS = "https://plain.example.com"
    }
    extra_secrets = {
      NAZR_IP_HASH_SALT = "arn:aws:secretsmanager:us-east-1:123456789012:secret:nazr/salt-AbCdEf"
      NAZR_JA4DB_TOKEN  = "arn:aws:secretsmanager:us-east-1:123456789012:secret:nazr/bundle-GhIjKl:ja4db_token::"
      NAZR_REDIS_URL    = "arn:aws:secretsmanager:us-east-1:123456789012:secret:nazr/bundle-GhIjKl:redis_url::"
      NAZR_CORS_ORIGINS = "arn:aws:secretsmanager:us-east-1:123456789012:secret:nazr/cors-MnOpQr"
    }
  }

  assert {
    condition     = aws_cloudwatch_log_group.this.retention_in_days == 90
    error_message = "log_retention_days must reach the log group."
  }

  assert {
    condition = { for s in jsondecode(aws_ecs_task_definition.this.container_definitions)[0].secrets : s.name => s.valueFrom } == {
      NAZR_DATABASE_URL = "arn:aws:secretsmanager:us-east-1:123456789012:secret:nazr-test/database-url-AbCdEf"
      NAZR_TLS_CERT_PEM = "arn:aws:secretsmanager:us-east-1:123456789012:secret:nazr-test/tls-cert-AbCdEf"
      NAZR_TLS_KEY_PEM  = "arn:aws:secretsmanager:us-east-1:123456789012:secret:nazr-test/tls-key-AbCdEf"
      NAZR_ADMIN_TOKEN  = "arn:aws:secretsmanager:us-east-1:123456789012:secret:nazr-test/admin-token-AbCdEf"
      NAZR_IP_HASH_SALT = "arn:aws:secretsmanager:us-east-1:123456789012:secret:nazr/salt-AbCdEf"
      NAZR_JA4DB_TOKEN  = "arn:aws:secretsmanager:us-east-1:123456789012:secret:nazr/bundle-GhIjKl:ja4db_token::"
      NAZR_REDIS_URL    = "arn:aws:secretsmanager:us-east-1:123456789012:secret:nazr/bundle-GhIjKl:redis_url::"
      NAZR_CORS_ORIGINS = "arn:aws:secretsmanager:us-east-1:123456789012:secret:nazr/cors-MnOpQr"
    }
    error_message = "Each extra secret must reach the container with its valueFrom unchanged, beside the module's own."
  }

  assert {
    condition = length(jsondecode(aws_ecs_task_definition.this.container_definitions)[0].secrets) == length(distinct(
      [for s in jsondecode(aws_ecs_task_definition.this.container_definitions)[0].secrets : s.name]
    ))
    error_message = "No secret name may appear twice."
  }

  assert {
    condition = length(setintersection(
      [for e in jsondecode(aws_ecs_task_definition.this.container_definitions)[0].environment : e.name],
      [for s in jsondecode(aws_ecs_task_definition.this.container_definitions)[0].secrets : s.name],
    )) == 0
    error_message = "A name delivered as a secret must not also be a plain variable: ECS rejects the task definition."
  }

  assert {
    condition = contains(
      [for e in jsondecode(aws_ecs_task_definition.this.container_definitions)[0].environment : "${e.name}=${e.value}"],
      "NAZR_STORE_IP=hash",
    )
    error_message = "extra_env entries that are not secrets must stay in the plain environment."
  }

  # The JSON-key suffix is not part of the ARN that IAM matches, and two keys
  # of one secret need one entry.
  assert {
    condition = toset(data.aws_iam_policy_document.execution_secrets.statement[0].resources) == toset([
      "arn:aws:secretsmanager:us-east-1:123456789012:secret:nazr-test/database-url-AbCdEf",
      "arn:aws:secretsmanager:us-east-1:123456789012:secret:nazr-test/tls-cert-AbCdEf",
      "arn:aws:secretsmanager:us-east-1:123456789012:secret:nazr-test/tls-key-AbCdEf",
      "arn:aws:secretsmanager:us-east-1:123456789012:secret:nazr-test/admin-token-AbCdEf",
      "arn:aws:secretsmanager:us-east-1:123456789012:secret:nazr/salt-AbCdEf",
      "arn:aws:secretsmanager:us-east-1:123456789012:secret:nazr/bundle-GhIjKl",
      "arn:aws:secretsmanager:us-east-1:123456789012:secret:nazr/cors-MnOpQr",
    ])
    error_message = "The execution role must be allowed to read each extra secret by its bare ARN, and nothing else."
  }
}
