// An open object: what is wrong with it, if anything, and the view the user
// chose. Where it is stands in the rows above the page (placerow.tsx, tabrow.tsx).
import { Band, OutdatedBand } from "./bands";
import { Neighbours } from "./neighbours";
import { databaseStep, type Step } from "./nextstep";
import { readObject } from "./objectActions";
import { EmptyPage } from "./page";
import { Source } from "./sourceview";
import { type ItemState, openObjectState } from "./states";
import { conn, isUnconfirmed, objectTitle, type ObjectTab, state, tabPlace, viewOf } from "./store";
import { Structure } from "./structure";
import { databaseOf } from "./tabtext";
import { hhmm, hhmmss } from "./text";
import { Btn, T } from "./ui";
import { shownWait } from "./waits";
import { WaitView } from "./waitview";

export function ObjectPage(props: { tab: ObjectTab }) {
  const { tab } = props;
  const database = databaseOf(tab);
  const view = viewOf(tab);
  const itemState = openObjectState(view, database, isUnconfirmed(tab.id));
  const isRefused = !!database && !database.show.allow && !view?.history;
  return (
    <div class="object-page">
      <OutdatedBand view={tab.id} />
      <Bands tab={tab} itemState={itemState} isRefused={isRefused} />
      {!isRefused && <Content tab={tab} itemState={itemState} />}
    </div>
  );
}

function Bands(props: { tab: ObjectTab; itemState: ItemState | undefined; isRefused: boolean }) {
  const { tab, itemState, isRefused } = props;
  const unit = viewOf(tab)?.unit;
  const title = objectTitle(tab);
  // That the program does not answer is said above the window, once for everything.
  const isSaidAbove = state.contactLost !== undefined && itemState?.word === "unconfirmed";
  const isBusy = itemState?.tone === "info";
  // The reasons of a read that is in order, such as where its limits are stated.
  const reasons = itemState ? [] : (unit?.mark.reasons ?? []);
  const readAt = itemState?.old && !isRefused && unit?.mark.at;
  const step = tab.busy ? undefined : nextStep(tab);
  return (
    <>
      {(isBusy || tab.busy) && <ReadingBand tab={tab} why={itemState?.why} />}
      {itemState && !isBusy && !isSaidAbove && (
        <Band tone={itemState.tone} cls={isRefused ? "refusal" : ""} about={title} step={step}>
          {readAt && `Read ${hhmmss(readAt)}. `}
          <T text={itemState.why} />
        </Band>
      )}
      {tab.error && !itemState?.why.includes(tab.error) && (
        <Band tone="bad" about={title} step={itemState ? undefined : step}>
          <T text={tab.error} />
        </Band>
      )}
      {reasons.map((reason) => (
        <Band tone="quiet" key={reason}>
          <T text={reason} />
        </Band>
      ))}
    </>
  );
}

/** Reads the object again, or first does what its database needs for that. */
function nextStep(tab: ObjectTab): Step | undefined {
  const database = databaseOf(tab);
  const connection = conn(tab.profile);
  if (!database || !connection || state.contactLost !== undefined) return undefined;
  if (!database.read.allow) return databaseStep(connection, database);
  return { label: "Read again", run: () => void readObject(tab) };
}

/** Over what is held from before, while it is read again. Without that, the page itself waits. */
function ReadingBand(props: { tab: ObjectTab; why?: string }) {
  const { tab, why } = props;
  const view = viewOf(tab);
  const wait = shownWait(tabPlace(tab)!);
  if (!view?.detail || (!wait && view.unit.state !== "loading")) return null;
  const readAt = view.unit.mark.at;
  return (
    <Band tone="info">
      {wait ? <WaitView wait={wait} /> : "It is being read now."}{" "}
      <span class="quiet">
        <T text={why} /> {readAt && `Until then this is from ${hhmm(readAt)}.`}
      </span>
    </Band>
  );
}

function Content(props: { tab: ObjectTab; itemState: ItemState | undefined }) {
  const { tab } = props;
  const view = viewOf(tab);
  if (tab.sub === "source") return <Source tab={tab} objectState={props.itemState} />;
  if (!view?.detail) return <NothingHeld tab={tab} isExplained={!!props.itemState} />;
  return tab.sub === "neighbours" ? <Neighbours view={view} /> : <Structure view={view} />;
}

/**
 * Only the name of the object is known. The page says so, and the rest of the
 * window goes on. isExplained: a band above says why, and offers the next step.
 */
function NothingHeld(props: { tab: ObjectTab; isExplained: boolean }) {
  const { tab } = props;
  const readState = viewOf(tab)?.unit.state;
  const wait = shownWait(tabPlace(tab)!);
  if (wait)
    return (
      <EmptyPage title="">
        <WaitView wait={wait} />
        <p>Only its name is known so far. You can go on elsewhere, it will be here when you come back.</p>
      </EmptyPage>
    );
  if (tab.busy) return null; // for a moment, so that nothing flickers
  const hasFailed = !!tab.error || state.outdated.has(tab.id);
  const awaitsNew = !!tab.held && !viewOf(tab); // another database took the place of the one it was read from
  if (readState === "loading" || (awaitsNew && !hasFailed))
    return (
      <EmptyPage title="Being read now">
        <p>Only its name is known so far.</p>
      </EmptyPage>
    );
  if (props.isExplained || hasFailed)
    return (
      <EmptyPage title="Nothing to show">
        <p>Nothing that was read before is held. Troth does not show what it guesses.</p>
      </EmptyPage>
    );
  const step = nextStep(tab);
  return (
    <EmptyPage title="Not read yet">
      <p>Only its name is known so far.</p>
      {step && (
        <div class="actions">
          <Btn about={objectTitle(tab)} onClick={step.run}>
            {step.label}
          </Btn>
        </div>
      )}
    </EmptyPage>
  );
}
