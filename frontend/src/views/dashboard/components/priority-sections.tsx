import "@monitor/views/dashboard/components/priority-sections.css";
import { Accordion } from "@canonical/react-ds-global";
import { useEffect, useRef, type ReactNode } from "react";

export type OverviewSection = {
  id: string;
  title: string;
  count: number;
  countLabel?: ReactNode;
  content: ReactNode;
  revealAction?: string | null;
};

const PopulatedSection = ({ section }: { section: OverviewSection }): React.JSX.Element => {
  const panel = useRef<HTMLDetailsElement>(null);

  // Native toggle events can arrive after Forward. Reveal the new selection without remounting the draft.
  useEffect(() => {
    if (section.revealAction && panel.current) panel.current.open = true;
  }, [section.revealAction]);

  return (
    <section aria-labelledby={section.id}>
      <Accordion.Item
        className="overview-sections__item"
        ref={panel}
        expanded
        heading={
          <span className="overview-sections__heading">
            <h2 id={section.id}>{section.title}</h2>
            <span className="overview-sections__count">
              {section.countLabel ?? `${section.count} ${section.count === 1 ? "item" : "items"}`}
            </span>
          </span>
        }
      >
        {section.content}
      </Accordion.Item>
    </section>
  );
};

export const PrioritySections = ({ sections }: { sections: OverviewSection[] }): React.JSX.Element => {
  const populated = sections.filter((section) => section.count > 0);
  const empty = sections.filter((section) => section.count === 0);

  return (
    <Accordion className="overview-sections">
      {populated.map((section) => (
        <PopulatedSection key={section.id} section={section} />
      ))}
      {populated.length === 0 && <p className="overview-sections__quiet">All dashboard sections are empty.</p>}
      {empty.length > 0 && (
        <Accordion.Item
          className="overview-sections__empty"
          heading={
            <span className="overview-sections__heading">
              <span>Empty sections</span>
              <span className="overview-sections__count">{empty.length}</span>
            </span>
          }
        >
          <ul className="overview-sections__empty-list">
            {empty.map((section) => (
              <li key={section.id} id={section.id}>
                {section.title}
              </li>
            ))}
          </ul>
        </Accordion.Item>
      )}
    </Accordion>
  );
};
