<!-- SPDX-FileCopyrightText: 2026 TOSSI Foundation -->
<!-- SPDX-License-Identifier: Apache-2.0 -->

<p align="center">
  <img src="docs/images/tossi_logo.webp" width="96" alt="TOSSI logo">
</p>

<h1 align="center">TOSSI Core NEF</h1>

<p align="center">
  The Network Exposure Function of TOSSI Core: it gives application functions (AFs) controlled access to the 5G core.
</p>

<p align="center">
  <a href="https://github.com/TOSSI-Foundation/TOSSI-CORE"><b>TOSSI Core</b></a>
  &nbsp;·&nbsp;
  <a href="https://tossi.org/docs/">Documentation</a>
  &nbsp;·&nbsp;
  <a href="#build-from-source">Build from source</a>
</p>

## Overview

An application platform knows its devices by an external identifier (GPSI), not by the SUPI, and has no direct
access to the network functions of the core. The NEF is the point where this boundary opens. An AF sends a request
to a northbound API of the NEF; the NEF translates the identifiers, calls the network function that owns the data
or the decision (AMF, PCF, UDM or UDR), and returns only what the AF may see. The SUPI is not returned to the AF.

TOSSI Core NEF is based on the free5GC NEF.

| Item | Value |
|---|---|
| Go module | `github.com/TOSSI-Foundation/tossi-nef` |
| Command | `nef -c config/nefcfg.yaml` |
| Container port | 29505 (`EXPOSE` in the Dockerfile) |
| Licence | Apache-2.0 |

## What TOSSI adds

The upstream NEF serves PFD Management and Traffic Influence. TOSSI adds these northbound APIs:

| API | Route | Specification | Backing NF |
|---|---|---|---|
| AsSessionWithQoS | `/3gpp-as-session-with-qos/v1` | TS 29.122 | PCF |
| MonitoringEvent | `/3gpp-monitoring-event/v1` | TS 29.122 | AMF (Namf_EventExposure) |
| ParameterProvision | `/3gpp-cp-parameter-provisioning/v1` | TS 29.122 | UDM |
| BDT negotiation | `/3gpp-bdt/v1` | TS 29.122, TS 29.554 | PCF (Npcf_BDTPolicyControl) |
| Sensing | `/3gpp-sensing/v1` | TS 29.522 | SenF |

Other TOSSI changes:

- **GPSI to SUPI translation** through the UDM (`id-translation-result`), used by all the new APIs and by Traffic Influence.
- **Sensing relay**: requests to `3gpp-sensing` are relayed to a SenF, selected by NRF discovery and service area, or
  set with `senfUri`. The SenF is called over HTTPS.
- **NRF heart-beat**: the NEF now renews its NRF profile periodically and registers again when a heart-beat fails.
  Before, the profile expired and other NFs (such as the SMF) could no longer discover the NEF.
- **SBI port fix**: the port of an NF registered with an FQDN was lost in service discovery, so the NEF called the
  wrong port. The port is now kept.
- **AMF unsubscribe**: any 2xx answer to a DELETE is taken as success.
- **Own copies of the free5GC libraries** in `internal/lib/` (openapi, util, aper, nas, ngap). See
  [internal/lib/UPSTREAM.md](internal/lib/UPSTREAM.md).
- **Container image** built from source on Alpine, with `tini` as PID 1 and a non-root user.
- **Deploy and test kit** for TOSSI Core in [`deploy/`](deploy).
- **TOSSI Core logging** with the logger of tossi-libs.

## Interfaces

| Interface | Peer | Service and specification |
|---|---|---|
| Northbound (N33) | AF | `3gpp-*` APIs above, `3gpp-traffic-influence`, `3gpp-pfd-management` (TS 29.122, TS 29.522) |
| SBI | SMF | `nnef-pfdmanagement` (Nnef_PFDManagement) |
| SBI | AMF | Namf_EventExposure (TS 29.518) |
| SBI | PCF | Npcf_PolicyAuthorization, Npcf_BDTPolicyControl (TS 29.554) |
| SBI | UDM | Nudm_SDM, Nudm_ParameterProvision (TS 29.503) |
| SBI | UDR | Nudr_DataRepository, application data (TS 29.504) |
| SBI | NRF | Nnrf_NFManagement, Nnrf_NFDiscovery (TS 29.510) |

## Configuration

The sample file is [`config/nefcfg.yaml`](config/nefcfg.yaml). Main settings of the `configuration` section:

| Key | Use |
|---|---|
| `sbi` | Scheme, register and binding address, port and TLS files |
| `nrfUri`, `nrfCertPem` | Address and certificate of the NRF |
| `serviceList` | The services to serve: `nnef-pfdmanagement`, `nnef-oam`, `nnef-callback`, `3gpp-traffic-influence`, `3gpp-as-session-with-qos`, `3gpp-monitoring-event`, `3gpp-cp-parameter-provisioning`, `3gpp-bdt`, `3gpp-sensing` |
| `senfUri` | Address of the SenF for `3gpp-sensing`, when it is not discovered through the NRF |
| `nfInstanceId` | NF instance ID (or the `NEF_NF_INSTANCE_ID` environment variable) |

Before deploying, note:

- The NEF certificate must be issued from the CA of the running TOSSI Core. A new install has a new CA.
  `deploy/deploy-nef.sh` issues the certificate again from the live CA.
- All AF subscriptions are held in memory. Run one replica only.
- The NEF needs the TOSSI Core UDR, which serves the application data and BDT data routes the NEF writes to.

## Limitations

- ParameterProvision data is stored in the UDR, but the AMF does not use it yet.
- BDT negotiation offers one candidate policy, which is the window the AF asked for.
- MonitoringEvent supports one-time reports. Continuous reports need an AMF that sends notifications.
- The AF-facing PFD API cannot create a new AF; a Traffic Influence request must create it first.

## Build from source

The module uses tossi-libs from a sibling folder (`replace ... => ../tossi-libs` in `go.mod`). Go 1.26 or later:

```sh
git clone https://github.com/TOSSI-Foundation/tossi-libs
git clone https://github.com/TOSSI-Foundation/tossi-nef
cd tossi-nef

make nf             # binary in build/bin/nef
go test ./...
```

Container image (tossi-libs is a second build context):

```sh
docker build --build-context tossilibs=../tossi-libs -t tossi/nef:dev .
```

Deploy into a running TOSSI Core with `IMAGE=<image> deploy/deploy-nef.sh`. The `deploy/test-*.sh` scripts test each
API.

## Project layout

```text
cmd/               main program
config/            sample configuration
deploy/            deploy script, manifest and test scripts for TOSSI Core
internal/context/  NEF context and AF subscriptions
internal/lib/      copies of the free5GC openapi, util, aper, nas and ngap libraries
internal/sbi/      northbound and SBI routes, processors, consumers and notifier
pkg/factory/       configuration loading
pkg/service/       start-up
```

## License

Licensed under the Apache License, Version 2.0 (see [LICENSE.txt](LICENSE.txt)). This repository contains code from
the projects listed in References; their copyright notices are kept in the source files and in [NOTICE](NOTICE).

## References

| Project | Use in this repository | Licence |
|---|---|---|
| [free5GC NEF](https://github.com/free5gc/nef) | Upstream project this NEF is forked from | Apache-2.0 |
| [free5GC openapi](https://github.com/free5gc/openapi) | Copy in `internal/lib/openapi` (v1.2.4) | Apache-2.0 |
| [free5GC util](https://github.com/free5gc/util) | Copy in `internal/lib/util` (v1.3.2) | Apache-2.0 |
| [free5GC aper](https://github.com/free5gc/aper) | Copy in `internal/lib/aper` (v1.1.1) | Apache-2.0 |
| [free5GC nas](https://github.com/free5gc/nas) | Copy in `internal/lib/nas` (v1.2.3) | Apache-2.0 |
| [free5GC ngap](https://github.com/free5gc/ngap) | Copy in `internal/lib/ngap` (v1.1.3) | Apache-2.0 |
| [tossi-libs](https://github.com/TOSSI-Foundation/tossi-libs) | Logger | Apache-2.0 |
| [tossi-senf](https://github.com/TOSSI-Foundation/tossi-senf) | SenF that serves the sensing requests | Apache-2.0 |
| [tossi-udr](https://github.com/TOSSI-Foundation/tossi-udr) | Stores the application and BDT data | Apache-2.0 |
| [Gin](https://github.com/gin-gonic/gin) | HTTP server | MIT |
| [logrus](https://github.com/sirupsen/logrus) | Logging | MIT |
| [zap](https://go.uber.org/zap) | Logging | MIT |
| [golang-jwt](https://github.com/golang-jwt/jwt) | OAuth2 access token claims (in `internal/lib/openapi`) | MIT |
| [govalidator](https://github.com/asaskevich/govalidator) | Configuration validation | MIT |
| [Prometheus Go client](https://github.com/prometheus/client_golang) | Metrics | Apache-2.0 |
| [OpenTelemetry Go Contrib](https://go.opentelemetry.io/contrib) | HTTP instrumentation | Apache-2.0 |
| [urfave/cli](https://github.com/urfave/cli) | Command line | MIT |
| 3GPP TS 23.502 | Procedures for the 5G System (clause 5.2.6, NEF services) | Specification |
| 3GPP TS 29.122 | T8 reference point for Northbound APIs | Specification |
| 3GPP TS 29.522 | Network Exposure Function Northbound APIs | Specification |
| 3GPP TS 29.554 | Background Data Transfer Policy Control Service | Specification |
| 3GPP TS 29.503 | Unified Data Management Services | Specification |
| 3GPP TS 29.504 | Unified Data Repository Services | Specification |
| 3GPP TS 29.518 | Access and Mobility Management Services | Specification |
| 3GPP TS 29.510 | Network Function Repository Services | Specification |
