package runsummary

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"
)

func Load(path string, stdin io.Reader) (map[string]any, error) {
	var data []byte
	var err error
	if path == "-" {
		data, err = io.ReadAll(stdin)
	} else {
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return nil, err
	}
	var value map[string]any
	if err := json.Unmarshal(data, &value); err != nil {
		return nil, err
	}
	return value, nil
}

func Format(run map[string]any) string {
	duration := time.Duration(integer(run["duration_seconds"])) * time.Second
	formatted := fmt.Sprintf("%02d:%02d:%02d", int(duration.Hours()), int(duration.Minutes())%60, int(duration.Seconds())%60)
	cache, _ := run["cache"].(map[string]any)
	if material, _ := run["material_change"].(bool); !material {
		return fmt.Sprintf(
			"SNAPCRAFTERS_MONITOR_FAST_PATH: no material changes; reused %d classifications, %d action plans, %d remediations; duration %s",
			integer(cache["classification_reused"]), integer(cache["action_plan_reused"]), integer(cache["remediation_reused"]), formatted,
		)
	}
	return fmt.Sprintf("SNAPCRAFTERS_MONITOR_RUN: material changes detected; duration %s", formatted)
}

func integer(value any) int64 {
	switch current := value.(type) {
	case float64:
		return int64(current)
	case int:
		return int64(current)
	case int64:
		return current
	default:
		return 0
	}
}
