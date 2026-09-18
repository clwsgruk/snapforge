package execution

import (
	"encoding/json"
	"fmt"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

// ReadInput decodes an application-owned workflow's immutable input for internal
// consumers. Inputs are never included in the public execution projection.
func (e *Engine) ReadInput(id string, target any) error {
	workflows, err := dbos.ListWorkflows(e.context,
		dbos.WithFilterApplicationName(ApplicationName), dbos.WithFilterWorkflowIDs(id),
		dbos.WithFilterLimit(1), dbos.WithFilterLoadInput(true), dbos.WithFilterLoadOutput(false),
	)
	if err != nil {
		return fmt.Errorf("load workflow input: %w", err)
	}

	if len(workflows) != 1 || workflows[0].ID != id {
		return fmt.Errorf("workflow %s was not found", id)
	}

	data := structuredOutput(workflows[0].Input)
	if len(data) == 0 {
		return fmt.Errorf("workflow %s has no structured input", id)
	}

	unmarshalErr := json.Unmarshal(data, target)
	if unmarshalErr != nil {
		return fmt.Errorf("decode workflow input: %w", unmarshalErr)
	}

	return nil
}
