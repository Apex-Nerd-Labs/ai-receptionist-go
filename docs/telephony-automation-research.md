# Telephony Onboarding Automation — Research (RES-26)

Prepared 2026-12-31 for Chief / Syl, to relay to Chris. Research only: nothing was signed up for, bought, submitted or changed in the repo.
Source guide: `/workspace/ai-receptionist-go/original/documentation/telephony-setup.md` (348 lines, read in full). Raw fetches and notes: `/workspace/projects/ai-receptionist-go/telephony-research-notes/`.

> **Repo fact that changes the brief:** the brief says the CLI uses Cobra/Viper. The local checkout at `/workspace/ai-receptionist-go` does **not**. `cmd/aireceptionist/main.go` dispatches subcommands by hand (`serve`, `demo`, `config check`, `retention sweep`, `messages list-failures`, `model-check`, `booking setup`, `tools`) with the stdlib `flag` package, and config is loaded with `gopkg.in/yaml.v3`. `go.mod` has no `spf13/cobra` or `spf13/viper`. The command tree below is written Cobra-style as requested, but it maps 1:1 onto the existing hand-rolled dispatcher if Chris wants to avoid new dependencies.

---

## 1. Recommendation — what to build first

**Next action:** build `telephony trunk sync` plus `telephony doctor` for **Path A with a newly bought number** (Twilio or Telnyx). Every step in that flow has an API, and none of it needs a human signature.

1. **Phase 1 (about 1 week): Path A, new DID, no port.**
   - Buy or pick a number, create the provider trunk, set the origination URI to LiveKit, attach the number, turn on SIP REFER, and create the LiveKit inbound trunk and dispatch rule.
   - All of this is API-driven on both Twilio and Telnyx, and on the LiveKit side through `server-sdk-go` (already a dependency, v2.20.1).
   - Add `telephony e911 set` in the same phase. The doc says the number provider owns 911, and Twilio charges $75 per 911 call from a number with no registered address.
2. **Phase 2: Path A with a port.** Add `telephony port …`, a persisted state machine, and a webhook receiver. Twilio and Telnyx both have port-in APIs with status webhooks. The LOA signature, the bill copy and the losing-carrier account details stay human.
3. **Phase 3: Path C.** Add `telephony gateway render` (templated `pjsip.conf`, `extensions.conf` and gateway config files). The physical install and lab tuning stay human, and the doc marks Path C "conceptual" and untested.
4. **Phase 4: Path B (BYOC).** Do this last. It depends on each customer's existing carrier, and I could not confirm a current Telnyx "BYOC transit" product matching the doc's description (see §2.2).

**Why Path A first:** the doc recommends it for new deployments. It is the path the project has tested (Twilio Elastic SIP Trunk → LiveKit Cloud). It has one vendor and no hardware. And its provider-side and LiveKit-side steps all have documented APIs.

**Managed service split:** the CLI does the API work. APEX Nerd Labs staff handle the human-only items: collecting the LOA signature and bill, KYC, the on-site install for Path C, and the test calls.

---

## 2. Per-path automation tables

Legend: **Full** = API or config generation can do it end to end. **Partly** = the API does the mechanics, but a human must supply data, sign, or approve. **Not** = human or physical only.

### 2.1 Path A — Port the number to a SIP trunk provider

| # | Step (from doc) | Automation | API / SDK | Human-only notes | Doc link |
|---|---|---|---|---|---|
| A1 | Pick a SIP trunking provider (Twilio Elastic SIP Trunking, Telnyx, SignalWire, Plivo, Bandwidth, Vonage, ...) | Partly | None. This is a business decision; `doctor` can check credentials | Account signup and KYC / verification (the deployment guide says to "complete account verification") | [Twilio SIP trunking](https://www.twilio.com/docs/sip-trunking) |
| A2a | Buy a new DID | **Full** | Twilio: [AvailablePhoneNumbers Local](https://www.twilio.com/docs/phone-numbers/api/availablephonenumberlocal-resource) + [IncomingPhoneNumber](https://www.twilio.com/docs/phone-numbers/api/incomingphonenumber-resource). Telnyx: [number search](https://developers.telnyx.com/api-reference/phone-number-search/list-available-phone-numbers) + [POST /number_orders](https://developers.telnyx.com/api-reference/phone-number-orders/create-a-number-order). LiveKit Phone Numbers: [Search/Purchase](https://docs.livekit.io/reference/telephony/phone-numbers-api/) (Go: `PhoneNumberClient`) | Spending money, so require a confirm flag | links in cell |
| A2b | Port the existing number | **Partly** | Twilio [PortIn API](https://www.twilio.com/docs/phone-numbers/port-in/port-in-request-api): `POST https://numbers.twilio.com/v1/Porting/PortIn` endpoint. Upload the utility bill first through the [Documents API](https://www.twilio.com/docs/phone-numbers/regulatory/api/supporting-documents). [Portability API](https://www.twilio.com/docs/phone-numbers/port-in/portability-api) (Public Beta). [Porting webhooks](https://www.twilio.com/docs/phone-numbers/port-in/porting-webhooks). Telnyx [porting orders](https://developers.telnyx.com/docs/numbers/porting/getting-started): create → edit (end user, address, LOA, invoice, FOC date) → submit; [Documents upload](https://developers.telnyx.com/api-reference/documents/upload-a-document); events `porting_order.status_changed` ([events](https://developers.telnyx.com/docs/numbers/porting/port-in-events)) | **LOA signature**: Twilio generates the LOA and emails it to the authorized representative for digital signature (status "Waiting for Signature", 30 days). **Bill / CSR copy**, losing-carrier **account number** and **PIN** (Twilio: PIN mandatory for mobile). Twilio PortIn supports landline and mobile only, **not toll-free** | [Twilio port-in guide](https://www.twilio.com/docs/phone-numbers/port-in), [Telnyx requirements](https://developers.telnyx.com/docs/numbers/porting/port-in-requirements) |
| A3 | Create a trunk in the provider dashboard | **Full** | Twilio [Trunk resource](https://www.twilio.com/docs/sip-trunking/api/trunk-resource). Telnyx SIP Connections (FQDN / credentials / IP auth, per the [deployment guide](https://developers.telnyx.com/docs/voice/sip-trunking/livekit-configuration-guide)) | — | links in cell |
| A4 | Set the trunk's Origination URI to the LiveKit SIP endpoint | **Full** | Twilio [OriginationUrls](https://www.twilio.com/docs/sip-trunking/api/originationurl-resource): `POST /v1/Trunks/{TrunkSid}/OriginationUrls`. Telnyx: connection inbound settings | — | links in cell |
| A5 | Associate the DID with the trunk | **Full** | Twilio [Trunk PhoneNumbers](https://www.twilio.com/docs/sip-trunking/api/phonenumber-resource): `POST /v1/Trunks/{TrunkSid}/PhoneNumbers`. Telnyx: assign the number to a connection | — | links in cell |
| A6 | Enable SIP REFER (Twilio `TransferMode=enable-all`; Telnyx "Call Transfer") | **Full** (Twilio) / **not confirmed** (Telnyx API field) | Twilio Trunk resource has `transferMode` (`enable-all`, `sip-only`, `disable-all`) and `transferCallerId`. Telnyx documents REFER behavior and a portal setting ([Telnyx REFER](https://support.telnyx.com/en/articles/2026120101-transfer-calls-using-sip-refer)); I did not confirm an API field for the "Call Transfer" toggle | Verify with a test transfer call (doc) | links in cell |
| A7 *(added; LiveKit side, implied by the doc's diagram and the deployment guide)* | Create the LiveKit inbound trunk + dispatch rule | **Full** | [LiveKit SIP API](https://docs.livekit.io/sip/api/): `CreateSIPInboundTrunk`, `CreateSIPOutboundTrunk`, `CreateSIPDispatchRule`, plus list/update/delete. Go: `livekit.NewSIPClient` with `CreateSIPInboundTrunk`, `CreateSIPOutboundTrunk`, `CreateSIPDispatchRule`, `ListSIPInboundTrunk`, `UpdateSIPInboundTrunk`, `DeleteSIPTrunk`, `TransferSIPParticipant`, etc. (source: [sipclient.go](https://github.com/livekit/server-sdk-go/blob/main/sipclient.go)). Needs a token with SIP `admin` | `allowed_addresses` "must be enabled for your project… Contact LiveKit support" | links in cell |
| A8 *(added; E911)* | Register an emergency address on the number | **Partly** | Twilio [Emergency Calling for SIP API](https://www.twilio.com/docs/voice/sip/api/emergency-calling-api): create and validate an Address with `EmergencyEnabled`, then set `emergencyAddressSid` on the [IncomingPhoneNumber](https://www.twilio.com/docs/phone-numbers/api/incomingphonenumber-resource). Telnyx: [POST /addresses](https://developers.telnyx.com/api-reference/addresses/creates-an-address) + [enable_emergency](https://developers.telnyx.com/api-reference/phone-number-configurations/enable-emergency-for-a-phone-number) | The customer must confirm the real dispatchable address (suite, floor) | links in cell |
| A9 *(added; CNAM, optional)* | Register outbound caller-ID name | **Partly** | Telnyx: `PATCH /v2/phone_numbers/{id}/voice` with `cnam_listing` (max 15 chars) ([Telnyx CNAM](https://developers.telnyx.com/docs/numbers/phone-numbers/caller-id-cnam)). Twilio: Trust Hub CNAM registration; needs an approved customer profile ([Twilio CNAM](https://www.twilio.com/docs/trust-hub/registrations/cnam)); toll-free CNAM goes through support | Trust Hub / compliance profile approval | links in cell |

**Path A verdict:** fully automatable for a new DID. For a port, the API handles everything except the LOA signature, the documents the customer supplies, and the carrier account details and PIN.

### 2.2 Path B — BYOC (Bring Your Own Carrier)

| # | Step (from doc) | Automation | API / SDK | Human-only notes | Doc link |
|---|---|---|---|---|---|
| B1 | Confirm the existing carrier supports SIP delivery | **Not** | No standard API. Could keep a manual checklist per carrier | Carrier-specific; the doc says pure-copper ILEC landlines need Path C | — |
| B2 | Open a BYOC trunk at the transit provider (e.g. Telnyx BYOC) | **Partly / not confirmed** | A normal Telnyx SIP Connection can be created by API, but I found no current Telnyx doc for a "BYOC transit" product in the doc's sense. Telnyx's [BYOC use-case page](https://telnyx.com/use-cases/bring-your-own-carrier) describes Telnyx acting *as* the carrier behind UC platforms. The [BYOC guides listing](https://developers.telnyx.com/docs/voice/sip-trunking/bring-your-own-carrier) is titled "Deprecated" | Confirm with Telnyx before productizing | links in cell |
| B3 | Whitelist the transit provider's IPs / credentials with the existing carrier | **Not** (usually) | Depends on the carrier's own portal or API; not generalizable | Often a carrier support ticket | — |
| B4 | Point the BYOC trunk's outbound target at LiveKit | **Full** | Same as A4 (provider connection settings) + LiveKit inbound trunk / dispatch rule via `SIPClient` | — | [LiveKit SIP API](https://docs.livekit.io/sip/api/) |
| B5 | Handle inbound caller-ID shape differences | **Full** (already handled) | The doc says the CallerID resolver fallback chain covers the known shapes | New shapes need a code change | — |

**Path B verdict:** only the LiveKit leg and the transit-trunk target are reliably automatable. The carrier-side steps stay manual and differ per carrier. Low priority for a service.

### 2.3 Path C — Keep the landline, add an FXS gateway + PBX

| # | Step (from doc) | Automation | API / SDK | Human-only notes | Doc link |
|---|---|---|---|---|---|
| C1 | Get an FXS gateway (HT813, SPA112, OBi200) and plug the landline into the FXS port | **Not** | — | Hardware purchase and **physical install** | — |
| C2 | Configure the FXS gateway to register with Asterisk | **Partly** | Generate the config file, and the device pulls it on boot. Grandstream: `cfgMAC.xml` over FTP/FTPS/TFTP/HTTP/HTTPS ([Grandstream provisioning guide](https://documentation.grandstream.com/knowledge-base/sip-device-provisioning-guide/)). OBi: "ConfigURL" provisioning field (third-party mirror of the [OBi admin manual](https://manualzz.com/doc/61703308/obihai-obi110--obi200--obi202--obi300--obi302-admin-manual); official Poly docs returned 403). Cisco SPA112: official Cisco pages returned 403/404, so **not confirmed** from an official source | First boot or pointing the device at the provisioning server may need someone on site | links in cell |
| C3 | Run a SIP server (Asterisk / FreePBX) | **Partly** | `telephony gateway render` writes templated `pjsip.conf` + `extensions.conf` from the doc's starter snippet, then reloads. [Realtime PJSIP](https://docs.asterisk.org/Configuration/Channel-Drivers/SIP/Configuring-res_pjsip/Setting-up-PJSIP-Realtime/) stores PJSIP config in a DB (ODBC). [AMI](https://docs.asterisk.org/Configuration/Interfaces/Asterisk-Manager-Interface-AMI/) is a TCP management/event API. [ARI](https://docs.asterisk.org/Configuration/Interfaces/Asterisk-REST-Interface-ARI/) is a REST API for building call-control apps, not for writing config | Host setup (Pi / VM), power and internet | links in cell |
| C4 | Open a small SIP trunk at a Path A provider as transit | **Full** | Same as A2a–A5 | — | see Path A |
| C5 | Route landline calls to the transit DID that LiveKit matches | **Full** (config generation) | Template `exten => _X.,1,Dial(PJSIP/livekit-trunk/sip:+1…@<trunk-host>)` | Echo / AEC / codec tuning in a lab (doc) | — |
| C6 | Keep 911 working on the landline | **Not** | — | Carrier-side; verify by test | [FCC MLTS 911](https://www.fcc.gov/mlts-911-requirements) |

**Path C verdict:** config generation and provisioning files can be automated. The install, tuning and 911 verification stay human. The doc says Path C is not smoke-tested in CI.

### 2.4 What has to stay human (all paths)
1. LOA signature by the authorized representative. Twilio emails it for digital signature; Telnyx, SignalWire and Plivo require a signed LOA upload.
2. Losing-carrier account number, port-out PIN, and the exact account name and service address.
3. Bill copy / CSR / utility bill (Twilio requires a utility bill upload before submitting a PortIn).
4. Provider account signup, KYC and verification; regulatory bundles for non-US numbers; CNAM / Trust Hub profile approval.
5. Physical install for Path C, and carrier-side changes for Path B.
6. Confirming the E911 dispatchable address, and live test calls, including transfers and 911 behavior.

---

## 3. Provider comparison

Prices are US list prices from live official pages, fetched 2026-12-31. "n/p" means not published or not readable.

| Provider | Go SDK | Porting API | E911 API | CNAM (outbound listing) | Number search/buy API | Number $/mo (US local) | Inbound $/min | Outbound $/min | Port-in fee | E911 fee |
|---|---|---|---|---|---|---|---|---|---|---|
| **Twilio** Elastic SIP Trunking | Official [twilio/twilio-go](https://github.com/twilio/twilio-go), last commit 2026-12-15 | Yes: [PortIn](https://www.twilio.com/docs/phone-numbers/port-in/port-in-request-api) + [webhooks](https://www.twilio.com/docs/phone-numbers/port-in/porting-webhooks) | Yes: [Emergency Calling API](https://www.twilio.com/docs/voice/sip/api/emergency-calling-api) | Trust Hub registration ([CNAM](https://www.twilio.com/docs/trust-hub/registrations/cnam)) | Yes | $1.15 ([pricing](https://www.twilio.com/en-us/sip-trunking/pricing/us)) | $0.0045 local ($0.0180 toll-free) | $0.0100 US-48 termination (page header says "starting at $0.0011") | $0 for US ([help](https://help.twilio.com/articles/223131967-How-much-does-it-cost-to-port-my-number-to-Twilio)) | $0.75/mo per number; $75 per 911 call without a registered address |
| **Telnyx** | Official [team-telnyx/telnyx-go](https://github.com/team-telnyx/telnyx-go) (Stainless-generated, v4), last commit 2026-12-31 | Yes: [porting orders](https://developers.telnyx.com/docs/numbers/porting/getting-started) + [events](https://developers.telnyx.com/docs/numbers/porting/port-in-events) | Yes: [addresses](https://developers.telnyx.com/api-reference/addresses/creates-an-address) + [enable_emergency](https://developers.telnyx.com/api-reference/phone-number-configurations/enable-emergency-for-a-phone-number) | Yes: [CNAM listing API](https://developers.telnyx.com/docs/numbers/phone-numbers/caller-id-cnam) | Yes | From $1.00 ([numbers](https://telnyx.com/pricing/numbers)) | From $0.0032 local ($0.015 toll-free) ([SIP](https://telnyx.com/pricing/elastic-sip)) | From $0.005 local | $0 US/Canada ([porting](https://telnyx.com/products/number-porting)) | $1.50/mo per number |
| **SignalWire** | [signalwire/signalwire-go](https://github.com/signalwire/signalwire-go) "AI Agents Go SDK, Relay and REST", includes `PhoneNumbers.Search`; last commit 2026-12-18 | Dashboard only per [porting guide](https://developer.signalwire.com/platform/phone-numbers/getting-started/porting-into-signalwire/); API not confirmed | Not confirmed | Not confirmed (CNAM *lookup* $0.008) | Yes (Go SDK search) | $0.50 ($0.80 toll-free) ([pricing](https://signalwire.com/pricing)) | $0.0066 PSTN local; $0.0030 SIP | $0.0080 PSTN local; $0.0030 SIP | "Ported into SignalWire for no charge"; port-out $5/number | $0.75/mo |
| **Plivo** | Official [plivo/plivo-go](https://github.com/plivo/plivo-go), last commit 2026-12-17 | Console/document process ([porting](https://plivo.com/docs/numbers/number-porting)); API not confirmed | Not confirmed | Not confirmed | Yes: [PhoneNumber API](https://www.plivo.com/docs/numbers/api/phone-number) | $0.50 ($1.00 toll-free) ([pricing](https://www.plivo.com/sip-trunking/pricing/)) | $0.0028 local | Starts at $0.0046 local | "Port-in is free of charge" | n/p |
| **Vonage** | [Vonage/vonage-go-sdk](https://github.com/Vonage/vonage-go-sdk) **archived 2024-03-20** (read-only) | Not confirmed (support page returned 403) | Not confirmed | Not confirmed | Yes: [Numbers API](https://developer.vonage.com/en/api/numbers) (search, buy, cancel, update) | n/p (Telnyx's comparison lists Vonage at $0.90–$1.00; third-party figure) | n/p (loaded client-side) | n/p | n/p | n/p |
| **Bandwidth** | No Go SDK found in the [Bandwidth GitHub org](https://github.com/orgs/Bandwidth/repositories) (Java, Python, Node, Ruby, PHP, C# SDKs listed); REST | Yes: [porting orders](https://dev.bandwidth.com/docs/numbers/porting/), poll or subscribe to notifications | Not confirmed | Not confirmed | Yes: [Numbers API](https://dev.bandwidth.com/docs/numbers/) | n/p | $0.0055 US local ([pricing](https://www.bandwidth.com/pricing/)) | $0.0100 US local | n/p | n/p |
| **Flowroute** | REST only; no Go SDK checked/found | Yes (beta): [Porting v2](https://developer.flowroute.com/api/porting/v2.0) (portability check, create order, add documents, status notifications) | Yes: Numbers v2 manages E911 addresses ([API overview](https://developer.flowroute.com/api)) | CNAM *storage* via API | Yes | $1.00/number ([pricing](https://www.flowroute.com/pricing/); period not stated on the page) | $0.005 domestic inbound | $0.00833 US lower 48 | n/p | $1.39/mo per number; $95 per unprovisioned 911 call |
| **VoIP.ms** | REST/JSON + SOAP, 100+ methods ([API overview](https://wiki.voip.ms/article/API_Overview)); must be enabled in the portal and IP-whitelisted | Not confirmed | Not confirmed | Not confirmed | Not confirmed | n/p (pages returned 403 to curl) | n/p | n/p | n/p | n/p |
| **LiveKit Phone Numbers** (Cloud) | `PhoneNumberClient` in [server-sdk-go](https://github.com/livekit/server-sdk-go) (Search, Purchase, List, Get, Update, Release) | Not offered (not confirmed) | Not confirmed | Not confirmed | Yes | 1 free, then $1.00/mo local; toll-free $2.00 ([pricing](https://livekit.io/pricing)) | $0.01 local after included minutes | n/a (inbound-only product; not confirmed) | n/a | n/p |

LiveKit Cloud also bills "third-party SIP minutes" (inbound and outbound over your own SIP trunk): 5,000 included then $0.004/min on Ship, 50,000 included then $0.003/min on Scale ([pricing](https://livekit.io/pricing)). Add this on top of the provider's per-minute cost.

Note: the repo's `deployment-guide.md` lists approximate prices (Twilio ~$1.00/mo, ~$0.0085 in, ~$0.014 out; Telnyx ~$0.007 in, ~$0.012 out). These differ from today's live pages above.

---

## 4. Service architecture outline

### 4.1 Command tree
```text
aireceptionist telephony
├── numbers search   --provider twilio|telnyx|livekit --area 801 [--limit 10]
├── numbers buy      --provider P --number +1... --yes          # spending: requires --yes
├── numbers list     --provider P
├── port check       --provider P --number +1...               # portability check
├── port create      --provider P --number +1... --loa-file F --bill-file F
├── port upload-loa  --port-id ID --file F                     # Telnyx/Flowroute upload; Twilio generates + emails LOA
├── port submit      --port-id ID
├── port status      [--port-id ID] [--watch]
├── trunk sync       --business NAME [--dry-run]               # provider trunk + origination + DID + REFER, then LiveKit inbound/outbound trunk + dispatch rule
├── e911 set         --business NAME --number +1... --address-file F
├── e911 status      --business NAME
├── cnam set         --business NAME --number +1... --name "..."
├── gateway render   --business NAME --model ht813|spa112|obi200 --out DIR
├── gateway provision --business NAME                          # publish rendered files to the provisioning server dir
└── doctor           --business NAME                           # read-only checks: creds, trunk, origination URI, DID mapping, REFER, LiveKit trunk/rule, E911 status, port state
```

### 4.2 Config schema (YAML; secrets referenced by env var name only)
```yaml
telephony:
  state_store: "sqlite:///runtime/telephony.db"     # or postgres:// via TELEPHONY_DB_URL
  webhook:
    listen: ":8090"
    public_url_env: "TELEPHONY_WEBHOOK_URL"
  livekit:
    url_env: "LIVEKIT_URL"
    api_key_env: "LIVEKIT_API_KEY"
    api_secret_env: "LIVEKIT_API_SECRET"
    sip_endpoint: "sip:<project-id>.sip.livekit.cloud;transport=tcp"
    agent_name: "receptionist"
  providers:
    twilio:
      account_sid_env: "TWILIO_ACCOUNT_SID"
      api_key_env: "TWILIO_API_KEY"
      api_secret_env: "TWILIO_API_SECRET"
    telnyx:
      api_key_env: "TELNYX_API_KEY"
businesses:
  - name: "example-dental"
    path: "A"                       # A | B | C
    provider: "twilio"
    number:
      e164: "+18015550100"
      source: "new"                 # new | port
      provider_sid: ""              # filled by sync
    trunk:
      provider_trunk_id: ""
      transfer_refer: true          # Twilio TransferMode=enable-all
      livekit_inbound_trunk_id: ""
      livekit_outbound_trunk_id: ""
      livekit_dispatch_rule_id: ""
    e911:
      address: { street: "", unit: "", city: "", state: "UT", zip: "" }
      provider_address_id: ""
      registered: false
    cnam: { listing: "", enabled: false }
    gateway:                        # Path C only
      model: "ht813"
      mac: ""
      provisioning_base_url: ""
      asterisk: { host: "", reload: "ami" }   # ami | cli
    port:                           # Path A port only
      losing_carrier: ""
      account_number_env: "PORT_ACCOUNT_NUMBER"   # never inline
      pin_env: "PORT_PIN"
```

### 4.3 Port state machine
```text
draft ──submit──▶ submitted ──▶ pending_docs ◀──▶ submitted
                     │               │
                     ▼               ▼
              foc_scheduled ──▶ completed
                     │
                     └──▶ rejected ──(fix + resubmit)──▶ submitted
any non-terminal ──▶ canceled
```
- **Provider mapping.** Twilio request statuses: In Review, Waiting for Signature, In Progress, Completed, Canceled. Twilio per-number webhook events: Submitted, Pending, Rejected, Completed, Canceled. Map "Waiting for Signature" → `pending_docs`. Telnyx: `draft` → `in-process` → `foc-date-confirmed` → completed, with `exception` → `rejected`.
- **Storage.** One `ports` table (id, business, provider, provider_order_id, state, foc_at, last_error, updated_at) plus a `port_events` append-only log. SQLite is enough for a single-operator CLI; use Postgres for the managed service.
- **Idempotent re-runs.** `trunk sync` lists existing resources by name or number before creating, and stores returned IDs in state. `port create` checks for an existing open port for the number before creating a new one. `numbers buy` refuses if the number is already owned.
- **Long-running.** Ports take days to weeks (the doc; Plivo says up to 4 weeks). The CLI never blocks: it records state and exits, and `port status --watch` or webhooks move it forward.

### 4.4 Webhook receiver
- Endpoints: `POST /webhooks/twilio/porting`, `POST /webhooks/telnyx/porting`, `POST /webhooks/flowroute/porting`.
- Verify provider signatures where the provider documents them (not verified in this research; **not confirmed** per provider).
- Store every event raw with a unique event key. Duplicates are ignored (idempotent). Apply transitions only if they are allowed from the current state, and ignore out-of-order older events.
- Always re-fetch the order from the provider API after an event, so the provider stays the source of truth. Run a periodic poll (`port status`) as a fallback for missed webhooks.
- Retries: return 2xx only after the event is persisted. Providers retry on failure (retry behavior not confirmed per provider). Alert a human on `rejected` / `pending_docs`.

---

## 5. Risks

1. **E911 compliance.** The doc says AIReceptionist does not provide E911 and the number provider is responsible. Twilio charges $75 per 911 call from a number without a registered emergency address. For Path C, an on-prem Asterisk is a multi-line telephone system. [Kari's Law](https://www.fcc.gov/mlts-911-requirements) requires direct 911 dialing and notification, and RAY BAUM'S Act requires dispatchable location (validated street address plus suite/floor) for MLTS installed after Feb 16, 2020. SignalWire notes "E911 registrations don't transfer with a port", so re-register after porting. Mitigation: make `e911 set` + `e911 status` a required gate in `doctor` before go-live, and keep the "call 911" persona line.
2. **Porting failures.** Causes include mismatched name or address versus the losing carrier's records (Plivo: must match exactly), wrong account number or PIN, missing bill, unsigned LOA (Twilio auto-cancels after 30 days), toll-free not supported by Twilio's PortIn API, partial or split orders (Telnyx may split numbers into multiple orders), and FOC date slips (Telnyx `foc_datetime_actual` may differ from the requested date). Mitigation: a portability check first, a pre-flight checklist of carrier records, per-number status tracking, and keeping the old carrier active until completion.
3. **Provider lock-in.** Mitigation: a `Provider` Go interface (`SearchNumbers`, `BuyNumber`, `EnsureTrunk`, `AttachNumber`, `EnableRefer`, `SetE911`, `CreatePort`, `GetPort`, `ParseWebhook`) with Twilio and Telnyx implementations first. Keep LiveKit trunk/dispatch logic provider-neutral. Store provider IDs in state, not in code.
4. **Reliability / failover.** Paths A and B fail completely if the internet is down (doc). Path C keeps the physical phone ringing. Twilio trunks expose a `disasterRecoveryUrl` field. Use provider origination priority/weight for a backup target where supported (backup behavior not tested here).
5. **Transfers.** Without SIP REFER enabled, `transfer_call` gets 403 (doc). `doctor` should check the Twilio `transferMode`.
6. **Unconfirmed items.** Telnyx BYOC-transit availability, the Telnyx API field for the Call Transfer toggle, Cisco SPA112 provisioning details, and Vonage/VoIP.ms pricing.

---

## 6. Sources

**Project docs (local):** `original/documentation/telephony-setup.md`, `original/documentation/deployment-guide.md`

**LiveKit**
- SIP API: https://docs.livekit.io/sip/api/
- Go SIP client: https://github.com/livekit/server-sdk-go/blob/main/sipclient.go
- Go PhoneNumberClient: https://github.com/livekit/server-sdk-go/blob/main/phonenumberclient.go
- Phone Numbers API: https://docs.livekit.io/reference/telephony/phone-numbers-api/
- SIP trunk setup: https://docs.livekit.io/telephony/start/sip-trunk-setup/
- Pricing: https://livekit.io/pricing

**Twilio**
- Port-in guide: https://www.twilio.com/docs/phone-numbers/port-in
- PortIn API: https://www.twilio.com/docs/phone-numbers/port-in/port-in-request-api
- Porting webhooks: https://www.twilio.com/docs/phone-numbers/port-in/porting-webhooks
- Portability API: https://www.twilio.com/docs/phone-numbers/port-in/portability-api
- Documents API: https://www.twilio.com/docs/phone-numbers/regulatory/api/supporting-documents
- Trunk resource: https://www.twilio.com/docs/sip-trunking/api/trunk-resource
- OriginationUrls: https://www.twilio.com/docs/sip-trunking/api/originationurl-resource
- Trunk PhoneNumbers: https://www.twilio.com/docs/sip-trunking/api/phonenumber-resource
- Available numbers: https://www.twilio.com/docs/phone-numbers/api/availablephonenumberlocal-resource
- IncomingPhoneNumber: https://www.twilio.com/docs/phone-numbers/api/incomingphonenumber-resource
- Emergency calling API: https://www.twilio.com/docs/voice/sip/api/emergency-calling-api
- CNAM: https://www.twilio.com/docs/trust-hub/registrations/cnam
- SIP trunking pricing: https://www.twilio.com/en-us/sip-trunking/pricing/us
- Porting fee: https://help.twilio.com/articles/223131967-How-much-does-it-cost-to-port-my-number-to-Twilio
- Go SDK: https://github.com/twilio/twilio-go

**Telnyx**
- Porting getting started: https://developers.telnyx.com/docs/numbers/porting/getting-started
- Port-in requirements: https://developers.telnyx.com/docs/numbers/porting/port-in-requirements
- Port-in events: https://developers.telnyx.com/docs/numbers/porting/port-in-events
- Number search: https://developers.telnyx.com/api-reference/phone-number-search/list-available-phone-numbers
- Number orders: https://developers.telnyx.com/api-reference/phone-number-orders/create-a-number-order
- Documents upload: https://developers.telnyx.com/api-reference/documents/upload-a-document
- Addresses: https://developers.telnyx.com/api-reference/addresses/creates-an-address
- Enable emergency: https://developers.telnyx.com/api-reference/phone-number-configurations/enable-emergency-for-a-phone-number
- CNAM: https://developers.telnyx.com/docs/numbers/phone-numbers/caller-id-cnam
- SIP REFER: https://support.telnyx.com/en/articles/2026120101-transfer-calls-using-sip-refer
- BYOC use case: https://telnyx.com/use-cases/bring-your-own-carrier
- BYOC guides (deprecated listing): https://developers.telnyx.com/docs/voice/sip-trunking/bring-your-own-carrier
- Numbers pricing: https://telnyx.com/pricing/numbers
- SIP pricing: https://telnyx.com/pricing/elastic-sip
- Porting pricing: https://telnyx.com/products/number-porting
- Go SDK: https://github.com/team-telnyx/telnyx-go

**SignalWire**
- Pricing: https://signalwire.com/pricing
- Porting: https://developer.signalwire.com/platform/phone-numbers/getting-started/porting-into-signalwire/
- Go SDK: https://github.com/signalwire/signalwire-go

**Plivo**
- Pricing: https://www.plivo.com/sip-trunking/pricing/
- Numbers API: https://www.plivo.com/docs/numbers/api/phone-number
- Porting: https://plivo.com/docs/numbers/number-porting
- Go SDK: https://github.com/plivo/plivo-go

**Vonage**
- Numbers API: https://developer.vonage.com/en/api/numbers
- Pricing (client-side rendered): https://www.vonage.com/communications-apis/voice/pricing/
- Go SDK (archived): https://github.com/Vonage/vonage-go-sdk

**Bandwidth**
- Pricing: https://www.bandwidth.com/pricing/
- Numbers: https://dev.bandwidth.com/docs/numbers/
- Porting: https://dev.bandwidth.com/docs/numbers/porting/
- GitHub org: https://github.com/orgs/Bandwidth/repositories

**Flowroute**
- Pricing: https://www.flowroute.com/pricing/
- API: https://developer.flowroute.com/api
- Porting v2: https://developer.flowroute.com/api/porting/v2.0

**VoIP.ms**
- API overview: https://wiki.voip.ms/article/API_Overview (curl got 403; read via fetch tool)

**Gateways / Asterisk**
- Grandstream provisioning: https://documentation.grandstream.com/knowledge-base/sip-device-provisioning-guide/
- OBi admin manual (third-party mirror): https://manualzz.com/doc/61703308/obihai-obi110--obi200--obi202--obi300--obi302-admin-manual
- Asterisk PJSIP Realtime: https://docs.asterisk.org/Configuration/Channel-Drivers/SIP/Configuring-res_pjsip/Setting-up-PJSIP-Realtime/
- AMI: https://docs.asterisk.org/Configuration/Interfaces/Asterisk-Manager-Interface-AMI/
- ARI: https://docs.asterisk.org/Configuration/Interfaces/Asterisk-REST-Interface-ARI/

**Regulation**
- FCC MLTS / Kari's Law / RAY BAUM'S Act: https://www.fcc.gov/mlts-911-requirements (curl got 403; read via fetch tool)

**Fetch notes:** these returned 403 or failed to curl: voip.ms, wiki.voip.ms, fcc.gov, cisco.com, docs.poly.com, the Vonage support article. Vonage pricing loads client-side, so no figures were captured. Cisco SPA112 provisioning was not confirmed from an official page.
