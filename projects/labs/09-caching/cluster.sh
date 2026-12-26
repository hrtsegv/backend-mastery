#!/usr/bin/env bash
# A Redis Cluster of three primaries and three replicas in one container: slots,
# redirects, keys that belong together, and a failover.   ./cluster.sh   (15 s)
set -euo pipefail
c=bem-cache-cluster
trap 'docker rm -fv $c >/dev/null 2>&1 || true' EXIT
docker rm -fv $c >/dev/null 2>&1 || true
# Nodes talk to each other on a second port, the cluster bus. Redis 8.12 refuses to
# start while that port is unauthenticated, unless TLS is on or the setting below
# declares that only trusted hosts can reach it. Here that is true: with
# "--network none" the container has nothing but its own loopback interface.
docker run -d --name $c --network none redis:8.12.2 sh -c '
  for p in 7001 7002 7003 7004 7005 7006; do
    mkdir -p /data/$p; cd /data/$p
    redis-server --port $p --cluster-enabled yes --cluster-node-timeout 2000 --cluster-bus-port-protected-mode no --save "" --appendonly no --pidfile /data/$p/pid --daemonize yes >/dev/null
  done; sleep infinity' >/dev/null
cli() { docker exec -i $c redis-cli "$@"; }
tries=0
for p in 7001 7002 7003 7004 7005 7006; do
  until cli -p $p ping >/dev/null 2>&1; do
    tries=$((tries + 1)); [ $tries -gt 100 ] && { echo "node $p does not start:"; docker logs $c 2>&1 | tail -5; exit 1; }
    sleep 0.1
  done
done
cli --cluster create 127.0.0.1:700{1,2,3,4,5,6} --cluster-replicas 1 --cluster-yes >/dev/null
until cli -p 7001 cluster info | grep -q cluster_state:ok; do sleep 0.2; done
# "ok" only means that every slot has a primary. A primary waits 5 s before it sends
# its data to a new replica (repl-diskless-sync-delay), and a replica that has never
# received the data cannot take over. Without this loop, step 3 usually fails.
for p in 7004 7005 7006; do until cli -p $p info replication | grep -q master_link_status:up; do sleep 0.2; done; done

echo "1. slots"
cli -p 7001 cluster nodes | awk '/master/ {split($2, a, "@"); print "   " a[1] " owns slots " $9}' | sort
for k in user:1 user:2 'user:{42}:name' 'user:{42}:cart'; do echo "   $k -> slot $(cli -p 7001 cluster keyslot "$k")"; done

echo "2. asking the wrong node, and asking for two keys at once"
echo "   SET user:1 Ada, sent to port 7001: $(cli -p 7001 set user:1 Ada 2>&1)"
echo "   MGET user:1 user:2: $(cli -p 7001 -c mget user:1 user:2 2>&1)"
cli -p 7001 -c mset 'user:{42}:name' Ada 'user:{42}:cart' 3 >/dev/null
echo "   MGET user:{42}:name user:{42}:cart: $(cli -p 7001 -c mget 'user:{42}:name' 'user:{42}:cart' 2>&1 | tr '\n' ' ')"

echo "3. one primary dies while a client writes to it"
key=counter:x; slot=$(cli -p 7001 cluster keyslot $key)
owner=$(cli -p 7001 cluster nodes | awk -v s="$slot" '/master/ {split($2, a, ":"); split(a[2], b, "@"); split($9, r, "-"); if (r[1]+0 <= s+0 && s+0 <= r[2]+0) print b[1]}')
other=7001; [ "$owner" = 7001 ] && other=7002
answers=$(mktemp)
(docker exec $c timeout 4 sh -c "yes INCR $key | redis-cli -p $owner" > "$answers" 2>/dev/null || true) &
sleep 2
docker exec $c sh -c "kill -9 \$(cat /data/$owner/pid)"
t0=$(date +%s%3N)
echo "   $key is in slot $slot; its primary, on port $owner, is killed"
seen=""
while :; do
  now=$(cli -p $other -c get $key 2>&1 | head -1 || true) # it fails while the primary is gone
  [[ $now =~ ^[0-9]+$ ]] && break
  [ $(( $(date +%s%3N) - t0 )) -gt 30000 ] && { echo "   no failover within 30 s"; exit 1; }
  [ "$now" != "$seen" ] && echo "   after $(( $(date +%s%3N) - t0 )) ms: ${now:-no answer}" && seen=$now
  sleep 0.05
done
echo "   after $(( $(date +%s%3N) - t0 )) ms: the replica has taken over (node timeout: 2000 ms)"
wait
echo "   last number confirmed by the old primary: $(grep -E '^[0-9]+$' "$answers" | tail -1); on the new primary: $now"
rm -f "$answers"
cli -p $other cluster nodes | awk '/master/ {split($2, a, "@"); print "   " a[1] " " $3 " " $9}' | sort
