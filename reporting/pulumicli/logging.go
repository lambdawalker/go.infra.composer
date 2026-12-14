package pulumicli

import "encoding/json"

const cloudWatchLogGroup = "aws:cloudwatch/logGroup:LogGroup"

func loggingProperty(typ string) (property, field string) {
	switch typ {
	case "aws:lambda/function:Function":
		return "loggingConfig", "logGroup"
	case "aws:apigatewayv2/stage:Stage":
		return "accessLogSettings", "destinationArn"
	}
	return "", ""
}

func hasLoggingProperty(s resource) bool {
	property, _ := loggingProperty(s.Type)
	_, input := s.Inputs[property]
	_, output := s.Outputs[property]
	return property != "" && (input || output)
}

// Logging destinations resolve only to managed log group URNs. The log group
// name and ARN used for lookup stay inside the state/preview reader.
func loggingDestination(s resource, ids map[string][]resource, groups map[string]bool) string {
	if s.Custom != nil && !*s.Custom {
		return ""
	}
	property, field := loggingProperty(s.Type)
	if property == "" {
		return ""
	}
	// Inputs describe the desired destination in preview. Recorded outputs
	// can supply provider defaults when the destination was not set directly.
	for _, values := range []map[string]json.RawMessage{s.Inputs, s.Outputs} {
		var config map[string]json.RawMessage
		if json.Unmarshal(values[property], &config) != nil {
			continue
		}
		if identity := plain(config, field); identity != "" {
			var candidates []string
			for _, match := range ids[identity] {
				candidates = append(candidates, match.URN)
			}
			return uniqueLogGroup(candidates, groups)
		}
	}
	return uniqueLogGroup(s.PropertyDependencies[property], groups)
}

func uniqueLogGroup(keys []string, groups map[string]bool) string {
	var target string
	for _, key := range keys {
		if !groups[key] {
			continue
		}
		if target != "" && target != key {
			return ""
		}
		target = key
	}
	return target
}
