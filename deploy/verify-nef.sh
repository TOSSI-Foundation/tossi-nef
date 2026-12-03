#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
# SPDX-FileCopyrightText: 2026 TOSSI Foundation
# SPDX-License-Identifier: Apache-2.0

# Prove the NEF is integrated with TOSSI Core and functional.
#
#   deploy/verify-nef.sh
#
# Checks, in order:
#   1. NEF pod is Running and reports its services
#   2. NEF is REGISTERED in TOSSI Core's NRF (integration, inbound)
#   3. NEF DISCOVERED TOSSI Core's PCF + UDR through the NRF (integration, outbound)
#   4. TLS to TOSSI Core works (no x509 errors)
#   5. All NEF route groups answer over HTTPS
#   6. FUNCTIONAL: PFD written via NEF -> readable via PFDF -> present in the UDR
#   7. FUNCTIONAL: Traffic Influence for the live UE -> PCC rule created in the PCF
#   8. User plane still passes traffic
set -uo pipefail
NS=tossi-core
K="kubectl"
ok(){ printf '  \033[1;32mPASS\033[0m  %s\n' "$1"; }
no(){ printf '  \033[1;31mFAIL\033[0m  %s\n' "$1"; }
hd(){ printf '\n\033[1;36m== %s\033[0m\n' "$1"; }

# helper: run a shell snippet inside a throwaway curl pod in the namespace.
# base64 avoids the nested-quoting corruption that silently mangles JSON.
incluster(){
  local script="$1" pod="vfy-$RANDOM"
  local b64; b64=$(printf '%s' "$script" | base64 -w0)
  $K run "$pod" --restart=Never -n "$NS" --image=curlimages/curl:8.7.1 \
      --command -- sh -c "echo $b64 | base64 -d > /tmp/s.sh; sh /tmp/s.sh" >/dev/null 2>&1
  local i=0; while [ $i -lt 40 ]; do
    case "$($K get pod "$pod" -n "$NS" -o jsonpath='{.status.phase}' 2>/dev/null)" in
      Succeeded|Failed) break;; esac; sleep 2; i=$((i+1)); done
  $K logs -n "$NS" "$pod" 2>/dev/null
  $K delete pod -n "$NS" "$pod" --wait=false >/dev/null 2>&1
}

hd "1. NEF pod"
$K get pods -n $NS -l app=nef 2>/dev/null | tail -2
if $K get pods -n $NS -l app=nef --no-headers 2>/dev/null | grep -q '1/1 *Running'; then
  ok "NEF pod Running"; else no "NEF pod not Running"; fi
echo "  services it mounted:"
$K logs -n $NS deploy/nef -c nef 2>/dev/null | grep -A12 'ServiceList' \
  | grep -oE '"(nnef|3gpp)[a-z0-9-]+"' | sed 's/^/    /'

hd "2. Can TOSSI Core NFs DISCOVER the NEF?  (nnrf-disc, the API NFs actually use)"
# Use /nnrf-disc (service discovery), NOT /nnrf-nfm (NF management). The nfm
# individual GET 404s on TOSSI Core's NRF even right after a successful register,
# and the nfm collection returns stale hrefs for long-dead pods - neither is a
# trustworthy integration signal. nnrf-disc returns the live full profile.
PROFILE=$(incluster "curl -sk 'https://nrf:29510/nnrf-disc/v1/nf-instances?target-nf-type=NEF&requester-nf-type=SMF&service-names=nnef-pfdmanagement'")
echo "$PROFILE" | tr ',' '\n' | grep -oE '"(nfInstanceId|nfType|nfStatus|serviceName|apiPrefix)":"[^"]*"' | sed 's/^/    /'
if echo "$PROFILE" | grep -q '"nfStatus":"REGISTERED"'; then
  ok "NEF is discoverable and REGISTERED in TOSSI Core's NRF"
  # This used to be true only for the first ~243s after a restart: TOSSI Core's NRF runs
  # nfProfileExpiryEnable: true and prunes profiles that stop heartbeating, and the NEF
  # sent none (D-17). It now renews its profile, so a PASS at a pod age well past that
  # is the real signal - and the pod age is printed so you can see which you are looking at.
  AGE=$($K get pods -n $NS -l app=nef --no-headers 2>/dev/null | awk '{print $5}')
  printf '  \033[1;33mNOTE\033[0m  pod age %s — >4m means the NRF heartbeat is holding (D-17 fixed)\n' "${AGE:-?}"
else
  no "NEF not discoverable"
  # The NEF renews its profile now (D-17), so this should not happen. Check the
  # keep-alive loop before suspecting the NRF:
  echo "    check the heartbeat: kubectl logs deploy/nef | grep -i heartbeat"
  echo "    and the NRF side:    kubectl logs deploy/nrf | grep 'nf profile \[NEF\] update'"
fi

hd "3. NEF discovered TOSSI Core's PCF + UDR through the NRF  (the NEF can find TOSSI Core)"
$K logs -n $NS deploy/nef -c nef 2>/dev/null | grep -E 'Set (pcfPaUri|udrDrUri)' | tail -2 | sed 's/^/  /'
$K logs -n $NS deploy/nef -c nef 2>/dev/null | grep -q 'Set udrDrUri' \
  && ok "NEF resolved TOSSI Core NF URIs via NRF discovery" \
  || echo "  (note: URIs are resolved lazily on first use - step 6 will trigger it)"

hd "4. TLS to TOSSI Core"
if $K logs -n $NS deploy/nef -c nef 2>/dev/null | grep -qiE 'x509|certificate signed by unknown'; then
  no "certificate errors present in the NEF log"
else ok "no x509/cert errors (NEF trusts TOSSI Core's CA via SSL_CERT_FILE)"; fi
$K logs -n $NS deploy/nef -c nef 2>/dev/null | grep -q 'register to NRF successfully' \
  && ok "'register to NRF successfully' (proves mutual TLS path works)"

hd "5. NEF route groups over HTTPS"
incluster '
N=https://nef:29505
p(){ printf "    %-44s" "$1"; c=$(curl -sk -o /tmp/o -w "%{http_code}" "$2"); printf "%s  %s\n" "$c" "$(head -c 70 /tmp/o)"; }
p "/3gpp-traffic-influence/v1/afx/subscriptions" "$N/3gpp-traffic-influence/v1/afx/subscriptions"
p "/3gpp-pfd-management/v1/afx/transactions"     "$N/3gpp-pfd-management/v1/afx/transactions"
p "/nnef-pfdmanagement/v1/applications"          "$N/nnef-pfdmanagement/v1/applications"
echo "    (a ProblemDetails JSON body = route mounted and answering;"
echo "     bare \"404 page not found\" would mean NOT mounted)"'

hd "6. FUNCTIONAL: PFD  NEF -> UDR -> PFDF"
UEIP=$(sudo ip netns exec ran ip -4 -o addr show uesimtun0 2>/dev/null | grep -Po 'inet \K[\d.]+')
incluster "
N=https://nef:29505; U=https://udr:29504; h='-H Content-Type:application/json'
r(){ printf '    %-40s' \"\$1\"; shift; c=\$(curl -sk -o /tmp/o -w '%{http_code}' \"\$@\"); printf '%s  %s\n' \"\$c\" \"\$(head -c 110 /tmp/o)\"; }
# the AF must exist first: only a TI POST creates it (upstream NEF behaviour)
cat > /tmp/ti.json <<'EOF'
{\"afAppId\":\"verify-app\",\"dnn\":\"internet\",\"anyUeInd\":true,
 \"notificationDestination\":\"http://af.example.com:8080/n\",
 \"trafficRoutes\":[{\"dnai\":\"mec\"}],\"suppFeat\":\"01\"}
EOF
r 'POST TI (bootstraps AF + writes to UDR)' -X POST \$h --data @/tmp/ti.json \"\$N/3gpp-traffic-influence/v1/afv/subscriptions\"
cat > /tmp/pfd.json <<'EOF'
{\"pfdDatas\":{\"verify-pfd\":{\"externalAppId\":\"verify-pfd\",
 \"pfds\":{\"p1\":{\"pfdId\":\"p1\",\"domainNames\":[\"verify.example.com\"]}}}}}
EOF
r 'POST PFD transaction via NEF'  -X POST \$h --data @/tmp/pfd.json \"\$N/3gpp-pfd-management/v1/afv/transactions\"
r 'GET  PFDF /applications (SMF view)'  \"\$N/nnef-pfdmanagement/v1/applications\"
r 'GET  UDR application-data/pfds'      \"\$U/nudr-dr/v2/application-data/pfds\"
"

hd "7. FUNCTIONAL: Traffic Influence for the live UE  NEF -> PCF"
if [ -z "${UEIP:-}" ]; then echo "  (no UE - run deploy/ran-start.sh first)"; else
echo "  UE = $UEIP"
incluster "
N=https://nef:29505; h='-H Content-Type:application/json'
# NOTE: no snssai on purpose - the TOSSI Core PCF compares S-NSSAI with reflect.DeepEqual,
# which never matches, and binding would fail with 500.
cat > /tmp/t.json <<'EOF'
{\"afServiceId\":\"verify\",\"afAppId\":\"verify-edge\",\"dnn\":\"internet\",
 \"ipv4Addr\":\"$UEIP\",\"notificationDestination\":\"http://af.example.com:8080/n\",
 \"trafficRoutes\":[{\"dnai\":\"mec\"}],\"appReloInd\":true,\"suppFeat\":\"01\"}
EOF
printf '    %-40s' 'POST TI for the real UE'
c=\$(curl -sk -o /tmp/o -w '%{http_code}' -X POST \$h --data @/tmp/t.json \"\$N/3gpp-traffic-influence/v1/afu/subscriptions\")
printf '%s  %s\n' \"\$c\" \"\$(head -c 120 /tmp/o)\"
"
echo "  PCF's own account of it:"
$K logs -n $NS deploy/pcf --since=2m 2>/dev/null \
  | grep -iE 'session Binding Success|influence on Traffic Routing|create PCC rule|app session Id' \
  | grep -v nrfcache | tail -4 | sed 's/.*INFO[[:space:]]*/    /' | cut -c1-140
fi

hd "8. User plane"
if [ -n "${UEIP:-}" ]; then
  sudo ip netns exec ran ping -I uesimtun0 -c 3 -W 3 8.8.8.8 2>&1 | tail -2 | sed 's/^/  /'
else echo "  (no UE)"; fi

hd "cleanup of what this script created"
incluster '
N=https://nef:29505
for a in afv afu; do for s in 1 2; do
  printf "    DELETE %s/%s: " "$a" "$s"
  curl -sk -o /dev/null -w "%{http_code}\n" -X DELETE "$N/3gpp-traffic-influence/v1/$a/subscriptions/$s"
done; done
printf "    DELETE PFD transactions: "
curl -sk -o /dev/null -w "%{http_code}\n" -X DELETE "$N/3gpp-pfd-management/v1/afv/transactions"'
echo
echo "done."
