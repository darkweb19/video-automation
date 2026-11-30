# Local setup

Clone the repository and run the commands below from its root.

```bash
git clone https://github.com/darkweb19/video-automation.git
cd video-automation
```

## Start with Docker Compose

Install Docker with the Compose plugin. Start the app and check that it responds.

```bash
docker compose up -d --build
curl -fsS http://localhost:8080/health
```

Open <http://localhost:8080> for the landing page. On a fresh data volume, generate a one-time setup code:

```bash
docker compose exec --user app video-automation /app/video-automation recovery-code
```

Select **Sign in → Set up or reset password**, enter the owner username `sujanshrestha` and the code, then choose a password. The code expires after 15 minutes. On upgrade, a previously changed password remains valid. If the historical default password was still in use, set a new one using the same procedure. You can explore the dashboard without any provider accounts. See [studio access](docs/STUDIO-ACCESS.md) for member invitations and recovery.

Compose binds to `127.0.0.1:8080`. If that port is taken, run `APP_PORT=8081 docker compose up -d` and use port 8081 in the browser and health check. Run `docker compose logs -f video-automation` if the service fails to start. `docker compose down` stops the app and keeps its data in the `video_automation_data` volume.

Compose reads optional settings from `.env`. Copy [`.env.example`](.env.example) if you want to keep your local overrides there.

## Run the Go service directly

For native development, install Go 1.24 or newer. Install FFmpeg with `libx264` and put `ffmpeg` and `ffprobe` on your `PATH` for media work and tests. Stop the Compose service first if it is using port 8080.

```bash
DATA_DIR=./data go run ./cmd/video-automation
```

Use the same browser address and first-run sign-in as above. For the one-time setup or recovery code, run a second command using the same data directory as the server:

```bash
DATA_DIR=./data go run ./cmd/video-automation recovery-code
```

The native service listens on port 8080 on all interfaces. `APP_PORT` changes the Compose host port only. The Go process reads its settings from the environment, so export any overrides in your shell before starting it.

## Invite members and enable Google sign-in (optional)

All accounts share one studio. Generate a single-use invitation for each person you trust with its work and settings:

```bash
docker compose exec --user app video-automation /app/video-automation invite-code
```

Each code expires after 24 hours. Google sign-in additionally requires `AUTH_BASE_URL`, `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET`, and the exact `/api/auth/google/callback` URI in a Google Web application OAuth client. For native commands, the full callback URL, reverse-proxy setup, and recovery details, see [studio access](docs/STUDIO-ACCESS.md).

## Configure OpenRouter

In **Settings → Generation → OpenRouter API key**, enter your key and select **Test and save key**. Select **OpenRouter** under **Video generation** if you want it to generate video. Projects use OpenRouter for story planning even when Modal generates the scenes. Planning uses a paid Haiku model, so the OpenRouter account needs credits for that workflow.

## Configure Modal for video generation

Use an existing Wan or SkyReels endpoint if you have one. Otherwise, install the Modal CLI in a Python 3.11 or newer virtual environment and sign in. Run these commands from the repository root.

```bash
python3 -m venv .venv
source .venv/bin/activate
python -m pip install modal
modal setup
```

In your Modal workspace and environment, create a secret named `video-api-secret` with a `MODAL_VIDEO_API_KEY` entry and a long random value. Deploy the worker you want to use.

```bash
modal deploy workers/modal/video.py       # Wan 2.2 Lightning
# Or use SkyReels V2
modal deploy workers/modal/skyreels.py
```

1. In **Settings → Generation → Video generation**, select **Modal**. Under **Modal accounts**, add the deployed web endpoint with `/api/v1` appended and enter the value of `MODAL_VIDEO_API_KEY`.
2. Give Modal a public HTTPS address for callbacks. For local development, use an HTTPS tunnel or reverse proxy forwarding to your local app port. Set `VIDEO_CALLBACK_BASE_URL` to the HTTPS origin alone, such as `https://video-dev.example.com`. The app supplies the callback path and the per-job bearer token. If the proxy has its own login, let `POST /api/video-callbacks/{job_id}` reach the app so it can authenticate the worker.
3. Restart the local Go process with the variable exported, or run `docker compose up -d` after setting it in `.env`. Confirm `/health` responds through the HTTPS address, then use **Test video provider**. The provider test checks the model endpoint. A video generation job exercises the callback and can incur Modal charges.

When upgrading an existing installation across a callback contract change, deploy the compatible worker before the matching Go app. See the [Modal worker API](workers/modal/README.md) for details.

## Enable Gemini clipping (optional)

Clipping can be developed and tested offline with Gemini disabled, which is the default. To try a real analysis locally, use the native Go setup with Google Cloud CLI installed. Use a Google Cloud project with billing and the Vertex AI API enabled, an account with prediction permission, and a location that supports the app's pinned model and YouTube input.

```bash
export CLIPPING_GEMINI_PROJECT_ID=your-google-cloud-project
export CLIPPING_GEMINI_LOCATION=global
export CLIPPING_GEMINI_ENABLED=true
gcloud auth application-default login
gcloud auth application-default set-quota-project "$CLIPPING_GEMINI_PROJECT_ID"
DATA_DIR=./data go run ./cmd/video-automation
```

The quota project requires `serviceusage.services.use`. Supported location values are `global`, `us`, and `eu`. Gemini uses the host's Application Default Credentials when you run Go directly. Compose passes the three routing settings, but the stock Compose file does not mount local ADC. For a deployed container, use an attached runtime identity. See [Gemini operations](docs/clipping/GEMINI-OPERATIONS.md) and [Google's local ADC setup](https://docs.cloud.google.com/docs/authentication/set-up-adc-local-dev-environment).

The Clipping screen shows whether routing is configured. Provider access and a particular video's availability are checked only when an analysis runs. Use a public YouTube video you have permission to process. Analysis can incur Google Cloud charges.

## Connect a YouTube channel (optional)

For manual uploads of finished videos, enable the YouTube Data API v3 in Google Cloud and create a **Web application** OAuth client. This connection is separate from Google account sign-in and its `openid`, `email`, and `profile` scopes. Add your account as a test user while the consent screen is in Testing.

1. Open **Settings → Publishing → YouTube** and enter the OAuth client ID, client secret, and the app origin. For local testing, use `http://localhost:8080` or the actual local Compose port.
2. Save and copy the exact **OAuth redirect URI** from the dashboard into the Google client's authorized redirect URIs.
3. Select **Connect YouTube channel** and approve the requested `youtube.upload` and `youtube.readonly` scopes. Reconnect when the test authorization expires.

## Run offline checks

Use Go 1.24 or newer, Node.js 22 or newer, and Python 3 for these checks. The callback check uses only the Python standard library.

```bash
go test ./...
node --check internal/webui/static/app.js
node --check internal/webui/static/account.js
node --check internal/webui/static/clipping.js
node --test tests/*.test.cjs
python3 -B workers/modal/callback_delivery_test.py
git diff --check
```
