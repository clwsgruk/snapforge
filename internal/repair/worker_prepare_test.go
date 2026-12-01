package repair

import (
	"strconv"
	"testing"
	"time"

	"hegel.dev/go/hegel"
)

func TestRepairPreparationBudgetBounds(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		budget := hegel.Draw(ht, hegel.Integers[int](-1, 301))
		reserve := hegel.Draw(ht, hegel.Integers[int](-1, 301))
		now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
		options := Preparation{TimeBudget: strconv.Itoa(budget), ValidationReserve: strconv.Itoa(reserve)}

		deadline, duration, err := options.budget(now)

		allowed := budget > 0 && budget <= 300 && reserve > 0 && reserve < budget
		if allowed != (err == nil) {
			ht.Fatalf("budget %d reserve %d: %v", budget, reserve, err)
		}

		if allowed && (deadline.Sub(now) != time.Duration(budget)*time.Minute || duration != time.Duration(reserve)*time.Minute) {
			ht.Fatalf("budget %d reserve %d gave deadline %s and duration %s", budget, reserve, deadline, duration)
		}
	})
}

func TestRepairPreparationRequiresEvidenceText(t *testing.T) {
	for _, value := range []string{`[null]`, `[42]`, `null`, `[] []`} {
		if _, err := prepareEvidence(value); err == nil {
			t.Errorf("accepted malformed evidence %s", value)
		}
	}
}
