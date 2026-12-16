package aws

import (
	"context"
	"fmt"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsar "github.com/aws/aws-sdk-go-v2/service/apprunner"
	artypes "github.com/aws/aws-sdk-go-v2/service/apprunner/types"

	"github.com/stackshy/cloudemu/v2"
	"github.com/stackshy/cloudemu/v2/internal/compat"
	awsprovider "github.com/stackshy/cloudemu/v2/providers/aws"
	awsserver "github.com/stackshy/cloudemu/v2/server/aws"
	netdriver "github.com/stackshy/cloudemu/v2/services/networking/driver"
)

const (
	arService = "apprunner"
	arImage   = "public.ecr.aws/example/app:1"
)

// arState carries the identifiers one op creates for the ops that follow it.
type arState struct {
	svcArn, privArn, ascArn, vpcArn, obsArn, connArn, ingressArn string
	opID                                                         string
}

// TestAppRunnerAWSCompat drives a real aws-sdk-go-v2 App Runner client against
// CloudEmu's in-process wire server and records one compat result per portable
// apprunner op the AWS handler routes.
func TestAppRunnerAWSCompat(t *testing.T) {
	cloud := cloudemu.NewAWS()
	sess := compat.BootAWS(t, awsserver.Drivers{AppRunner: cloud.AppRunner})

	client := awsar.NewFromConfig(sess.Config(), func(o *awsar.Options) {
		o.BaseEndpoint = aws.String(sess.Endpoint())
	})

	ctx := context.Background()
	st := &arState{}

	arConfigurationOps(ctx, sess, client, st, arSeedSubnet(t, cloud))
	arServiceOps(ctx, sess, client, st)
	arIngressAndDomainOps(ctx, sess, client, st)
	arTagOps(ctx, sess, client, st)
	arCleanupOps(ctx, sess, client, st)
}

func arSeedSubnet(t *testing.T, cloud *awsprovider.Provider) string {
	t.Helper()

	vpc, err := cloud.VPC.CreateVPC(context.Background(), netdriver.VPCConfig{CIDRBlock: "10.0.0.0/16"})
	if err != nil {
		t.Fatalf("CreateVPC: %v", err)
	}

	sn, err := cloud.VPC.CreateSubnet(context.Background(), netdriver.SubnetConfig{
		VPCID: vpc.ID, CIDRBlock: "10.0.1.0/24", AvailabilityZone: "us-east-1a",
	})
	if err != nil {
		t.Fatalf("CreateSubnet: %v", err)
	}

	return sn.ID
}

// arConfigurationOps covers the shared configuration resources: auto scaling,
// observability, VPC connectors and source connections.
func arConfigurationOps(ctx context.Context, sess *compat.AWSSession, c *awsar.Client, st *arState, subnet string) {
	sess.Op(arService, "CreateAutoScalingConfiguration", func() error {
		out, err := c.CreateAutoScalingConfiguration(ctx, &awsar.CreateAutoScalingConfigurationInput{
			AutoScalingConfigurationName: aws.String("compat-asc"), MinSize: aws.Int32(1), MaxSize: aws.Int32(3),
		})
		if err != nil {
			return err
		}

		st.ascArn = aws.ToString(out.AutoScalingConfiguration.AutoScalingConfigurationArn)

		return nil
	})

	sess.Op(arService, "DescribeAutoScalingConfiguration", func() error {
		out, err := c.DescribeAutoScalingConfiguration(ctx, &awsar.DescribeAutoScalingConfigurationInput{
			AutoScalingConfigurationArn: aws.String(st.ascArn),
		})
		if err != nil {
			return err
		}

		if aws.ToInt32(out.AutoScalingConfiguration.MaxSize) != 3 {
			return fmt.Errorf("MaxSize = %d, want 3", aws.ToInt32(out.AutoScalingConfiguration.MaxSize))
		}

		return nil
	})

	sess.Op(arService, "ListAutoScalingConfigurations", func() error {
		out, err := c.ListAutoScalingConfigurations(ctx, &awsar.ListAutoScalingConfigurationsInput{})
		if err != nil {
			return err
		}

		return arWant("ListAutoScalingConfigurations", len(out.AutoScalingConfigurationSummaryList) >= 1)
	})

	sess.Op(arService, "UpdateDefaultAutoScalingConfiguration", func() error {
		_, err := c.UpdateDefaultAutoScalingConfiguration(ctx, &awsar.UpdateDefaultAutoScalingConfigurationInput{
			AutoScalingConfigurationArn: aws.String(st.ascArn),
		})

		return err
	})

	sess.Op(arService, "CreateObservabilityConfiguration", func() error {
		out, err := c.CreateObservabilityConfiguration(ctx, &awsar.CreateObservabilityConfigurationInput{
			ObservabilityConfigurationName: aws.String("compat-obs"),
			TraceConfiguration:             &artypes.TraceConfiguration{Vendor: artypes.TracingVendorAwsxray},
		})
		if err != nil {
			return err
		}

		st.obsArn = aws.ToString(out.ObservabilityConfiguration.ObservabilityConfigurationArn)

		return nil
	})

	sess.Op(arService, "DescribeObservabilityConfiguration", func() error {
		_, err := c.DescribeObservabilityConfiguration(ctx, &awsar.DescribeObservabilityConfigurationInput{
			ObservabilityConfigurationArn: aws.String(st.obsArn),
		})

		return err
	})

	sess.Op(arService, "ListObservabilityConfigurations", func() error {
		out, err := c.ListObservabilityConfigurations(ctx, &awsar.ListObservabilityConfigurationsInput{})
		if err != nil {
			return err
		}

		return arWant("ListObservabilityConfigurations", len(out.ObservabilityConfigurationSummaryList) == 1)
	})

	sess.Op(arService, "CreateVpcConnector", func() error {
		out, err := c.CreateVpcConnector(ctx, &awsar.CreateVpcConnectorInput{
			VpcConnectorName: aws.String("compat-vpc"), Subnets: []string{subnet},
		})
		if err != nil {
			return err
		}

		st.vpcArn = aws.ToString(out.VpcConnector.VpcConnectorArn)

		return nil
	})

	sess.Op(arService, "DescribeVpcConnector", func() error {
		_, err := c.DescribeVpcConnector(ctx, &awsar.DescribeVpcConnectorInput{VpcConnectorArn: aws.String(st.vpcArn)})

		return err
	})

	sess.Op(arService, "ListVpcConnectors", func() error {
		out, err := c.ListVpcConnectors(ctx, &awsar.ListVpcConnectorsInput{})
		if err != nil {
			return err
		}

		return arWant("ListVpcConnectors", len(out.VpcConnectors) == 1)
	})

	sess.Op(arService, "CreateConnection", func() error {
		out, err := c.CreateConnection(ctx, &awsar.CreateConnectionInput{
			ConnectionName: aws.String("compat-conn"), ProviderType: artypes.ProviderTypeGithub,
		})
		if err != nil {
			return err
		}

		st.connArn = aws.ToString(out.Connection.ConnectionArn)

		return nil
	})

	sess.Op(arService, "ListConnections", func() error {
		out, err := c.ListConnections(ctx, &awsar.ListConnectionsInput{})
		if err != nil {
			return err
		}

		return arWant("ListConnections", len(out.ConnectionSummaryList) == 1)
	})
}

// arServiceOps covers the service lifecycle and its state machine.
func arServiceOps(ctx context.Context, sess *compat.AWSSession, c *awsar.Client, st *arState) {
	sess.Op(arService, "CreateService", func() error {
		out, err := c.CreateService(ctx, &awsar.CreateServiceInput{
			ServiceName:         aws.String("compat-svc"),
			SourceConfiguration: arSource(),
			InstanceConfiguration: &artypes.InstanceConfiguration{
				Cpu: aws.String("1024"), Memory: aws.String("2048"),
			},
			AutoScalingConfigurationArn: aws.String(st.ascArn),
			NetworkConfiguration: &artypes.NetworkConfiguration{
				EgressConfiguration: &artypes.EgressConfiguration{
					EgressType: artypes.EgressTypeVpc, VpcConnectorArn: aws.String(st.vpcArn),
				},
			},
		})
		if err != nil {
			return err
		}

		if out.Service.Status != artypes.ServiceStatusRunning {
			return fmt.Errorf("CreateService status = %s", out.Service.Status)
		}

		st.svcArn = aws.ToString(out.Service.ServiceArn)

		return nil
	})

	sess.Op(arService, "DescribeService", func() error {
		out, err := c.DescribeService(ctx, &awsar.DescribeServiceInput{ServiceArn: aws.String(st.svcArn)})
		if err != nil {
			return err
		}

		return arWant("DescribeService name", aws.ToString(out.Service.ServiceName) == "compat-svc")
	})

	sess.Op(arService, "ListServices", func() error {
		out, err := c.ListServices(ctx, &awsar.ListServicesInput{})
		if err != nil {
			return err
		}

		return arWant("ListServices", len(out.ServiceSummaryList) == 1)
	})

	sess.Op(arService, "ListServicesForAutoScalingConfiguration", func() error {
		out, err := c.ListServicesForAutoScalingConfiguration(ctx, &awsar.ListServicesForAutoScalingConfigurationInput{
			AutoScalingConfigurationArn: aws.String(st.ascArn),
		})
		if err != nil {
			return err
		}

		return arWant("ListServicesForAutoScalingConfiguration", len(out.ServiceArnList) == 1)
	})

	sess.Op(arService, "UpdateService", func() error {
		out, err := c.UpdateService(ctx, &awsar.UpdateServiceInput{
			ServiceArn:            aws.String(st.svcArn),
			InstanceConfiguration: &artypes.InstanceConfiguration{Cpu: aws.String("2048"), Memory: aws.String("4096")},
		})
		if err != nil {
			return err
		}

		return arWant("UpdateService cpu", aws.ToString(out.Service.InstanceConfiguration.Cpu) == "2048")
	})

	sess.Op(arService, "PauseService", func() error {
		out, err := c.PauseService(ctx, &awsar.PauseServiceInput{ServiceArn: aws.String(st.svcArn)})
		if err != nil {
			return err
		}

		return arWant("PauseService status", out.Service.Status == artypes.ServiceStatusPaused)
	})

	sess.Op(arService, "ResumeService", func() error {
		out, err := c.ResumeService(ctx, &awsar.ResumeServiceInput{ServiceArn: aws.String(st.svcArn)})
		if err != nil {
			return err
		}

		return arWant("ResumeService status", out.Service.Status == artypes.ServiceStatusRunning)
	})

	sess.Op(arService, "StartDeployment", func() error {
		out, err := c.StartDeployment(ctx, &awsar.StartDeploymentInput{ServiceArn: aws.String(st.svcArn)})
		if err != nil {
			return err
		}

		st.opID = aws.ToString(out.OperationId)

		return arWant("StartDeployment operation id", st.opID != "")
	})

	sess.Op(arService, "ListOperations", func() error {
		out, err := c.ListOperations(ctx, &awsar.ListOperationsInput{ServiceArn: aws.String(st.svcArn)})
		if err != nil {
			return err
		}

		return arWant("ListOperations", len(out.OperationSummaryList) >= 1)
	})
}

// arIngressAndDomainOps covers custom domains and VPC ingress connections.
func arIngressAndDomainOps(ctx context.Context, sess *compat.AWSSession, c *awsar.Client, st *arState) {
	sess.Op(arService, "AssociateCustomDomain", func() error {
		_, err := c.AssociateCustomDomain(ctx, &awsar.AssociateCustomDomainInput{
			ServiceArn: aws.String(st.svcArn), DomainName: aws.String("app.example.com"),
		})

		return err
	})

	sess.Op(arService, "DescribeCustomDomains", func() error {
		out, err := c.DescribeCustomDomains(ctx, &awsar.DescribeCustomDomainsInput{ServiceArn: aws.String(st.svcArn)})
		if err != nil {
			return err
		}

		return arWant("DescribeCustomDomains", len(out.CustomDomains) == 1)
	})

	sess.Op(arService, "DisassociateCustomDomain", func() error {
		_, err := c.DisassociateCustomDomain(ctx, &awsar.DisassociateCustomDomainInput{
			ServiceArn: aws.String(st.svcArn), DomainName: aws.String("app.example.com"),
		})

		return err
	})

	sess.Op(arService, "CreateVpcIngressConnection", func() error {
		priv, err := c.CreateService(ctx, &awsar.CreateServiceInput{
			ServiceName:         aws.String("compat-private"),
			SourceConfiguration: arSource(),
			NetworkConfiguration: &artypes.NetworkConfiguration{
				IngressConfiguration: &artypes.IngressConfiguration{IsPubliclyAccessible: false},
			},
		})
		if err != nil {
			return err
		}

		st.privArn = aws.ToString(priv.Service.ServiceArn)

		out, err := c.CreateVpcIngressConnection(ctx, &awsar.CreateVpcIngressConnectionInput{
			VpcIngressConnectionName: aws.String("compat-ingress"),
			ServiceArn:               priv.Service.ServiceArn,
			IngressVpcConfiguration: &artypes.IngressVpcConfiguration{
				VpcId: aws.String("vpc-0abc"), VpcEndpointId: aws.String("vpce-0abc"),
			},
		})
		if err != nil {
			return err
		}

		st.ingressArn = aws.ToString(out.VpcIngressConnection.VpcIngressConnectionArn)

		return nil
	})

	sess.Op(arService, "DescribeVpcIngressConnection", func() error {
		_, err := c.DescribeVpcIngressConnection(ctx, &awsar.DescribeVpcIngressConnectionInput{
			VpcIngressConnectionArn: aws.String(st.ingressArn),
		})

		return err
	})

	sess.Op(arService, "ListVpcIngressConnections", func() error {
		out, err := c.ListVpcIngressConnections(ctx, &awsar.ListVpcIngressConnectionsInput{})
		if err != nil {
			return err
		}

		return arWant("ListVpcIngressConnections", len(out.VpcIngressConnectionSummaryList) == 1)
	})

	sess.Op(arService, "UpdateVpcIngressConnection", func() error {
		_, err := c.UpdateVpcIngressConnection(ctx, &awsar.UpdateVpcIngressConnectionInput{
			VpcIngressConnectionArn: aws.String(st.ingressArn),
			IngressVpcConfiguration: &artypes.IngressVpcConfiguration{
				VpcId: aws.String("vpc-0def"), VpcEndpointId: aws.String("vpce-0def"),
			},
		})

		return err
	})
}

// arTagOps covers tagging on the service.
func arTagOps(ctx context.Context, sess *compat.AWSSession, c *awsar.Client, st *arState) {
	sess.Op(arService, "TagResource", func() error {
		_, err := c.TagResource(ctx, &awsar.TagResourceInput{
			ResourceArn: aws.String(st.svcArn),
			Tags:        []artypes.Tag{{Key: aws.String("env"), Value: aws.String("compat")}},
		})

		return err
	})

	sess.Op(arService, "ListTagsForResource", func() error {
		out, err := c.ListTagsForResource(ctx, &awsar.ListTagsForResourceInput{ResourceArn: aws.String(st.svcArn)})
		if err != nil {
			return err
		}

		return arWant("ListTagsForResource", len(out.Tags) == 1 && aws.ToString(out.Tags[0].Value) == "compat")
	})

	sess.Op(arService, "UntagResource", func() error {
		_, err := c.UntagResource(ctx, &awsar.UntagResourceInput{
			ResourceArn: aws.String(st.svcArn), TagKeys: []string{"env"},
		})

		return err
	})
}

// arCleanupOps deletes everything in dependency order, which also proves the
// in-use guards release once the services are gone.
func arCleanupOps(ctx context.Context, sess *compat.AWSSession, c *awsar.Client, st *arState) {
	sess.Op(arService, "DeleteVpcIngressConnection", func() error {
		_, err := c.DeleteVpcIngressConnection(ctx, &awsar.DeleteVpcIngressConnectionInput{
			VpcIngressConnectionArn: aws.String(st.ingressArn),
		})

		return err
	})

	sess.Op(arService, "DeleteService", func() error {
		for _, arn := range []string{st.privArn, st.svcArn} {
			if _, err := c.DeleteService(ctx, &awsar.DeleteServiceInput{ServiceArn: aws.String(arn)}); err != nil {
				return err
			}
		}

		return nil
	})

	// The default configuration cannot be deleted, so delete a separate one.
	sess.Op(arService, "DeleteAutoScalingConfiguration", func() error {
		out, err := c.CreateAutoScalingConfiguration(ctx, &awsar.CreateAutoScalingConfigurationInput{
			AutoScalingConfigurationName: aws.String("compat-asc-extra"),
		})
		if err != nil {
			return err
		}

		_, err = c.DeleteAutoScalingConfiguration(ctx, &awsar.DeleteAutoScalingConfigurationInput{
			AutoScalingConfigurationArn: out.AutoScalingConfiguration.AutoScalingConfigurationArn,
		})

		return err
	})

	sess.Op(arService, "DeleteObservabilityConfiguration", func() error {
		_, err := c.DeleteObservabilityConfiguration(ctx, &awsar.DeleteObservabilityConfigurationInput{
			ObservabilityConfigurationArn: aws.String(st.obsArn),
		})

		return err
	})

	sess.Op(arService, "DeleteVpcConnector", func() error {
		_, err := c.DeleteVpcConnector(ctx, &awsar.DeleteVpcConnectorInput{VpcConnectorArn: aws.String(st.vpcArn)})

		return err
	})

	sess.Op(arService, "DeleteConnection", func() error {
		_, err := c.DeleteConnection(ctx, &awsar.DeleteConnectionInput{ConnectionArn: aws.String(st.connArn)})

		return err
	})
}

func arSource() *artypes.SourceConfiguration {
	return &artypes.SourceConfiguration{
		ImageRepository: &artypes.ImageRepository{
			ImageIdentifier:     aws.String(arImage),
			ImageRepositoryType: artypes.ImageRepositoryTypeEcrPublic,
			ImageConfiguration:  &artypes.ImageConfiguration{Port: aws.String("8080")},
		},
		AutoDeploymentsEnabled: aws.Bool(false),
	}
}

func arWant(what string, ok bool) error {
	if !ok {
		return fmt.Errorf("%s: unexpected result", what)
	}

	return nil
}
