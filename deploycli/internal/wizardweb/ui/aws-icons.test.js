"use strict";

const assert = require("node:assert/strict");
const test = require("node:test");
const {awsIconFor} = require("../../../../internal/reportui/aws-icons.js");

test("maps the email verification and discovery AWS resource families", () => {
  const cases = {
    "aws:acm/certificate:Certificate": "acm",
    "aws:apigatewayv2/domainName:DomainName": "api-gateway-domain-name",
    "aws:apigatewayv2:DomainName": "api-gateway-domain-name",
    "aws:apigatewayv2/apiMapping:ApiMapping": "api-gateway-mapping",
    "aws:apigatewayv2:ApiMapping": "api-gateway-mapping",
    "aws:apigatewayv2:Stage": "api-gateway-stage",
    "aws:apigatewayv2/stage:Stage": "api-gateway-stage",
    "aws:cognito:UserPoolClient": "cognito-user-pool-client",
    "aws:cognito/userPoolClient:UserPoolClient": "cognito-user-pool-client",
    "aws:apigatewayv2/integration:Integration": "api-gateway-integration",
    "aws:apigateway:Integration": "api-gateway-integration",
    "aws:apigatewayv2:IntegrationResponse": "api-gateway",
    "aws:apigatewayv2/route:Route": "api-gateway-route",
    "aws:apigatewayv2:Route": "api-gateway-route",
    "aws:apigatewayv2/api:Api": "api-gateway",
    "aws:cognito/userPool:UserPool": "cognito",
    "aws:dynamodb/table:Table": "dynamodb",
    "aws:iam/rolePolicy:RolePolicy": "iam-policy",
    "aws:kms/key:Key": "kms",
    "aws:lambda/function:Function": "lambda",
    "aws:lambda/permission:Permission": "lambda-permission",
    "aws:route53/record:Record": "route53",
    "aws:secretsmanager/secretVersion:SecretVersion": "secret-version",
    "aws:secretsmanager:SecretVersion": "secret-version",
    "aws:ses/emailIdentity:EmailIdentity": "ses",
    "aws:cloudwatch/logGroup:LogGroup": "cloudwatch",
    "aws:cloudwatch/eventRule:EventRule": "eventbridge-rule",
    "aws:cloudwatch/eventBus:EventBus": "eventbridge",
    "aws:cloudwatch/eventTarget:EventTarget": "eventbridge-target"
  };
  for (const [type, icon] of Object.entries(cases)) {
    assert.equal(awsIconFor(type), `/icons/aws/${icon}.svg`, type);
  }
});

test("maps recorded state buckets and legacy abbreviated AWS types", () => {
  for (const type of ["aws:s3/stateBucket", "aws:s3/bucketV2:BucketV2", "aws:s3:Bucket",
    "aws:s3/bucket:Bucket", "aws:s3:BucketLifecycleConfigurationV2", "aws:s3:BucketObjectLockConfigurationV2"]) {
    assert.equal(awsIconFor(type), "/icons/aws/s3.svg", type);
  }
  assert.equal(awsIconFor("aws:cloudwatch:EventRule"), "/icons/aws/eventbridge-rule.svg");
  assert.equal(awsIconFor("aws:apigatewayv2:Authorizer", "jwt"), "/icons/aws/api-gateway-jwt.svg");
  assert.equal(awsIconFor("aws:apigatewayv2:Authorizer"), "/icons/aws/api-gateway.svg");
  const shortened = {
    "aws:s3:BucketObject": "s3-object", "aws:s3:BucketObjectV2": "s3-object",
    "aws:s3:BucketServerSideEncryptionConfiguration": "s3-bucket-encryption",
    "aws:s3:BucketVersioning": "s3-bucket-versioning",
    "aws:cognito:UserPoolDomain": "cognito-user-pool-domain",
    "aws:lambda:Permission": "lambda-permission",
    "aws:acm:Certificate": "acm", "aws:apigatewayv2:Api": "api-gateway",
    "aws:cognito:UserPool": "cognito", "aws:dynamodb:Table": "dynamodb",
    "aws:iam:Role": "iam-role", "aws:iam/policy:Policy":"iam-policy", "aws:iam/rolePolicy:RolePolicy":"iam-policy",
    "aws:iam:UserPolicy":"iam-policy", "aws:iam:GroupPolicy":"iam-policy", "aws:iam:RolePolicyAttachment":"iam", "aws:acm:CertificateValidation": "acm-validation", "aws:kms:Key": "kms", "aws:lambda:Function": "lambda",
    "aws:route53:Record": "route53", "aws:secretsmanager:Secret": "secretsmanager",
    "aws:ses:EmailIdentity": "ses", "aws:cloudwatch:LogGroup": "cloudwatch",
    "aws:cloudwatch:EventTarget": "eventbridge-target"
  };
  for (const [type, icon] of Object.entries(shortened)) {
    assert.equal(awsIconFor(type), `/icons/aws/${icon}.svg`, type);
  }
});

test("keeps custom, other-provider, and malformed types on the neutral fallback", () => {
  for (const type of ["", "pulumi:pulumi:Stack", "random:index/randomInteger:RandomInteger",
    "cloudflare:index/zone:Zone", "apexfission:email-verification:TestHost",
    "aws:unknown/resource:Resource", "aws:constructor/resource:Resource",
    "aws:s3/../../../secret:Bucket", "aws:s3/stateBucket/extra"]) {
    assert.equal(awsIconFor(type), "", type);
  }
});
