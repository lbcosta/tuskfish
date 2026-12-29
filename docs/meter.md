# The meter

`meter` compares two ways of building the same features: with tuskfish and with plain Claude Code. It follows the measurement protocol, which is frozen, and it never shows one flow against the other before the end.

The measurements live in `~/.local/share/tuskfish-meter` (or `METER_DIR`), never in this repository nor in the app's. The folder may be a private Git repository; the meter refuses one that it cannot confirm as private.

## Once

1. `meter init` creates the folder and freezes the price table.
2. Write `config.json` in that folder:

```json
{
  "dockerfile": "Dockerfile",
  "port": 8080,
  "home_text": "text of the first screen",
  "data_path": "/data",
  "sample_data": "sample",
  "models": {
    "planner": { "model": "exact-name", "effort": "high" },
    "builder": { "model": "exact-name", "effort": "medium" },
    "writer": { "model": "exact-name", "effort": "high" },
    "reviewer": { "model": "exact-name", "effort": "high" },
    "runner": { "model": "exact-name", "effort": "medium" }
  }
}
```

`planner` and `builder` must be the same as in the app's `workflow.yaml`. The first use freezes all five. `sample` is a folder with made-up data that the app can open.

## Each feature

| Step | tuskfish | Simple flow |
| --- | --- | --- |
| Before | `meter request`, `meter script 07`, `meter collect -container` | the same request and script |
| Open | `meter start 07 tuskfish -repo DIR` | `meter start 07 simple -repo DIR` |
| Build | `tuskfish chat -meter 07` and the usual commands | `meter session 07 -repo DIR` |
| You asked for a fix on the pull request | `meter correction 07 tuskfish` | `meter correction 07 simple` |
| You had a new idea | `meter change 07`, and `meter script 07` if it contradicts the request | |
| Merge | `meter finish 07 tuskfish -repo DIR` | `meter finish 07 simple -repo DIR` |

The session of the simple flow has auto mode off, so both flows work from the same list of allowed actions. A command on the list runs without a question, in plan mode too; anything else is refused without one.

`finish` keeps the conversations, the code, the image and the cost, for tuskfish also the whole branch of the feature, and proves that the saved version opens without internet.

## The hidden script

`meter script` has one Claude session write ten checks from the request and another one review them. Neither sees the app. Do not open the file. The first feature has no earlier function to check, so it gets eight checks of the request instead of six.

At the end of the pilot, `meter difficulty` runs the scripts of its last two features and answers only yes or no, and `meter limit` converts half of the weekly quota into dollars of the price table.

## The verdict

After the tiebreak: `meter accept`, then `meter run` for each feature. The six requests of the extra round and their scripts come before the first `meter verdict`, which says only whether that round is needed. Then `meter judge` shows each failure, and one in ten of the checks that passed, without the name of the flow. The last `meter verdict` gives the answer.

The verdict of each step of tuskfish (which one finds errors that no other finds) is not built yet.
