package customdomain

import (
	"fmt"
	"strings"

	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/route53"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

type dnsZone struct {
	ID   string `pulumi:"id"`
	Name string `pulumi:"name"`
}

func dnsName(name string) string { return strings.ToLower(strings.TrimSuffix(name, ".")) }

// The deployment base may be any subdomain of the provider's public DNS zone.
// Compare label boundaries, so notexample.com cannot match example.com.
func zoneContains(zone, base string) bool {
	zone, base = dnsName(zone), dnsName(base)
	return zone != "" && (base == zone || strings.HasSuffix(base, "."+zone))
}

func closestZone(base string, zones []dnsZone) (string, error) {
	matches := map[string]bool{}
	closest, selectedID := "", ""
	for _, zone := range zones {
		name := dnsName(zone.Name)
		if zone.ID == "" || !zoneContains(name, base) {
			continue
		}
		if len(name) > len(closest) {
			closest = name
			matches = map[string]bool{}
		}
		if name == closest {
			matches[zone.ID] = true
			selectedID = zone.ID
		}
	}
	if len(matches) == 0 {
		return "", fmt.Errorf("no accessible public DNS zone contains %s; check the provider credentials' access to its parent zone or supply that zone's ID", base)
	}
	if len(matches) > 1 {
		return "", fmt.Errorf("multiple public DNS zones named %s contain %s; supply the intended zone ID", closest, base)
	}
	return selectedID, nil
}

// ResolveZone returns the public zone that will hold the deployment records.
func ResolveZone(ctx *pulumi.Context, d Settings) (string, error) {
	if d.Provider == "cloudflare" {
		return cloudflareZone(ctx, d)
	}
	if d.ZoneID != "" {
		zone, err := route53.LookupZone(ctx, &route53.LookupZoneArgs{ZoneId: &d.ZoneID})
		if err != nil {
			return "", fmt.Errorf("read selected Route 53 zone: %w", err)
		}
		if (zone.PrivateZone != nil && *zone.PrivateZone) || !zoneContains(zone.Name, d.Base) {
			return "", fmt.Errorf("selected Route 53 zone must be public and contain %s", d.Base)
		}
		return zone.ZoneId, nil
	}
	// Listing IDs avoids interpreting a lookup error as 'no zone'. Authentication
	// and authorization failures must stop preview, rather than fall back silently.
	all, err := route53.GetZones(ctx)
	if err != nil {
		return "", fmt.Errorf("list Route 53 zones: %w", err)
	}
	zones := make([]dnsZone, 0, len(all.Ids))
	for _, id := range all.Ids {
		zone, err := route53.LookupZone(ctx, &route53.LookupZoneArgs{ZoneId: &id})
		if err != nil {
			return "", fmt.Errorf("read Route 53 zone: %w", err)
		}
		if zone.PrivateZone == nil || !*zone.PrivateZone {
			zones = append(zones, dnsZone{ID: zone.ZoneId, Name: zone.Name})
		}
	}
	return closestZone(d.Base, zones)
}

func cloudflareZone(ctx *pulumi.Context, d Settings) (string, error) {
	if d.ZoneID != "" {
		var zone dnsZone
		if err := ctx.Invoke("cloudflare:index/getZone:getZone", map[string]any{"zoneId": d.ZoneID}, &zone, pulumi.Version(cloudflareVersion)); err != nil {
			return "", fmt.Errorf("read selected Cloudflare zone: %w", err)
		}
		if zone.ID != d.ZoneID || !zoneContains(zone.Name, d.Base) {
			return "", fmt.Errorf("selected Cloudflare zone does not contain %s", d.Base)
		}
		return zone.ID, nil
	}
	// Query exact names from most specific to least specific. For
	// demo.test.example.com, try it, test.example.com, then example.com.
	for candidate := dnsName(d.Base); strings.Contains(candidate, "."); _, candidate, _ = strings.Cut(candidate, ".") {
		var result struct {
			Results []dnsZone `pulumi:"results"`
		}
		if err := ctx.Invoke("cloudflare:index/getZones:getZones", map[string]any{"name": candidate}, &result, pulumi.Version(cloudflareVersion)); err != nil {
			return "", fmt.Errorf("look up Cloudflare zone %s: %w", candidate, err)
		}
		matches := []dnsZone{}
		for _, zone := range result.Results {
			if dnsName(zone.Name) == candidate {
				matches = append(matches, zone)
			}
		}
		if len(matches) > 0 {
			return closestZone(d.Base, matches)
		}
	}
	return closestZone(d.Base, nil)
}
