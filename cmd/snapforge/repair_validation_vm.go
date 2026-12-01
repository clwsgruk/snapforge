package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/features/validation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

const (
	guestWorktree = "/var/tmp/snapforge-validation/worktree"
	guestLogs     = "/var/tmp/snapforge-validation/logs"
	guestReport   = "/var/tmp/snapforge-validation/report.json"
	guestWorker   = "/usr/local/bin/snapforge-validator"
	guestPatch    = "/var/tmp/snapforge-validation/candidate.patch"
	guestReadMax  = 1 << 20
)

var (
	validatorTemplateName = regexp.MustCompile(`^snapforge-validator-[a-z0-9-]{1,30}$`)
	errValidationGuest    = errors.New("isolated validation guest is unavailable")
	errGuestReport        = errors.New("isolated validation guest returned invalid evidence")
)

type lxdParityRunner struct{ template string }

func (r lxdParityRunner) Preflight(ctx context.Context, _ []string) error {
	if !validatorTemplateName.MatchString(r.template) {
		return errValidationGuest
	}

	output, err := lxdOutput(ctx, "list", "local:", r.template, "--format=json")
	if err != nil {
		return fmt.Errorf("read validator VM template: %w", err)
	}

	var instances []struct {
		Name   string `json:"name"`
		Status string `json:"status"`
		Type   string `json:"type"`
	}
	if err := json.Unmarshal(output, &instances); err != nil || len(instances) != 1 ||
		instances[0].Name != r.template || instances[0].Status != "Stopped" || instances[0].Type != "virtual-machine" {
		return errValidationGuest
	}

	return nil
}

func (r lxdParityRunner) Validate(ctx context.Context, input validation.Input) ([]validation.Result, error) {
	tree, err := validateTreeAndPatch(ctx, input)
	if err != nil {
		return nil, err
	}

	input.TreeSHA = tree

	identity := sha256.Sum256([]byte(input.ExecutionID))

	instance := fmt.Sprintf("local:snapforge-validator-attempt-%x", identity[:8])
	if _, err := lxdOutput(ctx, "copy", "local:"+r.template, instance, "--instance-only"); err != nil {
		return nil, fmt.Errorf("clone validator guest: %w", err)
	}

	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()

		_, _ = lxdOutput(cleanup, "delete", "--force", instance) // Hosted cleanup also removes interrupted attempt guests.
	}()

	if _, err := lxdOutput(ctx, "start", instance); err != nil {
		return nil, fmt.Errorf("start validator guest: %w", err)
	}

	if err := waitValidationGuest(ctx, instance); err != nil {
		return nil, err
	}

	if err := copyCandidateToGuest(ctx, instance, input.Workspace); err != nil {
		return nil, err
	}

	arguments := []string{
		guestWorker, "repair", "validate",
		"--workspace=" + guestWorktree, "--output-dir=" + guestLogs, "--output=" + guestReport,
		"--target-repository=" + input.Repository, "--base-sha=" + input.BaseSHA, "--workflow=" + input.WorkflowPath,
		"--tree-sha=" + input.TreeSHA, "--private-guest-evidence",
	}
	if input.PatchPath != "" {
		if err := copyPatchToGuest(ctx, instance, input.PatchPath); err != nil {
			return nil, err
		}

		arguments = append(arguments, "--patch-digest="+input.PatchDigest, "--patch="+guestPatch)
	}

	if _, err := runValidationGuest(ctx, instance, arguments...); err != nil {
		return nil, fmt.Errorf("run the isolated parity validator: %w", err)
	}

	return receiveValidationGuest(ctx, instance, input)
}

func validateTreeAndPatch(ctx context.Context, input validation.Input) (string, error) {
	head, err := runRepairGit(ctx, input.Workspace, "rev-parse", "HEAD")
	if err != nil || strings.TrimSpace(head) != input.BaseSHA {
		return "", errGuestReport
	}

	if _, err := runRepairGit(ctx, input.Workspace, "diff", "--quiet", "--no-ext-diff", "--no-textconv", "--"); err != nil {
		return "", errGuestReport
	}

	output, err := runRepairGit(ctx, input.Workspace, "write-tree")

	tree := strings.TrimSpace(output)
	if err != nil || !repairCommandBaseSHA.MatchString(tree) || input.TreeSHA != "" && input.TreeSHA != tree {
		return "", errGuestReport
	}

	if (input.PatchPath == "") != (input.PatchDigest == "") {
		return "", errGuestReport
	}

	if input.PatchPath != "" {
		digest, err := digestWorkerFile(input.PatchPath)
		if err != nil || digest != input.PatchDigest {
			return "", errGuestReport
		}
	}

	return tree, nil
}

func copyPatchToGuest(ctx context.Context, instance, filename string) error {
	file, err := os.Open(filename)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }() // The transport only reads the patch.

	command := lxdCommand(ctx, guestArguments(instance, "/usr/bin/tee", "--", guestPatch)...)

	command.Stdin = file
	if err := command.Run(); err != nil {
		return fmt.Errorf("copy candidate patch proof into the validator guest: %w", err)
	}

	return nil
}

func waitValidationGuest(ctx context.Context, instance string) error {
	bootContext, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()

	poll := time.NewTicker(2 * time.Second)
	defer poll.Stop()

	for {
		if _, err := runValidationGuest(bootContext, instance, "/usr/bin/true"); err == nil {
			return nil
		}

		select {
		case <-bootContext.Done():
			return fmt.Errorf("wait for validator guest agent: %w", bootContext.Err())
		case <-poll.C:
		}
	}
}

func copyCandidateToGuest(ctx context.Context, instance, workspace string) error {
	if _, err := runValidationGuest(ctx, instance, "/usr/bin/mkdir", "-p", guestWorktree, guestLogs); err != nil {
		return fmt.Errorf("prepare guest validation directories: %w", err)
	}

	source := exec.CommandContext(ctx, "tar", "-C", workspace, "-cf", "-", "--", ".")

	stream, err := source.StdoutPipe()
	if err != nil {
		return err
	}

	if err := source.Start(); err != nil {
		return err
	}

	guest := lxdCommand(ctx, guestArguments(instance, "/usr/bin/tar", "-xf", "-", "-C", guestWorktree, "--no-same-owner")...)
	guest.Stdin = stream
	guestErr := guest.Run()

	closeErr := stream.Close()
	if err := errors.Join(guestErr, closeErr, source.Wait()); err != nil {
		return fmt.Errorf("copy the exact candidate into the validator guest: %w", err)
	}

	return nil
}

func receiveValidationGuest(ctx context.Context, instance string, input validation.Input) ([]validation.Result, error) {
	data, err := runValidationGuest(ctx, instance, "/usr/bin/head", "-c", "1048577", "--", guestReport)
	if err != nil {
		return nil, fmt.Errorf("read guest validation report: %w", err)
	}

	report, err := decodeGuestReport(data, input)
	if err != nil {
		return nil, err
	}

	if err := receiveGuestLogs(ctx, instance, input.OutputDir, report.Evidence); err != nil {
		return nil, err
	}

	switch report.Outcome {
	case "validated":
		return report.Evidence, nil
	case "validation-failed":
		return report.Evidence, &validation.Failure{Reason: "isolated parity validation rejected the candidate"}
	case "validator-unavailable":
		if len(report.Evidence) > 0 && report.Evidence[len(report.Evidence)-1].Status == "unavailable" {
			return report.Evidence, errValidationGuest
		}

		return []validation.Result{{ValidatorID: "github-workflow", Status: "unavailable"}}, errValidationGuest
	default:
		return nil, errGuestReport
	}
}

func decodeGuestReport(data []byte, input validation.Input) (validationCommandReport, error) {
	var report validationCommandReport
	if err := json.Unmarshal(data, &report); err != nil || report.SchemaVersion != "snapforge-validation-report-v1" ||
		report.BaseSHA != input.BaseSHA || report.TreeSHA != input.TreeSHA || report.PatchDigest != input.PatchDigest {
		return validationCommandReport{}, errGuestReport
	}

	required := operation.RequiredRepairValidators()
	if len(report.Evidence) > len(required) || report.Outcome == "validated" && len(report.Evidence) != len(required) {
		return validationCommandReport{}, errGuestReport
	}

	for index, result := range report.Evidence {
		if result.ValidatorID != required[index] || len(result.Commands) > 64 || report.Outcome == "validated" && result.Status != "passed" {
			return validationCommandReport{}, errGuestReport
		}
	}

	return report, nil
}

func receiveGuestLogs(ctx context.Context, instance, output string, results []validation.Result) error {
	if err := os.MkdirAll(output, 0o750); err != nil {
		return err
	}

	for validatorIndex := range results {
		for commandIndex := range results[validatorIndex].Commands {
			command := &results[validatorIndex].Commands[commandIndex]
			if filepath.Dir(command.LogPath) != guestLogs || filepath.Clean(command.LogPath) != command.LogPath {
				return errGuestReport
			}

			data, err := runValidationGuest(ctx, instance, "/usr/bin/head", "-c", "1048576", "--", command.LogPath)
			if err != nil {
				return fmt.Errorf("read bounded validator log: %w", err)
			}

			command.LogPath = filepath.Join(output, fmt.Sprintf("validator-%02d-command-%02d.log", validatorIndex+1, commandIndex+1))
			if err := os.WriteFile(command.LogPath, []byte(operation.Diagnostic(string(data))), 0o600); err != nil {
				return err
			}
		}
	}

	return nil
}

func runValidationGuest(ctx context.Context, instance string, arguments ...string) ([]byte, error) {
	return lxdOutput(ctx, guestArguments(instance, arguments...)...)
}

func guestArguments(instance string, arguments ...string) []string {
	return append([]string{
		"exec", instance, "--mode=non-interactive", "--", "/usr/bin/env", "-i",
		"PATH=/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:/snap/bin", "HOME=/root", "LANG=C.UTF-8",
	}, arguments...)
}

func lxdCommand(ctx context.Context, arguments ...string) *exec.Cmd {
	command := exec.CommandContext(ctx, "lxc", arguments...)
	command.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "LANG=C.UTF-8"}

	return command
}

func lxdOutput(ctx context.Context, arguments ...string) ([]byte, error) {
	command := lxdCommand(ctx, arguments...)

	stream, err := command.StdoutPipe()
	if err != nil {
		return nil, err
	}

	if err := command.Start(); err != nil {
		return nil, err
	}

	var output bytes.Buffer

	_, readErr := io.Copy(&output, io.LimitReader(stream, guestReadMax+1))
	if output.Len() > guestReadMax {
		_ = command.Process.Kill() // Stop the transport before waiting on an over-limit stream.
		readErr = errGuestReport
	}

	if err := errors.Join(readErr, command.Wait()); err != nil {
		return nil, err
	}

	return output.Bytes(), nil
}
