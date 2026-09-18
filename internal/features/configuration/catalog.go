package configuration

import (
	"regexp"
	"strings"
)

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
	"failed-log-max-lines":       {"harness", "integer", "Maximum log lines retained per failed job.", true},
	"failed-annotation-limit":    {"harness", "integer", "Maximum annotations retained per failed or cancelled job; a full page requires review.", true},
	"runs-per-repo":              {"harness", "integer", "Recent workflow runs collected for each repository.", true},
	"workflow-runs-per-workflow": {"harness", "integer", "Recent runs collected for each workflow.", true},
	"repository-concurrency":     {"harness", "integer", "Repositories collected concurrently.", true},
	"tokenator-repository":       {"tokenator", "string", "Repository containing the Snapcrafters inventory.", true},
	"tokenator-path":             {"tokenator", "string", "Inventory path within the Tokenator repository.", true},
}

var profileSetting = regexp.MustCompile(`^agent-profile-[1-9][0-9]*-(model|cpus|memory|pids|timeout)$`)

var profileDefinitions = map[string]definition{
	"model":   {section: "agent", valueType: "string", description: "Model used by future agent runs.", editable: true},
	"cpus":    {section: "agent", valueType: "string", description: "CPU limit for future runs; fractional values such as 0.5 are supported.", editable: true},
	"memory":  {section: "agent", valueType: "string", description: "Memory limit for future runs, for example 8g or 512m (minimum 6m).", editable: true},
	"pids":    {section: "agent", valueType: "integer", description: "Maximum processes in each future agent container.", editable: true},
	"timeout": {section: "agent", valueType: "duration", description: "Maximum runtime for future agent attempts.", editable: true},
}

func describe(key string) definition {
	if parts := profileSetting.FindStringSubmatch(key); parts != nil {
		return profileDefinitions[parts[1]]
	}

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

	description := "Deployment-managed service path or access policy; changing it requires a coordinated deployment."
	if section == "agent" {
		description = "Deployment-managed profile identity or isolation setting; not changed by runtime tuning."
	}

	return definition{section: section, valueType: valueType, description: description}
}

func label(key string) string {
	words := strings.Fields(strings.NewReplacer("-", " ", "_", " ").Replace(key))
	for index := range words {
		if words[index] == "cpus" {
			words[index] = "CPUs"

			continue
		}

		if words[index] == "pids" {
			words[index] = "PIDs"

			continue
		}

		words[index] = strings.ToUpper(words[index][:1]) + words[index][1:]
	}

	return strings.Join(words, " ")
}
