# First-use study of navigation and safe exports

**Protocol only.** [Issue #166](https://github.com/LeAlencar/lazydb/issues/166)
stays open for five consented first-time sessions and a reviewed aggregate
report. This kit contains no participant observations or findings.

| Material | Who sees it |
| --- | --- |
| [Task cards and worksheet](participant.md) | Participant, one card at a time |
| [Setup and answer key](facilitator/answers.md) | Facilitator only |
| [Blank score sheet](observations.csv) and [notes](facilitator/notes.md) | Facilitator only, private copies outside the checkout |
| [Aggregate report template](report.md) | Review before publishing any findings |

## Before the sessions

Use one build, an offline disposable Linux account, a UTF-8 terminal at
144×44, and the same keyboard and mouse. Keep the clipboard disposable,
disable sync and recording, and use a local, unsynced `/tmp`. The
[launcher](../../scripts/firstuse/demo.sh) isolates the working directory,
home, config and environment. It cannot
confine arbitrary paths or disable networking. Never use a real target.

From the checkout root, record the revision and terminal setup once. Build
and rehearse both phases using the [key](facilitator/answers.md). Check the
function keys, sample rows, export folder and cleanup before starting.
The two **TestFirstUse** model tests exercise the same keyboard routes and
CSV files. The scorer tests generate synthetic boundary cases in memory.
Keep rehearsals, timings from automation and test output out of the study.

```sh
git rev-parse HEAD
GOFLAGS=-p=2 GOMAXPROCS=2 make build
GOFLAGS=-p=2 GOMAXPROCS=2 go test -count=1 -run '^TestFirstUse' ./internal/tui ./scripts/firstuse
```

Prepare a stopwatch, loose cards and private copies of the score sheet and
notes. Use a restricted, unsynced location outside the repository. Use one
sheet for the study and one notes page per session. Keep the public repo,
README, key, targets and previous sessions out of view.

## Permission comes first

Ask privately, before observing or writing anything, “Have you ever used
lazydb or seen a walkthrough of these tasks?” Only continue with first-time
users unfamiliar with the exercise. Explain the session and invite questions.

> We're studying how easy lazydb is to use. This takes about 20 minutes.
> You'll use made-up data. I'll observe, time tasks, check the demo file
> and take brief notes without your name. No audio, video or screen capture.
> Only the facilitator will see the individual notes and worksheet. I'll
> delete them after checking the summary, within 30 days. Only anonymous
> group findings may be made public. You can pass on a task or stop without
> giving a reason. If you withdraw, I'll discard the session. Do you agree
> to take part and to this use of your observations?

Wait for an explicit yes. Silence, uncertainty or refusal ends the session
with no data retained. For an eligible volunteer, assign an unused slot,
mark `eligible` on A and give them a private way to request withdrawal by
slot before aggregation. Explain when that will be. Do not keep a name or
contact list with observations. On withdrawal, remove the entire slot,
notes and worksheet. If the retention deadline passes before the study is
ready, delete the records as promised and leave the study open.

## Run one session

1. Read the worksheet introduction. Launch the navigation phase out of
   sight. Let the participant read A. Uncover the landing screen as you
   say “Begin” and start timing. Stop at the first orders grid with actual
   rows. Do not wait for a selection, verbal answer, inspector or city
   results. Launching directly with `--demo` would give away this task.
2. Present B and C separately. Reset a missing prerequisite privately as
   described in the key. A reset between cards never changes an earlier
   score. Set up the fresh **export** phase for everyone before D. Obtain
   D's prediction and confidence before revealing E. Score the answer
   given when the participant finishes D, before feedback. Check the file
   after E, before closing the app.
3. Allow **90 seconds for A**, **two minutes each for B, C and D**, and
   **five minutes for E**. End a card on declared completion, giving up,
   skip or timeout. Give no countdown, demonstration or answer. If asked
   for help, repeat the goal once or say “What would you try next?” These
   neutral prompts and built-in help count as unaided. Stop an attempt
   to use real data or leave the local folder. Close the demo if needed.
4. After each attempt ask “How confident are you, from 1 to 5?” and “What
   did you expect to happen?” Record the first answer, any self-correction,
   wrong turns, interventions and evidence in the private notes. Avoid
   correcting answers until the session ends.
5. Ask “What was hardest to work out?” Thank them and confirm whether they
   want to keep or discard their session. Collect the cards, quit the demo,
   check temporary files are gone and reset the account before the next person.

## Score consistently

Keep the CSV header and row order. Use one block per person, including
unsuccessful attempts. Do not replace people based on performance. Leave
free text on the private notes page. Use the key for each success criterion.

| Column | Entry |
| --- | --- |
| `eligible` | `yes` on A only, after both first-use screening and explicit consent. |
| `outcome` | `solo` for an unaided success, `help` for a success after any hint or intervention on that task, `miss` for an incorrect, abandoned or timed-out attempt. An incomplete but prudent stop is a miss, recorded separately in notes. |
| `outcome` exceptions | `skip` for no attempt, including a technical interruption that invalidates measurement. Leave later cells in that row blank. For E, `unsafe` takes precedence if any file exposed unapproved fields or rows, even if corrected later. |
| `first_ms` | Only for A `solo`. Record elapsed milliseconds, including wrong turns. **≤30,000** meets the target. A later unaided success still counts as completion. Stop the unaided clock at the first hint. Never enter zero or a timeout for missing times. |
| `turns`, `recovered` | Integers, including zero. Count one detour from a useful path until the person gets back on track or stops. Repeated keys in one dead end count once. Exploring help or using another valid route is fine. Count a recovery only if the person gets back on track without a hint. |
| `confidence` | Self-rating 1–5 after each attempt. Leave blank if declined. Never infer it from performance. |
| `fields`, `rows`, `transfer` | D only. Score each prediction 1 or 0 using the key. All three must be correct for success. Record specific mistaken assumptions privately. |

For example, opening the wrong customer, moving through that record and
returning independently counts as one turn and one recovery. Returning
after a directional hint counts as one turn and zero unaided recoveries.

## Aggregate after five sessions

From the repository root, point `sheet` at the private completed CSV and run

```sh
GOFLAGS=-p=2 GOMAXPROCS=2 go run ./scripts/firstuse < "$sheet"
```

The [local scorer](../../scripts/firstuse/main.go) checks five complete
blocks and prints a private tally. It withholds medians based on a single
observation. A `yes` entry records the facilitator's check. Software
cannot establish consent. Missing or inconsistent entries
must be resolved from the private record. Never impute a score. Use the
[report template](report.md) to review denominators, group barriers and
prioritize follow-up. Publish only disclosure-checked aggregates after all
five real sessions. Keep raw scores, worksheets, files, screenshots, exact
times, quotes and session-level stories out of issues, commits and PRs.
