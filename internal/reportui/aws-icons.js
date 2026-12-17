"use strict";

// Only known resource families resolve to bundled provider icons. The
// returned URL is fixed by this table, never interpolated from a resource name.
(() => {
  const services = Object.freeze({
    acm: "acm", apigateway: "api-gateway", apigatewayv2: "api-gateway",
    cognito: "cognito", dynamodb: "dynamodb", iam: "iam", kms: "kms",
    lambda: "lambda", neptune: "neptune", rds: "rds", route53: "route53", s3: "s3",
    secretsmanager: "secretsmanager", ses: "ses"
  });

  function awsIconFor(type, variant) {
    // Pulumi types end in :Kind; locally recorded resources such as the state
    // bucket can use aws:s3/stateBucket, and older records use aws:s3:Bucket.
    if (type === "random:index/randomBytes:RandomBytes") return "/icons/random/random-bytes.svg";
    if (type === "cloudflare:index/dnsRecord:DnsRecord" || type === "cloudflare:DnsRecord" ||
        type === "cloudflare:index/record:Record") return "/icons/cloudflare/dns.svg";
    const match = /^aws:([a-z0-9]+)(?:\/([A-Za-z0-9]+)(?::([A-Za-z0-9]+))?|:([A-Za-z0-9]+))$/.exec(type);
    if (!match) return "";
    const [, service] = match;
    const resource = match[2] || match[4];
    if ((service === "apigateway" || service === "apigatewayv2") && /^integration$/i.test(resource)) return "/icons/aws/api-gateway-integration.svg";
    if (service === "apigatewayv2" && /^domainName$/i.test(resource)) return "/icons/aws/api-gateway-domain-name.svg";
    if (service === "apigatewayv2" && /^apiMapping$/i.test(resource)) return "/icons/aws/api-gateway-mapping.svg";
    if (service === "apigatewayv2" && /^stage$/i.test(resource)) return "/icons/aws/api-gateway-stage.svg";
    if (service === "cloudfront" && /^distribution$/i.test(resource)) return "/icons/aws/cloudfront-distribution.svg";
    if (service === "cloudfront" && /^originAccessControl$/i.test(resource)) return "/icons/aws/cloudfront-origin-access-control.svg";
    if (service === "cloudfront" && /^responseHeadersPolicy$/i.test(resource)) return "/icons/aws/cloudfront-response-headers-policy.svg";
    if (service === "cognito" && /^userPoolClient$/i.test(resource)) return "/icons/aws/cognito-user-pool-client.svg";
    if (service === "cognito" && /^userPoolDomain$/i.test(resource)) return "/icons/aws/cognito-user-pool-domain.svg";
    if (service === "s3") {
      if (/^bucketPublicAccessBlock$/i.test(resource)) return "/icons/aws/s3-public-access-block.svg";
      if (/^bucketServerSideEncryptionConfiguration(?:v2)?$/i.test(resource)) return "/icons/aws/s3-bucket-encryption.svg";
      if (/^bucketVersioning(?:v2)?$/i.test(resource)) return "/icons/aws/s3-bucket-versioning.svg";
      if (/^bucketPolicy$/i.test(resource)) return "/icons/aws/s3-bucket-policy.svg";
      if (/^bucketObject(?:v2)?$/i.test(resource)) return "/icons/aws/s3-object.svg";
    }
    if (service === "cloudwatch" && /^eventTarget$/i.test(resource)) return "/icons/aws/eventbridge-target.svg";
    if (service === "apigatewayv2" && /^route$/i.test(resource)) return "/icons/aws/api-gateway-route.svg";
    if (service === "secretsmanager" && /^secretVersion$/i.test(resource)) return "/icons/aws/secret-version.svg";
    if (service === "iam" && /^(?:policy|rolePolicy|userPolicy|groupPolicy)$/i.test(resource)) return "/icons/aws/iam-policy.svg";
    if (service === "iam" && /^role$/i.test(resource)) return "/icons/aws/iam-role.svg";
    if (service === "acm" && /^certificateValidation$/i.test(resource)) return "/icons/aws/acm-validation.svg";
    if (service === "apigatewayv2" && /^authorizer$/i.test(resource) && variant === "jwt") return "/icons/aws/api-gateway-jwt.svg";
    if (service === "lambda" && /^permission$/i.test(resource)) return "/icons/aws/lambda-permission.svg";
    const icon = service === "cloudwatch" ?
      (/^eventRule$/i.test(resource) ? "eventbridge-rule" : /^eventBus$/i.test(resource) ? "eventbridge" : "cloudwatch") :
      (Object.hasOwn(services, service) ? services[service] : "");
    return icon ? "/icons/aws/" + icon + ".svg" : "";
  }

  if (typeof window !== "undefined") window.wizardAWSIconFor = awsIconFor;
  if (typeof module !== "undefined" && module.exports) module.exports = {awsIconFor};
})();
