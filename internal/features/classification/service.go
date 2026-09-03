package classification

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

//go:embed prompt-classify.md classifier-output.schema.json
var assets embed.FS

type Options struct {
	ObservationPath, StateDir, Model, Agent, AgentHome string
	Launcher                                           string
	Timeout                                            time.Duration
	ReuseCache                                         bool
}

type Result struct{ Written, Reused []string }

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
	outDir := filepath.Join(options.StateDir, "classifications")
	logDir := filepath.Join(options.StateDir, "logs")
	if err := os.MkdirAll(outDir, 0o750); err != nil {
		return Result{}, err
	}
	if err := os.MkdirAll(logDir, 0o750); err != nil {
		return Result{}, err
	}
	observation, err := readObject(options.ObservationPath)
	if err != nil {
		record := unavailable(map[string]any{"repo": "unknown", "workflow_role": "unknown"}, "observation is not valid JSON: "+err.Error())
		path := classificationPath(record, outDir)
		return Result{Written: []string{path}}, writeJSON(path, record)
	}
	findings, err := MakeFindings(observation)
	if err != nil {
		return Result{}, err
	}
	result := Result{Written: []string{}, Reused: []string{}}
	cachePath := filepath.Join(options.StateDir, "classification-cache.json")
	cache := readCache(cachePath)
	prompt, _ := assets.ReadFile("prompt-classify.md")
	schema, _ := assets.ReadFile("classifier-output.schema.json")
	for _, finding := range findings {
		if classified := ClassifyDeterministically(finding); classified != nil {
			record := classified.Record
			facts := SourceFacts(finding)
			facts["classified_by"] = classified.Name
			record["source_facts"] = facts
			path := classificationPath(record, outDir)
			if err := writeJSON(path, record); err != nil {
				return result, err
			}
			result.Written = append(result.Written, path)
			continue
		}
		fingerprint := fingerprint(finding, string(prompt), options.Agent+":"+options.Model)
		if options.ReuseCache {
			if path := cachedPath(cache, fingerprint); path != "" {
				result.Reused = append(result.Reused, path)
				continue
			}
		}
		if options.Agent != "codex" {
			record := unavailable(finding, fmt.Sprintf("unknown coding agent %q", options.Agent))
			path := classificationPath(record, outDir)
			if err := writeJSON(path, record); err != nil {
				return result, err
			}
			result.Written = append(result.Written, path)
			continue
		}
		record, agentErr := runCodex(ctx, finding, string(prompt), schema, options, logDir)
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
		path := classificationPath(record, outDir)
		if err := writeJSON(path, record); err != nil {
			return result, err
		}
		result.Written = append(result.Written, path)
		if agentErr == nil && options.ReuseCache {
			cache[fingerprint] = path
		}
	}
	if options.ReuseCache {
		if err := writeCache(cachePath, cache); err != nil {
			return result, err
		}
	}
	return result, nil
}
