import { Icon } from "@monitor/views/dashboard/lib/canonical";

type NavigationProps = {
  open: boolean;
  serviceHealth: string;
  failedCount: number;
  reviewCount: number;
  onClose: () => void;
  onToggle: () => void;
};

const Brand = ({ onClick }: { onClick: () => void }): React.JSX.Element => (
  <a className="p-panel__logo" href="#overview" onClick={onClick}>
    <span className="brand-mark" aria-hidden="true">
      S
    </span>
    <span className="p-panel__logo-name brand-name is-fading-when-collapsed">Snapcrafters Monitor</span>
  </a>
);

export const Navigation = ({
  open,
  serviceHealth,
  failedCount,
  reviewCount,
  onClose,
  onToggle,
}: NavigationProps): React.JSX.Element => (
  <>
    <div className="l-navigation-bar">
      <div className="p-panel is-dark monitor-navigation">
        <div className="p-panel__header">
          <Brand onClick={onClose} />
          <div className="p-panel__controls">
            <button
              aria-controls="primary-navigation"
              aria-expanded={open}
              aria-label={open ? "Close navigation" : "Open navigation"}
              className="p-button--base is-dark has-icon u-no-margin"
              onClick={onToggle}
              type="button"
            >
              <Icon name={open ? "close" : "menu"} />
            </button>
          </div>
        </div>
      </div>
    </div>

    <header className={`l-navigation${open ? "" : " is-collapsed"}`} id="primary-navigation">
      <div className="l-navigation__drawer">
        <div className="p-panel is-dark monitor-navigation">
          <div className="p-panel__header">
            <Brand onClick={onClose} />
            <div className="p-panel__controls u-hide--medium u-hide--large">
              <button
                aria-label="Close navigation"
                className="p-button--base is-dark has-icon u-no-margin"
                onClick={onClose}
                type="button"
              >
                <Icon name="close" />
              </button>
            </div>
          </div>
          <div className="p-panel__content">
            <nav className="p-side-navigation--icons" aria-label="Monitor sections">
              <ul className="p-side-navigation__list">
                <li className="p-side-navigation__item">
                  <a aria-current="page" className="p-side-navigation__link" href="#overview" onClick={onClose}>
                    <Icon className="p-side-navigation__icon" name="information" />
                    <span className="p-side-navigation__label">Overview</span>
                    <span className="p-side-navigation__status">
                      <span className={`health-dot health-dot--${serviceHealth}`} />
                    </span>
                  </a>
                </li>
                <li className="p-side-navigation__item">
                  <a className="p-side-navigation__link" href="#workflows" onClick={onClose}>
                    <Icon className="p-side-navigation__icon" name="task-outstanding" />
                    <span className="p-side-navigation__label">Workflows</span>
                    {failedCount > 0 && <span className="p-side-navigation__status nav-count">{failedCount}</span>}
                  </a>
                </li>
                <li className="p-side-navigation__item">
                  <a className="p-side-navigation__link" href="#activity" onClick={onClose}>
                    <Icon className="p-side-navigation__icon" name="history" />
                    <span className="p-side-navigation__label">Activity</span>
                  </a>
                </li>
                <li className="p-side-navigation__item">
                  <a className="p-side-navigation__link" href="#automation" onClick={onClose}>
                    <Icon className="p-side-navigation__icon" name="settings" />
                    <span className="p-side-navigation__label">Automation</span>
                    {reviewCount > 0 && <span className="p-side-navigation__status nav-count">{reviewCount}</span>}
                  </a>
                </li>
              </ul>
            </nav>
            <div className="navigation-meta is-fading-when-collapsed">
              <span className={`health-dot health-dot--${serviceHealth}`} />
              <div>
                <span className="navigation-meta__label">Service status</span>
                <strong>{serviceHealth}</strong>
              </div>
            </div>
          </div>
        </div>
      </div>
    </header>
  </>
);
