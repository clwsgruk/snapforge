package maintenance

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/clwsgruk/snapforge/internal/artifact"
	"github.com/clwsgruk/snapforge/internal/features/validation"
	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

func (s *Service) validationWorkflow(ctx dbos.Context, input validationInput) ([]validation.Result, error) {
	return dbos.RunAsStep(ctx, func(stepContext context.Context) ([]validation.Result, error) {
		config := s.currentConfig()
		validationContext, cancel := context.WithTimeout(stepContext, config.ValidationTimeout)
		defer cancel()
		output, err := prepareValidationOutput(input.OutputDirectory)
		if err != nil {
			return nil, err
		}
		results, err := s.validators.Validate(validationContext, validation.Input{
			WorkflowPath:       input.WorkflowPath,
			RequiredValidators: input.RequiredValidators,
			ExecutionID:        fmt.Sprintf("validate-%s-%d", input.FindingID, input.Attempt),
			Repository:         input.Repository, Workspace: input.Workspace, BaseSHA: input.BaseSHA, OutputDir: output, Architecture: config.ValidationArch,
		})
		var failure *validation.Failure
		if errors.As(err, &failure) {
			// A completed check's rejection is evidence for the next repair,
			// rather than an orchestration error that loses the validation logs.
			return results, nil
		}
		return results, err
	}, dbos.WithStepName("build-and-test-snap"))
}

func (s *Service) persistValidation(ctx dbos.Context, input remediationInput, directory string, results []validation.Result) (artifact.Record, error) {
	return dbos.RunAsStep(ctx, func(stepContext context.Context) (artifact.Record, error) {
		stored := append([]validation.Result(nil), results...)
		for resultIndex := range stored {
			stored[resultIndex].Commands = append([]validation.CommandResult(nil), results[resultIndex].Commands...)
			for commandIndex := range stored[resultIndex].Commands {
				path := stored[resultIndex].Commands[commandIndex].LogPath
				record, err := s.putFile(stepContext, input, artifactFile{Kind: "validation-log", Root: directory, Path: path, Limit: 100 << 20})
				if err != nil {
					return artifact.Record{}, err
				}
				stored[resultIndex].Commands[commandIndex].LogPath = record.Reference
			}
			stored[resultIndex].SnapPaths = append([]string(nil), results[resultIndex].SnapPaths...)
			for snapIndex, path := range stored[resultIndex].SnapPaths {
				record, err := s.putFile(stepContext, input, artifactFile{Kind: "snap-build", Root: directory, Path: path, Limit: 5 << 30})
				if err != nil {
					return artifact.Record{}, err
				}
				stored[resultIndex].SnapPaths[snapIndex] = record.Reference
			}
		}
		payload, err := json.Marshal(stored)
		if err != nil {
			return artifact.Record{}, err
		}
		return s.artifacts.Put(stepContext, artifact.Record{
			ExecutionID: input.Classification.ID, Repository: input.Finding.Repository,
			Kind: "validation", Pinned: true,
		}, bytes.NewReader(payload), 1<<20)
	}, dbos.WithStepName(fmt.Sprintf("persist-validation-%d", input.Attempt)))
}

func validationPassed(results []validation.Result) bool {
	if len(results) == 0 {
		return false
	}
	for _, result := range results {
		if result.Status != "passed" {
			return false
		}
	}
	return true
}

func (s *Service) validationFeedback(ctx dbos.Context, input remediationInput, patch artifact.Record, results []validation.Result, directory string) (string, error) {
	return dbos.RunAsStep(ctx, func(stepContext context.Context) (string, error) {
		var feedback strings.Builder
		feedback.WriteString(input.Guidance)
		feedback.WriteString("\nThe previous proposed change failed harness validation. Produce a complete replacement patch against the same recorded base, retaining the original repair and correcting the validation defects. Do not remove or weaken validation checks.\n")
		for _, result := range results {
			if result.Status == "passed" {
				continue
			}
			fmt.Fprintf(&feedback, "Validator %s: %s\n%s\n", result.ValidatorID, result.Status, result.Diagnostic)
			for _, command := range result.Commands {
				if command.ExitCode == 0 {
					continue
				}
				file, err := openArtifactOutput(directory, command.LogPath)
				if err != nil {
					return "", fmt.Errorf("open failed validation feedback: %w", err)
				}
				info, statErr := file.Stat()
				if statErr != nil {
					return "", errors.Join(statErr, file.Close())
				}
				_, seekErr := file.Seek(max(0, info.Size()-(16<<10)), io.SeekStart)
				contents, readErr := io.ReadAll(io.LimitReader(file, 16<<10))
				if err := errors.Join(seekErr, readErr, file.Close()); err != nil {
					return "", err
				}
				fmt.Fprintf(&feedback, "Failed command %s (exit %d), final log excerpt:\n%s\n", command.Name, command.ExitCode, contents)
			}
		}
		file, _, err := s.artifacts.Open(stepContext, patch.Reference)
		if err != nil {
			return "", err
		}
		contents, readErr := io.ReadAll(io.LimitReader(file, (256<<10)+1))
		if err := errors.Join(readErr, file.Close()); err != nil {
			return "", err
		}
		if len(contents) > 256<<10 {
			return "", errors.New("previous patch exceeds the bounded validation feedback size; operator review is required")
		}
		fmt.Fprintf(&feedback, "Previous complete patch (%s):\n%s\n", patch.Reference, contents)
		return feedback.String(), nil
	}, dbos.WithStepName(fmt.Sprintf("prepare-validation-feedback-%d", input.Attempt)))
}
