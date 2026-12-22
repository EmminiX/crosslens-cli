# The audit dashboard

`crosslens report --format html` writes the audit as one self-contained HTML file. Open it in any
browser, on any machine, with no server, no account and no network: the fonts, the script and the
report data are all inside the file. Nothing is sent anywhere, and the page works without
JavaScript for the first screen.

This tree is text-only (the leak gate refuses every file that is not decodable text), so this
guide carries no screenshots. Run the demo below and the page itself is the picture.

## Make the file

After an audit has converged, name the run and the format:

```sh
crosslens report --run <id> --format html                     # the page on stdout
crosslens report --run <id> --format html --out report.html   # the page in a file
```

The file lands wherever `--out` says, the same convention as the md, json and sarif formats. To
compare against an earlier audit, give the previous report:

```sh
crosslens report --run <id> --format html --compare old-report.json --out report.html
```

To try the dashboard right now, before running any audit of your own, build the committed fixture
audit offline and open its dashboard (needs go, git and jq):

```sh
bash acceptance/dashboard-demo.sh
```

The demo writes `crosslens-dashboard-demo.html` in the current directory and opens it on macOS. It
calls no model and touches no network.

## What each part means

The page has five views. The top navigation carries a counter of the findings to act on.

### At a glance

The verdict first: how many findings are urgent, and the one to start with. The three counters
below split the findings by what the re-read decided: to act on, to settle, set aside. "How this
result took shape" traces the claims from both passes to the final list, and the assurance line
states the review level the run reached. The page never claims a project is safe; a run with no
kept findings says to check the scope.

### Fix first

Every finding that was kept, ranked by severity, each with its file, its line range and its
decision. Open one to read the claim, the evidence span, what each pass said, the re-read decision
and the tool receipts behind it.

### Coverage

What each pass declared it read, and what the tool actually served, so the edges of the audit are
visible, not implied. Files outside the audit are listed with the reason.

### The audit

How the audit ran: the passes, the models, the spend the tool measured, and the run details. The
report states the review level; it does not give a confidence percentage.

### Hand off

A team brief in Markdown and the original JSON report, saved from the page, for sharing with a
development team.

## The three extras

**Filter.** On the Fix first view, the toolbar narrows the list by decision group (to act on, to
settle, set aside) and by severity level (P0 to P3). A view with no findings says so.

**Copy fix brief.** Every finding in depth has a Copy fix brief button. It copies a short plain
text brief, ready to paste into any coding agent or issue:

```
crosslens A-0001 · P1 · Export route returns any record by id
File: service/objects.py:17-22
Claim: The export route loads a record by the id in the path and returns it with no ownership check...
Evidence: record = models.get(object_id)
```

**Compare.** With `--compare old-report.json`, each finding is marked New, Still open, or absent
from the current list when it was fixed. The summary line counts all three against the older run.
Findings are matched by id, so this works between audits of the same project.

## On a phone

The page reflows to one column at phone width; nothing needs sideways scrolling.

## Keyboard and themes

Every control is reachable with the tab key, and the tab list of a finding in depth also answers
the arrow keys. The theme button in the header switches light and dark; the page follows the
system preference until then, and it respects the reduced-motion setting.
