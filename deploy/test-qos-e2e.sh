#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
# SPDX-FileCopyrightText: 2026 TOSSI Foundation
# SPDX-License-Identifier: Apache-2.0

# Prove an AF's QoS request reaches the USER PLANE, not just the PCF.
# AF -> NEF -> Npcf_PolicyAuthorization -> PCF -> SMF -> PFCP -> BESS UPF.
#
#   deploy/test-qos-e2e.sh
#
# This is the test defect D-1 used to make impossible. SelectedSessionRule() returned
# the in-progress policy update's ActiveSessRule even when it was nil - which is what
# happens whenever the PCF re-sends a session rule the SMF already knows, i.e. on every
# AF-triggered update - so the NGAP transfer failed "no PDU Session AMBR" and the SMF
# discarded the whole policy. Nothing reached the UPF. Needs the patched SMF from
# deploy/build-smf.sh.
#
# PREREQUISITE: a registered UE with an active PDU session (deploy/ran-start.sh).
set -uo pipefail
NS=${NS:-tossi-core}
AF=${AF:-qos-e2e}
K="kubectl"
ok(){ printf '  \033[1;32mPASS\033[0m  %s\n' "$1"; }
no(){ printf '  \033[1;31mFAIL\033[0m  %s\n' "$1"; }
hd(){ printf '\n\033[1;36m== %s\033[0m\n' "$1"; }

IP=$($K -n $NS get pod -l app=nef -o jsonpath='{.items[0].status.podIP}' 2>/dev/null)
[ -n "$IP" ] || { no "no NEF pod"; exit 1; }
# Take the address from the live tunnel first. The UPF log is a fallback only: it keeps
# the address of whatever session ran last, so trusting it first lets the test "pass"
# against a UE that is no longer attached.
UEIP=$(sudo ip netns exec ran ip -4 -o addr show uesimtun0 2>/dev/null | awk '{print $4}' | cut -d/ -f1)
[ -n "$UEIP" ] || UEIP=$($K -n $NS logs upf-0 -c pfcp-agent 2>/dev/null | grep -oE 'ueAddress=[0-9.]+' | tail -1 | cut -d= -f2)
[ -n "$UEIP" ] || { no "no UE address — run ran-start.sh first"; exit 1; }
N="https://$IP:29505/3gpp-as-session-with-qos/v1/$AF/subscriptions"
D=$(mktemp -d); trap 'rm -rf $D' EXIT

# How many metering rules the UPF datapath currently holds.
qerrules(){ $K -n $NS exec upf-0 -c bessd -- /opt/bess/bessctl/bessctl show module appQERLookup 2>/dev/null \
            | grep -oE 'Qos\([0-9]+ fields, [0-9]+ rules\)' | grep -oE '[0-9]+ rules' | grep -oE '[0-9]+'; }

hd "0. starting state"
echo "  UE address        : $UEIP"
BEFORE=$(qerrules); echo "  UPF appQER rules  : ${BEFORE:-?}"
SMFBEFORE=$($K -n $NS logs deploy/smf 2>/dev/null | grep -c 'no PDU Session AMBR')
echo "  SMF 'no PDU Session AMBR' so far: $SMFBEFORE"
$K -n $NS get deploy smf -o jsonpath='{.spec.template.spec.containers[0].image}' 2>/dev/null | sed 's|^|  SMF image         : |'; echo

hd "1. AF asks for QoS on the live UE's flow"
# ueIpv4Addr, not ipv4Addr: TS 29.122 clause 4.4.
BODY=$(printf '{"ueIpv4Addr":"%s","notificationDestination":"http://127.0.0.100:8080/n","supportedFeatures":"01","qosReference":"9","flowInfo":[{"flowId":1,"flowDescriptions":["permit out ip from %s to any","permit in ip from any to %s"]}]}' "$UEIP" "$UEIP" "$UEIP")
c=$(curl -sk -o $D/o -w '%{http_code}' --max-time 20 -X POST -H 'Content-Type: application/json' --data "$BODY" "$N")
echo "  POST -> $c"; head -c 300 $D/o; echo
case "$c" in 201) ok "subscription created";; *) no "POST -> $c (wanted 201)";; esac
SUB=$(python3 -c 'import json,sys; print(json.load(sys.stdin).get("self","").rsplit("/",1)[-1])' < $D/o 2>/dev/null)

sleep 6

hd "2. did the SMF accept the policy update?"
SMFAFTER=$($K -n $NS logs deploy/smf 2>/dev/null | grep -c 'no PDU Session AMBR')
if [ "$SMFAFTER" -gt "$SMFBEFORE" ]; then
  no "the SMF still fails with 'no PDU Session AMBR' ($SMFBEFORE -> $SMFAFTER) — D-1 not fixed here"
  $K -n $NS logs deploy/smf --tail=40 2>/dev/null | grep -i 'ambr' | tail -3 | sed 's/^/    /'
else
  ok "no new 'no PDU Session AMBR' — the session rule survived the update"
fi
echo "  PCF's account:"
$K -n $NS logs deploy/pcf --tail=60 2>/dev/null | grep -iE 'session Binding|PCC rule|app session' | tail -3 | sed 's/^/    /'

hd "3. did it reach the USER PLANE?"
AFTER=$(qerrules); echo "  UPF appQER rules  : ${BEFORE:-?} -> ${AFTER:-?}"
$K -n $NS logs upf-0 -c pfcp-agent --tail=60 2>/dev/null | grep -iE 'qer|PDRs:' | tail -2 | cut -c1-200 | sed 's/^/    /'
if [ -n "$AFTER" ] && [ -n "$BEFORE" ] && [ "$AFTER" -gt "$BEFORE" ]; then
  ok "a new metering rule appeared in the BESS datapath — the AF's QoS reached the UPF"
else
  no "no new UPF metering rule (${BEFORE:-?} -> ${AFTER:-?})"
fi

hd "4. user plane still passes traffic"
# -I uesimtun0 is not optional. The ran netns has its default route via the veth, so a
# plain `ping 8.8.8.8` leaves through that and the host's NAT and says nothing at all
# about the 5G data path - it passes just as happily with the UE dead. Binding to the
# tunnel is what forces the packet through GTP-U and the UPF.
if sudo ip netns exec ran ip -o link show uesimtun0 >/dev/null 2>&1; then
  sudo ip netns exec ran ping -I uesimtun0 -c3 -W2 8.8.8.8 2>&1 | tail -2 | sed 's/^/  /'
else
  no "uesimtun0 is absent - there is no PDU session, so nothing here touched the user plane"
fi

hd "5. cleanup"
[ -n "$SUB" ] && { c=$(curl -sk -o /dev/null -w '%{http_code}' --max-time 15 -X DELETE "$N/$SUB"); echo "  DELETE $SUB -> $c"; }
printf '\ndone.\n'
