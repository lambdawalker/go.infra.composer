package wizardweb

import "testing"

func TestArtifactConsoleURL(t *testing.T) {
	const logs = "aws:cloudwatch/logGroup:LogGroup"
	got := artifactConsoleURL("us-east-2", logs, "/aws/lambda/publish-123")
	if want := "https://us-east-2.console.aws.amazon.com/cloudwatch/home?region=us-east-2#logsV2:log-groups/log-group/$252Faws$252Flambda$252Fpublish-123"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	for _, tc := range [][3]string{{"us-east-2", logs, ""}, {"", logs, "abc"}, {"us-east-2", "pulumi:pulumi:Stack", "abc"}} {
		if got := artifactConsoleURL(tc[0], tc[1], tc[2]); got != "" {
			t.Errorf("unexpected link %q for %v", got, tc)
		}
	}
}
