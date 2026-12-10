package stack

import (
	"fmt"
	"strings"

	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/acm"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/apigatewayv2"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/route53"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi/config"
)

// Register the small DNS surface directly, with a pinned provider schema.
const cloudflareVersion = "6.24.0"

type domainSettings struct{ Provider, Base, ZoneID, Hostname string }

func readDomain(c *config.Config) (domainSettings, error) {
	d := domainSettings{c.Get("deploymentDNSProvider"), c.Get("deploymentDomain"), c.Get("deploymentDNSZoneID"), c.Get("deploymentHostname")}
	// Existing stacks remain readable/removable before their first domain upgrade.
	if d == (domainSettings{}) {
		return d, nil
	}
	if (d.Provider != "route53" && d.Provider != "cloudflare") || d.Base == "" || !strings.HasSuffix(d.Hostname, "."+d.Base) || strings.ContainsAny(d.Hostname, " /:*\n") {
		return d, fmt.Errorf("invalid deployment domain configuration; use the deployment wizard")
	}
	return d, nil
}

func customDomain(ctx *pulumi.Context, d domainSettings, api *apigatewayv2.Api, stage *apigatewayv2.Stage, index bool) (pulumi.StringOutput, error) {
	empty := pulumi.String("").ToStringOutput()
	zoneID, err := resolveDNSZone(ctx, d)
	if err != nil {
		return empty, err
	}
	d.ZoneID = zoneID
	cert, err := acm.NewCertificate(ctx, "domainCertificate", &acm.CertificateArgs{Tags: indexTags(index, "domainCertificate"), DomainName: pulumi.String(d.Hostname), ValidationMethod: pulumi.String("DNS")})
	if err != nil {
		return empty, err
	}
	validation := cert.DomainValidationOptions.Index(pulumi.Int(0))
	validationRecord, err := dnsRecord(ctx, d, "certificateDNS", validation.ResourceRecordName().Elem(), validation.ResourceRecordType().Elem(), validation.ResourceRecordValue().Elem(), index)
	if err != nil {
		return empty, err
	}
	validated, err := acm.NewCertificateValidation(ctx, "domainCertificateValidation", &acm.CertificateValidationArgs{CertificateArn: cert.Arn, ValidationRecordFqdns: pulumi.StringArray{validation.ResourceRecordName().Elem()}}, pulumi.DependsOn([]pulumi.Resource{validationRecord}))
	if err != nil {
		return empty, err
	}
	domain, err := apigatewayv2.NewDomainName(ctx, "domain", &apigatewayv2.DomainNameArgs{Tags: indexTags(index, "domain"), DomainName: pulumi.String(d.Hostname), DomainNameConfiguration: &apigatewayv2.DomainNameDomainNameConfigurationArgs{CertificateArn: validated.CertificateArn, EndpointType: pulumi.String("REGIONAL"), SecurityPolicy: pulumi.String("TLS_1_2")}})
	if err != nil {
		return empty, err
	}
	_, err = apigatewayv2.NewApiMapping(ctx, "domainMapping", &apigatewayv2.ApiMappingArgs{ApiId: api.ID(), DomainName: domain.DomainName, Stage: stage.Name})
	if err != nil {
		return empty, err
	}
	_, err = dnsRecord(ctx, d, "domainDNS", pulumi.String(d.Hostname), pulumi.String("CNAME"), domain.DomainNameConfiguration.TargetDomainName().Elem(), index)
	if err != nil {
		return empty, err
	}
	return pulumi.String("https://" + d.Hostname).ToStringOutput(), nil
}

func dnsRecord(ctx *pulumi.Context, d domainSettings, name string, recordName, recordType, value pulumi.StringInput, index bool) (pulumi.Resource, error) {
	if d.Provider == "cloudflare" {
		record := &pulumi.CustomResourceState{}
		args := pulumi.Map{
			"zoneId": pulumi.String(d.ZoneID), "name": recordName, "type": recordType, "content": value, "ttl": pulumi.Int(60), "proxied": pulumi.Bool(false),
		}
		if index {
			args["comment"] = pulumi.String(indexDNSComments[name])
		}
		err := ctx.RegisterResource("cloudflare:index/dnsRecord:DnsRecord", name, args, record, pulumi.Version(cloudflareVersion))
		return record, err
	}
	return route53.NewRecord(ctx, name, &route53.RecordArgs{ZoneId: pulumi.String(d.ZoneID), Name: recordName, Type: recordType, Records: pulumi.StringArray{value}, Ttl: pulumi.Int(60)})
}
