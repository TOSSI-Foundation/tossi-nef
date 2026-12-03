<!--
SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
SPDX-FileCopyrightText: 2026 TOSSI Foundation
SPDX-License-Identifier: Apache-2.0
-->

# Upstream sources of internal/lib

These packages are copies of free5GC libraries (commit `dde021b`, 2026-11-28), so that the
NEF needs no outside 5G modules. free5GC files carry no per-file headers; each directory
keeps the upstream LICENSE.txt.

| Directory | Upstream | Version | Licence | Copyright |
|---|---|---|---|---|
| openapi | https://github.com/free5gc/openapi | v1.2.4 | Apache-2.0 | 2019 Communication Service/Software Laboratory, National Chiao Tung University |
| util | https://github.com/free5gc/util | v1.3.2 | Apache-2.0 | same |
| aper | https://github.com/free5gc/aper | v1.1.1 | Apache-2.0 | same |
| nas | https://github.com/free5gc/nas | v1.2.3 | Apache-2.0 | same |
| ngap | https://github.com/free5gc/ngap | v1.1.3 | Apache-2.0 | same |

Changes made by coRAN LABS Private Limited and the TOSSI Foundation (import paths and
fixes) are recorded in the git history.
