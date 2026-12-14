package main

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestDiscoveryStackPreflight(t *testing.T) {
	index := discoveryStackSpec{PulumiProject: "email-verification-discovery", Stack: "shared"}
	for _, tt := range []struct {
		stacks string
		ok     bool
	}{
		{`[{"name":"shared"}]`, true},
		{`[{"name":"org/email-verification-discovery/shared"}]`, true},
		{`[{"name":"org/another-project/shared2"}]`, false},
		{`[]`, false},
		{`{"name":"shared"}`, false},
	} {
		err := requireDiscoveryStack([]byte(tt.stacks), index)
		if (err == nil) != tt.ok {
			t.Fatalf("stack listing %s returned %v", tt.stacks, err)
		}
	}
}

func TestStackTeardownUnprotectsManagedResourcesBeforeDestroy(t *testing.T) {
	const prefix = "urn:pulumi:test-dev::email-verification-testhost::"
	const table = prefix + "aws:dynamodb/table:Table::transactions"
	const key = prefix + "aws:kms/key:Key::signing"
	plan, err := readStackTeardown([]byte(`{"deployment":{"resources":[
		{"urn":"`+table+`","type":"aws:dynamodb/table:Table","protect":true},
		{"urn":"`+key+`","type":"aws:kms/key:Key","protect":true},
		{"urn":"`+prefix+`aws:dynamodb/table:Table::shared","type":"aws:dynamodb/table:Table","protect":true,"external":true},
		{"urn":"`+prefix+`cloudflare:index/dnsRecord:DnsRecord::hostname","type":"cloudflare:index/dnsRecord:DnsRecord"}
	]}}`), "email-verification-testhost", "test-dev")
	if err != nil || !plan.cloudflare {
		t.Fatalf("plan=%+v, err=%v", plan, err)
	}
	var got [][]string
	run := func(args ...string) error {
		got = append(got, args)
		return nil
	}
	var steps []string
	ctx := context.WithValue(t.Context(), teardownProgressKey{}, func(_ float64, step string) { steps = append(steps, step) })
	if err := plan.destroy(ctx, "test-dev", run); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(steps, []string{"Cleared protection on 1 of 2 resources", "Cleared protection on 2 of 2 resources", "Destroying Pulumi resources"}) {
		t.Fatalf("unexpected teardown milestones: %v", steps)
	}
	want := [][]string{
		{"state", "unprotect", table, "--stack", "test-dev", "--yes", "--non-interactive"},
		{"state", "unprotect", key, "--stack", "test-dev", "--yes", "--non-interactive"},
		{"destroy", "--stack", "test-dev", "--yes", "--non-interactive"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("commands: %v, want %v", got, want)
	}
}

func TestStackTeardownFailsClosed(t *testing.T) {
	for _, state := range []string{
		`{}`,
		`{"deployment":{"pending_operations":[{}]}}`,
		`{"deployment":{"resources":[{"urn":"urn:pulumi:shared::another-project::aws:dynamodb/table:Table::table","type":"aws:dynamodb/table:Table"}]}}`,
	} {
		if _, err := readStackTeardown([]byte(state), "email-verification-discovery", "shared"); err == nil {
			t.Fatalf("accepted unsafe stack state: %s", state)
		}
	}
	plan, err := readStackTeardown([]byte(`{"deployment":{"resources":[
		{"urn":"urn:pulumi:shared::email-verification-discovery::aws:dynamodb/table:Table::registry","type":"aws:dynamodb/table:Table","protect":true}
	]}}`), "email-verification-discovery", "shared")
	if err != nil {
		t.Fatal(err)
	}
	preparationError := errors.New("failed to unprotect")
	if err := plan.destroy(t.Context(), "shared", func(args ...string) error {
		if args[0] != "state" {
			t.Fatalf("unexpected command after failed unprotect: %v", args)
		}
		return preparationError
	}); !errors.Is(err, preparationError) {
		t.Fatalf("destroy returned %v", err)
	}
}

func TestStackTeardownCanRetryAfterDestroy(t *testing.T) {
	plan, err := readStackTeardown([]byte(`{"deployment":{"pending_operations":[]}}`), "email-verification-discovery", "shared")
	if err != nil || plan.cloudflare || len(plan.protected) != 0 {
		t.Fatalf("empty stack plan=%+v, err=%v", plan, err)
	}
	calls := 0
	if err := plan.destroy(t.Context(), "shared", func(args ...string) error {
		calls++
		if args[0] != "destroy" {
			t.Fatalf("unexpected command for empty stack: %v", args)
		}
		return nil
	}); err != nil || calls != 1 {
		t.Fatalf("empty stack destroy calls=%d, err=%v", calls, err)
	}
}
