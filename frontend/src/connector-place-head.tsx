import { ago } from "./browser-logins";
import type { RefreshTarget } from "./connector-rows";
import type { ConnectorLevelResult } from "./connector-snapshot";
import { hasChecked } from "./connector-status";
import { Icon } from "./Icon";
import type { ConnectorActions } from "./use-connectors";

// The head of a place's page (#3021): its title, and for a place that is
// checked, one quiet line of when, with Refresh, which stays off while it is
// checked again, and why its last check failed when it did.
export function ConnectorPlaceHead({ title, level, refresh, refreshLabel = "", now, actions }: {
  title: string; level?: ConnectorLevelResult; refresh?: RefreshTarget; refreshLabel?: string; now: number; actions: ConnectorActions;
}) {
  const checked = !level ? "" : level.isChecking ? "Rechecking in the background" : hasChecked(level.checkedAt) ? "Checked " + ago(level.checkedAt, now) : "Not checked yet";
  return <div className="connector-place-head">
    <h3>{title}</h3>
    {level && <p className="connector-checked">
      <span>{checked}</span>
      {refresh && <button type="button" className="connector-refresh" disabled={level.isChecking} aria-label={refreshLabel} onClick={() => actions.refresh(refresh)}><Icon name="refresh" />Refresh</button>}
    </p>}
    {level?.error && <p className="connector-note is-warning">Check failed: {level.error}</p>}
  </div>;
}
