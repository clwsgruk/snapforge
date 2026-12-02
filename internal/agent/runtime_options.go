package agent

import (
	"errors"
	"maps"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	errInvalidProcessLimits = errors.New("process limit and timeout must be positive")
	errInvalidCPUs          = errors.New("CPUs must be a positive number, for example 0.5 or 4")
	errInvalidMemoryFormat  = errors.New("memory must be bytes or a whole number with b, k, m, or g suffix, for example 8g")
	errInvalidMemoryRange   = errors.New("memory must be at least 6m and fit within a signed 64-bit byte count")
	errInvalidModel         = errors.New("model must be a non-empty single-line value")
)

// RuntimeOptions contains operator-tunable values, never executable code,
// arbitrary environment variables, network policy, or credential mounts.
type RuntimeOptions struct {
	Model   *string       `json:"model,omitempty"`
	CPUs    string        `json:"cpus"`
	Memory  string        `json:"memory"`
	PIDs    int           `json:"pids"`
	Timeout time.Duration `json:"timeout"`
}

// Options returns a detached snapshot of a profile's tunable values.
func (p Profile) Options() RuntimeOptions {
	options := RuntimeOptions{CPUs: p.CPUs, Memory: p.Memory, PIDs: p.PIDs, Timeout: p.Timeout}
	if model, exists := p.Environment["CODEX_MODEL"]; exists {
		options.Model = &model
	}

	return options
}

var memorySize = regexp.MustCompile(`(?i)^([0-9]+)([bkmg]?)$`)

// Validate rejects unbounded or malformed resource settings before dispatch.
func (o RuntimeOptions) Validate() error {
	validateCPUsErr := ValidateCPUs(o.CPUs)
	if validateCPUsErr != nil {
		return validateCPUsErr
	}

	validateMemoryErr := ValidateMemory(o.Memory)
	if validateMemoryErr != nil {
		return validateMemoryErr
	}

	if o.PIDs <= 0 || o.Timeout <= 0 {
		return errInvalidProcessLimits
	}

	if o.Model != nil {
		return ValidateModel(*o.Model)
	}

	return nil
}

// ValidateCPUs accepts a positive, finite CPU quota including fractional CPUs.
func ValidateCPUs(value string) error {
	cpus, err := strconv.ParseFloat(value, 64)
	if err != nil || math.IsNaN(cpus) || math.IsInf(cpus, 0) || cpus <= 0 {
		return errInvalidCPUs
	}

	return nil
}

// ValidateMemory accepts bounded container memory sizes, with a minimum of 6 MiB.
func ValidateMemory(value string) error {
	parts := memorySize.FindStringSubmatch(value)
	if parts == nil {
		return errInvalidMemoryFormat
	}

	amount, err := strconv.ParseUint(parts[1], 10, 64)

	shift := map[string]uint{"": 0, "b": 0, "k": 10, "m": 20, "g": 30}[strings.ToLower(parts[2])]
	if err != nil || amount > math.MaxInt64>>shift || amount<<shift < 6*1024*1024 {
		return errInvalidMemoryRange
	}

	return nil
}

// ValidateModel accepts a non-empty model identifier without control lines.
func ValidateModel(value string) error {
	if strings.TrimSpace(value) == "" || strings.ContainsAny(value, "\x00\r\n") {
		return errInvalidModel
	}

	return nil
}

// Apply returns a copy of the host profile with only validated tuning changed.
// The host remains authoritative for every execution and isolation setting.
func (o RuntimeOptions) Apply(profile Profile) (Profile, error) {
	validateErr := o.Validate()
	if validateErr != nil {
		return Profile{}, validateErr
	}

	profile.CPUs, profile.Memory, profile.PIDs, profile.Timeout = o.CPUs, o.Memory, o.PIDs, o.Timeout

	profile.Environment = maps.Clone(profile.Environment)
	if o.Model != nil {
		if profile.Environment == nil {
			profile.Environment = make(map[string]string)
		}

		profile.Environment["CODEX_MODEL"] = *o.Model
	}

	return profile, nil
}
