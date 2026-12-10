package stack

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

type zoneFixture struct {
	id, name string
	private  bool
}
type zoneCloud struct {
	mockCloud
	zones []zoneFixture
	calls []string
	fail  bool
}

func (m *zoneCloud) Call(a pulumi.MockCallArgs) (resource.PropertyMap, error) {
	m.calls = append(m.calls, a.Token)
	if m.fail {
		return nil, errors.New("access denied by fixture")
	}
	switch a.Token {
	case "cloudflare:index/getZones:getZones":
		name := a.Args["name"].StringValue()
		m.calls[len(m.calls)-1] += " " + name
		zones := []any{}
		for _, z := range m.zones {
			if dnsName(z.name) == name {
				zones = append(zones, map[string]any{"id": z.id, "name": z.name})
			}
		}
		return resource.NewPropertyMapFromMap(map[string]any{"results": zones}), nil
	case "cloudflare:index/getZone:getZone":
		for _, z := range m.zones {
			if z.id == a.Args["zoneId"].StringValue() {
				return resource.NewPropertyMapFromMap(map[string]any{"id": z.id, "name": z.name}), nil
			}
		}
		return nil, errors.New("zone not found")
	case "aws:route53/getZones:getZones":
		ids := []string{}
		for _, z := range m.zones {
			ids = append(ids, z.id)
		}
		return resource.NewPropertyMapFromMap(map[string]any{"ids": ids}), nil
	case "aws:route53/getZone:getZone":
		for _, z := range m.zones {
			if z.id == a.Args["zoneId"].StringValue() {
				return resource.NewPropertyMapFromMap(map[string]any{"zoneId": z.id, "name": z.name, "privateZone": z.private}), nil
			}
		}
		return nil, errors.New("zone not found")
	}
	return nil, fmt.Errorf("unexpected call %s", a.Token)
}
func newZoneCloud(zones ...zoneFixture) *zoneCloud {
	return &zoneCloud{mockCloud: mockCloud{resources: map[string]pulumi.MockResourceArgs{}}, zones: zones}
}
func resolveFixture(t *testing.T, provider, base, id string, m *zoneCloud) (string, error) {
	t.Helper()
	var got string
	err := pulumi.RunErr(func(ctx *pulumi.Context) error {
		var err error
		got, err = resolveDNSZone(ctx, domainSettings{Provider: provider, Base: base, ZoneID: id})
		return err
	}, pulumi.WithMocks("fixture", "dev", m))
	return got, err
}

func TestSubdomainUsesParentZoneWithoutChangingStackHostname(t *testing.T) {
	const base = "demo.test.apexfission.com"
	for _, provider := range []string{"cloudflare", "route53"} {
		id := "0123456789abcdef0123456789abcdef"
		if provider == "route53" {
			id = "ZPARENT"
		}
		for _, explicit := range []bool{false, true} {
			for _, index := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/explicit=%t/index=%t", provider, explicit, index), func(t *testing.T) {
					m := newZoneCloud(zoneFixture{id, "apexfission.com.", false})
					host := "env-dev-fox-8bc9f7858027." + base
					if index {
						host = "index-fox-8bc9f7858027." + base
					}
					cfg := map[string]string{"deploymentDomain": base, "deploymentHostname": host}
					if explicit {
						cfg["deploymentDNSZoneID"] = id
					}
					if err := runFixture(t, index, provider, m, cfg); err != nil {
						t.Fatal(err)
					}
					for _, name := range []string{"certificateDNS", "domainDNS"} {
						r := m.resources[name]
						if r.Inputs["zoneId"].StringValue() != id {
							t.Fatal("wrong zone", name)
						}
					}
					if m.resources["domainDNS"].Inputs["name"].StringValue() != host || m.resources["domainCertificate"].Inputs["domainName"].StringValue() != host {
						t.Fatal("base subdomain was lost")
					}
					if provider == "cloudflare" && !explicit {
						want := []string{"cloudflare:index/getZones:getZones demo.test.apexfission.com", "cloudflare:index/getZones:getZones test.apexfission.com", "cloudflare:index/getZones:getZones apexfission.com"}
						if !reflect.DeepEqual(m.calls, want) {
							t.Fatalf("lookups %v", m.calls)
						}
					}
				})
			}
		}
	}
}

func TestZoneSelectionIsSpecificAndRejectsUnsafeFallbacks(t *testing.T) {
	for _, provider := range []string{"cloudflare", "route53"} {
		t.Run(provider, func(t *testing.T) {
			zones := []zoneFixture{{"parent", "example.com", false}, {"child", "test.example.com", false}}
			m := newZoneCloud(zones...)
			got, err := resolveFixture(t, provider, "demo.test.example.com", "", m)
			if err != nil || got != "child" {
				t.Fatalf("closest = %s, %v", got, err)
			}
			m = newZoneCloud(zones...)
			got, err = resolveFixture(t, provider, "demo.test.example.com", "parent", m)
			if err != nil || got != "parent" || len(m.calls) != 1 {
				t.Fatalf("explicit parent = %s, %v (%v)", got, err, m.calls)
			}
			for _, base := range []string{"notexample.com", "example.com.attacker.test", "other.test"} {
				if _, err := resolveFixture(t, provider, base, "parent", newZoneCloud(zones...)); err == nil {
					t.Fatal("unrelated explicit zone accepted", base)
				}
			}
			duplicate := newZoneCloud(zoneFixture{"first", "test.example.com", false}, zoneFixture{"second", "test.example.com", false}, zoneFixture{"parent", "example.com", false})
			if _, err := resolveFixture(t, provider, "demo.test.example.com", "", duplicate); err == nil || !strings.Contains(err.Error(), "multiple") {
				t.Fatalf("ambiguous zone: %v", err)
			}
			got, err = resolveFixture(t, provider, "demo.test.example.com", "second", duplicate)
			if err != nil || got != "second" {
				t.Fatalf("explicit ambiguity resolution: %s, %v", got, err)
			}
			denied := newZoneCloud(zones...)
			denied.fail = true
			if _, err := resolveFixture(t, provider, "demo.test.example.com", "", denied); err == nil || !strings.Contains(err.Error(), "access denied") || len(denied.calls) != 1 {
				t.Fatalf("provider error swallowed: %v (%v)", err, denied.calls)
			}
			if _, err := resolveFixture(t, provider, "demo.test.example.com", "", newZoneCloud()); err == nil || !strings.Contains(err.Error(), "no accessible public DNS zone") {
				t.Fatalf("missing zone: %v", err)
			}
		})
	}
	m := newZoneCloud(zoneFixture{"private", "demo.test.example.com", true}, zoneFixture{"public", "example.com", false})
	got, err := resolveFixture(t, "route53", "demo.test.example.com", "", m)
	if err != nil || got != "public" {
		t.Fatalf("private zone selected: %s, %v", got, err)
	}
	if _, err := resolveFixture(t, "route53", "demo.test.example.com", "private", m); err == nil {
		t.Fatal("explicit private zone accepted")
	}
}

func TestZoneNamesRespectDNSLabelBoundariesAndNormalization(t *testing.T) {
	for _, tc := range []struct {
		zone, base string
		want       bool
	}{
		{"EXAMPLE.COM.", "demo.Test.Example.COM.", true}, {"example.com", "example.com", true},
		{"example.com", "notexample.com", false}, {"example.com", "example.com.attacker.test", false},
		{"test.example.com", "example.com", false}, {"", "example.com", false},
	} {
		if got := zoneContains(tc.zone, tc.base); got != tc.want {
			t.Fatalf("zoneContains(%q,%q)=%t", tc.zone, tc.base, got)
		}
	}
}
