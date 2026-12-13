#!/usr/bin/env bash
# Show node liveness, replica/lease counts, HAProxy backend state and
# leaseholder placement of the roachbank tables.
set -uo pipefail

for n in cockroach1 cockroach2 cockroach3 cockroach4; do
  if docker exec "$n" true 2>/dev/null; then HOST=$n; break; fi
done
SQL=(docker exec "$HOST" ./cockroach sql --insecure --format=table)

"${SQL[@]}" -e "
SELECT n.node_id, n.address, l.membership,
       CASE WHEN n.is_live THEN 'live' ELSE 'DOWN' END AS status,
       n.ranges, n.leases
FROM crdb_internal.gossip_nodes n JOIN crdb_internal.gossip_liveness l USING (node_id)
ORDER BY n.node_id;"

echo "Leaseholders of roachbank ranges per node:"
"${SQL[@]}" -d roachbank -e "
SET CLUSTER SETTING sql.show_ranges_deprecated_behavior.enabled = false;
SELECT lease_holder AS node_id, count(*) AS roachbank_leases
FROM [SHOW RANGES FROM DATABASE roachbank WITH DETAILS] GROUP BY 1 ORDER BY 1;" 2>/dev/null

echo "HAProxy backends (name, status, current sessions, total sessions):"
curl -s "http://localhost:8404/stats;csv" | awk -F, '$1=="cockroach_nodes" && $2!="BACKEND" {printf "  %-12s %-6s cur=%-4s total=%s\n", $2, $18, $5, $8}'
