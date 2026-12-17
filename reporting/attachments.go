package reporting

import "strings"

// Only structural AWS relationships belong in the hierarchy. A function that
// uses a table, role or signing key is still their peer in the component.
var attachmentHosts = map[string]string{
	"s3:bucketobject":              "s3:bucket",
	"s3:bucketobjectv2":            "s3:bucket",
	"lambda:permission":            "lambda:function",
	"iam:rolepolicy":               "iam:role",
	"iam:rolepolicyattachment":     "iam:role",
	"apigatewayv2:stage":           "apigatewayv2:api",
	"apigatewayv2:authorizer":      "apigatewayv2:api",
	"apigatewayv2:integration":     "apigatewayv2:api",
	"apigatewayv2:route":           "apigatewayv2:api",
	"apigatewayv2:apimapping":      "apigatewayv2:domainname",
	"cognito:userpoolclient":       "cognito:userpool",
	"cloudwatch:eventtarget":       "cloudwatch:eventrule",
	"secretsmanager:secretversion": "secretsmanager:secret",
	"acm:certificatevalidation":    "acm:certificate",
	"kms:alias":                    "kms:key",
}

func awsKind(typ string) string {
	parts := strings.Split(strings.ToLower(typ), ":")
	if len(parts) != 3 || parts[0] != "aws" {
		return ""
	}
	service, _, _ := strings.Cut(parts[1], "/")
	if service == "s3" && parts[2] == "bucketv2" {
		return "s3:bucket"
	}
	return service + ":" + parts[2]
}

func declaredParent(a Artifact) string {
	// Pulumi qualifies a nested URN with its parent's type. A root resource
	// can have a display parent inferred from AWS state, such as a Lambda's
	// execution role. That relationship does not change its Pulumi scope.
	parts := strings.SplitN(a.Key, "::", 4)
	if len(parts) == 4 && strings.HasPrefix(parts[0], "urn:pulumi:") && parts[2] == a.Type {
		return ""
	}
	return a.Parent
}

func samePulumiScope(a, b Artifact) bool {
	if declaredParent(a) != declaredParent(b) {
		return false
	}
	aParts, bParts := strings.SplitN(a.Key, "::", 4), strings.SplitN(b.Key, "::", 4)
	if len(aParts) == 4 && len(bParts) == 4 &&
		strings.HasPrefix(aParts[0], "urn:pulumi:") && strings.HasPrefix(bParts[0], "urn:pulumi:") {
		return aParts[0] == bParts[0] && aParts[1] == bParts[1]
	}
	return true
}

func logWriter(a Artifact) bool {
	return !a.Component && (awsKind(a.Type) == "lambda:function" || awsKind(a.Type) == "apigatewayv2:stage")
}

func dnsRecord(a Artifact) bool {
	return awsKind(a.Type) == "route53:record" ||
		strings.EqualFold(a.Type, "cloudflare:index/dnsRecord:DnsRecord") ||
		strings.EqualFold(a.Type, "cloudflare:index:DnsRecord")
}

// ResolveAttachments preserves the recorded Pulumi parent and derives a presentation edge
// from typed dependencies, configured log destinations, or explicit project hints.
func ResolveAttachments(items []Artifact, hints map[string]string) map[string]string {
	byKey := make(map[string]Artifact, len(items))
	byName := make(map[string][]string)
	for _, a := range items {
		byKey[a.Key] = a
		byName[a.Name] = append(byName[a.Name], a.Key)
	}
	resolved := make(map[string]string)
	for _, a := range items {
		hostType, ok := attachmentHosts[awsKind(a.Type)]
		if !ok || a.Component {
			continue
		}
		scope := declaredParent(a)
		parent, hasParent := byKey[a.Parent]
		if hasParent && !parent.Component {
			if awsKind(parent.Type) == hostType {
				resolved[a.Key] = parent.Key
				continue
			}
			if scope != "" {
				continue
			}
		}
		hosts := make(map[string]bool)
		for _, key := range a.Dependencies {
			if host, ok := byKey[key]; ok && !host.Component && awsKind(host.Type) == hostType {
				hosts[key] = true
			}
		}
		if hint := hints[a.Name]; len(hosts) == 0 && hint != "" {
			for _, key := range byName[hint] {
				host := byKey[key]
				if !host.Component && awsKind(host.Type) == hostType && samePulumiScope(a, host) {
					hosts[key] = true
				}
			}
		}
		if len(hosts) == 1 {
			for key := range hosts {
				if samePulumiScope(a, byKey[key]) {
					resolved[a.Key] = key
				}
			}
		}
	}
	resolveDedicatedAttachments(items, byKey, byName, hints, resolved)
	return resolved
}

// Logs and execution roles are referenced by the resources they support.
// IAM policy references to a log group do not make the policy a log writer.
func resolveDedicatedAttachments(items []Artifact, byKey map[string]Artifact, byName map[string][]string, hints, resolved map[string]string) {
	logWriters := make(map[string][]string)
	logConsumers := make(map[string][]string)
	roleConsumers := make(map[string][]string)
	for _, a := range items {
		if a.Component {
			continue
		}
		writer := logWriter(a)
		if writer && a.LogDestination != "" {
			logWriters[a.LogDestination] = append(logWriters[a.LogDestination], a.Key)
		}
		kind := awsKind(a.Type)
		for _, key := range a.Dependencies {
			switch awsKind(byKey[key].Type) {
			case "cloudwatch:loggroup":
				if writer && a.LogDestination == "" {
					logConsumers[key] = append(logConsumers[key], a.Key)
				}
			case "iam:role":
				if attachmentHosts[kind] != "iam:role" {
					roleConsumers[key] = append(roleConsumers[key], a.Key)
				}
			}
		}
	}
	for _, a := range items {
		if a.Component {
			continue
		}
		if parent := byKey[declaredParent(a)]; parent.Key != "" && !parent.Component {
			continue // Keep explicitly nested custom resources in their declared parent.
		}
		var host Artifact
		switch awsKind(a.Type) {
		case "cloudwatch:loggroup":
			writers := logWriters[a.Key]
			switch len(writers) {
			case 0:
				host = hintedHost(a, byKey, byName, hints, logWriter)
				if host.LogDestination != "" && host.LogDestination != a.Key {
					continue
				}
			case 1:
				host = byKey[writers[0]]
			default:
				continue
			}
			if usedElsewhere(logConsumers[a.Key], host.Key) {
				continue
			}
		case "iam:role":
			host = hintedHost(a, byKey, byName, hints, func(a Artifact) bool { return awsKind(a.Type) == "lambda:function" })
			if usedElsewhere(roleConsumers[a.Key], host.Key) {
				continue
			}
		default:
			if !dnsRecord(a) {
				continue
			}
			// DNS records may be shared or reused. Only the project can declare
			// that a particular record belongs in this certificate/domain group.
			host = hintedHost(a, byKey, byName, hints, func(a Artifact) bool {
				kind := awsKind(a.Type)
				return kind == "acm:certificate" || kind == "apigatewayv2:domainname"
			})
		}
		if host.Key != "" && samePulumiScope(a, host) {
			resolved[a.Key] = host.Key
		}
	}
}

func hintedHost(a Artifact, byKey map[string]Artifact, byName map[string][]string, hints map[string]string, supports func(Artifact) bool) Artifact {
	var host Artifact
	hint := hints[a.Name]
	if hint == "" {
		return host
	}
	for _, key := range byName[hint] {
		candidate := byKey[key]
		if !candidate.Component && supports(candidate) && samePulumiScope(a, candidate) {
			if host.Key != "" {
				return Artifact{}
			}
			host = candidate
		}
	}
	return host
}

func usedElsewhere(consumers []string, owner string) bool {
	for _, consumer := range consumers {
		if consumer != owner {
			return true
		}
	}
	return false
}
