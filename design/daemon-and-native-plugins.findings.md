# Findings: editor plugins on one shared daemon

One review round by another model (Astra), from the source alone, of the plan as first committed in `7ebde17`. It gave 14 blockers, 29 should-fix items and 7 nits. The blockers were checked against the code or the plan's text before the plan was changed; for the rest, those marked "read" were.

## Blockers

| # | Claim | Result | Where |
|---|---|---|---|
| B1 | The language link would change scope | Partly accepted: it may only choose among whole approved targets. Confirming each choice in Troth is not taken; it is the user's decision | 1.7, Q2 |
| B2 | A further database is not an approved target | Confirmed: a target is one database with its exact further ones | 1.7 |
| B3 | A request for one file approves the root | Confirmed; a known decision, which the request must say first | 1.11 |
| B4 | Rights come after the boundary they protect | Confirmed | 3.1 |
| B5 | Tabs have no owner | Confirmed: found by id alone | 3.2, 3.3 |
| B6 | Saving replaces the whole list | Confirmed | 3.5 |
| B7 | A rollback after two minutes cannot always be promised | Confirmed: a commit under way cannot be taken back | 3.15 |
| B8 | A lost answer is not a dead daemon | Confirmed | 3.4, 3.16 |
| B9 | The single-instance message cannot carry a handover | Confirmed: "activate" is its only message | 3.11 |
| B10 | Changing a connection ends other clients' work | Confirmed in the core: deleting or a new address disconnects at once | 3.6 |
| B11 | Pairing was not specified | Confirmed. Malware running as the same user stays outside, as the plan says | 4.2, 4.3, 4.14 |
| B12 | Rights had no limits by database | Confirmed | 4.5, 6.4 |
| B13 | The desktop's check does not hold a run to reading | Confirmed: a writable database passes at once | 6.1 |
| B14 | What runs was not tied to what was shown | Confirmed: in a program file the preview takes the whole string | 6.3 |

## Should-fix and nits

- **Taken into the plan:** S1–S11 (1.1–1.14), S12 read, S13 read, S14–S19 (2.2–2.12), S20–S25 (3.7–3.21), S26, S27 (4.6, 4.14, 4.15), S28 (5.3), S29 (6.5, 6.8), N1–N7.
- **S13 is a fault in 0.6.0**, not only in the plan: VS Code's Complete Here does not check that the text is unchanged after the choice (2.2).
- **Not known until tried in the editors:** S19, N6, and how each editor keeps secrets and trust.

Items 2.8 (snippets) and 2.9 were added after the review.

After the review the user decided that a plugin alone must be enough and that switching between applications should end (3.10–3.12, 4.2, 4.8–4.13, 5.6). That part has not been reviewed; it widens what a paired plugin may do, so it goes into the review that ends phase 4.
