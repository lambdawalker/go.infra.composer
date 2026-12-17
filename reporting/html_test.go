package reporting

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestHTMLBrowserLayoutAndEscapedMetadata(t *testing.T) {
	r := Report{Scope: Scope{Application: "attestra", Repository: "lambdawalker/go.attestra.aws"}, Artifacts: []Artifact{
		{Key: "bucket", Name: "Evidence", Owner: "go.feature", Feature: "capture", Type: "aws:s3/bucket:Bucket", Priority: 20, Observation: Observation{Status: Present}},
		{Key: "object", Name: `<img src=x onerror=alert(1)>`, Parent: "bucket", Owner: "go.feature", Feature: "capture", Type: "aws:s3/bucketObject:BucketObject", Observation: Observation{Status: Unknown}},
	}}
	var out bytes.Buffer
	if err := WriteHTML(&out, r); err != nil {
		t.Fatal(err)
	}
	html := out.String()
	for _, want := range []string{`aria-label="Deployment overview"`, `Application / Feature`, `github.com/lambdawalker/go.feature`, `class="owner-short">go.feature`, `class="owner-full"><strong>Owner</strong>`, `status-present`, `status-unknown`, `#icon-database`, `#icon-file`, `value="priority"`, `value="owner"`, `value="type"`, `Subartifacts · 1`} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Count(html, `<td>capture</td>`) != 1 {
		t.Fatal("duplicate feature rows")
	}
	if strings.Contains(html, `<img src=x`) || strings.Contains(html, `<details open`) || strings.Contains(html, `<script src=`) {
		t.Fatal("unsafe or non-self-contained output")
	}
	if !strings.Contains(html, `data-name="&lt;img`) {
		t.Fatal("attribute not escaped")
	}
}
func TestOwnerRepositoryAndIcons(t *testing.T) {
	for _, c := range []struct{ owner, repo, want string }{
		{"go.feature", "org/app", "github.com/org/go.feature"},
		{"different/feature", "org/app", "github.com/different/feature"},
		{"github.com/org/feature", "org/app", "github.com/org/feature"},
		{"go.feature", "", "go.feature"},
		{"", "org/app", "Not specified"},
	} {
		if got := ownerRepository(c.owner, c.repo); got != c.want {
			t.Errorf("%q: %q", c.owner, got)
		}
	}
	for _, c := range []struct{ typ, icon string }{{"aws:lambda/function:Function", "function"}, {"cloudflare:dnsRecord", "globe"}, {"aws:iam/rolePolicy:RolePolicy", "shield"}, {"unknown", "box"}} {
		if got := artifactIcon(Artifact{Type: c.typ}); got != c.icon {
			t.Errorf("%s: %s", c.typ, got)
		}
	}
}

func TestHTMLFilterControlsAndHostileMetadata(t *testing.T) {
	hostile := `"><img src=x onerror="alert(1)"></script><script>alert(1)</script>`
	started := time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC)
	finished := started.Add(time.Minute)
	r := Report{Metadata: Metadata{StartedAt: started, FinishedAt: finished}, Artifacts: []Artifact{{
		Key: hostile, Name: hostile, Owner: hostile, Type: hostile, Feature: hostile,
		Observation: Observation{Status: Present, ObservedAt: finished},
	}}}
	var out bytes.Buffer
	if err := WriteHTML(&out, r); err != nil {
		t.Fatal(err)
	}
	html := out.String()
	for _, id := range []string{"search", "filter-status", "filter-owner", "filter-type", "filter-feature", "reset"} {
		if !strings.Contains(html, `id="`+id+`"`) {
			t.Errorf("missing control %s", id)
		}
	}
	for _, want := range []string{`for="search"`, `for="filter-status"`, `for="filter-owner"`, `for="filter-type"`, `for="filter-feature"`, `id="result-count"`, `aria-live="polite"`, `id="filter-empty"`, `No artifacts match these filters`, `matching parents include all descendants`, `2026-11-03T10:00:00Z`, `2026-11-03T10:01:00Z`, `<dt>Observed</dt>`} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %s", want)
		}
	}
	for _, field := range []string{"key", "name", "owner", "type", "feature"} {
		if !strings.Contains(html, `data-`+field+`="&#34;&gt;&lt;img`) {
			t.Errorf("unescaped %s metadata", field)
		}
	}
	// The shared renderer contains HTTP loading code used by the live wizard.
	// The snapshot adapter parses bundled bytes and the document CSP blocks remote connections.
	if !strings.Contains(html, "connect-src data: blob:") {
		t.Fatal("missing offline content policy")
	}
	for _, unsafe := range []string{`<img src=x`, `<script>alert`, `innerHTML`, `<script src=`, `<link `} {
		if strings.Contains(html, unsafe) {
			t.Errorf("unsafe or external content %s", unsafe)
		}
	}
}

func TestSnapshotContainsOnlyInventoryArtworkFamilies(t *testing.T) {
	assets, err := snapshotArtwork([]Artifact{
		{Component: true},
		{Type: "aws:apigatewayv2/route:Route"},
		{Type: "aws:cloudfront/distribution:Distribution"},
		{Type: "aws:cloudfront/originAccessControl:OriginAccessControl"},
		{Type: "aws:cloudfront/responseHeadersPolicy:ResponseHeadersPolicy"},
		{Type: "aws:cloudwatch/eventRule:EventRule"},
		{Type: "aws:cognito/userPoolDomain:UserPoolDomain"},
		{Type: "aws:s3/bucketV2:BucketV2"},
		{Type: "aws:s3/bucketPublicAccessBlock:BucketPublicAccessBlock"},
		{Type: "aws:s3/bucketServerSideEncryptionConfigurationV2:BucketServerSideEncryptionConfigurationV2"},
		{Type: "aws:s3/bucketVersioningV2:BucketVersioningV2"},
		{Type: "aws:s3/bucketPolicy:BucketPolicy"},
		{Type: "aws:s3/bucketObjectv2:BucketObjectv2"},
		{Type: "aws:secretsmanager/secretVersion:SecretVersion"},
		{Type: "cloudflare:index/dnsRecord:DnsRecord"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"pulumi/component", "aws/api-gateway-route", "aws/eventbridge-rule", "aws/secret-version", "cloudflare/dns",
		"aws/cloudfront-distribution", "aws/cloudfront-origin-access-control", "aws/cloudfront-response-headers-policy",
		"aws/cognito-user-pool-domain", "aws/s3", "aws/s3-public-access-block", "aws/s3-bucket-encryption",
		"aws/s3-bucket-versioning", "aws/s3-bucket-policy", "aws/s3-object",
	} {
		if assets["/models/"+name+".glb"] == "" || assets["/icons/"+name+".svg"] == "" {
			t.Errorf("missing embedded artwork for %s", name)
		}
	}
	if assets["/models/aws/lambda.glb"] != "" {
		t.Error("embedded unrelated service model")
	}
}

func TestHTMLInventoryAndTopologyIncludeServiceAttachments(t *testing.T) {
	r := Report{Artifacts: []Artifact{
		{Key: "app", Component: true},
		{Key: "fn", Name: "worker", Parent: "app", Type: "aws:lambda/function:Function"},
		{Key: "p1", Parent: "app", Type: "aws:lambda/permission:Permission", Dependencies: []string{"fn"}},
		{Key: "p2", Name: "legacy", Parent: "app", Type: "aws:lambda/permission:Permission"},
	}}
	var out bytes.Buffer
	if err := WriteHTMLWithAttachmentHints(&out, r, map[string]string{"legacy": "worker"}); err != nil {
		t.Fatal(err)
	}
	html := out.String()
	if !strings.Contains(html, `<script id="attachments" type="application/json">{"p1":"fn","p2":"fn"}</script>`) {
		t.Fatal("missing recorded or project-declared host in offline topology")
	}
	_, afterFunction, found := strings.Cut(html, `data-key="fn">`)
	if !found {
		t.Fatal("missing Lambda in offline inventory")
	}
	beforeClose, _, _ := strings.Cut(afterFunction, `data-key="p2">`)
	for _, want := range []string{`Subartifacts · 2`, `data-dependencies="[&#34;fn&#34;]" data-parent="app"`, `data-key="p1">`} {
		if !strings.Contains(beforeClose, want) {
			t.Errorf("missing attachment hierarchy or original relationship %s", want)
		}
	}
}
