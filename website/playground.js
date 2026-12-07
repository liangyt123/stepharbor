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

(() => {
  "use strict";
  const zh = document.documentElement.lang === "zh-CN";
  const tr = (en, cn) => zh ? cn : en;
  const root = document.querySelector("#model-lab");
  const source = "https://github.com/liangyt123/stepharbor/blob/main/";
  if (!root) return;
  const $ = id => root.querySelector("#" + id);
  // Illustrative traces, not an implementation of the scheduler.
  const models = {
    Task: {
      why: tr("One typed durable operation; a retry can resume from a saved checkpoint.", "单个类型化持久任务；重试可以从已保存检查点继续。"),
      nodes: [tr("Submit", "提交"), tr("Claim", "领取"), tr("Checkpoint", "检查点"), tr("Result", "结果")],
      steps: [
        [[0], tr("Accept one task.", "接收一个任务。")],
        [[1], tr("Worker claims the task.", "Worker 领取任务。")],
        [[2], tr("Commit progress with a fenced transition.", "通过围栏状态迁移保存进度。")],
        [[3], tr("Publish the terminal result.", "发布终态结果。")]
      ], doc: "examples/quickstart/task/main.go"
    },
    Workflow: {
      why: tr("Typed stages, explicit decisions and asynchronous waits.", "类型化阶段、显式分支与异步等待。"),
      nodes: [tr("Validate", "校验"), tr("Await callback", "等待回调"), tr("Settle", "结算"), tr("Receipt", "回执")],
      steps: [
        [[0], tr("Validate business input.", "校验业务输入。")],
        [[1], tr("Persist the wait; release the worker.", "持久化等待并释放 Worker。")],
        [[2], tr("Callback resumes the eligible stage.", "回调恢复后继阶段。")],
        [[3], tr("Commit result and finish.", "提交结果并结束。")]
      ], doc: "examples/payment/README.md"
    },
    DAG: {
      why: tr("Append nodes dynamically; readiness follows dependencies, not a global wave.", "动态追加节点；按依赖就绪准入，不需要全局批次屏障。"),
      nodes: ["A", "B", "C ← A", "D ← B,C"],
      steps: [
        [[0,1], tr("A and B execute independently.", "A、B 独立执行。")],
        [[2], tr("A succeeds; append C and admit it while B is still running.", "A 完成；动态追加并准入 C，B 仍在运行。")],
        [[2], tr("C succeeds; D still waits for B.", "C 完成；D 仍等待 B。")],
        [[3], tr("B succeeds; D joins both parents and the graph is sealed.", "B 完成；D 汇聚两个父节点，图被封闭。")]
      ], doc: "examples/deep-research/README.md"
    },
    Tree: {
      why: tr("Recursive spawn/join expresses ownership of child work.", "递归派生与汇聚表达子任务归属。"),
      nodes: [tr("Root", "根任务"), tr("Child A", "子任务 A"), tr("Child B", "子任务 B"), tr("Grandchild", "孙任务"), tr("Join", "汇聚")],
      steps: [
        [[0], tr("Root spawns child tasks.", "根任务派生子任务。")],
        [[1,2], tr("Children become eligible.", "子任务就绪。")],
        [[3], tr("Child A spawns its own child.", "A 继续派生孙任务。")],
        [[4], tr("Collect child results through recursive joins.", "递归汇聚子任务结果。")]
      ], doc: "examples/deep-research/README.md"
    },
    Search: {
      why: tr("Generate, evaluate, prune and stop within a domain-defined budget.", "在业务定义预算内生成、评估、剪枝并停止。"),
      nodes: [tr("Generate", "生成"), tr("Candidate A", "候选 A"), tr("Candidate B", "候选 B"), tr("Candidate C", "候选 C"), tr("Next round / stop", "下一轮 / 停止")],
      steps: [
        [[0], tr("Generate a bounded set of candidates.", "生成有限候选。")],
        [[1,2,3], tr("Evaluate candidates.", "评估候选。")],
        [[2], tr("Keep B under the illustrative ranking policy; prune A and C.", "示意排序策略保留 B，剪去 A、C。")],
        [[4], tr("Update state; continue or stop at the budget.", "更新状态，在预算内继续或停止。")]
      ], doc: "examples/auto-optimizer/README.md"
    },
    FanOut: {
      why: tr("Split one batch into independent bounded parallel calls, then collect.", "单轮有界并行分发并归集结果。"),
      nodes: [tr("Split", "拆分"), "A", "B", "C", tr("Collect", "归集")],
      steps: [
        [[0], tr("Split the input into a batch.", "将输入拆成批次。")],
        [[1,2], tr("Admit two calls under the example concurrency limit.", "按示意并发上限准入两个调用。")],
        [[3], tr("A slot opens; admit C.", "释放一个槽位，准入 C。")],
        [[4], tr("Collect all results.", "归集所有结果。")]
      ], doc: "examples/group-chat/README.md"
    }
  };
  let step = -1;
  function render() {
    const model = models[$("lab-model").value];
    $("lab-explain").textContent = model.why;
    $("lab-source").href = source + model.doc;
    const active = step < 0 ? [] : model.steps[step][0];
    $("lab-nodes").replaceChildren(...model.nodes.map((label, i) => {
      const node = document.createElement("div");
      node.className = "pg-node";
      node.dataset.state = active.includes(i) ? "running" : "idle";
      const strong = document.createElement("strong");
      strong.textContent = label;
      node.append(strong);
      return node;
    }));
    $("lab-event").textContent = step < 0 ? tr("Ready to step through the illustrative trace.", "准备就绪，逐步查看示意轨迹。") :
      (step + 1) + " / " + model.steps.length + " · " + model.steps[step][1];
    $("lab-step").disabled = step >= model.steps.length - 1;
    $("lab-reset").disabled = step < 0;
  }
  $("lab-model").addEventListener("change", () => { step = -1; render(); });
  $("lab-step").addEventListener("click", () => { step++; render(); });
  $("lab-reset").addEventListener("click", () => { step = -1; render(); });
  render();
})();

(() => {
  "use strict";
  const container = document.querySelector("#plugin-catalog");
  const status = document.querySelector("#plugin-status");
  if (!container || !status) return;
  const zh = document.documentElement.lang === "zh-CN";
  // Published by CI from plugins/catalog.json in the same checkout.
  fetch("plugin-catalog.json").then(response => {
    if (!response.ok) throw Error("catalog unavailable");
    return response.json();
  }).then(catalog => {
    if (catalog.version !== 1 || !Array.isArray(catalog.plugins)) throw Error("invalid catalog");
    const cards = catalog.plugins.map(plugin => {
      if (!/^[a-z0-9-]+$/.test(plugin.name) || !Array.isArray(plugin.capabilities)) throw Error("invalid plugin");
      const card = document.createElement("article");
      card.className = "card";
      const h = document.createElement("h3");
      h.textContent = plugin.name;
      const p = document.createElement("p");
      p.textContent = plugin.description;
      const tags = document.createElement("p");
      tags.className = "note";
      tags.textContent = plugin.status + " · " + plugin.capabilities.join(" · ");
      const link = document.createElement("a");
      link.href = "https://github.com/liangyt123/stepharbor/blob/main/plugins/" + plugin.name + "/README.md";
      link.textContent = zh ? "插件文档 ↗" : "Plugin documentation ↗";
      card.append(h, p, tags, link);
      return card;
    });
    container.replaceChildren(...cards);
    status.textContent = zh ? "当前发布目录：" + cards.length + " 个插件（能力描述来自原始目录）" : cards.length + " plugins in the published catalog.";
  }).catch(() => {
    status.textContent = zh ? "发布目录暂不可用，请使用上方权威目录链接。" : "Published catalog unavailable; use the authoritative catalog link above.";
  });
})();
