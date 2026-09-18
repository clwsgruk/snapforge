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
	"scheduler-enabled": {
		section:     "harness",
		valueType:   "boolean",
		description: "Run repository discovery on the configured schedule.",
		editable:    true,
	},
	"maintenance-schedule": {
		section:     "harness",
		valueType:   "string",
		description: "Cron schedule used for automatic repository discovery.",
		editable:    true,
	},
	"write-actions": {
		section:     "harness",
		valueType:   "boolean",
		description: "Allow approved workflows to make external GitHub changes.",
		editable:    true,
	},
	"notification-user": {
		section:     "harness",
		valueType:   "string",
		description: "GitHub user used for participation-aware notifications.",
		editable:    true,
	},
	"validation-timeout": {
		section:     "harness",
		valueType:   "duration",
		description: "Maximum validation runtime in nanoseconds.",
		editable:    true,
	},
	"failed-log-max-lines": {
		section:     "harness",
		valueType:   "integer",
		description: "Maximum log lines retained per failed job.",
		editable:    true,
	},
	"failed-annotation-limit": {
		section:     "harness",
		valueType:   "integer",
		description: "Maximum annotations retained per failed or cancelled job; a full page requires review.",
		editable:    true,
	},
	"runs-per-repo": {
		section:     "harness",
		valueType:   "integer",
		description: "Recent workflow runs collected for each repository.",
		editable:    true,
	},
	"workflow-runs-per-workflow": {
		section:     "harness",
		valueType:   "integer",
		description: "Recent runs collected for each workflow.",
		editable:    true,
	},
	"repository-concurrency": {
		section:     "harness",
		valueType:   "integer",
		description: "Repositories collected concurrently.",
		editable:    true,
	},
	"tokenator-repository": {
		section:     "tokenator",
		valueType:   "string",
		description: "Repository containing the Snapcrafters inventory.",
		editable:    true,
	},
	"tokenator-path": {
		section:     "tokenator",
		valueType:   "string",
		description: "Inventory path within the Tokenator repository.",
		editable:    true,
	},
}

var profileSetting = regexp.MustCompile(`^agent-profile-[1-9][0-9]*-(model|cpus|memory|pids|timeout)$`)

var profileDefinitions = map[string]definition{
	"model": {
		section:     "agent",
		valueType:   "string",
		description: "Model used by future agent runs.",
		editable:    true,
	},
	"cpus": {
		section:     "agent",
		valueType:   "string",
		description: "CPU limit for future runs; fractional values such as 0.5 are supported.",
		editable:    true,
	},
	"memory": {
		section:     "agent",
		valueType:   "string",
		description: "Memory limit for future runs, for example 8g or 512m (minimum 6m).",
		editable:    true,
	},
	"pids": {
		section:     "agent",
		valueType:   "integer",
		description: "Maximum processes in each future agent container.",
		editable:    true,
	},
	"timeout": {
		section:     "agent",
		valueType:   "duration",
		description: "Maximum runtime for future agent attempts.",
		editable:    true,
	},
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

	return definition{
		section:     section,
		valueType:   valueType,
		description: description,
	}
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
