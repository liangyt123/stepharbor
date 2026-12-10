local root = KEYS[1]
local jobs = root .. ':jobs'
local completed = root .. ':completed'
local function eventHash(id) return root .. ':events:' .. id end
local payloads = root .. ':payloads'
local results = root .. ':results'
local op = ARGV[1]
local arg = cjson.decode(ARGV[2])
local clock = redis.call('TIME')
local now = tonumber(clock[1]) * 1000 + math.floor(tonumber(clock[2]) / 1000)

local function read(id)
    local raw = redis.call('HGET', jobs, id)
    if raw then return cjson.decode(raw) end
end

-- Checkpoints are fetched only when returning work to a caller, not on
-- lease renewal, retry, failure, callback wakeup, or result lookup.
local function row(job, raw)
    local payload = redis.call('HGET', payloads, job.id)
    if not payload then error('SH_MISSING_CHECKPOINT') end
    return {raw or cjson.encode(job), payload}
end

local function index(group, version, kind)
    return root .. ':' .. group .. ':' .. cjson.encode({version, kind})
end

local function indexes(group, job, visit)
    visit(index(group, job.version, job.kind))
    for pos in job.kind:gmatch('()%.') do
        visit(index(group, job.version, job.kind:sub(1, pos) .. '*'))
    end
end

local function group(job)
    if job.state == 'failed' then return 'failed' end
    if job.state ~= 'done' and job.state ~= 'cancelled' then return 'active' end
end

local writes, expected = {}, {}
local function stage(key, kind, command, ...)
    expected[key] = kind
    writes[#writes + 1] = {command, key, ...}
end

local function flush()
    -- Redis scripts run in isolation, but do not roll back completed commands
    -- on a runtime error. Check every written key before issuing any writes.
    for key, kind in pairs(expected) do
        local actual = redis.call('TYPE', key).ok
        if actual ~= 'none' and actual ~= kind then
            return redis.error_reply('SH_INVALID_KEY_TYPE')
        end
    end
    for _, command in ipairs(writes) do
        redis.call(unpack(command))
    end
end

local function save(job, before)
    assert(type(job.id) == 'string' and job.id ~= '', 'invalid job identity')
    local raw = cjson.encode(job)
    local dest = group(job)
    if before then
        local previous = group(before)
        if previous and (previous ~= dest or before.kind ~= job.kind) then
            indexes(previous, before, function(key) stage(key, 'zset', 'ZREM', job.id) end)
        end
    end
    if dest then
        local score = 0
        if job.state == 'ready' then score = job.ready_at end
        if job.state == 'running' then score = job.lease_until end
        assert(type(score) == 'number' and score == score and math.abs(score) ~= math.huge, 'invalid job schedule')
        indexes(dest, job, function(key) stage(key, 'zset', 'ZADD', score, job.id) end)
    end
    stage(jobs, 'hash', 'HSET', job.id, raw)
    return raw
end

local function eventID(id, key)
    return cjson.encode({id, key})
end

local function readEvent(id, key)
    local raw = redis.call('HGET', eventHash(id), key)
    if raw then return cmsgpack.unpack(raw) end
end

local joinGroups = root .. ':join:groups'
local joinMembers = root .. ':join:members'
local joinReceipts = root .. ':join:receipts'
local batchMembers = root .. ':join:batch_members'
local function batchJobID(gid) return 'join-run:' .. gid end
local function childID(gid,i) return 'child:' .. gid .. ':' .. i end
local function ownsLease(id)
    local job = read(arg.id)
    return job and job.id == id and job.subject == arg.subject and job.state == 'running'
        and job.fence == arg.fence and job.lease_until > now
end
local function parentGroups(id) return root .. ':join:parent:' .. id end
local function readGroup(id)
    local raw = redis.call('HGET', joinGroups, id)
    if raw then return cjson.decode(raw) end
end
local function decideJoin(g)
    local policy = g.policy or 0
    local successes = g.successes or 0
    if policy == 0 then return g.finished == g.expected, g.finished == g.expected end
    if policy == 1 or policy == 4 then return g.finished > 0, g.finished > 0 end
    if successes >= g.quorum then return true,true end
    if successes + g.expected - g.finished < g.quorum then return true,false end
    return false,false
end
local function markDecision(g)
    if g.decision_at then return false end
    local ready,satisfied=decideJoin(g)
    if ready then g.decision_at,g.satisfied=g.finished,satisfied;return true end
    return false
end
local function wakeJoin(gid,g)
    if g.decision_at then
        local parent = read(g.parent)
        local key = 'join:' .. gid
        -- Only wake the exact live wait. A timed-out or completed parent
        -- is not resurrected, but late child receipts remain durable.
        if parent and parent.wait_key == key and now < g.deadline
            and (parent.state == 'ready' or parent.state == 'running') then
            local prior = readEvent(parent.id,key)
            local eventPayload = (g.policy or 0)==0 and 'all-terminal' or 'join-ready'
            if prior and prior.payload ~= eventPayload then return redis.error_reply('SH_EVENT_CONFLICT') end
            if not prior then
                stage(eventHash(parent.id),'hash','HSET',key,cmsgpack.pack({payload=eventPayload,at=now}))
            end
            if parent.state == 'ready' then
                parent.ready_at = now
                save(parent)
            end
        end
    end
end

-- Progress policy is opt-in. Unlike one-shot join delivery, future
-- cursor keys may be recorded before the parent starts waiting on them.
-- The receipt and its notification are staged and flushed atomically.
local function wakeProgress(gid,g,after)
    if now >= g.deadline then return end
    local parent = read(g.parent)
    if not parent or (parent.state ~= 'ready' and parent.state ~= 'running') then return end
    local wake = false
    for cursor=after,g.finished-1 do
        local key = cursor==0 and 'join:'..gid or 'join-progress:'..gid..':'..cursor
        local prior = readEvent(parent.id,key)
        if prior and prior.payload ~= 'join-progress' then return redis.error_reply('SH_EVENT_CONFLICT') end
        if not prior then
            stage(eventHash(parent.id),'hash','HSET',key,cmsgpack.pack({payload='join-progress',at=now}))
        end
        if parent.state=='ready' and parent.wait_key==key and now < parent.wait_until then wake=true end
    end
    if wake then parent.ready_at=now;save(parent) end
end

local function recordTerminal(child, failed, reason, payload)
    local gid = redis.call('HGET', joinMembers, child.id)
    if not gid then return redis.error_reply('SH_JOIN_MEMBER_MISSING') end
    local g = readGroup(gid)
    if not g or g.revision or g.finished >= g.expected or redis.call('HEXISTS',joinReceipts,child.id)==1 then
        return redis.error_reply('SH_JOIN_INCONSISTENT')
    end
    g.finished = g.finished + 1
    if not failed then g.successes=(g.successes or 0)+1 end
    stage(joinReceipts,'hash','HSET',child.id,cmsgpack.pack({failed=failed,reason=reason,payload=payload,sequence=g.finished}))
    local notify=markDecision(g)
    stage(joinGroups,'hash','HSET',gid,cjson.encode(g))
    if (g.policy or 0)==4 then return wakeProgress(gid,g,g.finished-1) end
    if notify then return wakeJoin(gid,g) end
end

local function cancelJob(job, reason)
    local before = {kind=job.kind,version=job.version,state=job.state}
    job.state, job.fence, job.last_error = 'cancelled',job.fence+1,reason
    job.lease_until,job.wait_key,job.wait_until = nil,nil,nil
    save(job,before)
    stage(payloads,'hash','HDEL',job.id)
end

local function saveBatch(gid,g)
    g.revision = g.revision+1
    local notify = markDecision(g)
    stage(joinGroups,'hash','HSET',gid,cjson.encode(g))
    if notify then return wakeJoin(gid,g) end
end

local function batchTerminal(g,id,failed,cancelled,reason,payload)
    g.finished = g.finished+1
    if not failed then g.successes = g.successes+1 end
    stage(joinReceipts,'hash','HSET',id,cmsgpack.pack({failed=failed,cancelled=cancelled,reason=reason,payload=payload,sequence=g.finished}))
    stage(batchMembers,'hash','HDEL',id)
end

local function endBatch(gid,g,cancelled,reason)
    if g.finished == g.expected then return 0 end
    local initial = g.finished
    for i=0,g.expected-1 do
        local id = childID(gid,i)
        local pending = redis.call('HEXISTS',batchMembers,id)==1
        local terminal = redis.call('HEXISTS',joinReceipts,id)==1
        if pending == terminal then return nil,redis.error_reply('SH_JOIN_INCONSISTENT') end
        if pending then batchTerminal(g,id,true,cancelled,reason,'') end
    end
    if g.finished ~= g.expected then return nil,redis.error_reply('SH_JOIN_INCONSISTENT') end
    return g.finished-initial,saveBatch(gid,g)
end

if op == 'join_batch_load' or op == 'join_batch_checkpoint' then
    local gid = arg.subject
    if not ownsLease(batchJobID(gid)) then return redis.error_reply('SH_LEASE_LOST') end
    local g = readGroup(gid)
    if not g or not g.revision then return redis.error_reply('SH_LEASE_LOST') end
    if op == 'join_batch_load' then
        local ids, rows = {}, {}
        for i=0,g.expected-1 do ids[#ids+1] = childID(gid,i) end
        local members = redis.call('HMGET',batchMembers,unpack(ids))
        for _,raw in ipairs(members) do
            if raw then rows[#rows+1] = cmsgpack.unpack(raw) end
        end
        if #rows+g.finished ~= g.expected then return redis.error_reply('SH_JOIN_INCONSISTENT') end
        return {g.expected,g.revision,rows}
    end
    if (arg.revision or 0) ~= g.revision then return redis.error_reply('SH_LEASE_LOST') end
    local seen = {}
    for i,change in ipairs(arg.changes) do
        local id = change.id
        if seen[id] or redis.call('HGET',joinMembers,id) ~= gid then return redis.error_reply('SH_LEASE_LOST') end
        seen[id] = true
        local raw = redis.call('HGET',batchMembers,id)
        if not raw or redis.call('HEXISTS',joinReceipts,id)==1 then return redis.error_reply('SH_LEASE_LOST') end
        if change.status == 'pending' then
            local member = cmsgpack.unpack(raw)
            member[3],member[4] = change.attempts,change.retry_at
            stage(batchMembers,'hash','HSET',id,cmsgpack.pack(member))
        else
            batchTerminal(g,id,change.status=='failed',false,change.error or '',ARGV[2+i])
        end
    end
    if g.finished > g.expected then return redis.error_reply('SH_JOIN_INCONSISTENT') end
    local err = saveBatch(gid,g)
    if err then return err end
    return flush() or (g.finished==g.expected and 1 or 0)
end

-- Independent graph persistence. All mutations share the same staged
-- writes and type checks as ordinary queue transitions.
local dagRuns = root .. ':dag:runs'
local dagNodes = root .. ':dag:nodes'
local dagJobs = root .. ':dag:payloads'
local dagParents = root .. ':dag:parents'
local dagChildren = root .. ':dag:children'
local function dagOrder(run) return root .. ':dag:order:' .. run end
local function dagReady(run) return root .. ':dag:ready:' .. run end
local function runJobID(run) return 'dag-run:' .. run end

local function dagRead(hash,id)
    local raw=redis.call('HGET',hash,id)
    if raw then return cjson.decode(raw) end
end
local function dagWrite(hash,id,value)
    stage(hash,'hash','HSET',id,cjson.encode(value))
end

-- A local overlay keeps all graph changes invisible until flush, including
-- edges/ready nodes created earlier within a single append.
local changedNodes, changedChildren, newPayloads, newlyReady = {}, {}, {}, {}
local graphBatchSize = 64
local function graphNode(id)
    return changedNodes[id] or dagRead(dagNodes,id)
end
local function graphLoadNodes(ids)
    if #ids==1 then return {graphNode(ids[1]) or false} end
    local nodes={}
    for start=1,#ids,graphBatchSize do
        local batch={}
        for i=start,math.min(start+graphBatchSize-1,#ids) do batch[#batch+1]=ids[i] end
        local stored=redis.call('HMGET',dagNodes,unpack(batch))
        for i,id in ipairs(batch) do
            local n=changedNodes[id]
            if not n and stored[i] then n=cjson.decode(stored[i]) end
            nodes[start+i-1]=n or false
        end
    end
    return nodes
end
local function graphSave(n)
    changedNodes[n.id]=n
end
local function graphStageNodes()
    -- Persist each node's final state once, after dependency release and
    -- admission. Keep unpack bounded and use the ordinary prechecked flush.
    local fields={}
    for id,n in pairs(changedNodes) do
        fields[#fields+1]=id
        fields[#fields+1]=cjson.encode(n)
        if #fields==2*graphBatchSize then
            stage(dagNodes,'hash','HSET',unpack(fields))
            fields={}
        end
    end
    if #fields>0 then stage(dagNodes,'hash','HSET',unpack(fields)) end
end
local function graphReady(run,n)
    newlyReady[n.id]=n
    stage(dagReady(run),'zset','ZADD',n.position,n.id)
end
local function graphDispatch(g)
    local free=g.max_parallel-g.in_flight
    if free<0 or g.terminal+g.in_flight>g.count then return redis.error_reply('SH_DAG_INCONSISTENT') end
    if free>0 then
        local ids=redis.call('ZRANGE',dagReady(g.id),0,free-1)
        local eligible={}
        for i,n in ipairs(graphLoadNodes(ids)) do
            if not n then return redis.error_reply('SH_DAG_INCONSISTENT') end
            if n.status=='pending' and n.remaining==0 then eligible[ids[i]]=n end
        end
        for id,n in pairs(newlyReady) do
            if n.status=='pending' and n.remaining==0 then eligible[id]=n end
        end
        local ready={}
        for _,n in pairs(eligible) do ready[#ready+1]=n end
        table.sort(ready,function(a,b) return a.position<b.position end)
        for i=1,math.min(free,#ready) do
            local n=ready[i]
            if n.run~=g.id or not n.job or read(n.id) or redis.call('HEXISTS',joinMembers,n.id)==1 then
                return redis.error_reply('SH_DAG_INCONSISTENT')
            end
            local payload=newPayloads[n.id] or redis.call('HGET',dagJobs,n.id)
            if not payload then return redis.error_reply('SH_DAG_INCONSISTENT') end
            save(n.job)
            stage(payloads,'hash','HSET',n.id,payload)
            stage(dagJobs,'hash','HDEL',n.id)
            stage(dagReady(g.id),'zset','ZREM',n.id)
            n.status,n.job='queued',nil
            graphSave(n)
            g.in_flight=g.in_flight+1
        end
    end
    dagWrite(dagRuns,g.id,g)
    graphStageNodes()
end

local function graphDone(g)
    return g.sealed and g.terminal==g.count
end

local function graphAppend(g,specs)
    if #specs<1 or g.count+#specs>g.max_nodes then return redis.error_reply('SH_DAG_BUDGET') end
    for i,spec in ipairs(specs) do
        local id=spec.job.id
        if graphNode(id) or read(id) then return redis.error_reply('SH_JOB_EXISTS') end
        local n={id=id,run=g.id,name=spec.name,status='pending',remaining=0,position=g.count,error='',job=spec.job}
        for _,pid in ipairs(spec.parents) do
            local p=graphNode(pid)
            if not p or p.run~=g.id then return redis.error_reply('SH_DAG_DEPENDENCY') end
            if p.status=='failed' or p.status=='blocked' or p.status=='cancelled' then
                n.status,n.error='blocked','dependency did not succeed'
            elseif p.status~='succeeded' then
                n.remaining=n.remaining+1
            end
            if not g.revision then
                local children=changedChildren[pid] or dagRead(dagChildren,pid) or {}
                children[#children+1]=id
                changedChildren[pid]=children
            end
        end
        dagWrite(dagParents,id,spec.parents)
        stage(dagOrder(g.id),'zset','ZADD',n.position,id)
        if n.status=='blocked' then
            g.terminal=g.terminal+1
            n.job=nil
        else
            newPayloads[id]=ARGV[2+i]
            stage(dagJobs,'hash','HSET',id,ARGV[2+i])
            if not g.revision and n.remaining==0 then graphReady(g.id,n) end
        end
        graphSave(n)
        g.count=g.count+1
    end
    for id,children in pairs(changedChildren) do dagWrite(dagChildren,id,children) end
    if g.revision then
        dagWrite(dagRuns,g.id,g)
        graphStageNodes()
        return
    end
    return graphDispatch(g)
end

local function graphFinish(id,status,reason)
    local n=graphNode(id)
    if not n or n.status~='queued' then return redis.error_reply('SH_DAG_INCONSISTENT') end
    local g=dagRead(dagRuns,n.run)
    if not g or g.in_flight<1 then return redis.error_reply('SH_DAG_INCONSISTENT') end
    n.status,n.error=status,reason
    graphSave(n)
    g.in_flight,g.terminal=g.in_flight-1,g.terminal+1
    local todo={id}
    local pos=1
    while pos<=#todo do
        local children=dagRead(dagChildren,todo[pos]) or {}
        pos=pos+1
        for _,c in ipairs(graphLoadNodes(children)) do
            if not c or c.run~=g.id then return redis.error_reply('SH_DAG_INCONSISTENT') end
            if c.status~='blocked' then
                if c.status~='pending' or c.remaining<1 then return redis.error_reply('SH_DAG_INCONSISTENT') end
                if status=='succeeded' then
                    c.remaining=c.remaining-1
                    if c.remaining==0 then graphReady(g.id,c) end
                else
                    c.status,c.error,c.job='blocked','dependency did not succeed',nil
                    g.terminal=g.terminal+1
                    stage(dagJobs,'hash','HDEL',c.id)
                    todo[#todo+1]=c.id
                end
                graphSave(c)
            end
        end
    end
    local err=graphDispatch(g)
    if err then return err end
    if graphDone(g) then return nil,g.id end
end

if op=='dag_create' or op=='dag_append' then
    local g=dagRead(dagRuns,arg.run)
    if op=='dag_create' then
        if g then return redis.error_reply('SH_DAG_EXISTS') end
        g={id=arg.run,max_nodes=arg.max_nodes,max_parallel=arg.max_parallel,sealed=arg.sealed or false,count=0,in_flight=0,terminal=0}
        if arg.run_lease then
            if read(arg.run_lease.id) then return redis.error_reply('SH_JOB_EXISTS') end
            g.revision=0
            stage(payloads,'hash','HSET',arg.run_lease.id,'')
            save(arg.run_lease)
        end
    elseif not g then
        return redis.error_reply('SH_DAG_ABSENT')
    elseif g.sealed then
        return redis.error_reply('SH_DAG_SEALED')
    end
    local err=graphAppend(g,arg.nodes)
    if err then return err end
    return flush() or 'OK'
end

if op=='dag_run_load' or op=='dag_run_checkpoint' then
    if not ownsLease(runJobID(arg.subject)) then return redis.error_reply('SH_LEASE_LOST') end
    local g=dagRead(dagRuns,arg.subject)
    if not g or not g.revision then return redis.error_reply('SH_LEASE_LOST') end
    if op=='dag_run_load' then
        local ids=redis.call('ZRANGE',dagOrder(g.id),0,-1)
        if #ids~=g.count then return redis.error_reply('SH_DAG_INCONSISTENT') end
        local rows={}
        for start=1,#ids,graphBatchSize do
            local chunk={}
            for i=start,math.min(start+graphBatchSize-1,#ids) do chunk[#chunk+1]=ids[i] end
            local nodes=redis.call('HMGET',dagNodes,unpack(chunk))
            local inputs=redis.call('HMGET',dagJobs,unpack(chunk))
            local outputs=redis.call('HMGET',results,unpack(chunk))
            local parents=redis.call('HMGET',dagParents,unpack(chunk))
            for i,raw in ipairs(nodes) do
                if not raw or not parents[i] then return redis.error_reply('SH_DAG_INCONSISTENT') end
                rows[#rows+1]={raw,inputs[i],outputs[i],parents[i]}
            end
        end
        return {g.max_parallel,g.revision,rows}
    end
    if (arg.revision or 0)~=g.revision then return redis.error_reply('SH_LEASE_LOST') end
    for i,change in ipairs(arg.changes) do
        local n=graphNode(change.id)
        if not n or n.run~=g.id or n.status~='pending' then return redis.error_reply('SH_LEASE_LOST') end
        n.status,n.remaining,n.attempts,n.retry_at,n.error=change.status,change.remaining or 0,change.attempts,change.retry_at,change.error or ''
        if n.status~='pending' then
            g.terminal=g.terminal+1
            n.job=nil
            stage(dagJobs,'hash','HDEL',n.id)
        end
        if n.status=='succeeded' then
            if redis.call('HEXISTS',results,n.id)==1 then return redis.error_reply('SH_DAG_INCONSISTENT') end
            stage(results,'hash','HSET',n.id,ARGV[2+i])
        end
        graphSave(n)
    end
    if g.terminal>g.count then return redis.error_reply('SH_DAG_INCONSISTENT') end
    g.revision=g.revision+1
    dagWrite(dagRuns,g.id,g)
    graphStageNodes()
    return flush() or (graphDone(g) and g.id) or 'OK'
end

if op=='dag_seal' or op=='dag_snapshot' or op=='dag_snapshot_if_done' or op=='dag_parents' then
    local g=dagRead(dagRuns,arg.run)
    if not g then return redis.error_reply('SH_DAG_ABSENT') end
    if op=='dag_seal' then
        g.sealed=true
        dagWrite(dagRuns,g.id,g)
        return flush() or (graphDone(g) and g.id) or 'OK'
    end
    if op=='dag_parents' then
        local n=graphNode(arg.node)
        if not n or n.run~=g.id then return redis.error_reply('SH_DAG_ABSENT') end
        local refs={}
        for _,p in ipairs(graphLoadNodes(dagRead(dagParents,n.id) or {})) do
            if not p or p.run~=g.id then return redis.error_reply('SH_DAG_INCONSISTENT') end
            refs[#refs+1]={ID=p.name,JobID=p.id}
        end
        if #refs==0 then return '[]' end
        return cjson.encode(refs)
    end
    if op=='dag_snapshot_if_done' and not graphDone(g) then
        return 0
    end
    local ids=redis.call('ZRANGE',dagOrder(g.id),0,-1)
    if #ids~=g.count then return redis.error_reply('SH_DAG_INCONSISTENT') end
    local nodes={}
    for _,n in ipairs(graphLoadNodes(ids)) do
        if not n or n.run~=g.id then return redis.error_reply('SH_DAG_INCONSISTENT') end
        nodes[#nodes+1]={ID=n.name,JobID=n.id,Status=n.status,Remaining=n.remaining,Error=n.error}
    end
    return cjson.encode({ID=g.id,MaxNodes=g.max_nodes,MaxParallel=g.max_parallel,Sealed=g.sealed,InFlight=g.in_flight,Terminal=g.terminal,Nodes=nodes})
end

local function endGraph(g,status,reason)
    local ids=redis.call('ZRANGE',dagOrder(g.id),0,-1)
    if #ids~=g.count then return redis.error_reply('SH_DAG_INCONSISTENT') end
    local active,terminal=0,0
    for i,n in ipairs(graphLoadNodes(ids)) do
        local id=ids[i]
        if not n or n.run~=g.id then return redis.error_reply('SH_DAG_INCONSISTENT') end
        if n.status=='pending' or n.status=='queued' then
            if n.status=='queued' then
                local job=read(id)
                if not job or (job.state~='ready' and job.state~='running') then return redis.error_reply('SH_DAG_INCONSISTENT') end
                cancelJob(job,reason)
                active=active+1
            else
                stage(dagJobs,'hash','HDEL',id)
                if not g.revision then stage(dagReady(g.id),'zset','ZREM',id) end
            end
            n.status,n.error,n.job=status,reason,nil
            graphSave(n)
        else
            terminal=terminal+1
        end
    end
    if active~=g.in_flight or terminal~=g.terminal then return redis.error_reply('SH_DAG_INCONSISTENT') end
    g.sealed,g.in_flight,g.terminal=true,0,g.count
    dagWrite(dagRuns,g.id,g)
    graphStageNodes()
end

if op=='dag_cancel' then
    local g=dagRead(dagRuns,arg.run)
    if not g then return redis.error_reply('SH_DAG_ABSENT') end
    if g.revision and not graphDone(g) then
        local lease=read(runJobID(g.id))
        if not lease or (lease.state~='ready' and lease.state~='running') then return redis.error_reply('SH_DAG_INCONSISTENT') end
        cancelJob(lease,arg.reason)
    end
    local err=endGraph(g,'cancelled',arg.reason)
    return err or flush() or g.id
end

local cancellations = root .. ':tree:cancellations'
local pendingCancellations = root .. ':tree:pending'

if op == 'begin_tree_cancel' then
    local job = read(arg.id)
    if not job or job.kind ~= arg.kind or job.version ~= arg.version then
        return redis.error_reply('SH_JOB_MISSING')
    end
    if arg.id:sub(1,4)=='dag:' or redis.call('HEXISTS',joinMembers,arg.id)==1 then
        return redis.error_reply('SH_TREE_NOT_ACTIVE')
    end
    local prior = redis.call('HGET',cancellations,arg.id)
    if prior then
        local intent = cjson.decode(prior)
        return {intent.reason, intent.finished and 1 or 0}
    end
    if job.state == 'ready' or job.state == 'running' then
        cancelJob(job,arg.cause)
    elseif job.state ~= 'failed' then
        return redis.error_reply('SH_TREE_NOT_ACTIVE')
    end
    stage(cancellations,'hash','HSET',arg.id,cjson.encode({reason=arg.cause,finished=false}))
    stage(pendingCancellations,'zset','ZADD',0,arg.id)
    return flush() or {arg.cause,0}
end

if op == 'finish_tree_cancel' then
    local raw = redis.call('HGET',cancellations,arg.id)
    if not raw then return redis.error_reply('SH_JOB_MISSING') end
    local intent = cjson.decode(raw)
    intent.finished = true
    stage(cancellations,'hash','HSET',arg.id,cjson.encode(intent))
    stage(pendingCancellations,'zset','ZREM',arg.id)
    return flush() or 1
end

if op == 'pending_tree_cancels' then
    local ids = redis.call('ZRANGEBYLEX',pendingCancellations,'(' .. arg.after,'+','LIMIT',0,arg.limit)
    local rows = {}
    for _, id in ipairs(ids) do
        local raw = redis.call('HGET',cancellations,id)
        if not raw then return redis.error_reply('SH_JOIN_INCONSISTENT') end
        local intent = cjson.decode(raw)
        if intent.finished then return redis.error_reply('SH_JOIN_INCONSISTENT') end
        rows[#rows+1] = {id,intent.reason}
    end
    return rows
end

if op == 'tree_groups' then
    local ids = redis.call('ZRANGEBYLEX', parentGroups(arg.id), '(' .. arg.after, '+', 'LIMIT', 0, arg.limit)
    local rows = {}
    for _, id in ipairs(ids) do
        local g = readGroup(id)
        if not g or g.parent ~= arg.id or g.expected < 1 or g.expected > 1000 then
            return redis.error_reply('SH_JOIN_INCONSISTENT')
        end
        rows[#rows+1] = {id, g.expected}
    end
    return rows
end

if op == 'cancel_task' then
    local job = read(arg.id)
    if not job or job.kind ~= arg.kind or job.version ~= arg.version then
        return 0
    end
    if arg.id:sub(1,4)=='dag:' or redis.call('HEXISTS',joinMembers,arg.id)==1 then
        return 2
    end
    if job.state == 'cancelled' then return 1 end
    if (job.state ~= 'ready' and job.state ~= 'running') or (job.wait_key and job.wait_key ~= '') then
        return 2
    end
    cancelJob(job,arg.cause)
    return flush() or 1
end

if op == 'cancel_group' then
    local g = readGroup(arg.group_id)
    if not g or g.parent ~= arg.id then return redis.error_reply('SH_JOB_MISSING') end
    if g.expected < 1 or g.expected > 1000 then return redis.error_reply('SH_JOIN_INCONSISTENT') end
    if g.revision then
        if g.finished == g.expected then return 0 end
        local lease = read(batchJobID(arg.group_id))
        if not lease or (lease.state ~= 'ready' and lease.state ~= 'running') then return redis.error_reply('SH_JOIN_INCONSISTENT') end
        cancelJob(lease,arg.cause)
        local count,err = endBatch(arg.group_id,g,true,arg.cause)
        return err or flush() or count
    end
    local count, notify = 0, false
    local initialFinished = g.finished
    for i=0,g.expected-1 do
        local id = 'child:' .. arg.group_id .. ':' .. i
        if redis.call('HGET',joinMembers,id) ~= arg.group_id then return redis.error_reply('SH_JOIN_INCONSISTENT') end
        if redis.call('HEXISTS',joinReceipts,id)==0 then
            local child = read(id)
            if not child or (child.state ~= 'ready' and child.state ~= 'running') then return redis.error_reply('SH_JOIN_INCONSISTENT') end
            cancelJob(child, arg.cause)
            count = count + 1
            stage(joinReceipts,'hash','HSET',id,cmsgpack.pack({failed=true,cancelled=true,reason=arg.cause,payload='',sequence=initialFinished+count}))
            g.finished = initialFinished+count
            if markDecision(g) then notify=true end
        end
    end
    if initialFinished + count ~= g.expected then return redis.error_reply('SH_JOIN_INCONSISTENT') end
    if count==0 then return 0 end
    g.finished = g.expected
    stage(joinGroups,'hash','HSET',arg.group_id,cjson.encode(g))
    if (g.policy or 0)==4 then
        local err = wakeProgress(arg.group_id,g,initialFinished)
        if err then return err end
    elseif notify then
        local err = wakeJoin(arg.group_id,g)
        if err then return err end
    end
    return flush() or count
end

if op == 'release_group' then
    local g=readGroup(arg.group_id)
    if not g then return 0 end
    if g.parent~=arg.id then return redis.error_reply('SH_JOIN_INCONSISTENT') end
    if g.expected<1 or g.expected>1000 or g.finished~=g.expected then
        return redis.error_reply('SH_JOIN_BUSY')
    end
    -- Missing parent is allowed only under the ordinary store invariant:
    -- a spawned parent exists and only completed jobs can be purged.
    local parent=read(g.parent)
    if parent and parent.state~='done' then return redis.error_reply('SH_JOIN_BUSY') end
    if g.revision then
        local lease = read(batchJobID(arg.group_id))
        if lease and (lease.state=='ready' or lease.state=='running') then return redis.error_reply('SH_JOIN_BUSY') end
    end
    for i=0,g.expected-1 do
        local id='child:' .. arg.group_id .. ':' .. i
        if redis.call('HGET',joinMembers,id)~=arg.group_id then return redis.error_reply('SH_JOIN_INCONSISTENT') end
        if redis.call('ZCARD',parentGroups(id)) ~= 0 then return redis.error_reply('SH_JOIN_BUSY') end
        local raw=redis.call('HGET',joinReceipts,id)
        if not raw then return redis.error_reply('SH_JOIN_INCONSISTENT') end
        local receipt=cmsgpack.unpack(raw)
        local child=read(id)
        if child and child.state~='done' and child.state~='failed' and child.state~='cancelled' then
            return redis.error_reply('SH_JOIN_BUSY')
        end
        -- Receipts own the canonical successful payload. Move it back to
        -- the ordinary result hash for an unpurged child, not for a purged
        -- one. Validate existing prototype copies before replacing them.
        if child and child.state=='done' and not receipt.failed and receipt.payload and receipt.payload~='' then
            local prior=redis.call('HGET',results,id)
            if prior and prior~=receipt.payload then return redis.error_reply('SH_JOIN_INCONSISTENT') end
            if not prior then stage(results,'hash','HSET',id,receipt.payload) end
        end
        stage(joinReceipts,'hash','HDEL',id)
        stage(joinMembers,'hash','HDEL',id)
    end
    stage(joinGroups,'hash','HDEL',arg.group_id)
    stage(parentGroups(g.parent),'zset','ZREM',arg.group_id)
    return flush() or 1
end

if op == 'join_receipts_after' then
    local g = readGroup(arg.group_id)
    if not g or g.parent ~= arg.id then return redis.error_reply('SH_JOB_MISSING') end
    local after = arg.cursor or 0
    if after < 0 or after > g.finished or g.finished > g.expected or g.expected < 1 or g.expected > 1000 then
        return redis.error_reply('SH_JOIN_INCONSISTENT')
    end
    local result = {}
    if after < g.finished then
        for i=0,g.expected-1 do
            local id = 'child:' .. arg.group_id .. ':' .. i
            local raw = redis.call('HGET',joinReceipts,id)
            if raw then
                local r = cmsgpack.unpack(raw)
                if not r.sequence or r.sequence < 1 or r.sequence > g.finished then
                    return redis.error_reply('SH_JOIN_INCONSISTENT')
                end
                if r.sequence > after then
                    local pos = r.sequence-after
                    if result[pos] then return redis.error_reply('SH_JOIN_INCONSISTENT') end
                    result[pos] = {id,r.failed and 1 or 0,r.reason,r.payload,r.cancelled and 1 or 0,i}
                end
            end
        end
        for i=1,g.finished-after do
            if not result[i] then return redis.error_reply('SH_JOIN_INCONSISTENT') end
        end
    end
    return {g.finished,g.finished == g.expected and 1 or 0,result}
end

if op == 'join_results' or op == 'join_decision' then
    local g = readGroup(arg.group_id)
    if not g or g.parent ~= arg.id then return redis.error_reply('SH_JOB_MISSING') end
    if op=='join_results' and g.finished ~= g.expected then return redis.error_reply('SH_EVENT_PENDING') end
    if op=='join_decision' and not g.decision_at then return redis.error_reply('SH_EVENT_PENDING') end
    local result = {}
    for i=0,g.expected-1 do
        local id = 'child:' .. arg.group_id .. ':' .. i
        local raw = redis.call('HGET',joinReceipts,id)
        if raw then
            local receipt = cmsgpack.unpack(raw)
            if op=='join_results' or (receipt.sequence and receipt.sequence<=g.decision_at) then
                result[#result+1] = {id,receipt.failed and 1 or 0,receipt.reason,receipt.payload,receipt.cancelled and 1 or 0,i}
            end
        elseif op=='join_results' then return redis.error_reply('SH_JOIN_INCONSISTENT') end
    end
    if op=='join_decision' then
        if #result~=g.decision_at then return redis.error_reply('SH_JOIN_INCONSISTENT') end
        return {g.satisfied and 1 or 0,result}
    end
    return result
end

local function matches(job, kind, version)
    if job.version ~= version then return false end
    if kind:sub(-2) == '.*' then
        return job.kind:sub(1, #kind - 1) == kind:sub(1, -2)
    end
    return job.kind == kind
end

if op == 'commit' then
    -- Validate against staged state before writing any Redis keys. This also
    -- allows an event to follow an enqueue in the same transaction.
    local changed, originals, inbox = {}, {}, {}
    for i, item in ipairs(arg) do
        local payload = ARGV[2 + i]
        local id = item.id
        local job = changed[id] or read(id)
        if item.job then
            if job or (id:sub(1,6)=='child:' and redis.call('HEXISTS',joinMembers,id)==1)
                   or (id:sub(1,4)=='dag:' and redis.call('HEXISTS',dagNodes,id)==1) then
                return redis.error_reply('SH_JOB_EXISTS')
            end
            changed[id] = item.job
            stage(payloads, 'hash', 'HSET', id, payload)
        else
            if not job then return redis.error_reply('SH_JOB_MISSING') end
            local eventKey = eventID(id, item.key)
            local prior = inbox[eventKey] or readEvent(id, item.key)
            if prior then
                if prior.payload ~= payload then return redis.error_reply('SH_EVENT_CONFLICT') end
            else
                if job.state == 'done' or job.state == 'failed' or job.state == 'cancelled' then
                    return redis.error_reply('SH_EVENT_CLOSED')
                end
                if job.wait_key == item.key and now >= job.wait_until then
                    return redis.error_reply('SH_EVENT_LATE')
                end
                inbox[eventKey] = {id = id, key = item.key, payload = payload, at = now}
                if job.state == 'ready' and job.wait_key == item.key then
                    if not changed[id] then originals[id] = {kind = job.kind, version = job.version, state = job.state} end
                    job.ready_at = now
                    changed[id] = job
                end
            end
        end
    end
    for id, job in pairs(changed) do save(job, originals[id]) end
    for _, event in pairs(inbox) do
        stage(eventHash(event.id), 'hash', 'HSET', event.key, cmsgpack.pack({payload = event.payload, at = event.at}))
    end
    return flush() or 'OK'
end

if op == 'claim' then
    local claimKey = root .. ':claim:' .. arg.claim_id
    local saved = redis.call('GET', claimKey)
    local result = {}
    if saved then
        local receipt = cjson.decode(saved)
        if now < receipt.until_ms then
            for _, entry in ipairs(receipt.jobs) do
                local job = read(entry.id)
                if job and job.state == 'running' and job.fence == entry.fence and job.lease_until > now then
                    result[#result + 1] = row(job)
                end
            end
        end
        return result
    end

    local ids = redis.call('ZRANGEBYSCORE', index('active', arg.version, arg.kind), '-inf', now, 'LIMIT', 0, arg.limit)
    if #ids == 0 then return result end
    local receipt = {until_ms = now + arg.lease, jobs = {}}
    for _, id in ipairs(ids) do
        local job = read(id)
        if not job or not matches(job, arg.kind, arg.version)
            or not ((job.state == 'ready' and job.ready_at <= now)
                or (job.state == 'running' and job.lease_until <= now)) then
            return redis.error_reply('SH_INVALID_CLAIM_INDEX')
        end
        job.state, job.lease_until = 'running', receipt.until_ms
        job.fence, job.attempt = job.fence + 1, job.attempt + 1
        result[#result + 1] = row(job, save(job))
        receipt.jobs[#receipt.jobs + 1] = {id = id, fence = job.fence}
    end
    -- Keep the receipt through the lease and an additional retry window.
    stage(claimKey, 'string', 'SET', cjson.encode(receipt), 'PX', arg.lease + 120000)
    return flush() or result
end

if op == 'failed' then
    local ids = redis.call('ZRANGEBYLEX', index('failed', arg.version, arg.kind), '(' .. arg.after, '+', 'LIMIT', 0, arg.limit)
    local result = {}
    for _, id in ipairs(ids) do
        local job = read(id)
        if not job or job.state ~= 'failed' or not matches(job, arg.kind, arg.version) then
            return redis.error_reply('SH_INVALID_FAILED_INDEX')
        end
        result[#result + 1] = row(job)
    end
    return result
end

if op == 'event' then
    local event = readEvent(arg.id, arg.key)
    if event and event.at < arg.deadline then return event.payload end
    if now >= arg.deadline then return redis.error_reply('SH_EVENT_EXPIRED') end
    return redis.error_reply('SH_EVENT_PENDING')
end

if op == 'result' then
    local result = redis.call('HGET', results, arg.id)
    if result and result ~= '' then return result end
    -- Child receipts own their result bytes. Keep ordinary job lookup
    -- unchanged; a purged child still has join history, not a live result.
    if arg.id:sub(1,6)=='child:' then
        local child=read(arg.id)
        if child and child.state=='done' then
            local raw=redis.call('HGET',joinReceipts,arg.id)
            if raw then
                local receipt=cmsgpack.unpack(raw)
                if not receipt.failed and receipt.payload and receipt.payload~='' then return receipt.payload end
            end
        end
    end
    return redis.error_reply('SH_RESULT_MISSING')
end

if op == 'purge' then
    local ids = redis.call('ZRANGEBYSCORE', completed, '-inf', math.min(arg.ready_at, now), 'LIMIT', 0, arg.limit)
    for _, id in ipairs(ids) do
        local job = read(id)
        if not job or job.state ~= 'done' then
            return redis.error_reply('SH_INVALID_COMPLETED_INDEX')
        end
        stage(jobs, 'hash', 'HDEL', id)
        stage(results, 'hash', 'HDEL', id)
        stage(payloads, 'hash', 'HDEL', id)
        -- One per-job hash; UNLINK frees potentially large inboxes asynchronously.
        stage(eventHash(id), 'hash', 'UNLINK')
        stage(completed, 'zset', 'ZREM', id)
    end
    return flush() or #ids
end

local job = read(arg.id)

local before, terminalGraph
if job then before = {kind = job.kind, version = job.version, state = job.state} end
if op == 'replay' then
    if arg.id:sub(1,4)=='dag:' then return redis.error_reply('SH_JOB_NOT_FAILED') end
    if not job or job.state ~= 'failed' or not matches(job, arg.kind, arg.version) then
        return redis.error_reply('SH_JOB_NOT_FAILED')
    end
    job.state, job.ready_at = 'ready', arg.ready_at
    job.fence, job.replay_count = job.fence + 1, job.replay_count + 1
    job.attempt, job.wait_key, job.wait_until, job.last_error = 0, nil, nil, nil
else
    if not job or job.state ~= 'running' or job.fence ~= arg.fence or job.lease_until <= now then
        return redis.error_reply('SH_LEASE_LOST')
    end
    if op == 'renew' then
        job.lease_until = now + arg.lease
    elseif op == 'release_unstarted' then
        if job.attempt <= 0 then return redis.error_reply('SH_LEASE_LOST') end
        job.state, job.ready_at, job.lease_until = 'ready', now, nil
        job.fence, job.attempt = job.fence + 1, job.attempt - 1
    elseif op == 'apply' or op == 'spawn' or op == 'child_apply' or op == 'dag_apply' then
        job.state, job.ready_at = 'ready', now
        job.lease_until, job.wait_key, job.wait_until, job.last_error = nil, nil, nil, nil
        job.attempt, job.fence = 0, job.fence + 1
        if arg.next then
            job.kind = arg.next
            job.generation = (job.generation or 0) + 1
            if not arg.keep_payload then stage(payloads, 'hash', 'HSET', job.id, ARGV[3]) end
        elseif arg.key then
            job.wait_key, job.wait_until = arg.key, arg.deadline
            if not arg.keep_payload then stage(payloads, 'hash', 'HSET', job.id, ARGV[3]) end
            local event = readEvent(job.id, arg.key)
            if not event or event.at >= arg.deadline then job.ready_at = arg.deadline end
            if op == 'spawn' then
                if event or arg.deadline <= now or readGroup(arg.group_id) then return redis.error_reply('SH_JOIN_INCONSISTENT') end
                local seen = {}
                local lease = arg.batch_job
                if lease and read(lease.id) then return redis.error_reply('SH_JOB_EXISTS') end
                for i,child in ipairs(arg.children) do
                    if seen[child.id] or read(child.id) or redis.call('HEXISTS',joinMembers,child.id)==1 then return redis.error_reply('SH_JOB_EXISTS') end
                    seen[child.id]=true
                    stage(joinMembers,'hash','HSET',child.id,arg.group_id)
                    if lease then
                        stage(batchMembers,'hash','HSET',child.id,cmsgpack.pack({cjson.encode(child),ARGV[4+i],0,0}))
                    else
                        stage(payloads,'hash','HSET',child.id,ARGV[4+i])
                        save(child)
                    end
                end
                local revision
                if lease then
                    stage(payloads,'hash','HSET',lease.id,'')
                    save(lease)
                    revision = 0
                end
                stage(joinGroups,'hash','HSET',arg.group_id,cjson.encode({parent=job.id,deadline=arg.deadline,expected=#arg.children,finished=0,policy=arg.policy or 0,quorum=arg.quorum or 0,successes=0,revision=revision}))
                stage(parentGroups(job.id),'zset','ZADD',0,arg.group_id)
            end
        else
            job.state = 'done'
            if op~='dag_apply' then stage(completed, 'zset', 'ZADD', now, job.id) end
            stage(payloads, 'hash', 'HDEL', job.id)
            if op ~= 'child_apply' and ARGV[4] ~= '' then stage(results, 'hash', 'HSET', job.id, ARGV[4]) end
            if op == 'child_apply' then
                if job.id == batchJobID(job.subject) then
                    local g = readGroup(job.subject)
                    if not g or not g.revision or g.finished ~= g.expected then return redis.error_reply('SH_JOIN_INCONSISTENT') end
                else
                    local err = recordTerminal(job,false,'',ARGV[4])
                    if err then return err end
                end
            elseif op == 'dag_apply' then
                local err
                err,terminalGraph=graphFinish(job.id,'succeeded','')
                if err then return err end
            elseif job.id:sub(1,4)=='dag:' then
                return redis.error_reply('SH_DAG_ROUTE')
            end
        end
    elseif op == 'retry' or op == 'fail' or op == 'child_fail' or op == 'dag_fail' or op == 'dag_run_fail' then
        job.lease_until, job.last_error = nil, arg.cause
        if op == 'retry' then
            job.state, job.ready_at = 'ready', arg.ready_at
        else
            job.state = 'failed'
            if op == 'child_fail' then
                if job.id == batchJobID(job.subject) then
                    local g = readGroup(job.subject)
                    if not g or not g.revision then return redis.error_reply('SH_JOIN_INCONSISTENT') end
                    local _,err = endBatch(job.subject,g,false,arg.cause)
                    if err then return err end
                else
                    local err = recordTerminal(job,true,arg.cause,'')
                    if err then return err end
                end
            elseif op == 'dag_fail' then
                local err
                err,terminalGraph=graphFinish(job.id,'failed',arg.cause)
                if err then return err end
            elseif op == 'dag_run_fail' then
                local g=dagRead(dagRuns,job.subject)
                if not g or not g.revision or job.id~=runJobID(g.id) then return redis.error_reply('SH_DAG_INCONSISTENT') end
                local err=endGraph(g,'failed',arg.cause)
                if err then return err end
                terminalGraph=g.id
            elseif job.id:sub(1,4)=='dag:' then
                return redis.error_reply('SH_DAG_ROUTE')
            end
        end
    end
end
save(job, before)
return flush() or terminalGraph or 'OK'
