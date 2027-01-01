"use strict";
// Optional UI verification. The viewer itself has no Node/browser package dependency.
const assert=require("node:assert/strict");
const path=require("node:path");
const {pathToFileURL}=require("node:url");
const {chromium}=require("playwright");

(async()=>{
  const browser=await chromium.launch(process.env.CHROME_BIN ? {executablePath:process.env.CHROME_BIN} : {});
  try{
    for(const [width,height,mobile] of [[1440,900,false],[390,844,true]]){
      const page=await browser.newPage({viewport:{width,height},isMobile:mobile,hasTouch:mobile});
      const faults=[];
      const requests=[];
      page.on("pageerror",err=>faults.push(err.message));
      page.on("request",req=>{if(!req.url().startsWith("file:"))requests.push(req.url())});
      await page.goto(pathToFileURL(path.join(__dirname,"index.html")).href);
      const value=id=>page.locator("#"+id).textContent();
      const click=id=>page.locator("#"+id).click();
      const scene=i=>page.selectOption("#episode",String(i));
      const moveFrame=async idx=>page.locator("#time").evaluate((el,n)=>{el.value=n;el.dispatchEvent(new Event("input",{bubbles:true}))},idx);
      const file=(name,obj)=>({name,mimeType:"application/json",buffer:Buffer.from(typeof obj==="string"?obj:JSON.stringify(obj))});
      assert.match(await value("source"),/内置合成示意/);
      assert.equal(await value("actual-text"),"0 → 2");
      await click("forward");
      assert.match(await value("decision"),/减速/);
      await click("forward");
      assert.match(await value("decision"),/刹停 · 重新规划/);
      assert.equal(await value("cover"),"超出预测范围");
      await moveFrame(4);
      assert.match(await value("gate"),/开启/);
      await click("back");
      assert.match(await value("gate"),/关闭/);
      await scene(1);
      await click("play");
      await page.waitForFunction(()=>document.querySelector("#time").value==="1",null,{timeout:4000});
      await click("play");
      assert.match(await value("sensor"),/过期/);
      assert.equal(await value("actual-text"),"2 → 2");
      assert.equal(await value("prediction-text"),"4（3–4）");
      await page.waitForTimeout(700);
      assert.equal(await page.locator("#time").inputValue(),"1","pause did not hold current frame");
      assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth),width);
      if(process.env.VIEWER_SCREENSHOT_DIR)await page.screenshot({fullPage:true,path:path.join(process.env.VIEWER_SCREENSHOT_DIR,"robot-lab-"+width+".png")});

      const f={tick:0,before:0,after:1,requested:1,applied:1,
        gate_cell:-1,gate_closed:false,observation:"fresh",clearance:12,
        predicted:1,low:0,high:1,reason:"<img src=https://example.invalid/a onerror=alert(1)>",
        veto:false,replan:false};
      const report=(planner,example=f)=>({schema:"robot-lab/v1",planner,
        episodes:[{name:"本地试验",goal:12,frames:[example]}]});
      await page.locator("#files").setInputFiles([file("recorded.json",report("recorded-llm")),file("live.json",report("live-llm"))]);
      await page.getByText("已读取 2 个报告。文件未离开此设备。").waitFor();
      assert.match(await value("source"),/记录的 LLM/);
      assert.equal(await value("reason"),f.reason);
      assert.equal(await page.locator("#reason img").count(),0,"input text became markup");
      await page.selectOption("#report","2");
      assert.match(await value("source"),/实时 LLM/);
      await page.locator("#files").setInputFiles([file("valid.json",report("scripted")),file("broken.json","{")]);
      await page.getByText(/文件 2 导入失败/).waitFor();
      assert.match(await value("source"),/实时 LLM/);
      assert.equal(await page.locator("#report").inputValue(),"2","failed batch replaced the current report");
      await page.locator("#files").setInputFiles(file("bad-range.json",report("scripted",{...f,low:2})));
      await page.getByText(/第 1 帧无效/).waitFor();
      assert.match(await value("source"),/实时 LLM/);
      await page.locator("#files").setInputFiles(file("huge.json",".".repeat(4*1024*1024+1)));
      await page.getByText(/4 MiB。保留当前回放/).waitFor();
      assert.equal(await page.locator("#report").inputValue(),"2");
      const arrival={...f,before:11,after:12,requested:2,applied:1,predicted:12,low:11,high:12,reason:"advance"};
      await page.locator("#files").setInputFiles(file("arrival.json",report("scripted",arrival)));
      await page.getByText(/已读取 1 个报告/).waitFor();
      assert.equal(await value("decision"),"到达终点");
      assert.equal(await value("reason"),"推进（advance）");
      if(process.env.VIEWER_TRACE){
        await page.locator("#files").setInputFiles(process.env.VIEWER_TRACE);
        await page.getByText(/已读取 1 个报告/).waitFor();
        assert.ok(await page.locator("#episode option").count()>=1);
        const eps=await page.locator("#episode option").allTextContents();
        for(const [i,label] of eps.entries()){
          await scene(i);
          const last=Number(await page.locator("#time").getAttribute("max"));
          await moveFrame(last);
          assert.match(await value("source"),/报告声明/);
          assert.ok((await value("actual-text")).includes("→"));
          console.log(width+" px: imported "+label+", final "+await value("actual-text"));
        }
      }
      assert.deepEqual(requests,[],"viewer attempted a network request");
      assert.deepEqual(faults,[],"viewer emitted a browser exception");
      console.log(width+"×"+height+": both scenes, playback, local batch import, malformed/oversize rollback, no network");
      await page.close();
    }
  }finally{await browser.close()}
})().catch(err=>{console.error(err);process.exitCode=1});
