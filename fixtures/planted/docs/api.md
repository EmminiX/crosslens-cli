# API notes

All requests carry an `Authorization: Bearer <token>` header. There are no cookies.

| Method | Path | Purpose |
|---|---|---|
| POST | /login | Exchange a username and password for a token |
| POST | /password/reset | Ask for a reset token to be mailed |
| GET | /objects | List the caller's records |
| GET | /objects/summary | Count the caller's records |
| GET | /objects/<id>/export | Export one record |
| POST | /items | Create an item |
| GET | /go | Redirect to a local page |
| GET | /reports/daily | Totals for the day |
| POST | /webhooks/inbound | Receive a signed event |
