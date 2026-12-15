package main

import (
	"maps"
	"strings"
	"testing"
)

func TestStateMetadata(t *testing.T) {
	tags := map[string]string{"Owner": "operator"}
	if !mergeStateTags(tags, "demo", "qa") {
		t.Fatal("initial metadata unchanged")
	}
	if tags["Name"] != "demo-qa" || tags["Project"] != "demo" || tags["Environment"] != "qa" || tags["Owner"] != "operator" {
		t.Fatal(tags)
	}
	if mergeStateTags(tags, "demo", "qa") {
		t.Fatal("unchanged metadata triggers write")
	}
	if !mergeStateTags(tags, "demo", "dev") || tags["Name"] != "demo-dev" {
		t.Fatal("environment change missing")
	}
}

func TestManagedBucketDomainCorrection(t *testing.T) {
	const owner = "github.com/team/verifier"
	for _, env := range []string{"shared", "dev"} {
		t.Run(env, func(t *testing.T) {
			tags := map[string]string{"CostCenter": "keep"}
			apply := func(domain string) (bool, error) { return reconcileStateTags(tags, "ibis", env, owner, domain) }
			if changed, err := apply("demo.email-verification.example.com"); !changed || err != nil {
				t.Fatal(changed, err)
			}
			expected := maps.Clone(tags)
			expected["ic:domain"] = "demo.apexfission.com"
			if changed, err := apply(expected["ic:domain"]); !changed || err != nil || !maps.Equal(tags, expected) {
				t.Fatal(tags, err)
			}
			for _, domain := range []string{expected["ic:domain"], ""} {
				if changed, err := apply(domain); changed || err != nil || !maps.Equal(tags, expected) {
					t.Fatal(tags, err)
				}
			}
			for _, key := range []string{"ic:owner", "ic:environment", "Project", "Environment", "ManagedBy", "Component"} {
				for _, missing := range []bool{false, true} {
					tags = maps.Clone(expected)
					if missing {
						delete(tags, key)
					} else {
						tags[key] = "foreign"
					}
					original := maps.Clone(tags)
					if changed, err := apply("new.apexfission.com"); changed || err == nil || !strings.Contains(err.Error(), key) || !maps.Equal(tags, original) {
						t.Fatalf("unsafe domain change for %s: %v %v", key, tags, err)
					}
				}
			}
		})
	}
}
