import type { ReactNode } from "react";

import { repositoryName } from "@monitor/lib/repository";
import "@monitor/components/filter-field.css";

// Native controls remain visible to callers so values and query behavior stay
// feature-owned. The installed Pragma packages do not include form fields.
export const FilterField = ({ label, children }: { label: string; children: ReactNode }): React.JSX.Element => (
  <label className="filter-field">
    <span>{label}</span>
    {children}
  </label>
);

type SelectFilterProps = {
  value: string;
  options: string[];
  onChange: (value: string) => void;
};

export const SelectFilter = ({
  label,
  allLabel,
  value,
  options,
  optionLabel,
  onChange,
}: SelectFilterProps & {
  label: string;
  allLabel: string;
  optionLabel?: (value: string) => string;
}): React.JSX.Element => {
  const choices = [...new Set([value, ...options].filter(Boolean))];

  choices.sort();

  return (
    <FilterField label={label}>
      <select value={value} onChange={(event) => onChange(event.target.value)}>
        <option value="">{allLabel}</option>
        {choices.map((option) => (
          <option key={option} value={option}>
            {optionLabel ? optionLabel(option) : option}
          </option>
        ))}
      </select>
    </FilterField>
  );
};

export const RepositoryFilter = (props: SelectFilterProps): React.JSX.Element => (
  <SelectFilter {...props} label="Repository" allLabel="All repositories" optionLabel={repositoryName} />
);
