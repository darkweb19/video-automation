# FrameVault Dashboard UX Contract

This contract records observable behavior for studio access and the Clipping workflow. See [DESIGN.md](DESIGN.md) for visual conventions and stylesheet ownership.

## Business and API sources

| Decision area | Authority |
|---|---|
| Gemini workflow, source reference, limits, result provenance, and no-acquisition rule | [ADR-005](docs/architecture/005-gemini-clipping.md) and the [Clipping API contract](docs/clipping/GEMINI-DASHBOARD.md#http-contract) |
| Legacy records and compatibility | [Legacy clipping compatibility](docs/clipping/LEGACY-RETIREMENT.md#compatibility-that-remains) and the authenticated source/job APIs |
| Dashboard shell, same-origin authentication, existing controls, and accessibility conventions | [AGENTS.md](AGENTS.md) and [DESIGN.md](DESIGN.md) |
| Shared studio membership, invitations, recovery, and Google sign-in | [Studio access](docs/STUDIO-ACCESS.md) and the account handlers in `internal/app/` |

Business and API documents define data policy. This file describes what the browser shows and how it behaves; it does not redefine API validation or provider lifecycle rules.

## Studio access

- `/` is the public landing page. `/login` and `/signup` contain the account forms. `/studio` is the authenticated workspace.
- Sign-in accepts the existing username and password, with inline validation and a pending state. Successful sign-in opens the studio. Password setup and recovery use a one-time code and return the user to sign-in after success.
- Signup requires an invitation. The form explains that members share work and settings, normalizes new usernames to lowercase, and displays actionable errors. The server consumes an invitation when an account is created.
- When configured, Google sign-in starts only after an explicit action. A new Google account needs an invitation. Returning Google members sign in with their existing Google identity. The form keeps Google unavailable when configuration is absent and explains cancelled or failed authorization.
- Account forms use associated labels, field errors, visible keyboard focus, protected password fields with a reveal control, and duplicate-submit protection. Password values are cleared when the browser restores a cached page after an external provider handoff.

## Clipping workflow

| Operation | Trigger | Pending state | Success state | Failure and recovery | Focus |
|---|---|---|---|---|---|
| Request Gemini analysis from a link | **Analyze video** with a valid YouTube URL, rights attestation, and options | Disable duplicate submission and fields; say the request is being saved. Do not show media import progress or a percentage. | On the server's persisted job response, show the job and refresh saved references/jobs. Clear the link and attestation after acceptance. | Keep the entered URL and options. Show the safe inline error. Do not auto-submit, poll, or retry. An explicit resend carries the same idempotency key and identical body until the request is accepted; block other submissions while its outcome is unresolved. | After acceptance, focus the Analysis heading. On validation failure, focus the first invalid field. |
| Analyze a saved YouTube source | **Analyze with Gemini** on a ready YouTube URL reference or supported legacy YouTube source | Disable that row's action and announce request saving; do not imply a media download. | Display the persisted Gemini job in Analysis. | Keep the saved row and show safe inline action feedback. Never replay an unknown provider attempt; follow the job's `retry_safety` value. | Keep focus in the source row on failure; focus Analysis after acceptance. |
| Read analysis | **View saved analysis** or the current job result state | Show a stable loading message in the result area. | Render the existing results envelope; display legacy artifacts and schema-v3 Gemini analysis by their exact schema. Preserve candidate order, rank, proposed millisecond boundaries, title variant order, evidence, estimates, shortfall, and limitations. | Keep the job visible and offer a manual refresh. Do not replace an error with a guessed result or rescore candidates. | Keep focus on the result disclosure through live updates. |
| Delete a saved source or job | **Delete** action in a source/job row | Open an app-owned modal; name the affected source/results and consequence. Initially focus **Cancel**. Keep the dialog open while deletion is pending. | Remove the deleted row after server acknowledgement and announce the server result. | Keep the dialog or row context and show a safe error. No optimistic deletion or automatic retry. | Restore focus to the trigger if canceled; after deletion, focus the next action or owning list heading. |

## Provider state and recovery

- Configuration is read only from the authenticated same-origin `/api/clipping/config` response. `configured` and `enabled` gate the new form; `verification: unverified` is shown as unverified. The browser does not probe ADC or claim live provider access.
- The URL request atomically saves a rights-attested reference and job through `POST /api/clipping/gemini/jobs`. The request body carries the original trimmed URL or source ID and the exact options; the server remains authoritative for URL validation. `Idempotency-Key` protects an explicit same-body resubmission.
- New URL references show a generic YouTube label only. They do not expose source URLs, filenames, file sizes, local paths, or presumed media duration. No import, download, extraction, or fabricated progress state appears in the flow.
- Job status is authoritative. Gemini jobs do not display a percentage unless a future API supplies meaningful determinate progress. No client timer or automatic retry is used.
- Interpret `retry_safety` as returned: `not_submitted_retryable`, `rate_limited_wait` (show `retry_at` without a timer), `response_received_terminal`, `outcome_unknown_no_replay`, `terminal`, or `none`. An unknown provider outcome is never replayed by the browser.
- After a known terminal outcome, **Analyze again** explicitly creates a new job with the chosen options and a new idempotency key; it does not retry a stage. Explain that a new analysis may incur provider charges. Active and unknown outcomes remain blocked, including canceled jobs whose provider outcome is unknown.
- Legacy saved source/job endpoints and artifact envelopes remain readable. Legacy artifacts keep their established renderer; only the exact `framevault.clipping.analysis.v3` artifact uses the typed Gemini renderer.

## Shared interaction rules

- API requests remain authenticated and same-origin. Existing logout lifecycle invalidation, stale-list response protection, SSE updates, and deleted-record tombstones remain active.
- Clipping content type and suggestion count use native `<select>` controls; the browser or operating system owns their popup geometry and keyboard behavior. Their values remain part of the labeled analysis form.
- While a submission's HTTP outcome is unresolved, keep its body and idempotency key only in memory. An explicit resend uses those exact values even if the visible options have changed; no automatic submission is made. Block other new submissions until that response is recovered because an unacknowledged link cannot yet be associated with a saved source. Known video-to-source associations stay in memory for the current session so the link form cannot bypass a visible active or unknown provider outcome.
- A first HTTP 409 from the creation endpoint is a known rejection. Show its error and permit a later explicit new request; do not submit automatically. A 409 on a resend does not resolve an earlier ambiguous POST, so retain the original body and key.
- Canceling an analysis is an app-owned confirmation and changes the saved local job. It does not assert that Google has stopped work already submitted. Deletion has a separate confirmation.
- Forms use `novalidate`, associated labels, inline errors, preserved non-sensitive values, and duplicate-submit protection. Disabled states do not trigger actions.
- Empty, loading, stale, and error states stay within their owning panel. Status text is visible and announced without moving the primary controls.
- The page follows the existing responsive dashboard shell, visible focus style, keyboard-operable controls, and reduced-motion behavior. Browser-native `alert()`, `confirm()`, and `prompt()` are not product UI.
