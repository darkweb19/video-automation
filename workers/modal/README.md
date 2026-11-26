# Modal video workers

FrameVault has two separately deployed Modal video-generation apps. For deployment commands and dashboard configuration, see [local setup](../../SETUP.md#configure-modal-for-video-generation).

| Worker | Source | Modal app | Volumes |
| --- | --- | --- | --- |
| Wan 2.2 Lightning | `video.py` | `video-generation` | `wan22-model-cache`, `video-generation-jobs` |
| SkyReels V2 T2V 14B | `skyreels.py` | `skyreels-v2-video-generation` | `skyreels-v2-model-cache`, `skyreels-v2-video-generation-jobs` |

Both worker apps read `MODAL_VIDEO_API_KEY` from the `video-api-secret` Modal secret. SkyReels adapts `skyreel-model.py` from the [upstream project at commit `a7676dc`](https://github.com/darkweb19/skyreel-modal/blob/a7676dc46a7f4084552cdbe80bc93de6c02a9add/skyreel-model.py).

## API

Configure the dashboard with the worker's HTTPS URL ending in `/api/v1`. The worker expects `Authorization: Bearer <MODAL_VIDEO_API_KEY>` on these routes, relative to that base.

- `GET /videos/models` returns the worker's current capabilities.
- `POST /videos` submits a job.
- `GET /videos/{id}` returns status.
- `GET /videos/{id}/content?index=0` streams the completed video and supports byte ranges.

Both workers support the project's six-second 480p vertical scene format. Modal bills infrastructure on the linked account. The model endpoints omit pricing SKUs, so pre-generation price estimates are unavailable.

## Callbacks

New submissions include `job_id`, `callback_url`, and `callback_token`. The worker returns `202` with the same job ID. It reuses the reservation for an identical submission and rejects changed requests for that ID. This lets the Go watchdog recover a dropped response without starting a second generation.

The worker sends `processing` at sequence 1 and a durable `completed` or `failed` result at sequence 2 to `POST /api/video-callbacks/{job_id}`. Each callback has the job's bearer token. Workers persist the result before terminal delivery, refuse redirects, and retry delivery through the durable supervisor. Keep the token out of public status fields and logs.

Older submissions with a callback URL and token but no job ID use the terminal-only `/api/provider-callbacks/modal` callback with `X-Modal-Callback-Token`. Submissions without callbacks can still poll status. Deploy workers that support both callback shapes before upgrading the matching Go receiver.

## Offline tests

The first command uses the Python standard library. The SkyReels ASGI tests also need `modal`, `fastapi`, and `httpx` installed in the active Python environment.

```bash
python3 -B workers/modal/callback_delivery_test.py
python3 -B -m unittest discover -s workers/modal -p 'test_skyreels.py'
```
