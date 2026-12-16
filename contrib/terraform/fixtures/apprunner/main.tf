resource "aws_vpc" "main" {
  cidr_block = "10.0.0.0/16"
}

resource "aws_subnet" "a" {
  vpc_id            = aws_vpc.main.id
  cidr_block        = "10.0.1.0/24"
  availability_zone = "us-east-1a"
}

resource "aws_security_group" "egress" {
  name        = "cloudemu-tf-apprunner"
  description = "App Runner VPC connector"
  vpc_id      = aws_vpc.main.id
}

resource "aws_apprunner_auto_scaling_configuration_version" "scaling" {
  auto_scaling_configuration_name = "cloudemu-tf-scaling"
  min_size                        = 1
  max_size                        = 3
  max_concurrency                 = 50

  tags = {
    env = "test"
  }
}

resource "aws_apprunner_observability_configuration" "trace" {
  observability_configuration_name = "cloudemu-tf-trace"

  trace_configuration {
    vendor = "AWSXRAY"
  }
}

resource "aws_apprunner_vpc_connector" "egress" {
  vpc_connector_name = "cloudemu-tf-egress"
  subnets            = [aws_subnet.a.id]
  security_groups    = [aws_security_group.egress.id]
}

resource "aws_apprunner_connection" "github" {
  connection_name = "cloudemu-tf-github"
  provider_type   = "GITHUB"
}

resource "aws_apprunner_service" "app" {
  service_name = "cloudemu-tf-app"

  source_configuration {
    auto_deployments_enabled = false

    image_repository {
      image_identifier      = "public.ecr.aws/example/app:1"
      image_repository_type = "ECR_PUBLIC"

      image_configuration {
        port = "8080"

        runtime_environment_variables = {
          STAGE = "test"
        }
      }
    }
  }

  instance_configuration {
    cpu    = "1024"
    memory = "2048"
  }

  auto_scaling_configuration_arn = aws_apprunner_auto_scaling_configuration_version.scaling.arn

  observability_configuration {
    observability_enabled           = true
    observability_configuration_arn = aws_apprunner_observability_configuration.trace.arn
  }

  network_configuration {
    egress_configuration {
      egress_type       = "VPC"
      vpc_connector_arn = aws_apprunner_vpc_connector.egress.arn
    }
  }

  health_check_configuration {
    protocol = "TCP"
  }

  tags = {
    env = "test"
  }
}
