import { useId, useState, type ReactNode } from "react";

type Section = { label: string; content: ReactNode };

export function DetailSections({ sections, initial }: { sections: Section[]; initial?: string }): React.JSX.Element {
  const id = useId();
  const [selection, setSelection] = useState(initial ?? sections[0]?.label);
  const selected = sections.find((section) => section.label === selection) ?? sections[0];

  return (
    <div className="detail-sections">
      <div className="detail-sections__tabs" role="tablist" aria-label="Detail sections">
        {sections.map((section, index) => (
          <button
            key={section.label}
            type="button"
            id={`${id}-tab-${index}`}
            role="tab"
            aria-selected={section === selected}
            aria-controls={`${id}-panel-${index}`}
            tabIndex={section === selected ? 0 : -1}
            onClick={() => setSelection(section.label)}
            onKeyDown={(event) => {
              const next = {
                ArrowLeft: (index + sections.length - 1) % sections.length,
                ArrowRight: (index + 1) % sections.length,
                Home: 0,
                End: sections.length - 1,
              }[event.key];

              if (next === undefined) return;

              event.preventDefault();
              document.getElementById(`${id}-tab-${next}`)?.focus();
              setSelection(sections[next]?.label);
            }}
          >
            {section.label}
          </button>
        ))}
      </div>
      {sections.map((section, index) => (
        <section
          key={section.label}
          id={`${id}-panel-${index}`}
          role="tabpanel"
          aria-labelledby={`${id}-tab-${index}`}
          hidden={section !== selected}
        >
          {section.content}
        </section>
      ))}
    </div>
  );
}
