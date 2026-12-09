const { chromium } = require("playwright");
const assert = require("node:assert/strict");

(async () => {
  const base = process.env.STEPHARBOR_WEBSITE_URL || "http://127.0.0.1:8765";
  const profiles = {
    desktop: {viewport:{width:1280,height:800}},
    mobile390: {viewport:{width:390,height:844},isMobile:true,hasTouch:true,deviceScaleFactor:3},
    mobile320: {viewport:{width:320,height:640},isMobile:true,hasTouch:true,deviceScaleFactor:2}
  };
  const selected = process.argv.slice(2);
  if (selected.length > 1 || (selected.length && !Object.hasOwn(profiles,selected[0]))) {
    throw Error("expected one website profile: desktop, mobile390 or mobile320");
  }
  const browser = await chromium.launch({headless:true});
  try {
    for (const profile of selected.length ? [profiles[selected[0]]] : Object.values(profiles)) {
      const context = await browser.newContext(profile);
      for (const [home,docs] of [["index.html","docs.html"],["zh.html","docs-zh.html"]]) {
        const page = await context.newPage();
        const errors = [];
        page.on("pageerror", err => errors.push(err.message));
        await page.goto(base+"/"+home);
        const hero = page.locator(".product-hero");
        assert.equal(await hero.locator("h1").count(), 1);
        assert.equal(await hero.locator("a.primary").getAttribute("href"), docs+"#consumer");
        assert.equal(await page.locator("#reuse-cycle li").count(), 4);
        assert.equal(await page.locator("#maintainability .maintain-card").count(), 4);
        assert(await page.locator("#maintainability .maintenance-example").isVisible());
        assert(await page.locator("#maintainability").evaluate(section => {
          return [...section.querySelectorAll(".maintain-card, .maintenance-example")].every(el =>
            el.scrollWidth <= el.clientWidth+1 && el.getBoundingClientRect().right <= document.documentElement.clientWidth+1);
        }), "Maintainability section overflows viewport");
        assert(await page.evaluate(() => {
          const hero = document.querySelector(".product-hero");
          const board = document.querySelector(".reuse-board");
          const root = document.documentElement;
          const rect = board.getBoundingClientRect();
          return hero.scrollWidth <= hero.clientWidth+1 && rect.left >= -1 && rect.right <= root.clientWidth+1;
        }), "Product hero overflows viewport");
        const start = page.locator("#pg-start");
        const click = async locator => profile.hasTouch ? locator.tap() : locator.click();
        await click(page.locator(".hero a[href='#playground']"));
        await page.waitForFunction(() => !document.querySelector("#pg-start").disabled);
        const visible = await start.boundingBox();
        assert(visible && visible.width >= 44 && visible.height >= 44, "Run control missing or too small");
        await start.scrollIntoViewIfNeeded();
        assert(await page.evaluate(() => {
          const panel = document.querySelector(".pg-panel");
          const p = panel.getBoundingClientRect();
          return p.left >= -1 && p.right <= innerWidth+1 && panel.scrollWidth <= panel.clientWidth+1;
        }), "Playground overflows viewport");
        // The catalog is a publication-time copy, never a second hand-maintained inventory.
        const catalog = require("../../plugins/catalog.json");
        await page.waitForFunction(count => document.querySelectorAll("#plugin-catalog .card").length === count, catalog.plugins.length);
        assert.deepEqual(await page.locator("#plugin-catalog h3").allTextContents(), catalog.plugins.map(p => p.name));
        const exampleIndex = require("node:fs").readFileSync(require("node:path").join(__dirname,"../../examples/README.md"),"utf8");
        const expectedExamples = [...exampleIndex.matchAll(/^\| \[[^\]]+\]\(([^/]+)\/README\.md\) \|/gm)].map(m => m[1]).sort();
        assert(expectedExamples.length > 0);
        const actualExamples = await page.locator("#examples article a").evaluateAll(links => links.map(a => a.href.match(/\/examples\/([^/]+)\/README(?:\.zh-CN)?\.md$/)[1]).sort());
        assert.deepEqual(actualExamples, expectedExamples);
        assert.equal(await page.locator("#examples .case-group").count(), 3);
        assert.equal(await page.locator('main a[href*="/actions/runs/"]').count(), 0);
        if (home === "zh.html") {
          assert(/[\u4e00-\u9fff]/.test(await page.locator("#plugin-catalog .card p").first().textContent()));
        }
        const next = page.locator("#lab-step");
        const back = page.locator("#lab-back");
        const phase = () => page.locator("#lab-phase").getAttribute("data-phase");
        const states = () => page.locator("#lab-nodes [data-lab-node]").evaluateAll(nodes => nodes.map(n => n.dataset.state));
        const edges = () => page.locator("#lab-nodes [data-edge]").count();
        for (const [model,total,terminal] of [
          ["Task",5,["done","failed","done","done"]],
          ["Workflow",5,["done","done","done","skipped","done"]],
          ["DAG",7,["done","done","done","done"]],
          ["Tree",6,["done","done","done","done"]],
          ["Search",6,["done","pruned","selected","pruned","done","done"]],
          ["FanOut",6,["done","done","done","done","done"]]
        ]) {
          await page.locator("#lab-model").selectOption(model);
          assert.equal(await page.locator("#lab-scenario").isVisible(), model === "DAG");
          assert.equal(await page.locator("#lab-scenario").isEnabled(), model === "DAG");
          assert(await page.locator("#lab-reset").isDisabled());
          assert(await back.isDisabled());
          const initial = await states();
          assert(initial.length > 0);
          for (let i = 1; i < total; i++) await click(next);
          assert(await next.isDisabled());
          assert.equal(await phase(),"done");
          assert.deepEqual(await states(),terminal);
          assert((await page.locator("#lab-event").textContent()).startsWith(total+" / "+total));
          await click(back);
          assert(await next.isEnabled());
          await click(page.locator("#lab-reset"));
          assert.deepEqual(await states(),initial);
        }
        await page.locator("#lab-model").selectOption("DAG");
        assert.deepEqual(await states(),["ready","ready"]);
        assert.equal(await edges(),0);
        await click(next);
        assert.deepEqual(await states(),["running","running"]);
        await click(next);
        assert.deepEqual(await states(),["done","running","running","waiting"]);
        assert.equal(await edges(),3);
        await click(next);
        assert.deepEqual(await states(),["done","running","done","waiting"]);
        assert.equal(await phase(),"open");
        await click(next);
        assert.equal(await phase(),"sealed");
        assert.deepEqual(await states(),["done","running","done","waiting"]);
        await click(next);
        assert.deepEqual(await states(),["done","done","done","running"]);
        await click(next);
        assert.equal(await phase(),"done");
        await page.locator("#lab-scenario").selectOption("failure");
        assert.equal(await edges(),0);
        await click(next);
        await click(next);
        assert.deepEqual(await states(),["done","running","failed","blocked"]);
        assert.equal(await phase(),"open");
        await click(next);
        assert.equal(await phase(),"sealed");
        await click(next);
        assert.deepEqual(await states(),["done","done","failed","blocked"]);
        assert.equal(await phase(),"failed");
        assert(await next.isDisabled());
        await page.locator("#lab-model").selectOption("Search");
        assert(await page.locator("#lab-scenario").isDisabled());
        assert(await page.locator("#lab-scenario").isHidden());
        assert.equal(await page.locator("#lab-scenario").inputValue(),"normal");
        assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth+1), "Lab/catalog overflows viewport");
        await page.locator("#pg-parallel").selectOption("4");
        await page.locator("#pg-mode").selectOption("retry");
        await click(start);
        await page.waitForFunction(() => document.querySelector("#pg-join").dataset.state === "done", {timeout:10000});
        assert.equal(await page.locator("#pg-completed").textContent(),"4 / 4");
        assert.equal(await page.locator("#pg-retries").textContent(),"1");
        await click(start);
        await page.waitForFunction(() => document.querySelector("[data-worker='1']").dataset.state === "running");
        await click(page.locator("#pg-cancel"));
        assert.equal(await page.locator("#pg-parent").getAttribute("data-state"),"cancelled");
        await click(page.locator("#pg-reset"));
        assert.equal(await page.locator("#pg-parent").getAttribute("data-state"),"idle");
        await page.waitForTimeout(800);
        assert.equal(await page.locator("#pg-completed").textContent(),"0 / 4");
        await page.goto(base+"/"+docs+"#api");
        assert((await page.locator(".api-detail").first().locator("pre").textContent()).includes("// "));
        assert((await page.locator("#fanout pre").textContent()).includes("stepharbor.FanOut"));
        assert.equal(await page.locator("#api details.api-detail").count(), 6);
        await page.goto(base+"/"+home+"#dag");
        assert.equal(await page.locator("section#dag svg").count(),1);
        await click(page.locator("section#dag a[href='"+docs+"#dag']"));
        await page.waitForURL("**/"+docs+"#dag");
        assert((await page.locator("details#dag pre").textContent()).includes("stepharbor.BindDAG"));
        assert((await page.locator("details#dag pre").textContent()).includes("DependsOn"));
        assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth+1), "DAG docs overflow viewport");
        await page.goto(base+"/"+home+"#ai");
        await click(page.locator("section#ai a[href='"+docs+"#ai']"));
        await page.waitForURL("**/"+docs+"#ai");
        assert((await page.locator("section#ai").textContent()).includes("scripts/install-ai.sh"));
        assert((await page.locator("section#ai").textContent()).includes("STEPHARBOR_EVAL_MODEL"));
        assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth+1), "AI docs overflow viewport");
        const reference = home === "zh.html" ? "reference-zh.html" : "reference.html";
        await page.goto(base+"/"+reference);
        const core = require("../../src/capabilities.json").core;
        assert.deepEqual(await page.locator("#core-capabilities h3").allTextContents(), core.map(e => e.package === "." ? "stepharbor" : e.package));
        const application = home === "zh.html" ? "reference-application-zh.html" : "reference-application.html";
        // Touch navigation can expose the new DOM before its CSS finishes loading.
        // Wait for the destination's load event before measuring computed styles.
        await Promise.all([
          page.waitForURL("**/"+application, {waitUntil:"load"}),
          click(page.locator('main a[href="'+application+'"]'))
        ]);
        assert((await page.locator(".reference-source").textContent()).includes("stepharbor.BindDAG"));
        const referenceLayout = await page.evaluate(() => {
          const pre = document.querySelector("pre.reference-source");
          const code = pre?.querySelector("code");
          const style = pre ? getComputedStyle(pre) : null;
          const codeStyle = code ? getComputedStyle(code) : null;
          return {
            viewport: document.documentElement.clientWidth,
            document: document.documentElement.scrollWidth,
            preWhiteSpace: style?.whiteSpace,
            preOverflowWrap: style?.overflowWrap,
            codeWhiteSpace: codeStyle?.whiteSpace,
            preWidth: pre?.clientWidth,
            preScrollWidth: pre?.scrollWidth,
            codeWidth: code?.getBoundingClientRect().width
          };
        });
        assert.equal(referenceLayout.preWhiteSpace, "pre-wrap", "Reference source stylesheet was not applied: "+JSON.stringify(referenceLayout));
        assert.equal(referenceLayout.preOverflowWrap, "anywhere", "Reference source must wrap long tokens: "+JSON.stringify(referenceLayout));
        assert.equal(referenceLayout.codeWhiteSpace, "pre-wrap", "Reference source code must inherit wrapping: "+JSON.stringify(referenceLayout));
        assert(referenceLayout.document <= referenceLayout.viewport+1, "Reference docs overflow viewport: "+JSON.stringify(referenceLayout));
        if (process.env.STEPHARBOR_REQUIRE_ARCHITECTURE === "1") {
          await page.goto(base+"/"+home);
          const index = home === "zh.html" ? "architectures-zh.html" : "architectures.html";
          await Promise.all([
            page.waitForURL("**/"+index, {waitUntil:"load"}),
            click(page.locator('a[href="'+index+'"]'))
          ]);
          assert.equal(await page.locator('main li a[href$=".html"]').count(), expectedExamples.length);
          await Promise.all([
            page.waitForURL("**/architecture-math-discovery.html", {waitUntil:"load"}),
            click(page.locator('a[href="architecture-math-discovery.html"]'))
          ]);
          if (profile.hasTouch) {
            assert(await page.locator(".architecture-mobile-note").isVisible(), "desktop-only architecture notice missing");
            assert(await page.locator(".architecture-report").isHidden(), "mobile architecture report must be hidden");
          } else {
            assert(await page.locator(".architecture-report").isVisible(), "desktop architecture report hidden");
            assert(await page.locator("section svg:visible").count() > 0, "no visible architecture diagram");
            assert(await page.locator("section details:visible").count() > 0, "no visible source evidence");
            assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth+1), "Generated architecture overflows viewport");
          }
        }
        assert.deepEqual(errors, []);
        console.log(home,profile.viewport.width,"PASS");
        await page.close();
      }
      await context.close();
    }
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode=1; });
