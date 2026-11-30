# Studio access

A FrameVault installation is one shared studio. Invited members can use its shared work, settings, and configured providers. The Vault has its own unlock step. Give invitations only to people you trust with that access.

The landing page is `/`, sign-in is `/login`, account creation is `/signup`, and the authenticated dashboard is `/studio`. Opening the studio while signed out takes you to sign-in.

## Set up or recover the owner password

Set a password for the owner username `sujanshrestha` after a fresh installation. An upgrade retires the historical default password if it was still in use. An existing password that was already changed continues to work. On a fresh install or when the old default was still in use, generate a one-time setup code against the same data volume as the server:

```bash
docker compose exec --user app video-automation /app/video-automation recovery-code
```

Open **Sign in**, select **Set up or reset password**, and enter `sujanshrestha`, the code, and a new password. The code expires after 15 minutes and works once. Generating another invalidates the earlier code. For a native server started with `DATA_DIR=./data`, use:

```bash
DATA_DIR=./data go run ./cmd/video-automation recovery-code
```

Use the actual server `DATA_DIR` if it differs. To reset another existing password account, append its exact username to either command. Google-only accounts recover access through their Google Account.

## Invite a member

Generate an invitation from the running Compose service:

```bash
docker compose exec --user app video-automation /app/video-automation invite-code
```

For a native installation, run `DATA_DIR=./data go run ./cmd/video-automation invite-code`, using the server's actual `DATA_DIR`. Each invitation expires after 24 hours and creates one account. Generating another code creates another invitation. Share codes privately.

The recipient selects **Create an account**, enters the invitation, and chooses a username and password, or continues with Google if enabled. New usernames are normalized to lowercase. Existing usernames retain their original case when signing in. The first sign-in with a Google account requires an invitation. Returning Google members use **Sign in** with their linked account.

## Enable Google sign-in

Google sign-in is optional. Username and password access remains available.

1. In Google Cloud Console, configure the OAuth consent screen and create an OAuth client of type **Web application**. While the consent screen is in Testing, add the Google accounts that will sign in as test users.
2. Set `AUTH_BASE_URL` to the exact origin users open, without a path, query, or fragment. For example, use `https://studio.example.com` or `http://localhost:8080` for local development. HTTPS is required except for loopback development.
3. Register the exact redirect URI `<AUTH_BASE_URL>/api/auth/google/callback` with the OAuth client. For the examples above these are `https://studio.example.com/api/auth/google/callback` and `http://localhost:8080/api/auth/google/callback` respectively.
4. Set `GOOGLE_CLIENT_ID` and `GOOGLE_CLIENT_SECRET` in the server environment and restart FrameVault. With Compose, supply the variables through the shell or an untracked `.env` file. Keep the client secret private.
5. Open FrameVault at the configured origin. If HTTPS terminates at a reverse proxy, preserve the public `Host` and configure the trusted proxy to replace any client-supplied `X-Forwarded-Proto` value with `https`.

Account sign-in requests the `openid`, `email`, and `profile` scopes and requires a verified Google email. A Google identity creates a separate invited studio account. Returning sign-ins match that account by verified Google identity. The Google sign-in configuration is separate from the YouTube connection in **Settings → Publishing → YouTube**. That connection has its own `/api/youtube/oauth/callback` and requests the `youtube.upload` and `youtube.readonly` scopes for manual uploads. See the [YouTube upload guide](youtube-upload-ui.md).

Gemini clipping uses its own Google Cloud Application Default Credentials. See [Gemini operations](clipping/GEMINI-OPERATIONS.md).
