#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
# SPDX-FileCopyrightText: 2026 TOSSI Foundation
# SPDX-License-Identifier: Apache-2.0

# Prove Nnef_BDTPNegotiation (TS 29.122 clause 5.9) works end to end:
# AF -> NEF -> Npcf_BDTPolicyControl -> PCF -> UDR -> Mongo.
#
#   deploy/test-bdt.sh
#
# PREREQUISITE: the patched UDR. The PCF reads GET /policy-data/bdt-data on every
# BDT create and treats anything but 200 as fatal, answering 503 "UDR query failed";
# stock TOSSI Core answers 501 there, so the whole negotiation is dead without
# deploy/build-udr.sh (defect D-13).
#
# No UE is needed: BDT is a negotiation about future traffic, not about a session.
set -uo pipefail
NS=${NS:-tossi-core}
AF=${AF:-bdt-test}
ASP=${ASP:-asp-$RANDOM}
K="kubectl"
ok(){ printf '  \033[1;32mPASS\033[0m  %s\n' "$1"; }
no(){ printf '  \033[1;31mFAIL\033[0m  %s\n' "$1"; }
hd(){ printf '\n\033[1;36m== %s\033[0m\n' "$1"; }

IP=$($K -n $NS get pod -l app=nef -o jsonpath='{.items[0].status.podIP}' 2>/dev/null)
[ -n "$IP" ] || { no "no NEF pod"; exit 1; }
N="https://$IP:29505/3gpp-bdt/v1/$AF/subscriptions"
D=$(mktemp -d); trap 'rm -rf $D' EXIT

WIN='{"startTime":"2026-09-25T02:00:00Z","stopTime":"2026-09-25T05:00:00Z"}'
GOOD="{\"aspId\":\"$ASP\",\"numberOfUEs\":500,\"volumePerUE\":{\"totalVolume\":20971520},\"desiredTimeWindow\":$WIN}"
req(){ curl -sk -o $D/o -w '%{http_code}' --max-time 20 "$@"; }
# What the UDR has stored for this ASP, as one line.
stored(){ $K -n $NS exec mongodb-0 -- mongosh --quiet tossi --eval \
  'var d=db.getCollection("policyData.bdtData").findOne({aspId:"'"$ASP"'"},{_id:0});
   print(d ? JSON.stringify(d.transPolicy) : "NO DOCUMENT")' 2>/dev/null | tail -1; }

hd "0. prerequisite: is the UDR's bdt-data route wired?"
UDR=$($K -n $NS get pod -l app=udr -o jsonpath='{.items[0].status.podIP}' 2>/dev/null)
c=$(curl -sk -o /dev/null -w '%{http_code}' --max-time 10 "https://$UDR:29504/nudr-dr/v2/policy-data/bdt-data")
[ "$c" = 200 ] && ok "GET /policy-data/bdt-data -> 200" \
  || no "GET /policy-data/bdt-data -> $c (stock UDR answers 501; run build-udr.sh — D-13)"

hd "1. validation is enforced before the PCF is bothered"
chk(){ local c; c=$(req -X POST -H 'Content-Type: application/json' -d "$3" "$N")
       [ "$c" = "$2" ] && ok "$1 -> $c" || no "$1 -> $c (wanted $2)"; }
chk "no aspId"            400 "{\"numberOfUEs\":5,\"volumePerUE\":{\"totalVolume\":100},\"desiredTimeWindow\":$WIN}"
chk "zero numberOfUEs"    400 "{\"aspId\":\"a\",\"numberOfUEs\":0,\"volumePerUE\":{\"totalVolume\":100},\"desiredTimeWindow\":$WIN}"
chk "zero volume"         400 "{\"aspId\":\"a\",\"numberOfUEs\":5,\"volumePerUE\":{\"totalVolume\":0},\"desiredTimeWindow\":$WIN}"
chk "no desiredTimeWindow" 400 "{\"aspId\":\"a\",\"numberOfUEs\":5,\"volumePerUE\":{\"totalVolume\":100}}"
chk "backwards window"    400 "{\"aspId\":\"a\",\"numberOfUEs\":5,\"volumePerUE\":{\"totalVolume\":100},\"desiredTimeWindow\":{\"startTime\":\"2026-09-25T05:00:00Z\",\"stopTime\":\"2026-09-25T02:00:00Z\"}}"
# warningNotification is refused rather than silently dropped: this PCF never sends one.
chk "warningNotification" 501 "{\"aspId\":\"a\",\"warningNotification\":true,\"numberOfUEs\":5,\"volumePerUE\":{\"totalVolume\":100},\"desiredTimeWindow\":$WIN}"

hd "2. negotiate: does the network offer a transfer window?"
c=$(req -X POST -H 'Content-Type: application/json' -d "$GOOD" "$N")
[ "$c" = 201 ] && ok "POST -> 201" || no "POST -> $c"
python3 -m json.tool < $D/o 2>/dev/null | head -22
SUB=$(python3 -c 'import json,sys; print(json.load(sys.stdin).get("self","").rsplit("/",1)[-1])' < $D/o 2>/dev/null)
REF=$(python3 -c 'import json,sys; print(json.load(sys.stdin).get("referenceId",""))' < $D/o 2>/dev/null)
POL=$(python3 -c 'import json,sys; d=json.load(sys.stdin); print(d["transferPolicies"][0]["transferPolicyId"])' < $D/o 2>/dev/null)
[ -n "$REF" ] && ok "referenceId = $REF" || no "no referenceId"
[ -n "$POL" ] && ok "offered transferPolicyId = $POL" || no "no transferPolicies offered"
# The northbound names must be TS 29.122's, not the PCF's TS 29.554 ones.
grep -q 'transferPolicyId' $D/o && grep -q 'recommendedTimeWindow' $D/o \
  && ok "translated to TS 29.122 names (not transPolicyId/recTimeInt)" \
  || no "the PCF's own field names leaked through"
echo "  UDR stored: $(stored)"
[ "$(stored)" != "NO DOCUMENT" ] && ok "the negotiated policy reached the UDR" \
  || no "nothing in policyData.bdtData for $ASP"

# Be clear about what these PASSes do and do not show. The negotiation is
# structurally complete - real referenceId, real selection, persisted decision - but
# TOSSI Core's PCF makes no actual policy *decision*: getDefaultTransferPolicy echoes
# the AF's desiredTimeWindow straight back as the recommendedTimeWindow with
# ratingGroup 1 and no bit-rate caps, and createBDTPolicyContextProcedure carries
# "Only support one bdt policy, TODO: more policy for decision". So exactly one
# candidate is ever offered and it is always what the AF asked for. Nothing here is
# shifting load off peak yet (defect D-15).
printf '  \033[1;33mNOTE\033[0m  one candidate only, echoing the requested window — see D-15\n'

hd "3. read"
c=$(req "$N");        [ "$c" = 200 ] && ok "GET collection -> 200" || no "GET collection -> $c"
c=$(req "$N/$SUB");   [ "$c" = 200 ] && ok "GET individual -> 200 (refreshed from the PCF)" || no "GET individual -> $c"

hd "4. select a transfer policy — the point of the whole service"
c=$(req -X PATCH -H 'Content-Type: application/json' -d '{"selectedPolicy":99}' "$N/$SUB")
[ "$c" = 400 ] && ok "a policy that was never offered -> 400" || no "unoffered policy -> $c"
c=$(req -X PATCH -H 'Content-Type: application/json' -d "{\"selectedPolicy\":$POL}" "$N/$SUB")
[ "$c" = 200 ] && ok "PATCH selectedPolicy=$POL -> 200" || no "PATCH -> $c"
python3 -c 'import json,sys; d=json.load(sys.stdin); print("  selectedPolicy now:", d.get("selectedPolicy"))' < $D/o 2>/dev/null
grep -q "\"selectedPolicy\":$POL" $D/o && ok "the selection is reflected back" || no "selectedPolicy not set"

hd "5. replace and delete"
c=$(req -X PUT -H 'Content-Type: application/json' -d "$GOOD" "$N/$SUB")
[ "$c" = 200 ] && ok "PUT -> 200 (renegotiated)" || no "PUT -> $c"
c=$(req -X DELETE "$N/$SUB"); [ "$c" = 204 ] && ok "DELETE -> 204" || no "DELETE -> $c"
c=$(req "$N/$SUB"); [ "$c" = 404 ] && ok "GET after delete -> 404" || no "GET after delete -> $c"

printf '\ndone.\n'
