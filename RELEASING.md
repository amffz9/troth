# Releasing Troth

How the version number is chosen and changed, and how a release is published.

## The number

The version is `MAJOR.MINOR.PATCH`, three plain numbers with nothing after
them. While Troth is before 1.0:

- **PATCH** goes up for a release that only fixes things.
- **MINOR** goes up for a release that adds or changes what a user sees, and
  PATCH returns to 0.
- **MAJOR** stays 0.

The number is changed once per release, in the commit that prepares it, and not
with each change. Between releases `main` carries the number of the release
being prepared, so a build from it says for example 0.5.0 before 0.5.0 is
published. Settings, About tells such builds apart by their commit.

The editor plugins in `editors/` have version numbers of their own and change
only when the plugin changes.

## Where it is written

| File | What to change |
| --- | --- |
| `cmd/troth/main.go` | `const version` |
| `cmd/troth-editor/main.go` | `const version`, the same |
| `frontend/package.json`, `frontend/package-lock.json` | `npm version <number> --no-git-tag-version`, run in `frontend` |

`go test ./cmd/troth -run TestVersionIsWrittenTheSameEverywhere` fails while
they differ. The commit and its date in Settings, About are not written
anywhere: `go build` records them from git.

## Steps

1. Change the number in the places above.
2. Rebuild the window and run the checks:

   ```
   cd frontend
   npm ci
   npm run build
   cd ..
   go run ./build/check -all -front
   ```

   That runs every check anew, those of both extensions too (set `JAVA_HOME`
   for the JetBrains ones). `-front` opens the window on your screen for one
   test; leave the keyboard alone until it has ended.

3. Commit all of it, `frontend/dist` included, as "Prepare Troth <number> with
   <what is new>".
4. Tag that commit and push both:

   ```
   git tag v<number>
   git push origin main v<number>
   ```

   The tag is `v` and the number, exactly. The check for a newer version reads
   the tags of the releases and ignores any that is not of this form.
5. Build from the tagged commit with nothing uncommitted, or About says "with
   changes that were not committed":

   ```
   go build -trimpath -tags production -ldflags "-H=windowsgui" -o troth.exe ./cmd/troth
   ```

   The editor plugins are built from the same commit, since each carries the
   `troth-editor` of that version: `npm run package` in `editors/vscode`,
   `./gradlew buildPlugin` in `editors/jetbrains`. Both need Go.

6. Quit every other Troth from its icon. Start that `troth.exe` and read
   Settings, About: the version and the commit must be those of the tag.
7. Publish the release on GitHub for that tag, named "Troth <number>", with the
   same files as the release before it: `troth.exe`, its zip, the editor
   plugins and `SHA256SUMS.txt` over all of them. Mark it as a pre-release
   while Troth is a beta; the check for a newer version counts pre-releases,
   and leaves out drafts.

A release that is published is what running copies are told about, within a
day. To take one back, delete the release or make it a draft.