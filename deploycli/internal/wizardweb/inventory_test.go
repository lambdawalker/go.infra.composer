package wizardweb

import (
	"testing"

	"github.com/lambdawalker/go.infra.composer/reporting"
)

func TestBucketFileInventoryKeepsPulumiIdentityAndCheckResult(t *testing.T) {
	s := newSession("test", func() {})
	s.Inventory(reporting.Report{Artifacts: []reporting.Artifact{
		{Key: "site", Component: true},
		{Key: "web", Type: "aws:s3/bucketV2:BucketV2", Parent: "site"},
		{Key: "file", Name: "index.html", Type: "aws:s3/bucketObjectv2:BucketObjectv2",
			Parent: "site", Dependencies: []string{"web"}, PlannedAction: "update",
			Observation: reporting.Observation{Status: reporting.Unknown, Reason: reporting.CheckFailed}},
	}})
	items := s.snapshot().Inventory.Artifacts
	if len(items) != 3 {
		t.Fatalf("unexpected artifact count: %d", len(items))
	}
	file := items[2]
	if file.Attachment != "web" || file.Parent != "site" || file.Name != "index.html" ||
		file.Key != "file" || file.Action != "update" || !file.CheckFailed || items[1].CheckFailed {
		t.Fatalf("lost relationship or check evidence: %+v", items)
	}
}
