// What a double click or Enter does on a row of the explorer.
import { reviewCertificate } from "./certificateActions";
import { connect } from "./connectionActions";
import { openFound } from "./lookupActions";
import { toggle } from "./nameActions";
import { state } from "./store";
import type { Row } from "./treerows";

export { toggle };

export function activateRow(row: Row) {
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
      void openFound(connection.profile.id, row.object.object);
      return;
    case "note":
      row.run?.();
      return;
    default:
      toggle(row.node);
  }
}
