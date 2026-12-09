package pulumicli

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/lambdawalker/go.infra.composer/reporting"
)

func TestResolveConfiguredLoggingFromStateAndPlan(t *testing.T) {
	state := `{"deployment":{"resources":[
		{"urn":"run","type":"aws:lambda/function:Function","dependencies":["execution-role","runtime","unrelated"],
		 "inputs":{"role":"role-arn","loggingConfig":{"logGroup":"runtime-physical","logFormat":"Text"}}},
		{"urn":"stage","type":"aws:apigatewayv2/stage:Stage",
		 "outputs":{"accessLogSettings":{"destinationArn":"api-log-arn","format":"private-format-marker"}}},
		{"urn":"execution-role","type":"aws:iam/role:Role","outputs":{"arn":"role-arn"}},
		{"urn":"runtime","type":"aws:cloudwatch/logGroup:LogGroup","id":"runtime-physical"},
		{"urn":"access","type":"aws:cloudwatch/logGroup:LogGroup","id":"access-physical","outputs":{"arn":"api-log-arn"}},
		{"urn":"unrelated","type":"aws:cloudwatch/logGroup:LogGroup","id":"unrelated-physical"}
	]}}`
	// Plan metadata can be the only record of a computed log group name.
	plan := `{"resourcePlans":{
		"run":{"goal":{"type":"aws:lambda/function:Function","custom":true,
			"propertyDependencies":{"loggingConfig":["runtime"],"environment":["unrelated"]}}},
		"stage":{"goal":{"type":"aws:apigatewayv2/stage:Stage","custom":true,
			"propertyDependencies":{"accessLogSettings":["access"]}}},
		"runtime":{"goal":{"type":"aws:cloudwatch/logGroup:LogGroup","custom":true}},
		"access":{"goal":{"type":"aws:cloudwatch/logGroup:LogGroup","custom":true}},
		"unrelated":{"goal":{"type":"aws:cloudwatch/logGroup:LogGroup","custom":true}}
	}}`
	check := func(as []reporting.Artifact, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		got := reporting.ResolveAttachments(as, nil)
		want := map[string]string{"access": "stage", "runtime": "run"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("attachments = %v, want %v", got, want)
		}
		for _, a := range as {
			if a.Key == "run" && a.Parent != "" {
				t.Fatalf("Lambda incorrectly placed under execution role: %v", a.Parent)
			}
		}
		body, err := json.Marshal(as)
		if err != nil || strings.Contains(string(body), "private-format-marker") || strings.Contains(string(body), "api-log-arn") {
			t.Fatalf("unexpected serialized inventory: %s (%v)", body, err)
		}
	}
	check(ReadState(strings.NewReader(state), time.Now()))
	check(ApplyPlanDependencies(nil, strings.NewReader(plan)))
}
