# FrameVault engineering guide

Read [README.md](README.md) for the product workflows and [SETUP.md](SETUP.md) for local setup and checks. Start by inspecting the current branch, worktree and affected code. Preserve unrelated edits. Use `work/` for temporary files. Keep setup and engineering guidance current when behavior changes.

## Code layout

- `cmd/video-automation/` starts the Go service. `internal/app/` owns HTTP routes, provider clients, processing, SQLite storage, and migrations. Keep provider-specific payloads in the provider clients.
- `internal/webui/static/` is a plain JavaScript and CSS dashboard embedded by `internal/webui/`. Preserve `/static/...` paths, authenticated same-origin requests, existing EventSource updates, accessible focus, and responsive layouts. See [DESIGN.md](DESIGN.md) and [UX-CONTRACT.md](UX-CONTRACT.md).
- `workers/modal/video.py` and `workers/modal/skyreels.py` are separate video-generation apps. `cmd/clipping-gemini-eval/` is the offline evaluator for saved Gemini output and human labels.

## Video generation

- Single clips use the selected video provider. Keep provider capabilities and prices in the runtime model catalog, and validate requested options against `VideoModel`.
- OpenRouter plans every project. Keep five sequential six-second silent scenes at 480p and 9:16. FFmpeg assembles the final silent 1080×1920 video with the medium preset and CRF 20. Preserve limits on FFmpeg threads and concurrent combining.
- Story planning and random project ideas use `anthropic/claude-haiku-4.5`. Keep strict output validation, category guidance and the existing deadlines. Story planning allows up to two three-minute attempts within six minutes and five seconds. A single-clip random prompt tries one eligible shuffled free model for up to 35 seconds, then Haiku within the 110-second total budget. Honor caller cancellation. Keep free-model cooldowns separate from paid cooldowns and preserve account-wide limits. YouTube metadata remains free-only. Check the live catalog before changing a model pin.
- Persist job state and provider credential snapshots before dispatch. Keep terminal failures actionable and reuse successful scenes when retrying a project. OpenRouter jobs poll status. Modal jobs use stable job IDs and authenticated callbacks at `/api/video-callbacks/{job_id}`. Preserve idempotent watchdog recovery and the legacy callback shape for already issued jobs. During a callback upgrade, roll out compatible workers before the Go receiver. See the [Modal contract](workers/modal/README.md).

## Clipping

- New analysis is opt-in through Gemini on Vertex AI. Accept one rights-attested public YouTube URL or a supported saved source. Use ADC and the server's pinned model, endpoints, and request settings. The configured state describes local routing only.
- URL references carry no local path, file SHA, byte size, or measured duration. Keep source acquisition out of the new path. Gemini owns candidate selection, order, scores, and proposed boundaries. Go validates and persists the exact ranked output, and the dashboard renders it read-only.
- Persist immutable intent before provider execution. Preserve idempotency, bounded retries for known safe outcomes, unknown-outcome quarantine, and cancellation/deletion/retention fences. An exact HTTP resubmission may recover a lost response. Unknown inference outcomes stay fenced across restarts.
- Keep historical results and issued v2 callback/media settlement readable and authenticated. Preserve callback capability checks, source SHA validation for legacy files, and expiry and drain evidence. New legacy imports, dispatches, and retries stay retired. See the [Gemini architecture decision](docs/architecture/005-gemini-clipping.md) and [legacy drain procedure](docs/clipping/LEGACY-RETIREMENT.md).

## State and security

- Run a single service instance per persistent `/data` volume. Back up SQLite, `secret.key`, and media together. Use compatible migrations for existing state. Keep provider credentials and callback tokens encrypted and out of logs and browser responses. Never read or print `.env` contents or credentials.
- Stream media to files, sync and rename completed downloads atomically, and pass paths to FFmpeg. Authorize before serving byte ranges or evaluating cache validators. Keep Vault media `no-store` and retain `blob:` in CSP for its player downloads.
- Keep idle worker scans cheap. Use `projectForWorker` for processor reads and `Store.Project` for detail data. Keep large raw traces out of list and live snapshots, and skip publishing events when there are no subscribers.
- The app listens on port `8080` and exposes `GET /health`. `APP_PORT` controls the Compose host binding. `VIDEO_CALLBACK_BASE_URL` is the public HTTPS origin for Modal callbacks, with `PUBLIC_BASE_URL` available as a compatibility fallback.

## Collaboration and checks

- The lead owns architecture, integration, Git, and review. For delegated work, the standing preferences are GPT-6.1 SOL at High for the lead, TERRA at Max for larger implementations, and LUNA at Max for focused changes, subject to the current task and available models. Assign non-overlapping write paths, record which models actually ran, and use an independent review for substantive implementation.
- Use the offline checks in [SETUP.md](SETUP.md#run-offline-checks). Add focused checks for changed boundaries and migrations. Keep paid inference and deployment separate from local verification, and report the checks and limitations you actually observed.
