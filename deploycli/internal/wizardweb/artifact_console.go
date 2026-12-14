package wizardweb

import (
	"net/url"
	"regexp"
	"strings"
)

var consoleRegion = regexp.MustCompile(`^[a-z]{2}-[a-z]+(?:-[a-z]+)*-[0-9]+$`)

func artifactConsoleURL(region, kind, id string) string {
	if !consoleRegion.MatchString(region) || id == "" || strings.TrimSpace(id) != id || strings.ContainsAny(id, "<>\r\n") {
		return ""
	}
	domain := "console.aws.amazon.com"
	if strings.HasPrefix(region, "cn-") {
		domain = "console.amazonaws.cn"
	}
	if strings.HasPrefix(region, "us-gov-") {
		domain = "console.amazonaws-us-gov.com"
	}
	base := "https://" + region + "." + domain + "/"
	query := "?region=" + region
	name := url.QueryEscape(id)
	switch kind {
	case "aws:cloudwatch/logGroup:LogGroup":
		return base + "cloudwatch/home" + query + "#logsV2:log-groups/log-group/" + strings.ReplaceAll(url.QueryEscape(name), "%", "$")
	case "aws:lambda/function:Function":
		return base + "lambda/home" + query + "#/functions/" + name
	case "aws:dynamodb/table:Table":
		return base + "dynamodbv2/home" + query + "#table?name=" + name
	case "aws:iam/role:Role":
		return base + "iam/home" + query + "#/roles/details/" + name
	case "aws:s3/bucket:Bucket", "aws:s3/bucketV2:BucketV2":
		return base + "s3/buckets/" + name + query
	case "aws:apigatewayv2/api:Api":
		return base + "apigateway/main/api-detail" + query + "&api=" + name
	case "aws:acm/certificate:Certificate":
		_, cert, ok := strings.Cut(id, ":certificate/")
		if ok && cert != "" {
			return base + "acm/home" + query + "#/certificates/" + url.QueryEscape(cert)
		}
	}
	return ""
}
