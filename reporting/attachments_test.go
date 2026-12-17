package reporting

import (
	"reflect"
	"testing"
)

func TestAttachmentsPreserveOwnershipAndExcludeOrdinaryDependencies(t *testing.T) {
	items := []Artifact{
		{Key: "host", Component: true}, {Key: "other", Component: true},
		{Key: "role", Name: "role", Type: "aws:iam/role:Role", Parent: "host"},
		{Key: "fn", Name: "function", Type: "aws:lambda/function:Function", Parent: "host", Dependencies: []string{"role", "table"}},
		{Key: "table", Type: "aws:dynamodb/table:Table", Parent: "other"},
		{Key: "perm", Type: "aws:lambda/permission:Permission", Parent: "host", Dependencies: []string{"fn", "table"}},
		{Key: "policy", Name: "legacy-policy", Type: "aws:iam/rolePolicy:RolePolicy", Parent: "host"},
		{Key: "cross", Type: "aws:lambda/permission:Permission", Parent: "other", Dependencies: []string{"fn"}},
		{Key: "foreign", Type: "custom:lambda:Permission", Parent: "host", Dependencies: []string{"fn"}},
	}
	got := ResolveAttachments(items, map[string]string{"legacy-policy": "role"})
	if !reflect.DeepEqual(got, map[string]string{"perm": "fn", "policy": "role"}) || items[4].Parent != "other" {
		t.Fatal(got)
	}
}

func TestInvokePermissionSharesPulumiScopeWithFunctionGroupedUnderRole(t *testing.T) {
	const prefix = "urn:pulumi:shared::greeting-discovery::"
	const functionType = "aws:lambda/function:Function"
	const permissionType = "aws:lambda/permission:Permission"
	const roleType = "aws:iam/role:Role"
	role := Artifact{Key: prefix + roleType + "::beginRole", Type: roleType}
	function := Artifact{
		Key: prefix + functionType + "::begin", Type: functionType, Name: "begin",
		Parent: role.Key, Dependencies: []string{role.Key},
	}
	permission := Artifact{Key: prefix + permissionType + "::beginPermission", Type: permissionType, Name: "beginPermission"}
	want := map[string]string{permission.Key: function.Key}

	// A state export can infer the role as the function's display parent.
	// Both URNs still identify resources at the root of the same stack.
	for _, recorded := range []bool{true, false} {
		var hints map[string]string
		if recorded {
			permission.Dependencies = []string{function.Key}
		} else {
			permission.Dependencies = nil
			hints = map[string]string{permission.Name: function.Name}
		}
		items := []Artifact{role, function, permission}
		if got := ResolveAttachments(items, hints); !reflect.DeepEqual(got, want) {
			t.Errorf("recorded dependency %t: attachments = %v, want %v", recorded, got, want)
		}
		if items[1].Parent != role.Key || items[2].Parent != "" {
			t.Fatal("attachment resolution changed the underlying hierarchy")
		}
	}
}

func TestDedicatedAttachmentsRespectSharedResourcesAndPulumiScope(t *testing.T) {
	const stack = "urn:pulumi:index::project::"
	const fn = "aws:lambda/function:Function"
	const role = "aws:iam/role:Role"
	const log = "aws:cloudwatch/logGroup:LogGroup"
	const stage = "aws:apigatewayv2/stage:Stage"
	const exclusive = stack + log + "::runtime"
	const shared = stack + log + "::shared"
	const executionRole = stack + role + "::executionRole"
	const lambda = stack + fn + "::list"
	items := []Artifact{
		{Key: lambda, Name: "list", Type: fn, Parent: executionRole, LogDestination: exclusive},
		{Key: executionRole, Name: "executionRole", Type: role},
		{Key: exclusive, Name: "runtime", Type: log},
		{Key: shared, Name: "shared", Type: log},
		{Key: stack + stage + "::public", Name: "public", Type: stage, LogDestination: shared},
		{Key: stack + fn + "::writer", Name: "writer", Type: fn, LogDestination: shared},
		{Key: stack + log + "::unrelated", Type: log},
		{Key: stack + fn + "::reader", Type: fn, Dependencies: []string{stack + log + "::unrelated"}},
		{Key: "policy", Type: "aws:iam/rolePolicy:RolePolicy", Dependencies: []string{executionRole, exclusive}},
		{Key: stack + "aws:acm/certificate:Certificate::certificate", Name: "certificate", Type: "aws:acm/certificate:Certificate"},
		{Key: stack + "aws:route53/record:Record::validation", Name: "validation", Type: "aws:route53/record:Record"},
		{Key: "urn:pulumi:other::project::" + log + "::foreign", Name: "foreign", Type: log},
	}
	hints := map[string]string{
		"executionRole": "list", "shared": "public", "foreign": "list", "validation": "certificate",
	}
	want := map[string]string{
		executionRole: lambda, exclusive: lambda, "policy": executionRole,
		items[10].Key: items[9].Key,
	}
	items = Normalize(Report{Artifacts: items}).Artifacts
	for _, a := range items {
		if a.Key == lambda && (a.Parent != "" || !reflect.DeepEqual(a.Dependencies, []string{executionRole})) {
			t.Fatalf("legacy Lambda lost its role dependency: %#v", a)
		}
	}
	if got := ResolveAttachments(items, hints); !reflect.DeepEqual(got, want) {
		t.Fatalf("attachments = %v, want %v", got, want)
	}
	items = append(items, Artifact{Key: "second-client", Type: fn, Dependencies: []string{executionRole, exclusive}})
	got := ResolveAttachments(items, hints)
	if got[executionRole] != "" || got[exclusive] != "" {
		t.Fatalf("attached a resource with another potential user: %v", got)
	}
}

func TestS3ObjectsUseOnlyOneBucketInTheirComponent(t *testing.T) {
	const object = "aws:s3/bucketObjectv2:BucketObjectv2"
	items := []Artifact{
		{Key: "app", Component: true}, {Key: "other", Component: true},
		{Key: "web", Parent: "app", Type: "aws:s3/bucketV2:BucketV2"},
		{Key: "data", Parent: "app", Type: "aws:s3/bucket:Bucket"},
		{Key: "policy", Parent: "app", Type: "aws:s3/bucketPolicy:BucketPolicy", Dependencies: []string{"web"}},
		{Key: "page", Parent: "app", Type: object, Dependencies: []string{"policy", "web", "web"}},
		{Key: "old", Parent: "app", Type: "aws:s3/bucketObject:BucketObject", Dependencies: []string{"data"}},
		{Key: "nested", Parent: "web", Type: object},
		{Key: "ambiguous", Parent: "app", Type: object, Dependencies: []string{"web", "data"}},
		{Key: "unrelated", Parent: "other", Type: object, Dependencies: []string{"web"}},
		{Key: "unknown", Parent: "app", Type: object},
		{Key: "component", Parent: "app", Type: object, Component: true, Dependencies: []string{"web"}},
		{Key: "foreign", Parent: "app", Type: "example:s3:BucketObject", Dependencies: []string{"web"}},
	}
	want := map[string]string{"page": "web", "old": "data", "nested": "web"}
	if got := ResolveAttachments(items, nil); !reflect.DeepEqual(got, want) {
		t.Fatalf("S3 attachments = %v, want %v", got, want)
	}
	if items[5].Parent != "app" || items[6].Parent != "app" {
		t.Fatal("changed the Pulumi parent")
	}
}
