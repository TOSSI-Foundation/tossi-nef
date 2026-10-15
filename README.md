# NEF

A Network Exposure Function for Aether SD-Core, built on the free5GC NEF.

This fork adds four `Nnef_*` services, GPSI to SUPI identifier translation, and two fixes
to defects that made the NEF undiscoverable and unable to reach SD-Core's network
functions. It runs against a stock Aether SD-Core control plane and has been verified
against a physical handset on an srsRAN O-CU/O-DU split with a USRP B210.

## What a NEF is for

A 5G core exposes nothing to the applications running over it, and that is deliberate. An
application platform knows its devices by an external identifier, an MSISDN or an operator
issued id. It does not learn the IMSI, it cannot see which cell a device is attached to,
and it has no path into policy or the user plane.

The NEF is the one place that boundary is allowed to open. 3GPP TS 23.502 clause 5.2.6
defines 36 `Nnef_*` services as the sanctioned way to cross it. An application asks a
question or makes a request, the NEF translates it, talks to the network function that
owns the answer, and returns only what the application is entitled to see.

## What this fork adds

Upstream ships two services that are real: PFD Management and Traffic Influence. Four more
are added here.

| Service | Northbound route | Spec | Backing NF |
|---|---|---|---|
| **AsSessionWithQoS** | `/3gpp-as-session-with-qos/v1` | TS 29.122 clause 4.4 | PCF |
| **MonitoringEvent** | `/3gpp-monitoring-event/v1` | TS 29.122 clause 5.3 | AMF |
| **ParameterProvision** | `/3gpp-cp-parameter-provisioning/v1` | TS 29.122 clause 5.10 | UDM |
| **BDTPNegotiation** | `/3gpp-bdt/v1` | TS 29.122 clause 5.9, TS 29.554 | PCF |

**AsSessionWithQoS** lets an application ask for quality of service on a named flow for a
specific device, identified by IP filters rather than by guessing. The PCF binds the
request to that device's live session, builds a PCC rule, and the SMF carries it to the
user plane over PFCP. On the reference deployment this results in two new metering rules
in the UPF's packet processing pipeline.

**MonitoringEvent** answers where a device is and whether the network still holds a live
registration for it. Both questions matter, because the AMF retains a device's last known
cell after it leaves, so a location report on its own is not evidence the device is there.
The second question is what distinguishes a device that is quiet from one that is gone.

**ParameterProvision** runs in the other direction. The application tells the network how a
device behaves, that it wakes hourly, talks for sixty seconds and never moves, and the
network stores it as subscriber data instead of guessing.

**BDTPNegotiation** is a negotiation rather than a request. The application states how much
data, for how many devices, and the window it would prefer. The network offers candidate
windows and the application picks one, receiving a reference id to quote when the transfer
starts.

### Identifier translation

Every new service needed the same thing first. An application addresses a device by GPSI.
Every internal interface works in SUPI. This fork resolves one to the other through the
UDM's `id-translation-result` and treats it as shared infrastructure rather than a per
service concern, so it was also retrofitted into Traffic Influence, which previously had no
way to accept an external identifier at all.

The SUPI never crosses the northbound boundary. An application asks about an MSISDN and is
answered about an MSISDN.

### Two defects fixed

**Dropped SBI port.** `searchNFServiceUri` tests the FQDN branches before the branch that
appends the port, so any network function registered with an FQDN resolved to the scheme
default. The NEF dialled `https://amf` on port 443 and timed out. Most free5GC network
functions register an `ipv4Address` and no `fqdn`, which is why this had not surfaced.

**No NRF heartbeat.** The NEF registered once and then disappeared from the NRF after 243
seconds, measured. This is invisible from inside the NEF, because it caches the URIs it has
already discovered, so everything it initiates keeps working. What breaks is every other
network function's ability to find the NEF, including the SMF locating
`nnef-pfdmanagement` to fetch PFD notifications. After the fix the profile was still
registered at 422 seconds with fifteen heartbeats recorded by the NRF.

A third change is in the `Dockerfile`: the helm chart invokes `/sbin/tini -- ./nef` and the
upstream published image ships `tini`, but this Dockerfile did not install it, so a build
from source broke that command.

## Layout of the changes

32 files, roughly 4,300 added lines.

```
internal/sbi/api_qos.go         api_monevt.go  api_cpprov.go  api_bdt.go
internal/sbi/processor/         qos.go  monevt.go  cpprov.go  bdt.go
                                monevt_model.go  cpprov_model.go  bdt_model.go
                                monevt_callback.go  monevt_test.go
internal/sbi/consumer/          udm_service.go    Nudm_SDM, Nudm_ParameterProvision
                                amf_service.go    Namf_EventExposure
                                pcf_bdt_service.go  Npcf_BDTPolicyControl
internal/context/               af_qos_subscription.go  af_monitoring_subscription.go
                                af_cp_subscription.go   af_bdt_subscription.go
```

The northbound models are hand written. `free5gc/openapi` carries the southbound payloads
but nothing application facing from TS 29.122. If this work is contributed upstream those
models belong in `free5gc/openapi`, generated from the specification, rather than hand
maintained here.

## Build

```bash
CGO_ENABLED=0 go build -o build/bin/nef ./cmd
docker build -t <registry>/free5gc-nef:<tag> -f Dockerfile .
```

Needs Go 1.26 or newer. The NEF is not part of the sd-core Helm release, so its image is
swapped directly with `kubectl set image` rather than through Helm.

Deployment manifests, the certificate issuing step and the host side setup live in the
companion repository, [sdcore-nef-dep](https://github.com/TOSSI-Foundation/sdcore-nef-dep),
along with the UDR this NEF depends on,
[sdcore-udr](https://github.com/TOSSI-Foundation/sdcore-udr).

## Two things to know before deploying

**The certificate must be reissued from the live SD-Core CA.** It is signed by the CA of
one particular install, so a fresh SD-Core install means a fresh CA and a NEF that cannot
complete TLS.

**All application state is held in memory.** Never run more than one replica and never
enable the shipped HPA. Subscription identifiers only resolve on the pod that minted them.

## What these services cannot do yet, and why

None of the following is unfinished work in this NEF. Three are capabilities SD-Core has
never implemented and one is a property of a single UPF topology. All four were checked
against the latest upstream.

**ParameterProvision has no consumer.** `ExpectedUeBehaviour` appears nowhere in SD-Core's
AMF. The data is written correctly to the UDR and the chain stops there. Closing it means
implementing paging optimisation in the AMF.

**BDT has no consumer, and the PCF makes no real decision.** No network function reads
`bdtData` but the PCF that wrote it, and `getDefaultTransferPolicy` returns the
application's own requested window back as the recommendation. Exactly one candidate is
ever offered and it is always the one asked for. The negotiation is structurally real, with
a real reference id and a persisted selection, but nothing is being shifted off peak.

**MonitoringEvent is limited to the one shot mode.** SD-Core's AMF has no outbound
notification sender; it stores `eventNotifyUri` and never posts to it. One shot is itself a
mode TS 29.122 defines, so the service is complete for it, and the relay handler for
continuous notifications is implemented here and works against a compliant AMF.

**Traffic Influence steering cannot be demonstrated.** The policy reaches the UPF. The
effect cannot be shown because a DNAI has nowhere to point when there is only one UPF.

One further gap, and it is ours. The application facing PFD API cannot create its own AF,
because `PostPFDManagementTransactions` calls `GetAf()` and returns 404 instead of
`NewAf()`. On a stock chart with Traffic Influence disabled the entire PFD API is therefore
unreachable, and the current workaround is to issue a Traffic Influence POST first to
bootstrap the AF.

Separately, the QoS flow that reaches the UPF carries no bitrate, because SD-Core's PCF
ignores `qosReference` entirely. Real metering rules are installed with no rate attached to
them. Mapping `qosReference` onto `marBwUl` and `marBwDl` on the media components would
close this, and the PCF does honour those fields.

## Reference

- 3GPP TS 23.502 clause 5.2.6, NEF services and procedures
- 3GPP TS 29.122, northbound application APIs
- 3GPP TS 29.522, traffic influence
- 3GPP TS 29.554, background data transfer policy
- 3GPP TS 29.503 and TS 29.504, UDM and UDR
- 3GPP TS 29.518, AMF event exposure
- Upstream NEF, https://github.com/free5gc/nef
- Aether SD-Core, https://github.com/omec-project
