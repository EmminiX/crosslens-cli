# Sample service

An invented web service. It exists only as an audit test target and does nothing useful.

## What it does

- Accounts sign in with a password and receive a bearer token.
- Accounts can list, create and export their records.
- A background worker settles payments for finished jobs.
- Inbound events arrive on a signed webhook.

## Behaviour

- Sessions expire after 30 minutes of inactivity.
- Passwords are stored as salted hashes, never in plain text.
- Every response carries a request id.

## Layout

- `service/` holds the web application.
- `validation/` holds the request schemas.
- `worker/` holds the payment worker.
- `docs/` holds the API and operations notes.
