package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"sort"
	"strings"
)

func tagManagedStateBucket(ctx context.Context, bucket, account, project, environment, owner string) error {
	cmd := exec.CommandContext(ctx, "aws", "s3api", "get-bucket-tagging", "--bucket", bucket, "--expected-bucket-owner", account, "--output", "json")
	b, e := cmd.CombinedOutput()
	var existing struct{ TagSet []struct{ Key, Value string } }
	if e != nil && !strings.Contains(string(b), "(NoSuchTagSet)") {
		return fmt.Errorf("cannot inspect state bucket tags: %w", e)
	}
	if e == nil && json.Unmarshal(b, &existing) != nil {
		return fmt.Errorf("invalid state bucket tags")
	}
	tags := map[string]string{}
	for _, t := range existing.TagSet {
		tags[t.Key] = t.Value
	}
	changed, err := reconcileStateTags(tags, project, environment, owner, domainFrom(ctx).Domain)
	if err != nil {
		return err
	}
	if !changed {
		return nil
	}

	payload := struct{ TagSet []map[string]string }{TagSet: []map[string]string{}}
	keys := make([]string, 0, len(tags))
	for k := range tags {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		payload.TagSet = append(payload.TagSet, map[string]string{"Key": k, "Value": tags[k]})
	}
	encoded, _ := json.Marshal(payload)
	return command(ctx, "", "aws", "s3api", "put-bucket-tagging", "--bucket", bucket, "--expected-bucket-owner", account, "--tagging", string(encoded))
}

func mergeStateTags(tags map[string]string, project, environment string) bool {
	identity := project + "-" + environment
	changed := false
	for k, v := range map[string]string{"Name": identity, "Project": project, "Environment": environment, "ManagedBy": "infra-composer", "Component": "deployment-state", "Description": identity + ": Pulumi deployment state"} {
		if tags[k] != v {
			tags[k] = v
			changed = true
		}
	}
	return changed
}

// Both callers verify the bootstrap receipt against the bucket, account and
// region. Check the original tags before merging defaults so missing evidence
// cannot be manufactured during a domain change.
func reconcileStateTags(tags map[string]string, project, environment, owner, domain string) (bool, error) {
	previous, tagged := tags["ic:domain"]
	changingDomain := tagged && domain != "" && previous != domain
	for _, identity := range [][2]string{
		{"ic:owner", owner}, {"ic:environment", "shared"}, {"Project", project},
		{"Environment", environment}, {"ManagedBy", "infra-composer"}, {"Component", "deployment-state"},
	} {
		key, want := identity[0], identity[1]
		old, ok := tags[key]
		if ok && old != want {
			return false, fmt.Errorf("conflicting state bucket ownership tag %s", key)
		}
		if changingDomain && (!ok || want == "") {
			return false, fmt.Errorf("cannot update state bucket domain without a matching %s tag", key)
		}
	}
	changed := mergeStateTags(tags, project, environment)
	for key, value := range map[string]string{"ic:owner": owner, "ic:environment": "shared", "ic:domain": domain} {
		if value != "" && tags[key] != value {
			tags[key] = value
			changed = true
		}
	}
	return changed, nil
}
