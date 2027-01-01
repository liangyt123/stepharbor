# Robot Lab trace viewer

Open `index.html` directly in a desktop or mobile browser. No server, build,
network, package install, or model access is required. The built-in two-scene
sample is synthetic and is not evidence of a model run. Select **导入本地 JSON**
to replace the imported reports with a new batch while retaining the sample in
the report picker. Invalid input preserves the active report, scene and frame.
The viewer does not run the simulator, send prompts, or control hardware.

## Input contract

Import a local UTF-8 `robot-lab/v1` JSON document with a declared `planner`
(`recorded-llm`, `live-llm` or `scripted`) and `episodes`. Each episode
contains a `name`, positive integer `goal`, and ordered `frames`. Frame
coordinates are one-dimensional integer grid cells. `predicted` lies inside
`[low, high]`; the actual result is `after`. A `gate_cell` of −1 means
there is no gate. `clearance` is the offered sensor reading, not ground truth,
particularly when `observation` is `stale`. A reduced movement counts as a
`veto` unless movement was simply clipped at the goal. `replan` is the report's own
record; the viewer does not decide when replanning is safe. Planner labels are
as declared in the JSON, not authenticated provenance.

Playback defaults to paused; use **播放**, **上一帧**, **下一帧** or the timeline.
The Actual lane shows movement from before to after; the Prediction lane shows the
estimate and its interval. Tick identity is from the report, independent of the
frame's position in the timeline. Intervals are shown directly, not inferred.
An actual coordinate outside the interval is shown as such even when the action
was legitimately vetoed; the UI does not attribute all misses to the model.

Input is bounded to 4 MiB per batch, eight files, 64 episodes per file, 20,000
frames per file, and 2,048 characters per reason. The viewer constructs elements
from known fields and displays imported text as text, never as markup. It makes
no network requests and intentionally does not store imports across reloads.

## Optional browser verification

For contributors with the Playwright JavaScript module and Chromium installed:
run `node examples/robot-system1/viewer/smoke.cjs` from a Node environment
where Playwright resolves. Set `CHROME_BIN` for a non-default Chromium binary
and `VIEWER_TRACE` to also import a local simulator-generated report. Tests
open the page via a file URL and exercise both desktop and mobile viewports.
