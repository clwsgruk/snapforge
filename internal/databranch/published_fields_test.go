package databranch

import (
	"fmt"
	"reflect"
	"regexp"
	"strings"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

// publishedField is one string in the snapshot contract that must undergo
// either free-text or link validation. Its value refers to the original
// dashboard, so a property can mutate it and then restore it.
type publishedField struct {
	name  string
	value reflect.Value
	link  bool
}

func excludedJSONFields(names ...string) map[string]bool {
	excluded := make(map[string]bool, len(names))
	for _, name := range names {
		excluded[name] = true
	}

	return excluded
}

var (
	// String fields not listed here are considered published free text by
	// default. Adding a structural string requires a deliberate exclusion;
	// adding another diagnostic or link cannot silently escape the properties.
	structuralJSONFields = map[reflect.Type]map[string]bool{
		reflect.TypeFor[Scan]():                       excludedJSONFields("id", "operation_id", "status", "outcome", "missing_repositories"),
		reflect.TypeFor[Inventory]():                  excludedJSONFields("digest"),
		reflect.TypeFor[Operation]():                  excludedJSONFields("id", "kind", "status", "outcome", "request_id"),
		reflect.TypeFor[Attempt]():                    excludedJSONFields("status", "patch_digest"),
		reflect.TypeFor[Phase]():                      excludedJSONFields("status"),
		reflect.TypeFor[operation.EffectReceipt]():    excludedJSONFields("effect"),
		reflect.TypeFor[observation.Finding]():        excludedJSONFields("id", "repository", "kind", "fingerprint", "status", "observation_ref"),
		reflect.TypeFor[observation.Classification](): excludedJSONFields("id", "finding_id", "repository", "classifier_id", "disposition"),
		reflect.TypeFor[PendingAction]():              excludedJSONFields("id", "repository", "finding_id", "operation_id", "proposal_id", "state", "request_id", "binding_hash"),
		reflect.TypeFor[ProposalReview]():             excludedJSONFields("base_sha", "staging_repository", "staging_commit_sha", "patch_digest", "validation_digest"),
		reflect.TypeFor[Control]():                    excludedJSONFields("subject_id", "binding_hash"),
		reflect.TypeFor[AuditEntry]():                 excludedJSONFields("event_id", "operation_id", "kind", "repository", "actor", "status", "outcome", "request_id"),
	}
	// These nested records contain identifiers or separately validated
	// evidence, not the free-text fields covered by this walker.
	structuralRecords = map[reflect.Type]bool{
		reflect.TypeFor[operation.Run]():             true,
		reflect.TypeFor[operation.Subject]():         true,
		reflect.TypeFor[operation.Lineage]():         true,
		reflect.TypeFor[operation.Intent]():          true,
		reflect.TypeFor[operation.EvidenceRef]():     true,
		reflect.TypeFor[operation.EffectTargetRun](): true,
	}
)

var fieldPosition = regexp.MustCompile(`\[[0-9]+\]`)

// publishedTextFields derives the checked text and link fields from their
// contract structures. Observations are deliberately limited to ConfigErrors;
// the remaining observation records are upstream data outside this contract's
// current free-text checks. Slice entries share a validation path, so one
// populated representative per structural field is enough.
func publishedTextFields(dashboard *Dashboard) []publishedField {
	var fields []publishedField

	collect := func(name string, value any) {
		collectPublishedFields(&fields, name, reflect.ValueOf(value))
	}

	if dashboard.LastScan != nil {
		collect("last_scan", dashboard.LastScan)
	}

	for index := range dashboard.Observations.ConfigErrors {
		collect(fmt.Sprintf("observations.config_errors[%d]", index), &dashboard.Observations.ConfigErrors[index])
	}

	for index := range dashboard.Operations {
		collect(fmt.Sprintf("operations[%d]", index), &dashboard.Operations[index])
	}

	for index := range dashboard.Findings {
		collect(fmt.Sprintf("findings[%d]", index), &dashboard.Findings[index])
	}

	for index := range dashboard.Classifications {
		collect(fmt.Sprintf("classification_history[%d]", index), &dashboard.Classifications[index])
	}

	for index := range dashboard.PendingActions {
		collect(fmt.Sprintf("pending_actions[%d]", index), &dashboard.PendingActions[index])
	}

	for index := range dashboard.AllowedControls {
		collect(fmt.Sprintf("allowed_controls[%d]", index), &dashboard.AllowedControls[index])
	}

	for index := range dashboard.Audit {
		collect(fmt.Sprintf("audit[%d]", index), &dashboard.Audit[index])
	}

	seen := make(map[string]bool)
	unique := fields[:0]

	for _, field := range fields {
		path := fieldPosition.ReplaceAllString(field.name, "[]")
		if !seen[path] {
			unique = append(unique, field)
			seen[path] = true
		}
	}

	return unique
}

func collectPublishedFields(fields *[]publishedField, name string, value reflect.Value) {
	if value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return
		}

		collectPublishedFields(fields, name, value.Elem())

		return
	}

	switch value.Kind() {
	case reflect.String:
		leaf := name[strings.LastIndex(name, ".")+1:]
		if bracket := strings.IndexByte(leaf, '['); bracket >= 0 {
			leaf = leaf[:bracket]
		}

		*fields = append(*fields, publishedField{
			name:  name,
			value: value,
			link:  leaf == "url" || strings.HasSuffix(leaf, "_url"),
		})
	case reflect.Struct:
		if structuralRecords[value.Type()] {
			return
		}

		typeInfo := value.Type()
		for index := range value.NumField() {
			fieldInfo := typeInfo.Field(index)
			if fieldInfo.PkgPath != "" {
				continue
			}

			jsonName, _, _ := strings.Cut(fieldInfo.Tag.Get("json"), ",")
			if jsonName == "" || jsonName == "-" || structuralJSONFields[typeInfo][jsonName] {
				continue
			}

			collectPublishedFields(fields, name+"."+jsonName, value.Field(index))
		}
	case reflect.Slice, reflect.Array:
		for index := range value.Len() {
			collectPublishedFields(fields, fmt.Sprintf("%s[%d]", name, index), value.Index(index))
		}
	}
}
