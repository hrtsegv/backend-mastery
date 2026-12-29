-- A token bucket in one number: the moment at which the bucket will be full again.
-- KEYS[1]: the customer. ARGV: microseconds per token, size of the bucket, tokens wanted.
-- Returns 0 if allowed, otherwise the milliseconds until it is worth trying again.
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000000 + tonumber(t[2])
local per, size, want = tonumber(ARGV[1]), tonumber(ARGV[2]), tonumber(ARGV[3])
local full = math.max(now, tonumber(redis.call('GET', KEYS[1]) or now)) + want * per
local wait = full - size * per - now
if wait > 0 then
  return math.ceil(wait / 1000)
end
local ttl = math.ceil((full - now) / 1000)
redis.call('SET', KEYS[1], string.format('%.0f', full), 'PX', ttl)
return 0
