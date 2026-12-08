local key = KEYS[1]
local op, receiptKey = ARGV[1], 'receipt:' .. ARGV[2]
local amount = cjson.decode(ARGV[3])
local zero = {0,0,0,0}
local function equal(a,b)
    for i=1,4 do if a[i]~=b[i] then return false end end
    return true
end
local function fits(a,b)
    for i=1,4 do if a[i]>b[i] then return false end end
    return true
end
local function add(a,b)
    local out={}
    for i=1,4 do out[i]=a[i]+b[i] end
    return out
end
local function sub(a,b)
    local out={}
    for i=1,4 do out[i]=a[i]-b[i] end
    return out
end
-- Redis cjson defaults to 14 significant digits, which is insufficient for
-- our integer bound. Persist exact decimal strings and return exact JSON
-- numbers via a custom encoder; never round a budget on serialization.
local function vector(v)
    return '['..string.format('%.0f',v[1])..','..string.format('%.0f',v[2])..','..string.format('%.0f',v[3])..','..string.format('%.0f',v[4])..']'
end
local function snapshot(s)
    return '{"Limit":'..vector(s.Limit)..',"Held":'..vector(s.Held)..',"Spent":'..vector(s.Spent)..'}'
end
local function receipt(r)
    return '{"State":"'..r.State..'","Held":'..vector(r.Held)..',"Actual":'..vector(r.Actual)..'}'
end
local raw=redis.call('HGET',key,'ledger')
if op=='create' then
    if raw then
        if not equal(cjson.decode(raw).Limit,amount) then return redis.error_reply('BUDGET_CONFLICT') end
    else
        redis.call('HSET',key,'ledger',snapshot({Limit=amount,Held=zero,Spent=zero}))
    end
    return 'OK'
end
if not raw then return redis.error_reply('BUDGET_MISSING') end
local s=cjson.decode(raw)
if op=='snapshot' then return raw end
local saved=redis.call('HGET',key,receiptKey)
local r=nil
if saved then r=cjson.decode(saved) end
if op=='reserve' then
    if r then
        if not equal(r.Held,amount) then return redis.error_reply('BUDGET_CONFLICT') end
        return saved
    end
    if not fits(amount,sub(sub(s.Limit,s.Held),s.Spent)) then return redis.error_reply('BUDGET_EXHAUSTED') end
    s.Held=add(s.Held,amount)
    r={State='reserved',Held=amount,Actual=zero}
elseif op=='settle' then
    if not r then return redis.error_reply('BUDGET_MISSING') end
    if r.State=='settled' then
        if not equal(r.Actual,amount) then return redis.error_reply('BUDGET_CONFLICT') end
        return saved
    end
    if r.State~='reserved' then return redis.error_reply('BUDGET_CLOSED') end
    if not fits(amount,r.Held) then return redis.error_reply('BUDGET_OVERRUN') end
    s.Held=sub(s.Held,r.Held)
    s.Spent=add(s.Spent,amount)
    r.State,r.Actual='settled',amount
elseif op=='release' then
    if not r then return redis.error_reply('BUDGET_MISSING') end
    if r.State=='released' then return saved end
    if r.State~='reserved' then return redis.error_reply('BUDGET_CLOSED') end
    s.Held=sub(s.Held,r.Held)
    r.State='released'
else
    return redis.error_reply('BUDGET_INVALID')
end
local out=receipt(r)
redis.call('HSET',key,'ledger',snapshot(s),receiptKey,out)
return out
