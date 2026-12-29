// What Troth says about itself: the version and the build it came from, to
// quote in a report, and whether a newer version exists.
import { Choice, Group } from "./formfields";
import { say } from "./messages";
import { setSetting } from "./settings";
import type { State } from "./store";
import type { Info } from "./types";
import { checkForUpdate, openReleasePage } from "./updates";

/** As many characters of a commit as tell it from the others. */
const SHORT_COMMIT = 12;

/** The facts about this build, as label and value. */
function factsOf(info: Info): Array<[string, string]> {
  const facts: Array<[string, string]> = [["Version", info.version + (info.demo ? " (demo data)" : "")]];
  if (info.commit)
    facts.push([
      "Commit",
      info.commit.slice(0, SHORT_COMMIT) + (info.modified ? ", with changes that were not committed" : ""),
    ]);
  if (info.commitTime) facts.push(["Commit made", new Date(info.commitTime).toLocaleString()]);
  facts.push(["System", `${info.platform.os} ${info.platform.arch}`]);
  if (info.goVersion) facts.push(["Built with", info.goVersion]);
  return facts;
}

async function copyFacts(facts: Array<[string, string]>) {
  const text = ["Troth", ...facts.map(([label, value]) => `${label}: ${value}`)].join("\n");
  try {
    await navigator.clipboard.writeText(text);
    say("Copied.", { about: "about" });
  } catch {
    say("The clipboard could not be written.", { tone: "warn", about: "about" });
  }
}

export function AboutSettings(props: { info: Info | null; update: State["update"]; checksDaily: boolean }) {
  const { info, update } = props;
  if (!info) return null;
  const facts = factsOf(info);
  return (
    <>
      <Group title="About Troth" words="build commit">
        <dl class="about-facts">
          {facts.map(([label, value]) => (
            <div key={label}>
              <dt>{label}</dt>
              <dd>{value}</dd>
            </div>
          ))}
        </dl>
        <div>
          <button class="btn" type="button" onClick={() => void copyFacts(facts)}>
            Copy
          </button>
        </div>
      </Group>
      <Group title="Newer versions" words="update upgrade release">
        {info.demo ? (
          <p>The demo connects to nothing, so it does not check for a newer version.</p>
        ) : (
          <>
            <Choice
              type="checkbox"
              label="Check for a newer version once a day"
              explanation="Asks github.com for the list of Troth's releases. Nothing about your connections or databases is sent, and nothing is installed."
              checked={props.checksDaily}
              onChange={(checkUpdates) => setSetting("checkUpdates", checkUpdates)}
            />
            <p role="status" class="about-update">
              {updateWords(update)}
            </p>
            <div class="about-actions">
              <button
                class="btn"
                type="button"
                disabled={update.checking}
                onClick={() => void checkForUpdate(true)}
              >
                Check now
              </button>
              {update.status?.newer && (
                <button class="btn primary" type="button" onClick={() => void openReleasePage()}>
                  Open the releases page
                </button>
              )}
            </div>
          </>
        )}
      </Group>
    </>
  );
}

function updateWords({ status, checking, problem }: State["update"]): string {
  if (checking) return "Checking…";
  if (problem) return problem;
  if (!status) return "Not checked yet in this run.";
  return status.newer
    ? `Troth ${status.latest} is available. This is ${status.current}.`
    : `This is the newest version, ${status.current}.`;
}
