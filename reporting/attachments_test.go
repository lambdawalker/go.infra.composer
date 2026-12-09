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
