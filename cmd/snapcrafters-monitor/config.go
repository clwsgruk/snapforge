package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/clwsgruk/snapcrafters-monitor/internal/state"
	"github.com/spf13/viper"
)

const defaultStateDir = "/var/lib/snapcrafters-monitor"

type settings struct {
	StateDir                string        `mapstructure:"state-dir"`
	Listen                  string        `mapstructure:"listen"`
	SchedulerEnabled        bool          `mapstructure:"scheduler-enabled"`
	Interval                time.Duration `mapstructure:"interval"`
	WriteActions            bool          `mapstructure:"write-actions"`
	GuardrailsEnabled       bool          `mapstructure:"guardrails-enabled"`
	HealthURL               string        `mapstructure:"health-url"`
	TokenatorRepository     string        `mapstructure:"tokenator-repository"`
	TokenatorPath           string        `mapstructure:"tokenator-path"`
	Model                   string        `mapstructure:"model"`
	Agent                   string        `mapstructure:"agent"`
	AgentHome               string        `mapstructure:"agent-home"`
	Launcher                string        `mapstructure:"codex-launcher"`
	ClassifierTimeout       time.Duration `mapstructure:"classifier-timeout"`
	FailedLogLines          int           `mapstructure:"failed-log-max-lines"`
	FailedAnnotationLimit   int           `mapstructure:"failed-annotation-limit"`
	RunsPerRepository       int           `mapstructure:"runs-per-repo"`
	WorkflowRunsPerWorkflow int           `mapstructure:"workflow-runs-per-workflow"`
	RepositoryConcurrency   int           `mapstructure:"repository-concurrency"`
}

type configLoader struct {
	viper *viper.Viper
}

func newConfigLoader() *configLoader {
	v := viper.New()
	v.SetConfigName("snapcrafters-monitor")
	v.SetConfigType("yaml")
	v.AddConfigPath("/etc/snapcrafters-monitor")
	v.AddConfigPath(".")
	v.SetEnvPrefix("SNAPCRAFTERS_MONITOR")
	v.SetEnvKeyReplacer(strings.NewReplacer("-", "_"))
	v.AutomaticEnv()

	defaults := map[string]any{
		"state-dir":                  defaultStateDir,
		"listen":                     ":8080",
		"scheduler-enabled":          true,
		"interval":                   time.Hour,
		"write-actions":              false,
		"guardrails-enabled":         true,
		"health-url":                 "http://127.0.0.1:8080/api/v1/health",
		"tokenator-repository":       "snapcrafters/tokenator",
		"tokenator-path":             "tokenator.yaml",
		"model":                      "gpt-5.6-sol",
		"agent":                      "codex",
		"agent-home":                 "/home/jon",
		"codex-launcher":             "mise",
		"classifier-timeout":         10 * time.Minute,
		"failed-log-max-lines":       80,
		"failed-annotation-limit":    20,
		"runs-per-repo":              50,
		"workflow-runs-per-workflow": 5,
		"repository-concurrency":     4,
	}
	for key, value := range defaults {
		v.SetDefault(key, value)
	}

	exactEnvironment := map[string]string{
		"tokenator-repository": "SNAPCRAFTERS_TOKENATOR_REPO",
		"tokenator-path":       "SNAPCRAFTERS_TOKENATOR_PATH",
		"model":                "SNAPCRAFTERS_MONITOR_CODEX_MODEL",
		"agent-home":           "SNAPCRAFTERS_MONITOR_CODEX_HOME",
		"codex-launcher":       "SNAPCRAFTERS_MONITOR_CODEX_LAUNCHER",
	}
	for key, name := range exactEnvironment {
		_ = v.BindEnv(key, name) // Both names are non-empty compile-time configuration.
	}
	return &configLoader{viper: v}
}

func (l *configLoader) load(path string) (settings, error) {
	if path != "" {
		l.viper.SetConfigFile(path)
	}
	if err := l.viper.ReadInConfig(); err != nil {
		var missing viper.ConfigFileNotFoundError
		if path != "" || !errors.As(err, &missing) {
			return settings{}, fmt.Errorf("load config: %w", err)
		}
	}
	if _, modern := os.LookupEnv("SNAPCRAFTERS_MONITOR_CLASSIFIER_TIMEOUT"); !modern {
		if legacy, exists := os.LookupEnv("SNAPCRAFTERS_CLASSIFIER_TIMEOUT_SECONDS"); exists {
			seconds, err := strconv.Atoi(legacy)
			if err != nil || seconds <= 0 {
				return settings{}, errors.New("parse config: SNAPCRAFTERS_CLASSIFIER_TIMEOUT_SECONDS must be a positive integer")
			}
			l.viper.Set("classifier-timeout", time.Duration(seconds)*time.Second)
		}
	}
	var result settings
	if err := l.viper.UnmarshalExact(&result); err != nil {
		return settings{}, fmt.Errorf("parse config: %w", err)
	}
	return result, validateSettings(result)
}

func (l *configLoader) loadDatabase(current settings, root string, persist bool) (settings, error) {
	store, err := state.New(root)
	if err != nil {
		return settings{}, fmt.Errorf("open configuration database: %w", err)
	}
	defer func() { _ = store.Close() }() // Configuration reads and writes complete before return.
	stored, err := store.Configuration(context.Background())
	if err != nil {
		return settings{}, err
	}
	if len(stored) > 0 {
		persisted := viper.New()
		for key, raw := range stored {
			var value any
			if err := json.Unmarshal(raw, &value); err != nil {
				return settings{}, fmt.Errorf("decode stored configuration %s: %w", key, err)
			}
			persisted.Set(key, value)
		}
		databaseSettings := settings{GuardrailsEnabled: true}
		if err := persisted.UnmarshalExact(&databaseSettings); err != nil {
			return settings{}, fmt.Errorf("parse stored configuration: %w", err)
		}
		applyStoredSettings(&current, databaseSettings, l.viper)
	}
	current.StateDir = root
	if err := validateSettings(current); err != nil {
		return settings{}, err
	}
	if persist {
		if err := store.SaveConfiguration(context.Background(), current.configuration()); err != nil {
			return settings{}, err
		}
	}
	return current, nil
}

func (s settings) configuration() map[string]any {
	return map[string]any{
		"state-dir": s.StateDir, "listen": s.Listen, "scheduler-enabled": s.SchedulerEnabled,
		"interval": s.Interval, "write-actions": s.WriteActions, "health-url": s.HealthURL,
		"guardrails-enabled":   s.GuardrailsEnabled,
		"tokenator-repository": s.TokenatorRepository, "tokenator-path": s.TokenatorPath,
		"model": s.Model, "agent": s.Agent, "agent-home": s.AgentHome, "codex-launcher": s.Launcher,
		"classifier-timeout": s.ClassifierTimeout, "failed-log-max-lines": s.FailedLogLines,
		"failed-annotation-limit": s.FailedAnnotationLimit, "runs-per-repo": s.RunsPerRepository,
		"workflow-runs-per-workflow": s.WorkflowRunsPerWorkflow, "repository-concurrency": s.RepositoryConcurrency,
	}
}

func applyStoredSettings(current *settings, stored settings, source *viper.Viper) {
	if !configured(source, "listen") {
		current.Listen = stored.Listen
	}
	if !configured(source, "scheduler-enabled") {
		current.SchedulerEnabled = stored.SchedulerEnabled
	}
	if !configured(source, "interval") {
		current.Interval = stored.Interval
	}
	if !configured(source, "write-actions") {
		current.WriteActions = stored.WriteActions
	}
	if !configured(source, "guardrails-enabled") {
		current.GuardrailsEnabled = stored.GuardrailsEnabled
	}
	if !configured(source, "health-url") {
		current.HealthURL = stored.HealthURL
	}
	if !configured(source, "tokenator-repository") {
		current.TokenatorRepository = stored.TokenatorRepository
	}
	if !configured(source, "tokenator-path") {
		current.TokenatorPath = stored.TokenatorPath
	}
	if !configured(source, "model") {
		current.Model = stored.Model
	}
	if !configured(source, "agent") {
		current.Agent = stored.Agent
	}
	if !configured(source, "agent-home") {
		current.AgentHome = stored.AgentHome
	}
	if !configured(source, "codex-launcher") {
		current.Launcher = stored.Launcher
	}
	if !configured(source, "classifier-timeout") {
		current.ClassifierTimeout = stored.ClassifierTimeout
	}
	if !configured(source, "failed-log-max-lines") {
		current.FailedLogLines = stored.FailedLogLines
	}
	if !configured(source, "failed-annotation-limit") {
		current.FailedAnnotationLimit = stored.FailedAnnotationLimit
	}
	if !configured(source, "runs-per-repo") {
		current.RunsPerRepository = stored.RunsPerRepository
	}
	if !configured(source, "workflow-runs-per-workflow") {
		current.WorkflowRunsPerWorkflow = stored.WorkflowRunsPerWorkflow
	}
	if !configured(source, "repository-concurrency") {
		current.RepositoryConcurrency = stored.RepositoryConcurrency
	}
}

func configured(source *viper.Viper, key string) bool {
	if source.InConfig(key) {
		return true
	}
	names := []string{"SNAPCRAFTERS_MONITOR_" + strings.ToUpper(strings.ReplaceAll(key, "-", "_"))}
	aliases := map[string][]string{
		"tokenator-repository": {"SNAPCRAFTERS_TOKENATOR_REPO"}, "tokenator-path": {"SNAPCRAFTERS_TOKENATOR_PATH"},
		"model": {"SNAPCRAFTERS_MONITOR_CODEX_MODEL"}, "agent-home": {"SNAPCRAFTERS_MONITOR_CODEX_HOME"},
		"codex-launcher":     {"SNAPCRAFTERS_MONITOR_CODEX_LAUNCHER"},
		"classifier-timeout": {"SNAPCRAFTERS_CLASSIFIER_TIMEOUT_SECONDS"},
	}
	names = append(names, aliases[key]...)
	for _, name := range names {
		if _, exists := os.LookupEnv(name); exists {
			return true
		}
	}
	return false
}

func validateSettings(value settings) error {
	if value.StateDir == "" {
		return errors.New("parse config: state-dir must not be empty")
	}
	if value.Listen == "" || value.HealthURL == "" {
		return errors.New("parse config: listen and health-url must not be empty")
	}
	if value.TokenatorRepository == "" || value.TokenatorPath == "" {
		return errors.New("parse config: Tokenator repository and path must not be empty")
	}
	if value.Agent == "" || value.Model == "" || value.AgentHome == "" {
		return errors.New("parse config: agent, model, and agent-home must not be empty")
	}
	if value.Launcher != "mise" && value.Launcher != "direct" {
		return fmt.Errorf("parse config: codex-launcher must be mise or direct, got %q", value.Launcher)
	}
	if !value.GuardrailsEnabled {
		return errors.New("parse config: guardrails-enabled must remain true")
	}
	if value.Interval <= 0 {
		return errors.New("parse config: interval must be positive")
	}
	if value.ClassifierTimeout <= 0 {
		return errors.New("parse config: classifier timeout must be positive")
	}
	for _, item := range []namedInt{
		{name: "failed-log-max-lines", value: value.FailedLogLines},
		{name: "failed-annotation-limit", value: value.FailedAnnotationLimit},
		{name: "runs-per-repo", value: value.RunsPerRepository},
		{name: "workflow-runs-per-workflow", value: value.WorkflowRunsPerWorkflow},
		{name: "repository-concurrency", value: value.RepositoryConcurrency},
	} {
		if item.value <= 0 {
			return fmt.Errorf("parse config: %s must be positive", item.name)
		}
	}
	return nil
}
