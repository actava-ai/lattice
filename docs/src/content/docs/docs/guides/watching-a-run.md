---
title: "Watching a run"
description: "Time limits, pause rules and the reports a running campaign sends you."
---

The runner watches a running campaign for you and reports to whoever started it (the grid's Claude, or your admiral), so nobody has to poll `lattice campaign status`. In a grid, lattice types one line into the Claude on the left when a report arrives, once Claude is idle and its input box is empty. Claude then reads the report and tells you. If you quit that Claude and start it again by hand in the shell it leaves (`claude -c`), no line is typed until you open the grid again (`lattice grid --name NAME`). All keys go in `[campaign]`; `unit_time` and `unit_time_max` also go in a `[unit.x]` of their own.

| Key | Default | Does |
|---|---|---|
| `unit_time = "120m"` | none | Until then a running unit's cell shows how long it has run of it (`41m of 2h`). Past it the unit is overtime: the time turns to the waiting colour (`2h03m of 2h`), and you get one report an attempt: `overtime: <unit> running 2h03m of 2h; <its last line>` |
| `unit_time_max = "180m"` | none | At it the attempt is stopped and fails with `timed out after 3h`; the unit's retries apply as for any failure |
| `pause_on_fail = ["reflect-*"]` | none | When a unit whose name or group matches fails out of retries, the campaign pauses, as `lattice campaign pause` does, and you get a report with the unit and why it failed |
| `pause_on_fail_rate = "0.5"` | none | Pause when more than this share of the last 10 attempts failed (counted from the last resume) |
| `fail_burst = "5"` | 5 | A report when this many attempts fail within 10 minutes, or more than half of the last 10 do, naming the causes; then none for 30 minutes. `"0"` turns it off |

Each wave's end also gets one report of a few lines: its units done, failed and skipped, its spend and the campaign's, how many still run and wait, its open findings (★ for one flagged high) and its most common failure causes. A wave is a `[unit.x]` group when any group has more than one unit, else a layer of needs (the units that need nothing, then those that need only them, and so on). The last wave's end is the campaign's end, which has its own report.

A report that is sent once stays sent when the runner starts again (`lattice campaign resume`, or a retry of an ended campaign): you are not told twice of the same attempt's overtime or stall, and a failure burst keeps its 30 quiet minutes.

When a worker pod's sandbox ends, Lattice drops the pod and you get one report for it, whether the runner, an open grid or a `lattice pool` command noticed it first; pods of one campaign that end together share a report. While a runner drives the campaign, the pod's units run again and another pod can start. If the campaign is paused, has no runner or has ended, the report says so: nothing runs those units again until `lattice campaign resume <id>`.

```toml
[campaign]
pool = "science"
unit_time = "2h"
unit_time_max = "3h"
pause_on_fail = ["reflect"]

[unit.reflect]
unit_time = "30m"          # this group's own soft limit; it keeps the 3h hard one
goal = "Read the round's results and write what to try next."
```

`lattice campaign status` prints the limits and rules in one line, such as `units overtime at 2h, stopped at 3h, pauses when reflect fails`. In the grid, `?` lists them under the keys.
