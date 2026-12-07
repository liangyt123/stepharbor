const { chromium } = require("playwright");
const assert = require("node:assert/strict");

(async () => {
  const browser = await chromium.launch({headless:true});
  try {
    for (const profile of [
      {viewport:{width:1280,height:800}},
      {viewport:{width:390,height:844},isMobile:true,hasTouch:true,deviceScaleFactor:3},
      {viewport:{width:320,height:640},isMobile:true,hasTouch:true,deviceScaleFactor:2}
    ]) {
      const context = await browser.newContext(profile);
      for (const [home,docs] of [["index.html","docs.html"],["zh.html","docs-zh.html"]]) {
        const page = await context.newPage();
        const errors = [];
        page.on("pageerror", err => errors.push(err.message));
        await page.goto("http://127.0.0.1:8765/"+home);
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
        assert.equal(await page.locator("#examples .case-icon").count(), 20);
        for (const model of ["Task", "Workflow", "DAG", "Tree", "Search", "FanOut"]) {
          await page.locator("#lab-model").selectOption(model);
          assert(await page.locator("#lab-reset").isDisabled());
          for (let i = 0; i < 4; i++) await click(page.locator("#lab-step"));
          assert(await page.locator("#lab-step").isDisabled());
          assert((await page.locator("#lab-event").textContent()).startsWith("4 / 4"));
          await click(page.locator("#lab-reset"));
          assert(await page.locator("#lab-step").isEnabled());
        }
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
        await page.goto("http://127.0.0.1:8765/"+docs+"#api");
        assert((await page.locator(".api-detail").first().locator("pre").textContent()).includes("// "));
        await page.goto("http://127.0.0.1:8765/"+home+"#dag");
        assert.equal(await page.locator("section#dag svg").count(),1);
        await click(page.locator("section#dag a[href='"+docs+"#dag']"));
        await page.waitForURL("**/"+docs+"#dag");
        assert((await page.locator("details#dag pre").textContent()).includes("stepharbor.BindDAG"));
        assert((await page.locator("details#dag pre").textContent()).includes("DependsOn"));
        assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth+1), "DAG docs overflow viewport");
        await page.goto("http://127.0.0.1:8765/"+home+"#ai");
        await click(page.locator("section#ai a[href='"+docs+"#ai']"));
        await page.waitForURL("**/"+docs+"#ai");
        assert((await page.locator("section#ai").textContent()).includes("scripts/install-ai.sh"));
        assert((await page.locator("section#ai").textContent()).includes("STEPHARBOR_EVAL_MODEL"));
        assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth+1), "AI docs overflow viewport");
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
