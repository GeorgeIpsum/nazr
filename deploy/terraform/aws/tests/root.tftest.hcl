# Plans against mocked providers: no AWS account, credentials or network are
# needed, and nothing is created. Run with `terraform test` from
# deploy/terraform/aws after `terraform init -backend=false`.
#
# These runs check what the configuration computes (defaults, the container's
# secrets, the IAM statement, variable validation). They cannot show that AWS
# accepts the result: only an apply does that.

# The mocked policy documents render as an empty JSON object: the provider
# checks at plan time that a role's trust policy is JSON. Assertions read a
# document's statements, never its rendered JSON.
mock_provider "aws" {
  mock_data "aws_iam_policy_document" {
    defaults = {
      json = "{}"
    }
  }

  mock_data "aws_partition" {
    defaults = {
      partition = "aws"
    }
  }

  mock_data "aws_caller_identity" {
    defaults = {
      account_id = "123456789012"
    }
  }
}
mock_provider "acme" {}
mock_provider "random" {}
mock_provider "tls" {}

variables {
  region          = "us-east-1"
  domain          = "nazr.example.com"
  route53_zone_id = "Z0123456789ABC"

  # An existing VPC and a supplied certificate keep the network and cert
  # modules, which read data sources, out of the plan.
  vpc_id             = "vpc-0123456789abcdef0"
  private_subnet_ids = ["subnet-0aaaaaaaaaaaaaaa1", "subnet-0aaaaaaaaaaaaaaa2"]
  public_subnet_ids  = ["subnet-0bbbbbbbbbbbbbbb1", "subnet-0bbbbbbbbbbbbbbb2"]
  certificate_pem    = "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n"
  private_key_pem    = "-----BEGIN PRIVATE KEY-----\nMIIB\n-----END PRIVATE KEY-----\n"
}

run "root_defaults" {
  command = plan

  assert {
    condition     = var.db_multi_az == false && var.db_deletion_protection == false && var.db_backup_retention_days == 7 && var.log_retention_days == 30
    error_message = "The database and log defaults must stay at the values the module had before they became variables."
  }

  assert {
    condition     = length(aws_secretsmanager_secret.ip_hash_salt) == 0 && length(random_password.ip_hash_salt) == 0
    error_message = "No salt may be generated unless generate_ip_hash_salt is set."
  }

  assert {
    condition     = output.ip_hash_salt_secret_arn == ""
    error_message = "ip_hash_salt_secret_arn must be empty without a generated salt."
  }
}

run "root_generated_salt" {
  command = plan

  variables {
    generate_ip_hash_salt = true
    extra_secrets = {
      NAZR_JA4DB_TOKEN = "arn:aws:secretsmanager:us-east-1:123456789012:secret:nazr/ja4db-AbCdEf"
    }
  }

  assert {
    condition     = length(aws_secretsmanager_secret.ip_hash_salt) == 1 && length(aws_secretsmanager_secret_version.ip_hash_salt) == 1
    error_message = "generate_ip_hash_salt must create one secret with one version."
  }

  assert {
    condition     = random_password.ip_hash_salt[0].length == 48 && random_password.ip_hash_salt[0].special == false
    error_message = "The generated salt must be 48 alphanumeric characters."
  }
}

run "rejects_a_secret_the_module_sets" {
  command = plan

  variables {
    extra_secrets = {
      NAZR_ADMIN_TOKEN = "arn:aws:secretsmanager:us-east-1:123456789012:secret:mine-AbCdEf"
    }
  }

  expect_failures = [var.extra_secrets]
}

run "rejects_a_value_that_is_not_a_secret_arn" {
  command = plan

  variables {
    extra_secrets = {
      NAZR_JA4DB_TOKEN = "the-token-itself"
    }
  }

  expect_failures = [var.extra_secrets]
}

run "rejects_a_parameter_store_arn" {
  command = plan

  variables {
    extra_secrets = {
      NAZR_JA4DB_TOKEN = "arn:aws:ssm:us-east-1:123456789012:parameter/nazr/ja4db"
    }
  }

  expect_failures = [var.extra_secrets]
}

# ECS reads a json key only from the ten-field form; eight fields would pass
# a plan and fail when the task starts.
run "rejects_a_json_key_without_its_trailing_colons" {
  command = plan

  variables {
    extra_secrets = {
      NAZR_JA4DB_TOKEN = "arn:aws:secretsmanager:us-east-1:123456789012:secret:nazr/bundle-GhIjKl:ja4db_token"
    }
  }

  expect_failures = [var.extra_secrets]
}

run "accepts_a_json_key_and_a_version_stage" {
  command = plan

  variables {
    extra_secrets = {
      NAZR_JA4DB_TOKEN  = "arn:aws:secretsmanager:us-east-1:123456789012:secret:nazr/bundle-GhIjKl:ja4db_token::"
      NAZR_PROXY_SECRET = "arn:aws-us-gov:secretsmanager:us-gov-west-1:123456789012:secret:nazr/edge-MnOpQr::AWSPREVIOUS:"
    }
  }

  assert {
    condition     = length(var.extra_secrets) == 2
    error_message = "Both forms of a ten-field valueFrom must be accepted."
  }
}

run "rejects_two_salts" {
  command = plan

  variables {
    generate_ip_hash_salt = true
    extra_secrets = {
      NAZR_IP_HASH_SALT = "arn:aws:secretsmanager:us-east-1:123456789012:secret:nazr/salt-AbCdEf"
    }
  }

  expect_failures = [var.generate_ip_hash_salt]
}

# The generated salt would silently take the place of the plain one.
run "rejects_a_generated_salt_over_a_plain_one" {
  command = plan

  variables {
    generate_ip_hash_salt = true
    extra_env = {
      NAZR_IP_HASH_SALT = "the-salt-in-use"
    }
  }

  expect_failures = [var.generate_ip_hash_salt]
}

run "rejects_backup_retention_out_of_range" {
  command = plan

  variables {
    db_backup_retention_days = 36
  }

  expect_failures = [var.db_backup_retention_days]
}

run "rejects_a_log_retention_cloudwatch_does_not_offer" {
  command = plan

  variables {
    log_retention_days = 45
  }

  expect_failures = [var.log_retention_days]
}
