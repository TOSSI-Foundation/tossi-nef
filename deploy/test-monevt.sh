#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
# SPDX-FileCopyrightText: 2026 TOSSI Foundation
# SPDX-License-Identifier: Apache-2.0

# Prove Nnef_EventExposure / MonitoringEvent (TS 29.122 clause 5.3) works end to end:
# AF -> NEF -> Nudm_SDM (GPSI->SUPI) -> Namf_EventExposure -> AMF.
#
#   deploy/test-monevt.sh [externalId]
#
# PREREQUISITE: the UE must be REGISTERED. The AMF matches on SUPI and refuses an
# unknown UE with 403 "UE is not served by this AMF", so run
#   deploy/ran-start.sh
# first. The subscriber also needs a subscriptionData.identityData entry mapping the
# GPSI to its SUPI (seeded for Step 1).
#
# Only LOCATION_REPORTING and LOSS_OF_CONNECTIVITY are supported, and that is set by
# what TOSSI Core's AMF really reports - see D-5 and D-11 in
# ~/NEF-DEVELOPMENT-PROGRESS.md. UE_REACHABILITY is deliberately a 501.
set -uo pipefail
NS=${NS:-tossi-core}
GPSI=${1:-msisdn-0900000000}
AF=${AF:-monevt-test}
K="kubectl"
ok(){ printf '  \033[1;32mPASS\033[0m  %s\n' "$1"; }
no(){ printf '  \033[1;31mFAIL\033[0m  %s\n' "$1"; }
hd(){ printf '\n\033[1;36m== %s\033[0m\n' "$1"; }

IP=$($K -n $NS get pod -l app=nef -o jsonpath='{.items[0].status.podIP}' 2>/dev/null)
[ -n "$IP" ] || { no "no NEF pod"; exit 1; }
N="https://$IP:29505/3gpp-monitoring-event/v1/$AF/subscriptions"
D=$(mktemp -d); trap 'rm -rf $D' EXIT

body(){ # monitoringType maxReports
  printf '{"externalId":"%s","notificationDestination":"http://127.0.0.100:8080/n","monitoringType":"%s","maximumNumberOfReports":%s}' \
    "$GPSI" "$1" "$2"
}
post(){ curl -sk -o $D/o -w '%{http_code}' --max-time 20 -X POST -H 'Content-Type: application/json' --data "$1" "$N"; }
chk(){ printf '  %-44s' "$1"; }

hd "1. validation"
for spec in "no externalId/msisdn|400|{\"notificationDestination\":\"http://a/n\",\"monitoringType\":\"LOCATION_REPORTING\",\"maximumNumberOfReports\":1}" \
            "no notificationDestination|400|{\"externalId\":\"$GPSI\",\"monitoringType\":\"LOCATION_REPORTING\",\"maximumNumberOfReports\":1}" \
            "bogus monitoringType|400|{\"externalId\":\"$GPSI\",\"notificationDestination\":\"http://a/n\",\"monitoringType\":\"NOT_A_TYPE\",\"maximumNumberOfReports\":1}"; do
  IFS='|' read -r name want b <<<"$spec"
  c=$(post "$b"); [ "$c" = "$want" ] && ok "$name -> $c" || no "$name -> $c (wanted $want)"
done
# A real monitoring type the AMF cannot back is a 501 naming what works, not a 400.
for t in UE_REACHABILITY COMMUNICATION_FAILURE PDN_CONNECTIVITY_STATUS; do
  c=$(post "$(body $t 1)")
  if [ "$c" = 501 ] && grep -q LOCATION_REPORTING $D/o; then
    ok "unbacked $t -> 501 listing what works"
  else
    no "unbacked $t -> $c"
  fi
done

hd "2. one-time LOCATION_REPORTING (200 + MonitoringNotification)"
c=$(post "$(body LOCATION_REPORTING 1)")
[ "$c" = 200 ] && ok "POST -> 200" || no "POST -> $c"
cat $D/o | head -c 400; echo
if grep -q '"cellId"' $D/o && grep -q '"plmnId"' $D/o; then
  ok "the AMF's real cell / TAC / PLMN reached the AF"
else
  no "no location in the report (is the UE registered? run ran-start.sh)"
fi
grep -q '"ageOfLocationInfo"' $D/o && no "a bogus ageOfLocationInfo leaked through (D-11)" \
  || ok "no bogus ageOfLocationInfo"

hd "3. one-time LOSS_OF_CONNECTIVITY on a registered UE"
c=$(post "$(body LOSS_OF_CONNECTIVITY 1)")
[ "$c" = 200 ] && ok "POST -> 200" || no "POST -> $c"
# A registered UE has not lost connectivity, so the correct answer is no report.
if grep -q 'monitoringEventReports' $D/o; then
  no "reported loss of connectivity for a registered UE"
else
  ok "no report, which is the answer: the UE is on the network"
fi

hd "4. continuous subscription lifecycle"
c=$(post "$(body LOCATION_REPORTING 10)")
[ "$c" = 201 ] && ok "POST -> 201 Created" || no "POST -> $c"
SUB=$(python3 -c 'import json,sys; print(json.load(sys.stdin).get("self","").rsplit("/",1)[-1])' < $D/o 2>/dev/null)
[ -n "$SUB" ] && ok "self = .../subscriptions/$SUB" || no "no self in the response"
c=$(curl -sk -o $D/o -w '%{http_code}' --max-time 15 "$N"); \
  [ "$c" = 200 ] && ok "GET collection -> 200" || no "GET collection -> $c"
c=$(curl -sk -o $D/o -w '%{http_code}' --max-time 15 "$N/$SUB"); \
  [ "$c" = 200 ] && ok "GET individual -> 200" || no "GET individual -> $c"
c=$(curl -sk -o $D/o -w '%{http_code}' --max-time 20 -X PUT -H 'Content-Type: application/json' \
     --data "$(body LOCATION_REPORTING 20)" "$N/$SUB"); \
  [ "$c" = 200 ] && ok "PUT individual -> 200" || no "PUT individual -> $c"
c=$(curl -sk -o $D/o -w '%{http_code}' --max-time 15 -X DELETE "$N/$SUB"); \
  [ "$c" = 204 ] && ok "DELETE -> 204" || no "DELETE -> $c"
c=$(curl -sk -o $D/o -w '%{http_code}' --max-time 15 "$N/$SUB"); \
  [ "$c" = 404 ] && ok "GET after delete -> 404" || no "GET after delete -> $c"

hd "5. did the NEF release the AMF subscriptions it made?"
LEFT=$($K -n $NS logs deploy/nef --tail=400 2>/dev/null | grep -c 'Could not release AMF subscription')
[ "$LEFT" = 0 ] && ok "no leaked AMF subscriptions" || no "$LEFT AMF subscription(s) could not be released"

printf '\ndone.\n'
