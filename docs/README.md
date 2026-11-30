# Engineering and operations docs

Start with the [project README](../README.md) and the [local setup guide](../SETUP.md).

## Clipping

- User flow and authenticated HTTP endpoints. [Dashboard and API](clipping/GEMINI-DASHBOARD.md)
- Model, authentication, request limits, and response validation. [Gemini provider](clipping/GEMINI-PROVIDER.md)
- Job intent, retries, cancellation, and recovery. [Execution](clipping/GEMINI-EXECUTION.md)
- SQLite migration, source references, and result caching. [Persistence](clipping/GEMINI-PERSISTENCE.md)
- Deployment identity, backups, canary, and rollback. [Operations](clipping/GEMINI-OPERATIONS.md)
- Outstanding legacy callbacks, media history, and drain checks. [Legacy retirement](clipping/LEGACY-RETIREMENT.md)
- Offline evaluation of saved analyses and human labels. [Evaluation](clipping/EVALUATION.md)

## Other references

- [Studio access, invitations, recovery, and Google sign-in](STUDIO-ACCESS.md)
- [Architecture decisions](architecture/)
- [Dashboard design](../DESIGN.md) and [access and clipping interaction contract](../UX-CONTRACT.md)
- [Versioned generation prompts](prompts/)
- [Modal worker API](../workers/modal/README.md)
- [Manual YouTube upload](youtube-upload-ui.md)
