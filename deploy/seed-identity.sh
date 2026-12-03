#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
# SPDX-FileCopyrightText: 2026 TOSSI Foundation
# SPDX-License-Identifier: Apache-2.0

# Seed the subscriber data the NEF needs before any AF can address a UE by its
# external identifier.
#
#   deploy/seed-identity.sh <gpsi> <supi>
#   deploy/seed-identity.sh msisdn-0900000000 imsi-001010100007550
#   deploy/seed-identity.sh --show
#
# WHY THIS EXISTS: an AF only ever knows a GPSI - an MSISDN or external id - and the
# core NFs only know the SUPI. The NEF translates between them with Nudm_SDM
# id-translation-result, which reads subscriptionData.identityData. TOSSI Core provides no
# API to write that mapping and its webconsole does not create one, so without this seed
# every GPSI-addressed request fails: MonitoringEvent cannot find the UE, and
# ParameterProvision has nothing to key on.
#
# It also creates the empty subscriptionData.ppData document ParameterProvision needs.
# A JSON Patch cannot be applied to a document that does not exist, and neither TOSSI Core's
# UDM nor its UDR implements the pp-data-store resource TS 29.503 defines for creating
# one, so the first provisioning request would otherwise fail "403 Modify not allowed".
#
# RUN THIS WITH THE REAL SIM's VALUES after moving to real hardware - the IMSI will not
# be the one the simulator used.
set -uo pipefail
NS=${NS:-tossi-core}
DB=${DB:-tossi}
K="kubectl"
ok(){ printf '  \033[1;32mPASS\033[0m  %s\n' "$1"; }
no(){ printf '  \033[1;31mFAIL\033[0m  %s\n' "$1"; }

mongo(){ $K -n "$NS" exec mongodb-0 -- mongosh --quiet "$DB" --eval "$1" 2>/dev/null; }

if [ "${1:-}" = "--show" ]; then
  printf '\n\033[1;36m== identityData\033[0m\n'
  mongo 'printjson(db.getCollection("subscriptionData.identityData").find({},{_id:0}).toArray())' | sed 's/^/  /'
  printf '\n\033[1;36m== ppData\033[0m\n'
  mongo 'printjson(db.getCollection("subscriptionData.ppData").find({},{_id:0}).toArray())' | sed 's/^/  /'
  exit 0
fi

GPSI=${1:-}; SUPI=${2:-}
if [ -z "$GPSI" ] || [ -z "$SUPI" ]; then
  echo "usage: $0 <gpsi> <supi>        e.g. $0 msisdn-0900000000 imsi-001010100007550"
  echo "       $0 --show"
  exit 1
fi
case "$GPSI" in msisdn-*|extid-*) ;; *) no "gpsi should look like msisdn-... or extid-..., got '$GPSI'"; exit 1;; esac
case "$SUPI" in imsi-*) ;; *) no "supi should look like imsi-..., got '$SUPI'"; exit 1;; esac

printf '\n\033[1;36m== seeding %s -> %s\033[0m\n' "$GPSI" "$SUPI"

mongo "db.getCollection('subscriptionData.identityData').updateOne(
         {ueId:'$GPSI'}, {\$set:{ueId:'$GPSI', supiList:['$SUPI']}}, {upsert:true})" >/dev/null
got=$(mongo "var d=db.getCollection('subscriptionData.identityData').findOne({ueId:'$GPSI'});
             print(d ? d.supiList[0] : 'MISSING')" | tail -1 | tr -d '\r')
[ "$got" = "$SUPI" ] && ok "identityData: $GPSI -> $SUPI" || no "identityData not written (got '$got')"

# ppData is created empty on purpose: ParameterProvision fills it with a JSON Patch, and
# the patch needs the document to exist first.
mongo "db.getCollection('subscriptionData.ppData').updateOne(
         {ueId:'$GPSI'}, {\$setOnInsert:{ueId:'$GPSI'}}, {upsert:true})" >/dev/null
got=$(mongo "print(db.getCollection('subscriptionData.ppData').countDocuments({ueId:'$GPSI'}))" | tail -1 | tr -d '\r')
[ "$got" = "1" ] && ok "ppData document present for $GPSI" || no "ppData document missing"

cat <<NOTE

  The subscriber itself must also exist in TOSSI Core (webui / simapp) with this IMSI,
  otherwise it will never register and the AMF will refuse every MonitoringEvent
  request with 403 "UE is not served by this AMF".

  Then: deploy/test-monevt.sh $GPSI
NOTE
