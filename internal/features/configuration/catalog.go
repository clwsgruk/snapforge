package configuration

import "strings"

type definition struct {
	section     string
	valueType   string
	description string
	editable    bool
}

var editable = map[string]definition{
	"scheduler-enabled":          {"harness", "boolean", "Run repository discovery on the configured schedule.", true},
	"maintenance-schedule":       {"harness", "string", "Cron schedule used for automatic repository discovery.", true},
	"write-actions":              {"harness", "boolean", "Allow approved workflows to make external GitHub changes.", true},
	"notification-user":          {"harness", "string", "GitHub user used for participation-aware notifications.", true},
	"validation-timeout":         {"harness", "duration", "Maximum validation runtime in nanoseconds.", true},
	"failed-log-max-lines":       {"harness", "integer", "Maximum failed log lines retained per observation.", true},
	"failed-annotation-limit":    {"harness", "integer", "Maximum failed annotations retained per observation.", true},
	"runs-per-repo":              {"harness", "integer", "Recent workflow runs collected for each repository.", true},
	"workflow-runs-per-workflow": {"harness", "integer", "Recent runs collected for each workflow.", true},
	"repository-concurrency":     {"harness", "integer", "Repositories collected concurrently.", true},
	"tokenator-repository":       {"tokenator", "string", "Repository containing the Snapcrafters inventory.", true},
	"tokenator-path":             {"tokenator", "string", "Inventory path within the Tokenator repository.", true},
}

func describe(key string) definition {
	if value, ok := editable[key]; ok {
		return value
	}
	section := "harness"
	if strings.HasPrefix(key, "agent-profile-") || strings.HasPrefix(key, "runner-") {
		section = "agent"
	}
	if strings.HasPrefix(key, "tokenator-") {
		section = "tokenator"
	}
	valueType := "string"
	if strings.HasSuffix(key, "enabled") || key == "guardrails-enabled" {
		valueType = "boolean"
	}
	return definition{section: section, valueType: valueType, description: "Managed by the deployment and locked in the dashboard."}
}

func label(key string) string {
	words := strings.Fields(strings.NewReplacer("-", " ", "_", " ").Replace(key))
	for index := range words {
		if words[index] == "cpus" {
			words[index] = "CPUs"
			continue
		}
		words[index] = strings.ToUpper(words[index][:1]) + words[index][1:]
	}
	return strings.Join(words, " ")
}
