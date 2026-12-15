package agent

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/clwsgruk/snapforge/internal/operation"
)

// These trusted assets come from the same controller checkout as the agent image.

//go:embed container/opencode.json
var openCodeConfig []byte

//go:embed prompts/common.txt
var commonInstructions string

//go:embed prompts/classify.txt
var classificationInstructions string

//go:embed prompts/remediate.txt
var repairInstructions string

type agentMessages struct {
	Model, System, Instructions string
}

func messagesFor(purpose Purpose) (agentMessages, error) {
	role := "repair"
	if purpose == Classify {
		role = "triage"
	}

	var config struct {
		Agents map[string]struct{ Model, System string }
	}
	if err := json.Unmarshal(openCodeConfig, &config); err != nil {
		return agentMessages{}, fmt.Errorf("read embedded agent profile: %w", err)
	}

	profile := config.Agents[role]

	return agentMessages{Model: profile.Model, System: profile.System, Instructions: instructionsFor(purpose)}, nil
}

func instructionsFor(purpose Purpose) string {
	instructions := repairInstructions
	if purpose == Classify {
		instructions = classificationInstructions
	}

	return commonInstructions + strings.TrimSuffix(instructions, "\n") + operation.PromptSchemaSeparator + operation.ResultSchema(purpose)
}

func (m agentMessages) user(taskJSON []byte) string {
	return m.Instructions + operation.PromptTaskSeparator + string(taskJSON)
}

func (m agentMessages) publicPrompt(task Task, key []byte) ([]byte, error) {
	body, err := task.PublicJSON()
	if err != nil {
		return nil, err
	}

	header := "Model\n" + m.Model + "\n\nSystem message\n" + m.System + "\n\nUser message\n"

	data := []byte(header + m.user(body))
	if len(data) > operation.MaxPublicPromptBytes || len(key) > 0 && bytes.Contains(body, key) {
		// Keep the trusted instructions and make omissions explicit.
		data = []byte(header + m.user([]byte(operation.OmittedPromptTask)))
	}

	return data, nil
}
