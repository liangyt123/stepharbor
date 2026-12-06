(() => {
  "use strict";
  const zh = document.documentElement.lang === "zh-CN";
  const tr = (en, cn) => zh ? cn : en;
  const root = document.querySelector("#playground");
  if (!root) return;
  const $ = selector => root.querySelector(selector);
  const workers = Array.from(root.querySelectorAll("[data-worker]"));
  const states = {
    idle: tr("Idle", "空闲"), ready: tr("Ready", "就绪"), running: tr("Running", "执行中"),
    waiting: tr("Waiting", "等待汇聚"), retry: tr("Retry pending", "等待重试"),
    done: tr("Completed", "完成"), cancelled: tr("Cancelled", "已取消")
  };
  let generation = 0, timers = new Set(), active = false, jobs = [], inflight = 0, completed = 0, retries = 0;
  const log = message => {
    const item = document.createElement("li");
    item.textContent = message;
    const list = $("#pg-log");
    list.insertBefore(item, list.firstChild);
    while ($("#pg-log").children.length > 18) list.removeChild(list.lastElementChild);
  };
  function paint(node, state) {
    node.dataset.state = state;
    node.querySelector(".pg-state").textContent = states[state];
  }
  function later(ms, fn) {
    const current = generation;
    const id = setTimeout(() => {
      timers.delete(id);
      if (current === generation && active) fn();
    }, ms);
    timers.add(id);
  }
  function stopTimers() {
    generation++;
    timers.forEach(clearTimeout);
    timers.clear();
  }
  function stats() {
    $("#pg-running").textContent = inflight;
    $("#pg-completed").textContent = completed + " / 4";
    $("#pg-retries").textContent = retries;
    $("#pg-start").disabled = active;
    $("#pg-cancel").disabled = !active;
    $("#pg-mode").disabled = active;
    $("#pg-parallel").disabled = active;
  }
  function reset() {
    stopTimers();
    active = false;
    jobs = [];
    inflight = completed = retries = 0;
    [$("#pg-parent"), ...workers, $("#pg-join")].forEach(n => paint(n, "idle"));
    $("#pg-log").textContent = "";
    log(tr("Ready. Select a scenario and run.", "准备就绪。选择场景并运行。"));
    stats();
  }
  function pump() {
    if (!active) return;
    const limit = Number($("#pg-parallel").value);
    while (inflight < limit) {
      const index = jobs.findIndex(j => j.state === "ready");
      if (index < 0) break;
      const job = jobs[index];
      job.state = "running";
      job.attempt++;
      inflight++;
      paint(workers[index], "running");
      log(tr("Claim child ", "领取子任务 ") + (index+1) + tr(" · attempt ", " · 尝试 ") + job.attempt);
      later(850 + index * 190, () => {
        inflight--;
        if (index === 1 && job.attempt === 1 && $("#pg-mode").value === "retry") {
          job.state = "retry";
          retries++;
          paint(workers[index], "retry");
          log(tr("Child 2 failed transiently; retry scheduled.", "子任务 2 暂时失败，已安排重试。"));
          later(850, () => {
            job.state = "ready";
            paint(workers[index], "ready");
            pump();
          });
        } else {
          job.state = "done";
          completed++;
          paint(workers[index], "done");
          log(tr("Committed child receipt ", "提交子任务回执 ") + (index+1));
        }
        stats();
        if (completed === jobs.length) {
          paint($("#pg-parent"), "running");
          paint($("#pg-join"), "running");
          log(tr("WaitAll resolved; parent resumes.", "WaitAll 满足，父任务恢复。"));
          later(650, () => {
            paint($("#pg-parent"), "done");
            paint($("#pg-join"), "done");
            log(tr("Final result committed.", "最终结果已提交。"));
            active = false;
            stats();
          });
        } else {
          pump();
        }
      });
    }
    stats();
  }
  function start() {
    if (active) return;
    reset();
    active = true;
    paint($("#pg-parent"), "running");
    log(tr("Submit root; claim initial step.", "提交根任务，领取初始步骤。"));
    stats();
    later(600, () => {
      jobs = workers.map(() => ({state:"ready", attempt:0}));
      paint($("#pg-parent"), "waiting");
      paint($("#pg-join"), "waiting");
      workers.forEach(n => paint(n, "ready"));
      log(tr("Atomic wait + spawn: four child tasks.", "原子等待与派生：4 个子任务。"));
      pump();
    });
  }
  function cancel() {
    if (!active) return;
    stopTimers();
    active = false;
    inflight = 0;
    jobs.forEach((job,i) => {
      if (job.state !== "done") {
        job.state = "cancelled";
        paint(workers[i], "cancelled");
      }
    });
    paint($("#pg-parent"), "cancelled");
    paint($("#pg-join"), "cancelled");
    log(tr("Root cancellation fences outstanding children; committed receipts remain.", "根任务取消：未完成子任务被围栏阻止，已提交回执保留。"));
    stats();
  }
  $("#pg-start").addEventListener("click", start);
  $("#pg-cancel").addEventListener("click", cancel);
  $("#pg-reset").addEventListener("click", reset);
  reset();
  $("#pg-reset").disabled = false;
  $("#pg-status").textContent = tr("Ready — choose a scenario and press Run.", "准备就绪 — 选择场景后点击运行。");
})();
