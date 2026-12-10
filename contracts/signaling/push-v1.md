# Push delivery v1

Authenticated `PUT /v1/me/push-token` takes exactly `{"token":"FCM registration token"}`
and returns 204. `DELETE /v1/me/push-token` unregisters the current session (204).
401 means expired/revoked session; 400 invalid input; 503 unavailable. Tokens are
20–4096 visible ASCII bytes. Never log or return them. Each session has one device
address. Account-first locking rechecks registration authority; logout/recovery/
new login deletes the old address transactionally. Expired-session cleanup
cascades its registration. Apply migration 2; never edit the applied baseline.

With FCM configured, an online caller can invite an offline registered callee.
The API retains a bounded pending invite for its original 30-second deadline and
sends a high-priority data-only wakeup: kind, random call_id and UTC deadline,
plus the call-scoped presentation proof below. Do not send caller CIDN/username,
audio, encryption keys or account tokens to FCM. Show a generic Connect incoming
notification until authenticated signaling supplies caller details. A wakeup
grants no authority. The receiving app must restore and validate
its own account/session and attach signaling before accepting. Only that same
session can adopt the pending invite. No session token, audio or key enters push.
Expired/cancelled/replaced calls cannot be accepted. Push delivery and full-screen
presentation depend on Android/Google Play services, notification permissions and
OS settings; Android force-stop disables delivery until the app is opened again.

For a live callee that supports alert receipts, the server first offers the
invite on its authenticated socket. The push fallback becomes due after 500 ms
and is processed by the next expiration sweep if presentation is unconfirmed.
A disconnect during ringing bypasses that wait and reserves the invite for the
same session. Wake workers skip a queued invite once it has ended. If the
provider send is already in flight, the cancellation is queued after that send.
The phone briefly remembers ended call IDs to suppress late incoming hints
after restart. Only authenticated signaling changes verified call state.

`FCM_PROJECT_ID` and an absolute `FCM_CREDENTIALS_FILE` path configure the sender.
Keep the service-account JSON on the VPS, private to the service user. Neither
credential contents nor error responses are logged. Without configuration, online
calling works but offline wakeup is unavailable; release readiness must report it.
The client Firebase configuration is public project metadata, separate from the
server's private service-account file. Configure both during deployment.

## Call-scoped alert receipt

Incoming wakeups additionally contain `alert_token` (43-character random base64url).
The token expires with the original 30-second ringing
window and grants only permission to report alert presentation for this call.
It is not an account session and cannot fetch a profile, accept a call or enable audio.
Never log it, put it in a URL or include it in a caller's snapshot.

After successfully posting the call notification, the native receiver sends an
empty `POST /v1/calls/{call_id}/alerted` to its configured API origin, with
`Authorization: CallReceipt <alert_token>`. No query, Origin, body or redirect is
accepted. HTTPS is required outside direct loopback development. The API rechecks
the original callee session against PostgreSQL before confirming presentation.

- `204`: presentation recorded, or an already confirmed receipt repeated within
  its original window. Call acceptance and audio remain separate.
- `404`: unknown call or invalid receipt; the response does not distinguish them.
- `410`: valid receipt for an expired, ended or revoked call/session.
- `503`: temporary verification/capacity failure; no confirmation is recorded.
- `400` / `405`: malformed transport/request or unsupported method.

Receipts are idempotent. A lost receipt must leave the caller in Calling; it must
not fabricate Ringing. A rejected receipt cancels only an unverified native hint,
never a verified active call. Incoming notifications still expire at the original
deadline. Native receipt work is bounded and never starts Flutter or capture.
Cancellation hints use normal FCM priority; incoming alerts use high priority.
