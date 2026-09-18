package maintenance

import (
	"encoding/json"
	"fmt"

	"github.com/clwsgruk/snapforge/internal/classifierstats"
	"github.com/clwsgruk/snapforge/internal/features/triage"
)

func recordedMatches(matches []triage.Match) ([]classifierstats.Match, error) {
	result := make([]classifierstats.Match, 0, len(matches))

	seen := make(map[string]bool)
	for _, match := range matches {
		if !match.Matched || seen[match.ClassifierID] {
			continue
		}

		seen[match.ClassifierID] = true

		recorded, err := recordedMatch(match)
		if err != nil {
			return nil, err
		}

		result = append(result, recorded)
	}

	return result, nil
}

func recordedMatch(match triage.Match) (classifierstats.Match, error) {
	references, err := json.Marshal(match.EvidenceReferences)
	if err != nil {
		return classifierstats.Match{}, fmt.Errorf("encode evidence references: %w", err)
	}

	role := match.Role
	if role == "" {
		role = "unavailable"
	}

	producer := "deterministic"
	if match.Family == "agent" {
		producer = "agent"
	}

	evidence := make([]string, 0, len(match.Evidence))
	for _, line := range match.Evidence {
		evidence = append(evidence, classifierstats.Redact(line))
	}

	return classifierstats.Match{
		Classifier:             match.ClassifierID,
		Family:                 match.Family,
		Producer:               producer,
		Disposition:            string(match.Disposition),
		Confidence:             match.Confidence,
		Role:                   role,
		Summary:                classifierstats.Redact(match.Summary),
		Evidence:               evidence,
		References:             references,
		HumanReview:            match.HumanReview,
		ConflictsWithAutomatic: match.ConflictsWithAutomatic,
		Recovery:               string(match.Recovery),
		Validation:             match.Validation,
	}, nil
}
