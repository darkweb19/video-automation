# FrameVault Video Automation

FrameVault is a self-hosted dashboard for generating videos, reviewing Gemini clip suggestions for public YouTube videos, and managing saved media. The app is a Go HTTP service with an embedded JavaScript dashboard, SQLite, and FFmpeg.

## Get started

Install Docker with Compose, then run this from the repository root.

```bash
docker compose up -d --build
```

Open <http://localhost:8080>. The [local setup guide](SETUP.md) covers first sign-in, running Go directly, OpenRouter, Modal, Gemini, and YouTube OAuth.

## What you can do

- **Create videos.** Generate a single clip with OpenRouter or a Modal worker. A 30-second project uses OpenRouter to plan five six-second vertical scenes. The selected video provider generates them at 480p, and FFmpeg assembles a silent 1080×1920 video. Provider capabilities and available prices come from the selected provider.
- **Review clipping suggestions.** Submit one public YouTube URL and confirm you have permission to process it. Gemini analyzes the URL directly and saves ranked proposals with hooks, titles, timestamps, and evidence. Clipping defaults to disabled and requires Google Cloud Application Default Credentials. YouTube input is a Preview feature with video-dependent availability. FrameVault caps model-reported source duration at 40 minutes and accepts clip options of 15–180 seconds and 1–10 suggestions. Results are read-only proposals. See the [clipping workflow](docs/clipping/GEMINI-DASHBOARD.md).
- **Manage and upload finished videos.** Browse saved work in History, protect videos in the Vault, or manually send a completed video to a connected YouTube channel. Review the metadata and visibility before submitting. See the [upload guide](docs/youtube-upload-ui.md).

## Data and recovery

Compose mounts `video_automation_data` at `/data`. The volume holds `app.db`, the encryption key `secret.key`, generated media in `videos/` and `projects/`, and any retained legacy clipping media in `clipping/`. Gemini URL references and results are stored in SQLite. The app saves job state before background work and can recover persisted jobs after a restart.

Back up the entire volume while the service is stopped. The database and encryption key must travel together so the app can read saved credentials. Run one service instance per database. See the [backup and restore procedure](docs/clipping/GEMINI-OPERATIONS.md#persistent-state-and-backup).

If you lose the dashboard password, generate a one-time recovery code against the same data volume and enter it under **Forgot password?**. The code expires after 15 minutes.

```bash
docker compose exec --user app video-automation /app/video-automation recovery-code
```

## Code and documentation

- `cmd/video-automation/` starts the app. `internal/app/` contains the HTTP API, provider clients, background processor, and SQLite storage.
- `internal/webui/static/` contains the embedded dashboard. `workers/modal/` contains the Wan and SkyReels video-generation apps.
- `cmd/clipping-gemini-eval/` evaluates saved clipping analyses and human labels offline. See the [evaluation guide](docs/clipping/EVALUATION.md#g5-gemini-offline-evaluation).

See [AGENTS.md](AGENTS.md) for engineering guidance and the [documentation index](docs/README.md) for the architecture and operator references.
