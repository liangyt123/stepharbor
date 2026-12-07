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
  if (!root) return;
  const $ = id => root.querySelector("#" + id);
  const source = "https://github.com/liangyt123/stepharbor/blob/main/";
  // Explicit snapshots of illustrative scenarios, not another execution engine.
  // '-' = not yet created; no node or incident edge is rendered.
  const frame = (states, en, cn, phase = "active") => ({states: states.split(" "), event: tr(en, cn), phase});
  const models = {
    Task: {
      why: tr("One durable task, retry and fenced result. Boxes show the lifecycle of the same task, not four jobs.", "单个持久任务、重试和围栏结果；方框是同一个任务的生命周期，不是四个独立任务。"),
      nodes: [[tr("Submit","提交"),180,30],[tr("Attempt","执行尝试"),180,100],[tr("Retry","重试"),180,170],[tr("Result","结果"),180,240]],
      edges: [[0,1],[1,2],[2,3]], doc: "examples/quickstart/task/main.go",
      frames: [
        frame("done ready waiting waiting","Submit one typed operation.","提交一个类型化操作。"),
        frame("done running waiting waiting","A worker claims the task.","Worker 领取任务。"),
        frame("done failed retry waiting","Transient failure; retry according to policy.","暂时失败，按策略等待重试。"),
        frame("done failed running waiting","A new attempt obtains a valid lease.","新的执行尝试获得有效租约。"),
        frame("done failed done done","Commit a fenced terminal result; the failed attempt remains historical.","提交受围栏保护的终态结果；失败尝试仍是历史记录。","done")
      ]
    },
    Workflow: {
      why: tr("Typed stages, durable asynchronous waits and a chosen branch.", "类型化阶段、持久异步等待和分支决策。"),
      nodes: [[tr("Validate","校验"),180,30],[tr("Callback","回调等待"),180,95],[tr("Settle","结算"),90,165],[tr("Reconcile","对账"),270,165],[tr("Receipt","回执"),180,235]],
      edges: [[0,1],[1,2],[1,3],[2,4],[3,4]], doc: "examples/payment/README.md",
      frames: [
        frame("running waiting waiting waiting waiting","Validate the order.","校验订单。"),
        frame("done waiting waiting waiting waiting","Persist callback wait; release the worker.","持久化回调等待，释放 Worker。"),
        frame("done done running skipped waiting","Callback succeeds; choose settlement rather than reconciliation in this scenario.","回调成功；本场景选择结算分支，不进入对账。"),
        frame("done done done skipped running","Settlement completes; record the receipt.","结算完成，记录回执。"),
        frame("done done done skipped done","Publish the result of the chosen branch.","发布所选分支的结果。","done")
      ]
    },
    DAG: {
      why: tr("Append-only graph, two concurrent slots, independent dependency release. Seal closes topology, not execution.", "只追加的依赖图，两个并发槽位，依赖独立释放。Seal 关闭拓扑，不等于执行完成。"),
      nodes: [["A",90,38],["B",270,38],["C",90,125],["D",180,215]],
      edges: [[0,2],[1,3],[2,3]], doc: "src/dag/README.md",
      frames: [
        frame("ready ready - -","Create an open graph with independent A and B.","Create：创建开放图，加入独立节点 A、B。","open"),
        frame("running running - -","Claim A and B concurrently.","A、B 同时执行。","open"),
        frame("done running running waiting","A succeeds. Append C (depends on A), then D (depends on B and C); C can run while B is still running.","A 完成。Append C（依赖 A）和 D（依赖 B、C）；C 无需等待 B 即可执行。","open"),
        frame("done running done waiting","C succeeds; D still waits for B.","C 完成，D 仍等待 B。","open"),
        frame("done running done waiting","Seal: reject future appends, keep current nodes executing.","Seal：禁止继续追加，现有节点继续执行。","sealed"),
        frame("done done done running","B succeeds. Both parents of D succeeded; D is admitted.","B 完成，D 的两个父依赖均成功，D 准入执行。","sealed"),
        frame("done done done done","D succeeds. All nodes terminal AND graph sealed: completed.","D 完成。所有节点已终止且图已封闭，整图完成。","done")
      ],
      failure: [
        frame("running running - -","A and B execute independently in an open graph.","开放图中 A、B 独立执行。","open"),
        frame("done running running waiting","A succeeds; append C and D. C runs independently.","A 完成，追加 C、D，C 独立执行。","open"),
        frame("done running failed blocked","C fails terminally; D is blocked, but unrelated B continues.","C 最终失败，D 被阻塞，无关节点 B 继续执行。","open"),
        frame("done running failed blocked","Seal prevents further expansion; B continues.","Seal 停止拓扑扩展，B 继续执行。","sealed"),
        frame("done done failed blocked","All nodes terminal and sealed; graph is finished with failed/blocked nodes, not a successful result.","所有节点终止且图已封闭；整图结束，但存在失败和阻塞节点，不是成功结果。","failed")
      ]
    },
    Tree: {
      why: tr("Recursive ownership and joins. Edges denote parent/child ownership, not DAG dependencies.", "递归任务归属与汇聚；连线表示父子归属，而非 DAG 前置依赖。"),
      nodes: [[tr("Root","根任务"),180,38],[tr("Child A","子任务 A"),90,125],[tr("Child B","子任务 B"),270,125],[tr("Grandchild","孙任务"),90,215]],
      edges: [[0,1],[0,2],[1,3]], doc: "examples/deep-research/README.md",
      frames: [
        frame("running - - -","Root plans its work.","根任务执行规划。"),
        frame("waiting running running -","Root spawns A and B and waits for their receipts.","根任务派生 A、B 并等待回执。"),
        frame("waiting waiting running running","A spawns its own child and waits; B keeps running.","A 派生孙任务并等待；B 继续运行。"),
        frame("waiting running done done","Grandchild and B finish; A resumes its join.","孙任务和 B 完成，A 恢复并汇聚。"),
        frame("running done done done","A finishes; root resumes.","A 完成，根任务恢复。"),
        frame("done done done done","Root collects results; tree completes.","根任务归集结果，任务树完成。","done")
      ]
    },
    Search: {
      why: tr("Bounded candidate generation, evaluation, selection and stopping. Pruned candidates are not runtime failures.", "有界候选生成、评估、筛选及停止；剪枝不代表运行失败。"),
      nodes: [[tr("Generate","生成"),180,30],["A",60,103],["B",180,103],["C",300,103],[tr("Refine B","细化 B"),180,175],[tr("Stop","停止"),180,245]],
      edges: [[0,1],[0,2],[0,3],[2,4],[4,5]], doc: "examples/auto-optimizer/README.md",
      frames: [
        frame("running - - - - -","Generate candidates within the budget.","在预算内生成候选。"),
        frame("done running running running - -","Evaluate three candidates.","评估三个候选。"),
        frame("done done done done - -","Candidate evaluations complete.","候选评估完成。"),
        frame("done pruned selected pruned - -","Example ranking retains B and prunes A and C.","示意排序保留 B，剪枝 A、C。"),
        frame("done pruned selected pruned running waiting","Update the search state and evaluate a bounded refinement.","更新搜索状态，评估有界细化候选。"),
        frame("done pruned selected pruned done done","Stopping policy reached; return the selected result.","达到停止条件，返回选中结果。","done")
      ]
    },
    FanOut: {
      why: tr("One batch, two concurrent slots and a final collection.", "单轮批次，两个并发槽位，最终归集。"),
      nodes: [[tr("Split","拆分"),180,38],["A",60,125],["B",180,125],["C",300,125],[tr("Collect","归集"),180,215]],
      edges: [[0,1],[0,2],[0,3],[1,4],[2,4],[3,4]], doc: "examples/group-chat/README.md",
      frames: [
        frame("running - - - -","Split the input into a batch.","输入拆为批次。"),
        frame("done running running ready waiting","Admit A and B; C waits for a slot.","准入 A、B；C 等待并发槽位。"),
        frame("done done running running waiting","A frees a slot; C starts while B is still running.","A 完成释放槽位；B 仍在执行，C 开始。"),
        frame("done done done running waiting","B finishes; collection still waits for C.","B 完成，归集仍等待 C。"),
        frame("done done done done running","All calls finish; collect results.","全部调用完成，开始归集。"),
        frame("done done done done done","Return the collected result.","返回归集结果。","done")
      ]
    }
  };
  const labels = {ready:tr("Ready","就绪"),running:tr("Running","执行中"),waiting:tr("Waiting","等待"),retry:tr("Retry","待重试"),done:tr("Done","完成"),failed:tr("Failed","失败"),blocked:tr("Blocked","阻塞"),pruned:tr("Pruned","剪枝"),selected:tr("Selected","保留"),skipped:tr("Skipped","跳过")};
  const phases = {active:tr("In progress","进行中"),open:tr("OPEN · not sealed","OPEN · 未封闭"),sealed:tr("SEALED · not finished","SEALED · 未结束"),done:tr("Completed","已完成"),failed:tr("Finished with failure","结束 · 存在失败")};
  let step = 0;
  const ns = "http://www.w3.org/2000/svg";
  function svg(tag, attrs, value) {
    const node = document.createElementNS(ns, tag);
    Object.entries(attrs).forEach(([key,val]) => node.setAttribute(key,val));
    if (value !== undefined) node.textContent = value;
    return node;
  }
  function render() {
    const model = models[$("lab-model").value];
    const scenario = $("lab-scenario");
    scenario.hidden = scenario.disabled = !model.failure;
    if (scenario.disabled) scenario.value = "normal";
    const frames = scenario.value === "failure" ? model.failure : model.frames;
    const current = frames[step];
    $("lab-explain").textContent = model.why;
    $("lab-source").href = source + model.doc;
    const graph = svg("svg",{viewBox:"0 0 360 278",role:"img","aria-label":model.why+" "+current.event,class:"lab-graph"});
    const defs = svg("defs",{});
    const marker = svg("marker",{id:"lab-arrow",markerWidth:7,markerHeight:7,refX:6,refY:3,orient:"auto"});
    marker.append(svg("path",{d:"M0 0 L6 3 L0 6 Z",class:"lab-arrow"}));
    defs.append(marker); graph.append(defs);
    model.edges.forEach(([a,b]) => {
      if (current.states[a] === "-" || current.states[b] === "-") return;
      const [,x,y] = model.nodes[a], [,u,v] = model.nodes[b];
      graph.append(svg("path",{d:`M${x} ${y+21} V${(y+v)/2} H${u} V${v-23}`,class:"lab-edge","data-edge":a+"-"+b,"marker-end":"url(#lab-arrow)"}));
    });
    model.nodes.forEach(([name,x,y],i) => {
      const state = current.states[i];
      if (state === "-") return;
      const group = svg("g",{"data-lab-node":i,"data-state":state,class:"lab-node"});
      group.append(svg("rect",{x:x-53,y:y-21,width:106,height:42,rx:7}),
        svg("text",{x,y:y-3,class:"lab-name"},name),
        svg("text",{x,y:y+12,class:"lab-state"},labels[state]));
      graph.append(group);
    });
    $("lab-nodes").replaceChildren(graph);
    $("lab-phase").textContent = model === models.DAG && ["done","failed"].includes(current.phase) ? "SEALED · " + phases[current.phase] : phases[current.phase];
    $("lab-phase").dataset.phase = current.phase;
    $("lab-stats").textContent = tr("Visible / running / completed: ","可见 / 执行中 / 已完成：")+
      [current.states.filter(s=>s!=="-").length,current.states.filter(s=>s==="running").length,current.states.filter(s=>s==="done").length].join(" / ");
    $("lab-event").textContent = (step+1)+" / "+frames.length+" · "+current.event;
    $("lab-step").disabled = step === frames.length-1;
    $("lab-back").disabled = $("lab-reset").disabled = step === 0;
  }
  function reset() { step = 0; render(); }
  $("lab-model").addEventListener("change", () => { $("lab-scenario").value = "normal"; reset(); });
  $("lab-scenario").addEventListener("change", reset);
  $("lab-step").addEventListener("click", () => { step++; render(); });
  $("lab-back").addEventListener("click", () => { step--; render(); });
  $("lab-reset").addEventListener("click", reset);
  render();
})();

(() => {
  "use strict";
  const container = document.querySelector("#plugin-catalog");
  const status = document.querySelector("#plugin-status");
  if (!container || !status) return;
  const zh = document.documentElement.lang === "zh-CN";
  // Presentation-only translations keyed by the exact authoritative text.
  // A new or changed catalog description falls back to the original, never a stale translation.
  const descriptionsZh = new Map([
  [
    "Process-local elastic network lanes and bounded overload feedback",
    "进程内弹性网络通道与有界过载反馈"
  ],
  [
    "Immutable content-addressed artifacts with digest and size verification",
    "按内容寻址的不可变产物，支持摘要与大小校验"
  ],
  [
    "Reusable read-through, batch, SWR and versioned cache adapters",
    "可复用的读穿、批量加载、SWR 与版本化缓存适配器"
  ],
  [
    "External execution contracts, HTTP transport and durable SQL execution ledger",
    "外部执行契约、HTTP 传输与持久化 SQL 执行账本"
  ],
  [
    "Scoped typed SQLite knowledge records",
    "限定作用域的类型化 SQLite 知识记录"
  ],
  [
    "Trusted Lean project checks, goal probes and diagnostic sessions",
    "可信 Lean 项目检查、目标探测与诊断会话"
  ],
  [
    "Typed JSON output validation and local or OpenAI-compatible model calls",
    "类型化 JSON 输出校验、本地或 OpenAI 兼容模型调用"
  ],
  [
    "Typed candidate recall, ranking and refinement composition",
    "类型化候选召回、排序与细化组合"
  ],
  [
    "Stdio and authenticated Streamable HTTP MCP bridge for registered StepHarbor service capabilities",
    "面向已注册 StepHarbor 服务能力的 stdio 与鉴权 Streamable HTTP MCP 桥接"
  ],
  [
    "Conservative build-time workflow inline and checkpoint policy",
    "保守的构建期工作流内联与检查点策略"
  ],
  [
    "Bounded scored retrieval and prepared vector-index adapters",
    "有界评分检索与预构建向量索引适配器"
  ],
  [
    "Allowlisted SageMath computations with exact independent evidence checks",
    "白名单 SageMath 计算与独立精确证据校验"
  ],
  [
    "Bounded candidate selection, DAG iteration and deterministic expansion helpers",
    "有界候选选择、DAG 迭代与确定性扩展辅助"
  ],
  [
    "Per-role worker persistence profiles using existing worker configuration",
    "复用现有 Worker 配置的分角色持久化性能模式"
  ]
]);
  const statusZh = {active:"启用",experimental:"实验性",deprecated:"已弃用"};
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
      p.textContent = zh ? descriptionsZh.get(plugin.description) || plugin.description : plugin.description;
      const tags = document.createElement("p");
      tags.className = "note";
      tags.textContent = (zh ? statusZh[plugin.status] || plugin.status : plugin.status) + " · " + plugin.capabilities.join(" · ");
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
