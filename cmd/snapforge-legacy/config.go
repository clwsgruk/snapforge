package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/agent"
	"github.com/clwsgruk/snapforge/internal/state"
	"github.com/spf13/viper"
)

var (
	errEmptyStateDir            = errors.New("parse config: state-dir must not be empty")
	errEmptyListenAddress       = errors.New("parse config: listen and health-url must not be empty")
	errEmptyTokenatorSource     = errors.New("parse config: Tokenator repository and path must not be empty")
	errGuardrailsDisabled       = errors.New("parse config: guardrails-enabled must remain true")
	errEmptyMaintenanceSettings = errors.New("parse config: maintenance-schedule and notification-user must not be empty")
	errEmptyDashboardTrust      = errors.New("parse config: dashboard identity header and trusted proxies must not be empty")
	errEmptyRunnerSettings      = errors.New("parse config: runner socket and root must not be empty")
	errInvalidValidationTimeout = errors.New("parse config: validation timeout must be positive")
	errNonPositiveSetting       = errors.New("parse config: setting must be positive")
)

const (
	defaultStateDir   = "/var/lib/snapforge"
	defaultCodexModel = "gpt-6.2-sol"
)

type settings struct {
	StateDir                string          `mapstructure:"state-dir"`
	Listen                  string          `mapstructure:"listen"`
	SchedulerEnabled        bool            `mapstructure:"scheduler-enabled"`
	MaintenanceSchedule     string          `mapstructure:"maintenance-schedule"`
	WriteActions            bool            `mapstructure:"write-actions"`
	NotificationUser        string          `mapstructure:"notification-user"`
	DashboardApprover       string          `mapstructure:"dashboard-approver"`
	DashboardIdentityHeader string          `mapstructure:"dashboard-identity-header"`
	DashboardTrustedProxies []string        `mapstructure:"dashboard-trusted-proxies"`
	RunnerSocket            string          `mapstructure:"runner-socket"`
	RunnerRoot              string          `mapstructure:"runner-root"`
	AgentProfiles           []agent.Profile `mapstructure:"agent-profiles"`
	ValidationTimeout       time.Duration   `mapstructure:"validation-timeout"`
	GuardrailsEnabled       bool            `mapstructure:"guardrails-enabled"`
	HealthURL               string          `mapstructure:"health-url"`
	TokenatorRepository     string          `mapstructure:"tokenator-repository"`
	TokenatorPath           string          `mapstructure:"tokenator-path"`
	FailedLogLines          int             `mapstructure:"failed-log-max-lines"`
	FailedAnnotationLimit   int             `mapstructure:"failed-annotation-limit"`
	RunsPerRepository       int             `mapstructure:"runs-per-repo"`
	WorkflowRunsPerWorkflow int             `mapstructure:"workflow-runs-per-workflow"`
	RepositoryConcurrency   int             `mapstructure:"repository-concurrency"`

	DashboardDecisionCapability string `mapstructure:"dashboard-decision-capability"`
}

type configLoader struct {
	viper *viper.Viper
}

func newConfigLoader() *configLoader {
	v := viper.New()
	v.SetConfigName("snapforge")
	v.SetConfigType("yaml")
	v.AddConfigPath("/etc/snapforge")
	v.AddConfigPath(".")
	v.SetEnvPrefix("SNAPFORGE")
	v.SetEnvKeyReplacer(strings.NewReplacer("-", "_"))
	v.AutomaticEnv()

	defaults := map[string]any{
		"state-dir": defaultStateDir, "listen": ":8080", "scheduler-enabled": true,
		"maintenance-schedule": "0 0 * * * *", "write-actions": false, "notification-user": "jnsgruk",
		"dashboard-decision-capability": "", "dashboard-approver": "", "dashboard-identity-header": "Tailscale-User-Login",
		"dashboard-trusted-proxies": []string{"127.0.0.1/32", "::1/128"},
		"runner-socket":             "runner.sock", "runner-root": "runner", "agent-profiles": []agent.Profile{},
		"validation-timeout": 2 * time.Hour, "guardrails-enabled": true,
		"health-url":           "http://127.0.0.1:8080/api/v1/health",
		"tokenator-repository": "snapcrafters/tokenator", "tokenator-path": "tokenator.yaml",
		"failed-log-max-lines": 80, "failed-annotation-limit": 20, "runs-per-repo": 50,
		"workflow-runs-per-workflow": 5, "repository-concurrency": 4,
	}
	for key, value := range defaults {
		v.SetDefault(key, value)
	}

	return &configLoader{viper: v}
}

func (l *configLoader) load(path string) (settings, error) {
	if path != "" {
		l.viper.SetConfigFile(path)
	}

	readInConfigErr := l.viper.ReadInConfig()
	if readInConfigErr != nil {
		var missing viper.ConfigFileNotFoundError
		if path != "" || !errors.As(readInConfigErr, &missing) {
			return settings{}, fmt.Errorf("load config: %w", readInConfigErr)
		}
	}

	var result settings

	unmarshalExactErr := l.viper.UnmarshalExact(&result)
	if unmarshalExactErr != nil {
		return settings{}, fmt.Errorf("parse config: %w", unmarshalExactErr)
	}

	for index := range result.AgentProfiles {
		environment := make(map[string]string, len(result.AgentProfiles[index].Environment))
		for key, value := range result.AgentProfiles[index].Environment {
			environment[strings.ToUpper(key)] = value
		}

		if result.AgentProfiles[index].Name == "codex" {
			if _, exists := environment["CODEX_MODEL"]; !exists {
				environment["CODEX_MODEL"] = defaultCodexModel
			}
		}

		result.AgentProfiles[index].Environment = environment
	}

	return result, validateSettings(result)
}

func (l *configLoader) prepareState(current settings, root string, persist bool) (settings, error) {
	current.StateDir = root

	validateSettingsErr := validateSettings(current)
	if validateSettingsErr != nil {
		return settings{}, validateSettingsErr
	}

	if !persist {
		return current, nil
	}

	store, err := state.New(root)
	if err != nil {
		return settings{}, fmt.Errorf("open configuration database: %w", err)
	}

	defer func() { _ = store.Close() }() // The configuration write completes before return.

	saveConfigurationErr := store.SaveConfiguration(context.Background(), current.configuration())
	if saveConfigurationErr != nil {
		return settings{}, saveConfigurationErr
	}

	return current, nil
}

func (s settings) configuration() map[string]any {
	values := map[string]any{
		"state-dir": s.StateDir, "listen": s.Listen, "scheduler-enabled": s.SchedulerEnabled,
		"maintenance-schedule": s.MaintenanceSchedule, "write-actions": s.WriteActions,
		"notification-user": s.NotificationUser, "dashboard-approver": s.DashboardApprover,
		"dashboard-identity-header": s.DashboardIdentityHeader, "dashboard-decision-capability": s.DashboardDecisionCapability,
		"dashboard-trusted-proxies": s.DashboardTrustedProxies, "health-url": s.HealthURL,
		"runner-socket": s.RunnerSocket, "runner-root": s.RunnerRoot, "validation-timeout": s.ValidationTimeout,
		"guardrails-enabled": s.GuardrailsEnabled, "tokenator-repository": s.TokenatorRepository,
		"tokenator-path": s.TokenatorPath, "failed-log-max-lines": s.FailedLogLines,
		"failed-annotation-limit": s.FailedAnnotationLimit, "runs-per-repo": s.RunsPerRepository,
		"workflow-runs-per-workflow": s.WorkflowRunsPerWorkflow, "repository-concurrency": s.RepositoryConcurrency,
	}

	values["agent-profile-count"] = len(s.AgentProfiles)
	for index, profile := range s.AgentProfiles {
		prefix := fmt.Sprintf("agent-profile-%d", index+1)

		capabilities := make([]string, 0, len(profile.Capabilities))
		for _, capability := range profile.Capabilities {
			capabilities = append(capabilities, string(capability))
		}

		values[prefix+"-name"] = profile.Name
		values[prefix+"-image"] = profile.Image
		values[prefix+"-command"] = strings.Join(profile.Command, " ")
		values[prefix+"-capabilities"] = strings.Join(capabilities, ", ")
		values[prefix+"-network"] = profile.Network
		values[prefix+"-cpus"] = profile.CPUs
		values[prefix+"-memory"] = profile.Memory
		values[prefix+"-pids"] = profile.PIDs
		values[prefix+"-timeout"] = profile.Timeout

		values[prefix+"-read-only-auth-mounts"] = len(profile.Credentials)
		if model := profile.Environment["CODEX_MODEL"]; model != "" {
			values[prefix+"-model"] = model
		}
	}

	return values
}

func (s settings) withConfiguration(values map[string]any) (settings, error) {
	boolean := func(key string) bool {
		value, _ := values[key].(bool)

		return value
	}
	text := func(key string) string {
		value, _ := values[key].(string)

		return value
	}
	integer64 := func(key string) int64 {
		switch value := values[key].(type) {
		case int:
			return int64(value)
		case int64:
			return value
		case time.Duration:
			return int64(value)
		case float64:
			return int64(value)
		default:
			return 0
		}
	}
	s.SchedulerEnabled = boolean("scheduler-enabled")
	s.MaintenanceSchedule = text("maintenance-schedule")
	s.WriteActions = boolean("write-actions")
	s.NotificationUser = text("notification-user")
	s.TokenatorRepository = text("tokenator-repository")
	s.TokenatorPath = text("tokenator-path")
	s.FailedLogLines = int(integer64("failed-log-max-lines"))
	s.FailedAnnotationLimit = int(integer64("failed-annotation-limit"))
	s.RunsPerRepository = int(integer64("runs-per-repo"))
	s.WorkflowRunsPerWorkflow = int(integer64("workflow-runs-per-workflow"))
	s.RepositoryConcurrency = int(integer64("repository-concurrency"))
	s.ValidationTimeout = time.Duration(integer64("validation-timeout"))

	s.AgentProfiles = append([]agent.Profile(nil), s.AgentProfiles...)
	for index, profile := range s.AgentProfiles {
		prefix := fmt.Sprintf("agent-profile-%d", index+1)
		options := profile.Options()
		options.CPUs, options.Memory = text(prefix+"-cpus"), text(prefix+"-memory")

		options.PIDs, options.Timeout = int(integer64(prefix+"-pids")), time.Duration(integer64(prefix+"-timeout"))
		if _, exists := values[prefix+"-model"]; exists {
			model := text(prefix + "-model")
			options.Model = &model
		}

		updated, err := options.Apply(profile)
		if err != nil {
			return settings{}, fmt.Errorf("%s: %w", prefix, err)
		}

		s.AgentProfiles[index] = updated
	}

	return s, validateSettings(s)
}

func validateSettings(value settings) error {
	if value.StateDir == "" {
		return errEmptyStateDir
	}

	if value.Listen == "" || value.HealthURL == "" {
		return errEmptyListenAddress
	}

	if value.TokenatorRepository == "" || value.TokenatorPath == "" {
		return errEmptyTokenatorSource
	}

	if !value.GuardrailsEnabled {
		return errGuardrailsDisabled
	}

	if strings.TrimSpace(value.MaintenanceSchedule) == "" || strings.TrimSpace(value.NotificationUser) == "" {
		return errEmptyMaintenanceSettings
	}

	if value.DashboardIdentityHeader == "" || len(value.DashboardTrustedProxies) == 0 {
		return errEmptyDashboardTrust
	}

	if value.RunnerSocket == "" || value.RunnerRoot == "" {
		return errEmptyRunnerSettings
	}

	if value.ValidationTimeout <= 0 {
		return errInvalidValidationTimeout
	}

	for _, item := range []namedInt{
		{name: "failed-log-max-lines", value: value.FailedLogLines},
		{name: "failed-annotation-limit", value: value.FailedAnnotationLimit},
		{name: "runs-per-repo", value: value.RunsPerRepository},
		{name: "workflow-runs-per-workflow", value: value.WorkflowRunsPerWorkflow},
		{name: "repository-concurrency", value: value.RepositoryConcurrency},
	} {
		if item.value <= 0 {
			return fmt.Errorf("%w: %s", errNonPositiveSetting, item.name)
		}
	}

	return nil
}
