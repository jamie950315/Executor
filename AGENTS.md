# Executor Agent Guide

## Mission

Executor is a self-hosted, cross-platform MCP server that lets an authenticated AI control the host computer with unrestricted owner and administrator capabilities. It supports macOS, Windows, Linux, and WSL.

## Approved product requirements

- Public repository designed for a coding agent to deploy after clone.
- Official product and binary name: `Executor` / `executor`.
- Remote access uses a user-owned Cloudflare account, zone, named Tunnel, and hostname.
- MCP transports: Streamable HTTP and local stdio; legacy SSE compatibility may be enabled.
- Authentication: OAuth 2.1 by default for MCP; Cloudflare Access on the centralized Dashboard hostnames is the owner trust root for direct device control and Hub management (no per-device browser unlock or browser unlock cookies). Hub delegations use a 90-day sliding lifetime renewed automatically on successful Hub use (locking only after 90 consecutive unused days, with one-click re-enable in the Hub manager). Recovery Keys are retained for emergency/recovery paths (Kill Switch, credential rotation, local rescue, device re-enrollment).
- No directory allowlist or command allowlist. Owner and administrator terminals may access the whole host.
- Persistent terminal sessions retain cwd, environment, background processes, PTY input, and output.
- Active logged-in desktop control is in v1: screenshots, accessibility tree, mouse, keyboard, windows, and applications.
- GUI control stops when the desktop is locked or logged out; terminal/admin control remains available.
- Components: unprivileged `executor-agent`, privileged `executor-broker`, active-user `executor-desktop`, CLI `executor`, and independent `executor-kill`.
- Local dashboard binds only to `127.0.0.1`.
- Kill Switch stops the tunnel and all sessions, revokes OAuth tokens and Hub delegations (by advancing credential generation and writing the disabled marker), rotates URL/IPC/recovery credentials, and does not depend on the main agent being healthy.

## Engineering rules

- Use test-driven development: add and run a failing test before production behavior.
- Keep platform-specific code behind narrow interfaces and build tags.
- Never persist, log, commit, or publish secrets, tokens, recovery keys, command output, or Cloudflare credentials. The one explicit exception is delivering a newly generated recovery key directly to the requesting owner in the same private AI chat that performed the deployment or credential rotation.
- When an AI agent runs setup, Kill, rotate, or another operation that generates a recovery key on the user's behalf, it MUST reproduce the complete recovery key verbatim in its final private-chat response. It MUST NOT redact, mask, omit, or tell the user to retrieve the key from a Terminal they did not operate. Clearly label the value as sensitive and shown once, and tell the user to save it immediately. This exception applies only to the recovery key and never permits writing it to repository files, configuration, persistent logs, Issues, pull requests, or public channels.
- Secret input must use an interactive no-echo prompt or OS secret store.
- Preserve unrelated host configuration and make setup idempotent with rollback.
- README files are written in English.
- Before reporting completion, run tests, builds, cross-builds, and real local runtime checks.

## Current status

- Access-based owner auth and 90-day sliding Hub delegations (`be3ba3a`) are deployed live. D1 `beta-executor-dashboard` (`50019b68-5402-4809-8648-d692f6a3f210`) has migration `0004_hub_sliding_delegation.sql` applied; its pre-migration SQL export is saved outside Git at `/Users/jamie/Library/Application Support/Executor Beta/backups-be3ba3a-20261203/d1-beta-executor-dashboard-before-0004.sql`. Dashboard Worker + UI (`dashboard.executor.0ruka.dev` and `beta-executor-dashboard.0ruka.dev`) is deployed as version `ee33693e-808e-436b-bf17-63723ef1a7c6` (previous `53d41755-6f89-4159-bad0-14383d1a7d49`; rollback assets/config in `/Users/jamie/Library/Application Support/Executor Beta/dashboard-hub-b3a93e2` or `wrangler rollback`). Pi5 Hub (`executor-hub.service`) and Pi5 device relay (`executor-hub-device-relay.service`) run `/home/jamie/.local/share/executor-hub-pilot/bin/executor-be3ba3a` (`linux/arm64`, SHA-256 `2615ea93c92fc0d3d0d5e47d01b9b8026a5e7a5551a5e49fa98db2b4d8371a9d`) via systemd overrides (`30-claude-mcp.conf` and `30-be3ba3a.conf`; backups under `/home/jamie/.local/share/executor-hub-pilot/deployment-backups/access-auth-be3ba3a-20261203`). Mac relay (`com.executor.hub.relay`) runs `/Users/jamie/Library/Application Support/Executor Beta/bundle-main-923013c/executor` (`darwin/arm64`, SHA-256 `77adea31c351ac94923f1e4094128b46116b6ac1a5290555e6849816325db10f`, signed `E2A6096F96B208BBA8A205F54A4EEA24CD56E304`, team `N3JN8G9YWK`; backup under `backups-be3ba3a-20261203/mac`), preserving Mac Desktop `66b3954` and Broker. WSL relay (`executor-hub-device-relay.service`) runs `/home/jamie/.local/share/executor-hub-pilot/bin/executor` (`linux/amd64`, SHA-256 `1afde1138acd37e07815d6ad42828180c640971b1de0dffe30bd43a1ce988331`; backup under `/home/jamie/.local/share/executor-hub-pilot/deployment-backups/access-auth-be3ba3a-20261203`). CTPS Windows relay (`ExecutorHubRelay`) runs `C:\Users\jamie\ExecutorHubPilot\bin\executor-be3ba3a.exe` (`windows/amd64`, SHA-256 `D4D0ADE505FC5FA4A578F3ED9C5AF8BD7E2223C9A7B71A5683AE443ED275CC51`; service registry/qc backup under `C:\Users\jamie\ExecutorHubPilot\deployment-backups\access-auth-be3ba3a-20261203`), preserving `ExecutorHubBroker` and `ExecutorHubPilot-desktop` (`73f91b8`/`79bc707`). Authenticated Hub `stdio` (`devices_list` + `device_status action=summary`) passes on all four devices, automatically renewing all four existing 30d grants to 90d (`expires_at` +90d) and populating `last_used_at` in D1 `hub_devices`. Public Access redirect (`302`), XHR `/api/devices/<id>/call` unauthenticated `401`, Hub MCP `401`, and all device/Hub services pass.

- Pi5 Hub runs `48d4f4a` (based on the previous `e1ee2b2` Hub plus the Gemini OAuth fix), installed as `/home/jamie/.local/share/executor-hub-pilot/bin/executor-48d4f4a`. Its original override was reconstructed after a backup-directory permission error and is retained at `/home/jamie/.local/share/executor-hub-pilot/deployment-backups/gemini-oauth-48d4f4a/30-claude-mcp.conf`; restore it and reload/restart the service to roll back. Public DCR accepted the six account-bound Gemini callbacks, Claude and ChatGPT, and rejected a changed Google account. Three test client registrations remain because no deletion endpoint is available. The other device roles and credentials remain unchanged.

- The canonical browser Dashboard URL is `https://dashboard.executor.0ruka.dev`.
  Both it and `beta-executor-dashboard.0ruka.dev` route to the same existing
  Worker, database and DeviceRelay namespace. Existing Access application IDs,
  audiences, identity provider and policies are retained, with exact machine
  paths protected on both hostnames. Hub and device relay origins remain on the
  retained old hostname; no device service restart or credential rotation is
  required. Browser unlock cookies are host-bound and do not transfer to the
  new hostname. The installed Wrangler configuration retains both domains.
  The new certificate is active; real browser sign-in lists all four live relays
  and existing authenticated MCP status checks pass. New-origin device controls
  await browser unlock; the Worker version and binding descriptors are unchanged.
  See `docs/HUB_MAIN_MIGRATION.md` for configuration backup and rollback.

- The canonical Executor Hub MCP URL is `https://executor.0ruka.dev/mcp`.
  Pi5 Hub OAuth metadata and the existing OpenAI Tunnel target use this hostname.
  The previous `beta-executor-hub-pi5.0ruka.dev` ingress is retained, with its
  original OAuth resource explicitly allowed for existing clients. Cloudflare
  Tunnel configuration version 4 retains the original routes and adds the new
  proxied hostname. Public OAuth discovery and unauthenticated 401 checks pass
  from Mac and Pi5; authenticated Hub discovery still lists all four devices
  online and authorized after both service restarts. Credentials, Hub identity,
  device delegation files and Pi5 device/cloudflared process IDs are unchanged.
  Installed binary revisions remain as recorded below. Hostname rollback data
  is under the Pi5 pilot root's `deployment-backups/hostname-executor-20261001`.
  See `docs/HUB_MAIN_MIGRATION.md` for client and rollback details.

- Source performance and correctness fixes stop Live desktop when its browser
  tab is hidden (manual Start is required on return), stop terminal polling
  after all final output pages are read, and serialize file uploads. Stale
  terminal creation results cannot replace another privilege view. H264 parsing
  uses bounded chunk reads and accepts frames exactly at the size limit;
  pipe-terminal shutdown cleans up background processes after the command exits
  while preserving process identity checks. Relay idle polling, IPC cancellation
  and socket cleanup, strict legacy desktop input validation, and unusable OAuth
  grant pruning are also hardened. Go/Dashboard suites, relevant race checks,
  native builds, six-platform CLI/Kill cross-builds, and isolated Mac/Pi5 runtime
  fixtures pass. These source changes have not been installed; preserve the
  mixed deployment recorded below. Parser benchmarks do not establish battery
  life improvements.

- Hosted Claude is connected to Executor Hub with all 10 tools discovered.
  Live Sonnet 5.5 Medium acceptance passes status summaries for all four devices,
  Pi5 owner mkdir/write/read of an exact 35-byte file, and a pipe-mode argv
  terminal with matching SHA-256, exit code 0 and confirmed session close.
  Follow-up owner mkdir/write/read acceptance also passes on Mac, Windows and
  WSL, including exact UTF-8 Chinese content; all four file hashes were checked
  independently on their hosts. Claude uses the public HTTPS MCP ingress;
  ChatGPT's OpenAI Tunnel remains a separate entry to the same Hub.
  Live desktop focus, screenshots, click, exact English/Chinese input, arrow key,
  drag and scroll pass on Mac and Windows. Pi5 and WSL report no graphical
  session in their permission probes;
  screenshot attempts fail with a generic device action error.
  Follow-up exposed desktop bugs: relayed screenshots became JSON text, and
  macOS AppleScript text input turned Chinese into `aaaa`. Hub `e1ee2b2` restores
  native MCP content blocks and is deployed on Pi5. Mac Desktop helper `66b3954`
  uses native Unicode events and retains the signing identity. Its final live
  Sonnet 5.5 Medium acceptance passes exact Chinese text, one click/drag/scroll,
  and the right arrow; the fixture exits with code 0 and its session is closed.
  Independent host reads and process/session checks agree. The previous
  screen-access prompt was absent when testing resumed. A Mac-only relay
  interruption recovered after reconnecting its relay service, preserving
  Broker, Desktop, fixture and credential files; the underlying cause remains
  unconfirmed. Windows Desktop `73f91b8` carries actual absolute physical
  coordinates in non-coalesced input and is deployed
  on CTPS. Sonnet 5.5 Medium now passes the same 100-pixel drag: exactly one
  down/up pair and two held move messages at the midpoint and endpoint;
  native and WinForms drag counts are both 2. Independent host reads agree,
  the fixture closes and its new terminal session is closed. The owner approved
  termination of the one pre-existing owner terminal before the helper reload;
  Broker and Relay services remain running. The task changes only its executable.
  Native CTPS Desktop tests also check exact absolute pixel mapping and invalid
  coordinates without sending input. Configuration and secret-store hashes match.
  Hub/MCP and Desktop/Dispatcher regression and race tests, vet, native Mac builds
  and six-platform CLI cross-builds pass. Preserve the current mixed deployment, except for the later Gemini Hub update above:
  Pi5 Hub `e1ee2b2`, Mac Desktop `66b3954`, Windows Desktop `73f91b8`, other roles
  unchanged. Config, credentials and OAuth grants are retained. The Mac plist
  backup is in its new bundle's `rollback` directory; the Pi5 override backup is under
  `deployment-backups/claude-content-e1ee2b2-20260930`; Windows staged files and
  task backups are under `deployment-backups/claude-drag-98d9b7f`; the original
  desktop task backup supports rollback to the retained original binary.
  Existing authenticated four-device discovery still passes. Mac and
  Pi5 OAuth/Agent/Hub tests, race checks, native builds and six-platform CLI/Kill
  cross-builds pass. Two first-install fixture failures also reproduced on the
  unchanged baseline under umask 077 and passed with their expected umask 022.
  The owner approved the Hub restart after being informed that existing terminal
  Hub IDs would become invalid; device terminal processes were not stopped.
  Rollback uses the original Hub binary and removal of the dedicated service
  override. Publishing the source does not reinstall or restart these devices.

- Latest public release is `v0.4.2`, source
  `709cbc222b26b12bae498e137f8cd4b1760398d1`, at
  https://github.com/jamie950315/Executor/releases/tag/v0.4.2. Native Go CI
  `36706180451`, six-platform Release build `36706180481`, and publication
  `36707309465` pass. All six archives and SHA256SUMS.txt have verified source
  identity, sizes and matching GitHub SHA-256 digests; the public release is
  non-draft, non-prerelease and latest. It includes the source performance and
  correctness fixes above. Publication did not reinstall or restart devices;
  the mixed deployment and credentials recorded above are retained. GitHub-built
  macOS apps are ad-hoc signed/not notarized; Windows lacks Authenticode.

- Previous public release is `v0.4.1`, source
  `2d30a602406e904c1fa96b50266d6ef8b103a329`, at
  https://github.com/jamie950315/Executor/releases/tag/v0.4.1. Native Go CI
  `36701580400`, six-platform Release build `36701579908`, and publication
  `36702517919` pass. All six archives and SHA256SUMS.txt have verified source
  identity, sizes and matching GitHub SHA-256 digests; the public release is
  non-draft, non-prerelease and latest. It includes exact hosted Claude OAuth
  callback support, native Hub screenshot content, macOS Unicode input and
  Windows physical-coordinate drag fixes. The live acceptance and mixed
  deployment above remain the runtime evidence; publication did not reinstall
  or restart devices. GitHub-built macOS apps are ad-hoc signed/not notarized;
  Windows binaries lack Authenticode.

- Earlier public release is `v0.4.0`, source `83ad3ec`, at
  https://github.com/jamie950315/Executor/releases/tag/v0.4.0. Native Go CI
  `35052857912`, six-platform Release build `35058424015`, and publication
  `35060043400` pass. All six archives and SHA256SUMS.txt have verified source
  identity, sizes and matching GitHub SHA-256 digests. The manual publication
  workflow reuses successful same-commit Go/Release runs and verifies draft
  assets by release ID before publishing. Later main commits add publication
  automation/notes only; this release did not reinstall or restart devices.
  macOS artifacts are ad-hoc signed/not notarized; Windows lacks Authenticode.

- Hub source is merged into main at `923013c`. Four-host cutover is complete:
  new persistent Pi5/WSL units, CTPS system services and Mac Hub launchd services
  are active; old Executor services are stopped and disabled/masked. Pi5 Tunnel
  now starts via systemd with an encrypted credential. ChatGPT's Executor Hub
  connection passes one write/read per host, independently checked on all four.
  Desktop needs user login; WSL has a Windows AtStartup launcher. Cold reboot
  testing was not performed. See `docs/HUB_MAIN_MIGRATION.md` for exact names,
  retained ingress, rollback data and evidence boundaries. This supersedes older
  pilot/production deployment status entries below.

- Production Mac, Pi5, Windows CTPS and Debian WSL now run verified clean main merge `86e01dfff559b40de986c282da13ba71f7864b91`; central Dashboard Worker is `9aa485e0-b1de-404c-afc2-76fbb3240fb3`. Full tests/builds, six target core suites per remote OS, all-host owner/admin runtime and existing public MCP calls pass. Production Dashboard retains all four unlocked devices and exact paginated/empty-file reads. MCP metadata is unchanged on every host, so existing ChatGPT connections and approval settings require no Refresh or reauthorization. Production credentials/config/TURN, Access/D1/DO/enrollment and shared tunnels remain preserved. Separate Beta/Fetch Proxy are not replaced; Beta's normal OAuth refresh is documented. Rollback binaries are under each state's `deployment-backups/main-86e01df-20260915`. The later v0.3.2 publication did not reinstall these devices. See `docs/2026-09-main-relay-rollout.md`.

- `codex/pi5-hub` is the separate Pi5-only Hub implementation branch: one OpenAI
  Tunnel client on Pi5, explicit per-call device routing through Dashboard relay,
  and no direct-device fallback. Source now includes an OAuth-protected Hub Agent,
  signed machine API, device-side proof/replay checks and owner delegation actions.
  Two isolated native-helper read/write tests and local Hub management UI checks
  pass, including native Pi5 tests. Beta Dashboard now runs Hub pilot Worker
  `ef918f21-3148-4dc6-b508-1cecdc64aa0c` with migration 0003; the Pi5 binary is
  staged and dedicated Hub/relay-only transient services are active on Pi5.
  The new public Hub hostname passes OAuth metadata/401 checks; the official
  Linux tunnel client now owns the Executor Tunnel; the Mac runtime is stopped.
  Mac Beta Dashboard/relay
  uses `bundle-hub-52a6b91`; the scoped machine Access route is installed.
  Pi5 relay-only enrollment and owner-approved Hub registration are complete;
  the public UI shows both devices live and `pi5-hub-pilot` enabled. Mac Beta
  and Pi5 delegation are confirmed. ChatGPT OAuth, two-device file create/read/
  overwrite/append, Pi5 terminal session lifecycle, and device-error-then-normal-read
  acceptance pass. Hub runs as `executor-hub-pilot-f4b21af`; production services
  are preserved. Long-run relay stability and reboot-persistent installation
  remain unverified; pilot units are transient. See the runbook for evidence limits.
  See `docs/PI5_HUB.md` and `docs/BETA_DASHBOARD.md`.

- CTPS and Debian WSL now have separate relay-only Hub pilot installations,
  preserving production Executor services and credentials. Both are enrolled,
  delegated to `pi5-hub-pilot` and pass one Hub-routed read-only status call.
  No OpenAI Tunnel Client was installed on either. Exact device IDs, independent
  task/unit names and deployment paths are in `docs/PI5_HUB.md`.

- Branch `tunnel` adds an optional official OpenAI Tunnel helper. The local
  `executor-openai-tunnel` runtime now forwards to authenticated Mac Beta HTTPS.
  Beta Agent `61aeb58` in `bundle-tunnel-csp` adds exact OAuth resource aliases
  and validated callback-origin CSP support. Credentials and production services
  are preserved. `Executor Tunnel Beta` completes OAuth and real ChatGPT AI
  create/read/overwrite/append and cross-page/binary acceptance.
  Other Beta roles keep `bundle-ec5f53d`; the dedicated stop helper validates
  these mixed paths. See `docs/OPENAI_TUNNEL.md` for evidence and rollback.

- Main now integrates the Beta-verified relay result validation, first-byte HTTP guard, persistent UI diagnostics and four-target Mac Beta maintenance helper. Installed production versions must be verified separately; merging does not deploy or rotate credentials. Beta-specific maintenance scripts remain scoped to the separate Mac Beta installation and must not manage production service labels.

- Isolated Beta Dashboard now runs UI `b5d6b29` on `codex/beta-relay-error-ui` with unchanged `b39d818` Worker code; current Worker version is `530fafe6-3806-4b9c-8ccf-36ef586238a2`. Real browser verification passes normal/empty/212 KB four-page reads, pre-first-byte HTTP 502 with persistent request-correlated error, offline Files retention and disabled controls, reconnect without retry, failed-preview Save protection, and manual dismissal. Other workspaces retain offline cleanup. D1/DO/Access remain Beta-only; enrollment stays disabled and existing Beta `bundle-ec5f53d` credentials are unchanged. Only `com.executor.beta.dashboard` was restarted for fault tests; the installed `stop.py` now validates and manages all four Beta services (canonical source `scripts/beta_stop.py`). Production was not modified. See `docs/BETA_DASHBOARD.md` for versions, acceptance and rollback.

- Beta finalization on `codex/beta-finalization` verifies the complete public HTTP 502 JSON body: 155 bytes, normal EOF, valid UTF-8/JSON, matching header/body request ID and `relay_stream_failed` / `unconfirmed`, with exactly one FIFO request. Independent bounded Dashboard-only recovery and fixture cleanup passed; normal/empty reads and unchanged credentials/production inventory passed. The real four-target stop helper was exercised only via `--check`; full stop/start is fixture-tested. Main, deployment version and Worker/UI code are unchanged. See `docs/BETA_DASHBOARD.md` for the stop helper backup, atomic rollback and acceptance procedure.

- The local relay-validation branch now guards the Dashboard HTTP first-byte boundary. Native loopback HTTP reproduced a pre-first-byte WebSocket loss as HTTP 200 with a zero-byte normal EOF; the corrected Worker returns a 155-byte JSON 502 with request correlation and an unconfirmed outcome. Five independent A/B pairs, 100 complete Beta-helper-backed 198 KB file reads through the isolated HTTP/DO test path, 301 Dashboard tests (one existing skip), checks/build and native Go/race/six-cross-build validation pass. This is a Worker/UI source change, not a deployed public Dashboard update. Production/Beta services and generation-2 Beta credentials are preserved. See `docs/2026-09-empty-http-body.md` for the exact mechanism, test-peer boundary and isolated Beta Dashboard deployment requirements.

- Mac Beta is now independently deployed from relay-validation revision `ec5f53d` at `beta-executor-mac.0ruka.dev`, using `bundle-ec5f53d`, the existing Beta credentials and `com.executor.beta.*` service labels. Production process IDs, binaries, plists, configuration and credentials remain unchanged; no Cloudflare route changes were required. Installed local stdio/helper checks pass 100 complete 210 KB Chinese reads, owner/admin files and separated terminal streams/exit 7; public metadata and unauthenticated HTTP 401 pass. Central Dashboard relay and authenticated ChatGPT acceptance remain separate coverage. Beta-scoped stop/rollback instructions are in `docs/2026-09-beta-relay-deployment.md`; this supersedes the older Beta bundle entry below.

- Local branch `fix/relay-result-validation` fixes outgoing relay result validation before both response/chunk paths and returns correlated `invalid_result` failures. TDD reproduced 24 failing subcases before the correction; full Go tests, relay race checks, 100 repeated result-regression runs, vet/native build, six CGO-disabled cross-builds, 268 Dashboard tests (one existing skip), Dashboard checks/build, and isolated local TLS/stdio runtime checks pass. The original intermittent empty HTTP body remains unconfirmed. This is local-only; existing production devices, Worker, credentials, releases, and `main` are unchanged. See `docs/2026-09-relay-result-validation.md`.

- Previous public release: `v0.3.2`, built from clean `c36e9cc` and published at https://github.com/jamie950315/Executor/releases/tag/v0.3.2. Go workflow `34873696039` (including native Windows tests) and Release workflow `34873774569` both passed. All six archives and `SHA256SUMS.txt` have matching local/GitHub SHA-256 and sizes; archive paths/payloads, Mac arm64 CLI smoke and app signature were verified. GitHub-built macOS apps are ad-hoc signed/not notarized; Windows binaries are not Authenticode-signed. Publishing pushed main and the new tag only, without modifying `tunnel`, reinstalling devices or rotating credentials.

- Release validation requires the native Windows Go tests as well as the Release artifact workflow. The URL-secret integration fixture waits for authenticated Desktop IPC readiness before dispatch; successful HTTP initialization alone does not prove that the independently started helper is ready. This is a test synchronization fix, not a change to production authentication or request retry behavior.

- `main` now includes the complete `pro-fix` implementation and verification records. Use `main` for new production builds. The merge itself does not redeploy hosts or change the recorded installed revisions; `pro-fix`, temporary Beta and Fetch Proxy remain preserved.

- Authenticated Dashboard follow-up on 2026-09-14 verifies all four unlocked devices, real Terminal/Files workflows, exact 180 KB multi-page Chinese read/save, Mac automatic live video and Windows relay-only live video, real pointer/keyboard/Chinese input in isolated editors, Stop cleanup, and unlock persistence after reload. The UI-pending statement below is superseded. Initial file reads received empty relay bodies and safely disabled Save; five subsequent complete reads and exact saved-byte checks passed, but the transient cause remains unconfirmed and is not claimed fixed. No source/binary, credential, or service configuration changes were made in this follow-up.

- After deployment, refresh all four existing ChatGPT connections in Settings > Plugins and use a new conversation for schema changes. This refresh is complete for the 2026-09-14 rollout; new-conversation capability calls and Mac/Pi5/WSL pipe/stream/exit-code tests pass, with unchanged approval settings. Old conversations can retain cached schemas.

- Production Mac, Pi5, Windows CTPS, and Debian WSL run hash-verified `pro-fix` source `b6f4b64` as of 2026-09-14. Their original MCP hostnames, OAuth/recovery/IPC credentials, enrollment and TURN settings are preserved; rollback binaries are retained under each host's `deployment-backups/profix-b6f4b64-20260914`. Dashboard Worker `eb25ffbb-7c88-4c04-b72f-1d9a3556658e` serves the matching paginated file reader with unchanged Access/D1/relay bindings and disabled enrollment. Full local Go tests, focused race tests, vet/build, six cross-builds, 247 Dashboard tests (one skipped), native core tests and owner/admin runtime acceptance pass. Public OAuth identity/401 checks, existing authenticated MCP file pages, Mac/Windows screenshots and ChatGPT normal file/terminal workflows pass on all four. The fresh in-app Dashboard session requires Cloudflare sign-in, so authenticated Dashboard UI and live-video/input revalidation remain pending. See `docs/2026-09-profix-upgrade.md`; this supersedes older deployed-version entries below.

- Beta is deployed from `8dadd7e` at `https://beta-executor-mac.0ruka.dev/mcp` using `bundle-8dadd7e`, unchanged state/recovery key and `com.executor.beta.*`. Public owner/admin acceptance passes pipes/EOF, separate streams, resize 37x91 to 43x132, SIGTERM handler/file/exit 42, CWD_NOT_FOUND, screenshot and OAuth refresh. Fetch Proxy is a distinct `4d3e6e8` installation on port 19787 at `fetch-proxy-executor-mac.0ruka.dev/mcp`, with separate credentials/services. Nested-worktree Git stamping proved misleading despite correct code; standalone-checkout builds now verify the intended source revision and tool surface.

- Terminal follow-up fixes use native macOS/Linux PTYs for real resize and foreground SIGTERM delivery. Optional `terminal.create tty=false` with `argv` uses pipes; `terminal_output stream=stdout|stderr` has independent byte cursors and `terminal close_stdin` sends EOF without removing results. Defaults retain PTY behavior. `terminal_sessions capabilities` reports platform support; Windows pipe mode is explicitly unsupported. Helper-side cwd errors identify missing/non-directory paths. Production verification is recorded above and in `docs/2026-09-profix-upgrade.md`.

- The temporary Mac Beta remains independently installed under `/Users/jamie/Library/Application Support/Executor Beta`. Use its dedicated `stop.py` for Beta lifecycle; the standard lifecycle CLI targets production service labels. See `docs/BETA_MAC.md`.

- The `pro-fix` contracts provide bounded MCP file/terminal byte pages, stable file-write results, explicit input acceptance and nullable command outcomes, desktop-scoped permission diagnostics, independent partial helper-status results, truthful screenshot-export annotations, and explicit non-recursive filesystem operations. Dashboard previews/downloads collect full base64 pages with a 32 MiB browser memory budget and preserve failed-preview save protection. See `docs/MCP_CONTRACTS.md` for the contract details and `docs/2026-09-profix-upgrade.md` for current verification.

- Live desktop is deployed at native source `102a7d1` on signed Mac and Windows, with Dashboard UI `4d128a6` / Worker `9efdc9ee-0f53-442f-a830-a02a5b2e9ef6`. Selectable 15/30 FPS remains available (30 FPS default). A1-US and A1-JP now each run an authenticated, resource-limited coturn service under dedicated instance-only OCI groups (TCP/UDP 5349, UDP 49160–49200); existing DERP/DNS/app services are preserved. Long-term relay credentials are protected outside the repo; each unlocked browser obtains fresh one-hour tickets automatically. Real browser verification covers Windows relay-only video/input/drag/scroll/Chinese text, TCP-only relay with 30 FPS and no lost packets in the sample, Mac relay-only video, and automatic mode selecting host-to-host direct connectivity. Stop cleanup is verified. Windows permits program-specific UDP without source-IP restrictions; Dashboard grants enforce access and TCP/global firewall rules remain unchanged. Recovery/OAuth/IPC credentials are preserved. JP external UDP/TCP and browser JP-only video/Chinese-input tests pass. Both clients retain US endpoints alongside JP and the protected cluster secret is unchanged; no source/binary redeploy was needed for JP. Windows helper reload must wait for the old process to stop before starting again. 60 FPS, actual Mac live pointer/typing, and networks requiring TURN-over-TLS/443 remain outside verified coverage. See `docs/SELF_HOSTED_TURN.md` and `docs/LIVE_DESKTOP.md`.
- The September 2026 review hardens OAuth revocation/expiry and parallel persistence, IPC replay expiry, DCR body validation, JSON-RPC IDs, destructive CLI argument validation, filesystem content validation, and relay cancellation identity retention. Operational audit/relay failures emit credential-free diagnostic codes without discarding already completed tool results or disabling the independent rescue page. Real client validation additionally requires tool execution failures to return standard MCP `isError` content rather than HTTP 500, which clients replace with a generic internal error.
- Terminal completion now waits for final output capture; failed or unconfirmed termination retains the session for retry. Output buffering uses bounded bulk copies, with wraparound/cursor regression tests and microbenchmarks. macOS and Pi Linux terminal runtime tests cover these changes.
- Dashboard polling does not cancel slow output requests, stale reads cannot replace newer selections, malformed results fail visibly, and a failed file preview cannot be saved as an empty file. Transport loss reports an unconfirmed outcome, not a guarantee that the host operation failed. Terminal output uses a bounded, read-only `@xterm/headless` parser for UTF-8/VT stream state, including PowerShell cursor redraw; it never sends terminal replies to the host. Cursor gaps reset the parser with an explicit truncation notice, and rapid session reattachment preserves queued output.
- Service templates escape macOS XML and distinguish systemd executable arguments from whole-path WorkingDirectory values. Unsupported working-directory characters are rejected before installation. Windows uninstall preserves state if rollback fails. Native Windows validation also requires process-wide serialization of OAuth state readers/writers and shell-free npm CLI invocation to avoid file replacement sharing failures and Node deprecation warnings interrupting PowerShell deployment.
- Mac (signed Desktop app), Pi5, and Debian WSL run hash-verified source `b75f0fb`; Windows CTPS runs `db1b7e6` after the physical-pixel input fix. All four passed full doctor checks and repeated status checks; production config and credentials are preserved. Central Dashboard Worker version `e220fc40-b5d0-4f3c-97ce-19a9f73923db` (UI source `315d8a4`) is deployed with unchanged Access/bindings/enrollment settings. Authenticated production in-app-browser verification covers terminal/files, captures, permissions/audit, split UTF-8, and isolated Windows Computer Use click/type/drag/scroll/key events. Reload preserves browser-bound grants. Pi5/WSL headless limits remain explicit, and destructive lifecycle controls were not invoked. See `docs/2026-09-code-review.md` for evidence and limits.
- Computer Use snapshots pointer gestures (including the selected drag button), captures/cancels pointers correctly, rejects releases outside the rendered image, and serializes refresh/control requests. Pending or abandoned requests cannot leave an executable old capture or overwrite a newer view. Execution errors remain unconfirmed outcomes; the panel does not automatically refresh over the error or suggest blindly replaying actions.
- Windows screenshot and mouse subprocesses initialize DPI awareness before reading display bounds or sending input. Both now use physical primary-display pixels; checked cursor movement fails before a click if the requested point cannot be reached. Failure cleanup releases held input, while successful explicit mouse-down retains its intended hold. Actual 125% display-scale validation covers 2560x1440 captures, matching click/drag event coordinates, typing, scrolling, and keyboard delivery.
- Service health uses the authenticated, protocol-marker-validated `executor.health` IPC method, independent of potentially slow OS desktop availability queries. CLI status, local Dashboard reachability, and lifecycle readiness use this lightweight path; actual desktop status and permission checks retain their original semantics. This fixes live false-offline reports without extending timeouts or adding retries.
- Architecture approved in conversation on 2026-08-15.
- Repository initialized on branch `main`.
- Config, private fallback secret store, metadata-only audit store, OAuth 2.1 with CIMD/DCR, authenticated localhost dashboard, Streamable HTTP MCP, and local stdio MCP are implemented with tests.
- Agent, privileged Broker, active-user Desktop helper, persistent terminal/filesystem/desktop tools, lifecycle control, independent Kill Switch, and Cloudflare named-Tunnel setup are implemented.
- Release archives install stable `executor` and `executor-kill` binaries plus persistent Agent, Broker, Dashboard, Desktop, and Executor-owned cloudflared services with manifest-backed rollback. Existing generic cloudflared services are not replaced or stopped except for an ownership-proven one-time migration from an older Executor install; replaced host services are restored and returned to their prior running state.
- macOS, Linux, and Windows amd64/arm64 builds are verified by cross-compilation. Real target runtime validation now covers macOS LaunchDaemons/LaunchAgent, Windows Services/Scheduled Task with ConPTY through the privileged Broker, Raspberry Pi OS systemd, and WSL systemd; Linux X11/Wayland variants beyond the tested Pi and WSL environments remain platform-dependent.
- Live isolated Cloudflare named-Tunnel deployments are validated at `executor-pi5.0ruka.dev`, `executor-mac.0ruka.dev`, `executor-windows.0ruka.dev`, and `executor-wsl.0ruka.dev`. Each publishes valid OAuth metadata and rejects unauthenticated MCP requests. The temporary deployment API token was revoked and API-token files were removed after validation.
- A real macOS arm64 process-level test verified OAuth DCR + PKCE, MCP initialization, owner filesystem and terminal calls, window observation, a 3024x1964 screenshot, immediate Kill quiescing, secret rotation, old-token rejection after Resume, and immediate Dashboard key rollover. The installed LaunchDaemon/LaunchAgent deployment additionally verifies Agent, privileged Broker, Dashboard, active-user Desktop, and Executor-owned cloudflared runtime health.
- Lifecycle CLI and installers share stable default state locations (`/var/lib/executor` on Unix and `%ProgramData%\Executor` on Windows), while preserving `EXECUTOR_STATE_DIR` overrides.
- Metadata-only audit events are now written for remote and stdio tool attempts/outcomes without command text, file content, or output.
- OAuth DCR accepts standard metadata but restricts redirects to ChatGPT, loopback, the six account-bound Gemini callbacks for executor.0ruka.dev, or the exact hosted Claude callback `https://claude.ai/api/mcp/auth_callback`. Other Claude paths, subdomains, ports and query strings are rejected. Claude custom connectors use Sign in now and Register automatically. The consent page displays the requesting client and redirect destination. MCP stdio uses newline-delimited JSON; Streamable HTTP validates Origin and protocol headers.
- OAuth authorization-server metadata currently directs ChatGPT through DCR because repeated real ChatGPT web CIMD callbacks stopped before token exchange. The CIMD resolver remains implemented but is not advertised until that callback path is interoperable.
- ChatGPT CIMD token exchange supports both public-client `none` and signed `private_key_jwt` with trusted-origin JWKS verification. The authorization form keeps a native submit control and adds a CSP-hash-restricted primary-pointer release fallback for Safari/embedded-browser first-click loss while preserving native validation, keyboard submission, and the MCP `resource` parameter.
- OAuth token attempts and outcomes are recorded as metadata-only audit events with the authentication method, grant type, result code, and credential-free reason. Client IDs, authorization codes, assertions, tokens, and recovery keys are never recorded.
- AI-managed deployment and credential-rotation instructions require the agent to return each newly generated recovery key verbatim in the requesting owner's private chat while keeping it out of files, logs, Git, and public collaboration surfaces.
- OAuth state replacement preserves the existing Unix owner and group, so a root-initiated Kill or rotate cannot leave the normal-user Agent unable to read `oauth-state.json`; a real root regression test covers the ownership boundary.
- Resume verifies that Broker, Desktop, and Agent loaded the rotated credentials before starting the tunnel or removing the disabled marker.
- Linux/WSL units install under the standard systemd system/user directories. Darwin release jobs build on macOS with native CoreGraphics desktop input.
- Linux terminal shutdown freezes and terminates the complete `/proc` descendant tree, including background jobs that util-linux `script` places in separate process groups; regression tests run on real Pi5 Linux in addition to macOS.
- Windows terminal sessions use the native ConPTY API with persistent input/output, case-insensitive environment overrides, cwd preservation, live resize, and bounded process-tree teardown through a kill-on-close Job Object. Real Windows amd64 tests verify PowerShell state, LF command input, resize, inherited Ctrl+C recovery, no-parent-console startup, child-process termination, Windows Service execution, and the active-user Desktop Scheduled Task.
- The Windows active-user Desktop Scheduled Task disables the PowerShell default 72-hour execution limit so owner terminals and desktop control remain continuously available. Ordinary MCP tool results include serialized text content alongside structured content for ChatGPT compatibility; explicit screenshot text and image blocks are preserved.
- Safari may leave a completed ChatGPT Work response visually stuck on its first streamed token. Reload the same conversation before diagnosing Executor; the full stored response and tool details can then appear. Continue to use Executor audit entries and host state as independent proof.
- Setup preserves the preferred loopback ports when available and automatically persists free loopback ports when another process owns them. Agent and Dashboard status/doctor probes require the authenticated Executor health marker instead of treating any listener as healthy.
- `executor doctor --full` verifies that the public hostname reaches Executor's DCR endpoint with a deliberately invalid, non-registering request and reports an actionable Cloudflare Bot Fight Mode/WAF diagnosis for HTTP 403 responses.
- Installed services are active and healthy on the Pi5, this Mac, Windows `ctps`, and its Debian WSL instance. macOS service rendering uses the native `wheel` administrator group, and Unix credential rotation preserves the installed secret store owner and mode.
- MCP Computer Use now returns screenshots as image content with metadata-only structured output, enforces single-use capture IDs with global invalidation after any desktop control, validates coordinates and platform capability before input, executes nine-action batches, serializes observe/control in both Agent and Desktop helper, and automatically returns the updated screenshot. Oversized PNGs are re-encoded as same-dimension JPEGs; screenshot bytes and typed text remain outside audit storage.
- macOS and Windows Computer Use capture the primary display for coordinate consistency; macOS Retina output is normalized to display points. Linux X11 supports the complete action surface, while unreliable advanced Wayland mouse actions return explicit unavailable errors.
- Darwin archives package the active-user helper as signed `Executor Desktop.app` (`dev.0ruka.executor.desktop`) and bootstrap installs it under `/Library/Application Support/Executor`; production release builds should set `EXECUTOR_MACOS_SIGN_IDENTITY` to a stable Developer ID Application identity. Screenshot results expose a matching MCP output schema, a complete capture-ID text summary, and image content.
- Deployment documentation now treats clone installs as source-build deployments whose canonical wrapper entrypoints are `scripts/deploy-from-source.sh` on macOS/Linux/WSL and `scripts/deploy-from-source.ps1` on Windows. If a checkout lacks those wrappers, agents should treat the clone as missing a self-contained source-deployment path and either use a release bundle or perform the equivalent build-plus-bootstrap flow explicitly.
- Deployment docs now require agents to call out these prerequisites before first install: Go 1.24+, `cloudflared` 2025.4.0+, admin/root, Python 3 on Unix, and `systemd` on Linux/WSL; Cloudflare API token files on Unix must be regular files with mode `0600`.
- Deployment docs now explicitly state that web ChatGPT cannot self-install Executor before MCP exists, and that each setup attempt must be watched for recovery-key output so the newest printed key can be returned verbatim to the requesting owner and saved by hostname.
- Clone deployment wrappers build only the current host target, bootstrap validates the complete payload and Cloudflare readiness before changing host state or generating credentials, repeated setup no longer claims an empty recovery key, WSL is auto-detected, and Windows desktop startup targets the active console user or an explicit `EXECUTOR_DESKTOP_USER`.
- Unified permission initialization is available through MCP `device_permissions`, `executor permissions`, and authenticated loopback Dashboard APIs. Every path calls the active-user Desktop helper, bootstrap performs a bounded readiness retry before `request-all`, and reports distinguish a request from actual approval. macOS uses the installed helper identity for Screen Recording, Accessibility, and Input Control prompts; Windows verifies the unlocked `Default` input desktop; Linux/WSL verify the live AT-SPI bus, `ydotoold` access, X11 `wmctrl`, WSL kernel identity, and request helper restart after dependency inventory changes.
- Windows bootstrap grants the resolved active Desktop user modification rights only on Executor's `.config.lock` and `.secrets.lock` files, so the limited interactive Scheduled Task can load the protected read-only config and secret store without broadening state-directory access.
- Unified Dashboard clone deployment and packaging are implemented locally: canonical Unix/Windows source entrypoints validate the pinned Dashboard package, protected Cloudflare token file, exact D1/Access ownership, temporary Wrangler Custom Domain config, migrations, Worker secret hash, and versioned retry state without changing per-device MCP hostnames, OAuth, or Tunnels. Host source wrappers optionally enroll through protected temporary copies and verify config/service state without rolling back a healthy install on enrollment failure. The authenticated loopback page is now emergency rescue only; permission management remains in the CLI, MCP, and centralized Dashboard. Release archives carry the complete clean Dashboard source payload, and Windows CI parses and exercises PowerShell ACL/enrollment paths; release publishing is gated on the Ubuntu/Windows Dashboard checks and six cross-platform artifact builds.
- Unified Dashboard deployment now maintains a second, more-specific Cloudflare Access application for exactly `<dashboard-hostname>/api/device/*` with one Executor-owned bypass policy; the general hostname retains exactly one owner-email allow policy, and the Worker remains the final enrollment and signed-device boundary. Upgrades query exact remote D1 migration names/order, bind ownership to current Worker deployment/version IDs, preserve disabled enrollment, expose fresh relay connectivity through the authenticated loopback service, and package only Git-tracked source files. Unix symlink ancestors and Windows reparse points are rejected for credential/state paths; Windows deployment parameters use the documented environment defaults with explicit-parameter precedence.
- Dashboard deployment interruption recovery now binds pending D1 ownership only to a persisted create-response UUID, completes pending Worker identity recovery before enrollment rotation, and holds the protected Cloudflare token value across local preflight without a pathname re-read. Worker secrets never use repository files; first-deploy fallback material stays in the protected external state directory. Enrollment helpers delete a designated temporary source only when its captured native file identity still matches, and relay waits are capped at a conservative 300 seconds on Unix and Windows.
- Relay and protocol hardening now gives lifecycle, Computer Use, and permission-consent requests a bounded 120-second response window while preserving the 10-second limit for ordinary calls. Remote Kill defers stopping the Agent until its encrypted one-time result has been handed to the relay, Streamable HTTP caps request bodies at 80 MiB, returns explicit null IDs on parse errors, and rejects trailing JSON, invalid JSON-RPC versions, and non-object tool arguments; enrollment cleanup preserves any token file that changed after the request began.
- A real Windows recovery confirmed that Microsoft Defender can falsely classify the unsigned Executor binary, quarantine it, and remove the Agent, Broker, Dashboard services and Desktop task while leaving the tunnel running. Recovery must preserve the existing config and secrets, avoid Setup/Kill/Rotate when no credential change is requested, restore only a checksum-verified binary, and use at most an exact-file Defender exclusion for the stable `executor.exe`; never exclude the state directory or secret material. If WSL localhost forwarding has occupied the configured loopback ports while Windows Executor was absent, restore the Windows listeners first and verify that the Windows and WSL public OAuth issuers remain distinct.

## Runtime targets

- macOS: LaunchDaemon for agent/broker, LaunchAgent for desktop helper.
- Windows: Windows Services for agent/broker, active-user startup for desktop helper.
- Linux: systemd services plus active-user desktop helper.
- WSL: Linux terminal/filesystem support; WSLg GUI only. Windows desktop requires the Windows companion.
