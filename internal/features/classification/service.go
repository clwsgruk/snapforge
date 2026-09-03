package classification

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/clwsgruk/snapcrafters-monitor/internal/state"
)

//go:embed prompt-classify.md classifier-output.schema.json
var assets embed.FS

// Options configure a classification run.
type Options struct {
	ObservationPath, StateDir, Model, Agent, AgentHome string
	Launcher                                           string
	Timeout                                            time.Duration
	ReuseCache                                         bool
}

// Result lists newly written and reused classification paths.
type Result struct{ Written, Reused []string }

// Run classifies every finding in the configured observation.
func Run(ctx context.Context, options Options) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if options.StateDir == "" {
		return Result{}, errors.New("state directory is required")
	}
	if options.Model == "" {
		options.Model = "gpt-5.6-sol"
	}
	if options.Agent == "" {
		options.Agent = "codex"
	}
	if options.AgentHome == "" {
		options.AgentHome = "/home/jon"
	}
	if options.Launcher == "" {
		options.Launcher = "mise"
	}
	if options.Timeout == 0 {
		options.Timeout = 10 * time.Minute
	}
	store, err := state.New(options.StateDir)
	if err != nil {
		return Result{}, fmt.Errorf("open state store: %w", err)
	}
	defer func() { _ = store.Close() }() // All writes complete before Run returns.
	outDir := filepath.Join(options.StateDir, "classifications")
	observation := map[string]any{}
	err = store.ReadDocument(ctx, options.ObservationPath, &observation)
	if err != nil {
		record := unavailable(map[string]any{"repo": "unknown", "workflow_role": "unknown"}, "observation is not valid JSON: "+err.Error())
		path, pathErr := classificationPath(record, outDir)
		if pathErr != nil {
			return Result{}, pathErr
		}
		reference, saveErr := store.CreateDocument(ctx, "classification", filepath.Base(path), record)
		return Result{Written: []string{reference}}, saveErr
	}
	findings, err := MakeFindings(observation)
	if err != nil {
		return Result{}, err
	}
	result := Result{Written: []string{}, Reused: []string{}}
	prompt, err := assets.ReadFile("prompt-classify.md")
	if err != nil {
		return result, fmt.Errorf("read embedded classification prompt: %w", err)
	}
	schema, err := assets.ReadFile("classifier-output.schema.json")
	if err != nil {
		return result, fmt.Errorf("read embedded classifier schema: %w", err)
	}
	for _, finding := range findings {
		if classified := ClassifyDeterministically(finding); classified != nil {
			record := classified.Record
			facts := SourceFacts(finding)
			facts["classified_by"] = classified.Name
			record["source_facts"] = facts
			path, err := classificationPath(record, outDir)
			if err != nil {
				return result, err
			}
			reference, err := store.CreateDocument(ctx, "classification", filepath.Base(path), record)
			if err != nil {
				return result, err
			}
			result.Written = append(result.Written, reference)
			continue
		}
		fingerprint, err := fingerprint(finding, string(prompt), options.Agent+":"+options.Model)
		if err != nil {
			return result, err
		}
		if options.ReuseCache {
			if reference, cacheErr := store.CachedDocument(ctx, "classification", fingerprint); cacheErr == nil {
				result.Reused = append(result.Reused, reference)
				continue
			} else if !errors.Is(cacheErr, state.ErrNoDocument) {
				return result, cacheErr
			}
		}
		if options.Agent != "codex" {
			record := unavailable(finding, fmt.Sprintf("unknown coding agent %q", options.Agent))
			path, err := classificationPath(record, outDir)
			if err != nil {
				return result, err
			}
			reference, err := store.CreateDocument(ctx, "classification", filepath.Base(path), record)
			if err != nil {
				return result, err
			}
			result.Written = append(result.Written, reference)
			continue
		}
		record, agentErr := runCodex(ctx, finding, string(prompt), schema, options, store)
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if agentErr != nil {
			record = unavailable(finding, agentErr.Error())
		} else {
			facts := SourceFacts(finding)
			facts["classified_by"] = "agent:codex:" + options.Model
			record["source_facts"] = facts
		}
		path, err := classificationPath(record, outDir)
		if err != nil {
			return result, err
		}
		reference, err := store.CreateDocument(ctx, "classification", filepath.Base(path), record)
		if err != nil {
			return result, err
		}
		result.Written = append(result.Written, reference)
		if agentErr == nil && options.ReuseCache {
			if err := store.CacheDocument(ctx, "classification", fingerprint, reference); err != nil {
				return result, err
			}
		}
	}
	return result, nil
}
