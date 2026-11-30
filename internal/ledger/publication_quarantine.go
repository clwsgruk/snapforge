package ledger

import "slices"

// ApplyQuarantine adds collector-level rejected artifacts to an existing
// reduction. It is called before the same atomic Git commit as valid events.
func ApplyQuarantine(change Change, inputs []QuarantineInput, options Options) (Change, error) {
	if len(inputs) == 0 {
		return change, nil
	}

	options = options.withDefaults()

	changes := make(map[string]Record, len(change.Records)+len(inputs))
	for _, record := range change.Records {
		changes[record.Path] = record
	}

	r := reduction{
		state: NewState(Head{}, change.Dashboard), changes: changes,
		options: options, now: options.Now().UTC(),
	}
	r.state.Cursor = change.Cursor

	changed := false

	for _, input := range inputs {
		if quarantineExists(change.Dashboard, input) {
			continue
		}

		if err := r.recordQuarantine(input, ""); err != nil {
			return Change{}, err
		}

		changed = true
	}

	if !changed {
		change.Cursor = r.state.Cursor

		return change, nil
	}

	r.normalizeDashboard()
	r.state.Dashboard.GeneratedAt = r.now

	r.state.Dashboard.ApplicationVersion = options.ApplicationVersion
	if err := r.state.Dashboard.Validate(); err != nil {
		return Change{}, err
	}

	records := make([]Record, 0, len(r.changes))
	for _, record := range r.changes {
		records = append(records, record)
	}

	slices.SortFunc(records, func(left, right Record) int { return compareString(left.Path, right.Path) })
	change.Records = records
	change.Dashboard = r.state.Dashboard
	change.Cursor = r.state.Cursor

	return change, nil
}
