#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
# SPDX-FileCopyrightText: 2026 TOSSI Foundation
# SPDX-License-Identifier: Apache-2.0

# Prove Nnef_ParameterProvision (TS 29.122 clause 5.10) works end to end:
# AF -> NEF -> Nudm_ParameterProvision -> UDR -> Mongo.
#
#   deploy/test-cpprov.sh [gpsi]
#
# Unlike the PCF-backed services this one's effect is directly observable, so the
# script checks the core's own database rather than just the HTTP status.
#
# PREREQUISITE the script handles for you: the UE needs a subscriptionData.ppData
# document. A JSON Patch cannot be applied to a document that does not exist, and
# neither TOSSI Core's UDM nor its UDR implements the pp-data-store resource that
# TS 29.503 clause 6.6.3.3 defines for creating one (defect D-8). Without it the
# first POST returns the UDR's "403 Modify not allowed".
set -uo pipefail
NS=${NS:-tossi-core}
GPSI=${1:-msisdn-0900000000}
AF=${AF:-cpprov-test}
K="kubectl"
ok(){ printf '  \033[1;32mPASS\033[0m  %s\n' "$1"; }
no(){ printf '  \033[1;31mFAIL\033[0m  %s\n' "$1"; }
hd(){ printf '\n\033[1;36m== %s\033[0m\n' "$1"; }

IP=$($K -n $NS get pod -l app=nef -o jsonpath='{.items[0].status.podIP}' 2>/dev/null)
[ -n "$IP" ] || { no "no NEF pod"; exit 1; }
N="https://$IP:29505/3gpp-cp-parameter-provisioning/v1/$AF/subscriptions"

# What the UDR currently stores for this UE, as one line.
eub(){ $K -n $NS exec mongodb-0 -- mongosh --quiet tossi --eval \
  'var d=db.getCollection("subscriptionData.ppData").findOne({ueId:"'"$GPSI"'"},{_id:0});
   print(d ? JSON.stringify(d.expectedUeBehaviourParameters||null) : "NO DOCUMENT")' 2>/dev/null | tail -1; }

hd "0. prerequisite: ppData document for $GPSI"
if [ "$(eub)" = "NO DOCUMENT" ]; then
  $K -n $NS exec mongodb-0 -- mongosh --quiet tossi \
    --eval 'db.getCollection("subscriptionData.ppData").insertOne({ueId:"'"$GPSI"'"})' >/dev/null 2>&1
  ok "seeded (see D-8 — the create route does not exist in TOSSI Core)"
else
  ok "already present"
fi
echo "  stored now: $(eub)"

BODY='{"externalId":"'"$GPSI"'","dnn":"internet","supportedFeatures":"01",
 "cpParameterSets":[{"setId":"sensor-hourly","periodicCommunicationIndicator":"PERIODICALLY",
  "periodicTime":3600,"communicationDurationTime":60,"scheduledCommunicationType":"UPLINK_ONLY",
  "stationaryIndication":"STATIONARY","trafficProfile":"SINGLE_TRANS_UL"}]}'

hd "1. validation is enforced before anything reaches the UDM"
chk(){ # name expected-status body
  local c; c=$(curl -sk -o /dev/null -w '%{http_code}' --max-time 10 \
        -X POST -H 'Content-Type: application/json' --data "$3" "$N")
  [ "$c" = "$2" ] && ok "$1 -> $c" || no "$1 -> $c (wanted $2)"; }
chk "no externalId/msisdn"    400 '{"dnn":"internet","cpParameterSets":[{"setId":"s1","periodicTime":60}]}'
chk "empty cpParameterSets"   400 '{"externalId":"'"$GPSI"'","cpParameterSets":[]}'
chk "PERIODICALLY no period"  400 '{"externalId":"'"$GPSI"'","cpParameterSets":[{"setId":"s1","periodicCommunicationIndicator":"PERIODICALLY"}]}'

hd "2. provision -> does it land in the UDR?"
LOC=$(curl -sk -D - -o /dev/null --max-time 10 -X POST -H 'Content-Type: application/json' \
      --data "$BODY" "$N" | grep -i '^location:' | tr -d '\r' | awk '{print $2}')
[ -n "$LOC" ] && ok "POST 201, Location: $LOC" || { no "POST did not create a subscription"; }
STORED=$(eub); echo "  stored now: $STORED"
echo "$STORED" | grep -q '"periodicTime":3600' \
  && ok "periodicTime reached subscriptionData.ppData via the UDM" \
  || no "the provisioned values did not reach the UDR"

SUB=${LOC##*/}
hd "3. read / update"
for m in "GET $N/$SUB" "PUT $N/$SUB"; do
  set -- $m
  if [ "$1" = PUT ]; then
    c=$(curl -sk -o /dev/null -w '%{http_code}' --max-time 10 -X PUT \
        -H 'Content-Type: application/json' --data "$BODY" "$2")
  else
    c=$(curl -sk -o /dev/null -w '%{http_code}' --max-time 10 "$2")
  fi
  [ "$c" = 200 ] && ok "$1 individual -> 200" || no "$1 individual -> $c"
done
c=$(curl -sk -o /dev/null -w '%{http_code}' --max-time 10 "$N"); \
  [ "$c" = 200 ] && ok "GET collection -> 200" || no "GET collection -> $c"

hd "4. withdraw -> is the provisioning actually gone?"
c=$(curl -sk -o /dev/null -w '%{http_code}' --max-time 10 -X DELETE "$N/$SUB")
[ "$c" = 204 ] && ok "DELETE -> 204" || no "DELETE -> $c"
STORED=$(eub); echo "  stored now: $STORED"
# D-8: "remove" would be reported as applied but leave the old values behind, so
# the NEF empties the member instead. Anything with values left is a real failure.
echo "$STORED" | grep -q 'periodicTime' \
  && no "stale values survived the withdrawal" \
  || ok "provisioning withdrawn from the UDR"
c=$(curl -sk -o /dev/null -w '%{http_code}' --max-time 10 "$N/$SUB")
[ "$c" = 404 ] && ok "GET after delete -> 404" || no "GET after delete -> $c"

printf '\ndone.\n'
