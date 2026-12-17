// What a double click or Enter does on a row of the explorer.
import { reviewCertificate } from "./certificateActions";
import { connect } from "./connectionActions";
import { openFound } from "./lookupActions";
import { toggle } from "./nameActions";
import type { OpenOptions } from "./objectActions";
import { state } from "./store";
import type { Row } from "./treerows";

export { toggle };

/** With "keep" an object opens in a tab that stays, and not as a preview. */
export function activateRow(row: Row, options?: OpenOptions) {
  state.selected = row.node;
  const { connection } = row;
  switch (row.kind) {
    case "conn":
      if (connection.certificateChange) reviewCertificate(connection.profile.id);
      else if (connection.transport !== "connected" && connection.transport !== "connecting")
        void connect(connection.profile.id);
      else toggle(row.node);
      return;
    case "obj":
      void openFound(connection.profile.id, row.object.object, options);
      return;
    case "note":
      row.run?.();
      return;
    default:
      toggle(row.node);
  }
}
