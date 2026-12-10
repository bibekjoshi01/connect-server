# Update the existing VPS

Existing manual PostgreSQL, systemd service/socket and HTTPS Nginx setup is assumed.
Build from the current local checkout. This VPS uses the Linux amd64 archive.
The archive contains binaries, public notices and `.env.example`; Nginx/systemd
files are managed on the VPS. Never upload the local `.env` or private keys.

## Prerequisites

- Nginx, systemd service/socket files and `/var/www/projects/connect-server` are already set up on the VPS.
- `/var/www/projects/connect-server/.env` exists on the VPS.
- The `connect` system user and group exist.

## 1. Build and upload from your Mac

From `connect-server`:

```bash
make release
ssh finora@200.234.39.3 'mkdir -p ~/connect-deploy'
scp .build/connect-server-linux-amd64.tar.gz finora@200.234.39.3:connect-deploy/
ssh finora@200.234.39.3
```

## 2. Replace binaries, migrate and start (VPS)

Migration **2** adds private push registrations. Migration **3** sets a fixed default
for the unused session device-ID field, preserving existing data. Back up PostgreSQL
before updating. `up` preserves accounts, CIDNs and sessions; never reset the database.

Keep the existing `.env`, certificates, database and service files. Stop the service,
keep a copy of the previous API binary, then extract only `bin/` and `licenses/`:

```bash
sudo systemctl stop connect-server.socket connect-server.service
sudo cp -p /var/www/projects/connect-server/bin/connect-api /var/www/projects/connect-server/bin/connect-api.previous
sudo tar --no-same-owner \
  -xzf "$HOME/connect-deploy/connect-server-linux-amd64.tar.gz" \
  -C /var/www/projects \
  --wildcards \
  'connect-server/bin/*' \
  'connect-server/licenses/*'
```

Apply migrations as the `connect` user, start the service and check readiness:

```bash
sudo systemd-run --wait --pipe --collect --unit=connect-server-migrate \
  -p User=connect -p Group=connect \
  -p WorkingDirectory=/var/www/projects/connect-server \
  -p EnvironmentFile=/var/www/projects/connect-server/.env \
  /var/www/projects/connect-server/bin/connect-migrate up
sudo systemctl start connect-server.socket connect-server.service
sudo systemctl status connect-server.service --no-pager -l
sudo curl --fail --unix-socket /run/connect-server/api.sock http://localhost/readyz
```

> If the migration fails, do **not** start the service. Fix the error and run it again.

Configure Firebase below, then restart the service once more.

## 3. Enable WebSocket forwarding in Nginx

Edit `/etc/nginx/conf.d/connect-server.conf`. Replace the old signaling WebSocket location with this location inside the existing
HTTPS `server` block for `connect.bibekjoshi01.com.np`, next to the REST location.
Keep the existing REST and TLS configuration:

```nginx
location ~ ^/v1/(signaling|calls/[0-9a-f-]+/media)$ {
    proxy_pass http://unix:/run/connect-server/api.sock;
    proxy_http_version 1.1;
    proxy_set_header Host $host;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection "upgrade";
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header X-Forwarded-For "";
    proxy_set_header Forwarded "";
    proxy_buffering off;
    access_log off;
    proxy_read_timeout 60s;
    proxy_send_timeout 60s;
}
```

Validate and reload on the VPS:

```bash
sudo nginx -t && sudo systemctl reload nginx
curl --max-time 10 -i https://connect.bibekjoshi01.com.np/v1/signaling
```

The unauthenticated request should return JSON `401` with `{"error":"unauthorized"}`.
This proves routing/auth are reachable, not that a WebSocket upgrade or a full call
works. If needed, inspect `sudo journalctl -u connect-server.service -n 30 --no-pager`.

## 4. Configure Firebase incoming calls

Use one Firebase project for the Android app and server. In Firebase Console,
register Android package `dev.connect.connect_mobile`, download `google-services.json`
and put it at **connect-client/app/android/app/google-services.json** on your Mac.
It is ignored by Git. Enable the **Firebase Cloud Messaging API (HTTP v1)**.

Create a dedicated service account in that project and grant **Firebase Cloud
Messaging API Admin** (`roles/firebasecloudmessaging.admin`); it only needs to send
messages. Download a service-account JSON key and upload it privately to the VPS:

```bash
# On your Mac; replace the private source path.
scp /path/to/private/service-account.json finora@200.234.39.3:connect-deploy/service-account.json
```

On the VPS:

```bash
sudo install -d -o root -g connect -m 0750 /var/www/projects/connect-server/secrets
sudo install -o root -g connect -m 0640 "$HOME/connect-deploy/service-account.json" /var/www/projects/connect-server/secrets/firebase-admin.json
rm "$HOME/connect-deploy/service-account.json"
sudoedit /var/www/projects/connect-server/.env
```

Add the actual Firebase **project ID**, not its display name:

```dotenv
FCM_PROJECT_ID=your-firebase-project-id
FCM_CREDENTIALS_FILE=/var/www/projects/connect-server/secrets/firebase-admin.json
```

Keep this key on the server only. It must never enter the APK, Git or a release
archive. Retain your private local backup securely and rotate/revoke keys through
Google IAM. The systemd service needs outbound HTTPS to Google OAuth and FCM;
no public Firebase listener or inbound port is needed.

```bash
sudo systemctl restart connect-server.service
sudo journalctl -u connect-server.service -n 20 --no-pager
sudo curl --fail --unix-socket /run/connect-server/api.sock http://localhost/readyz
sudo curl --fail --unix-socket /run/connect-server/api.sock http://localhost/metrics
```

Bad/missing credentials fail startup when either FCM setting is supplied. With both
blank the API runs with an explicit warning, and background call delivery is unavailable.
`connect_push_failures_total` should stay flat when testing; FCM acceptance does not
prove delivery to a phone. Android apps synchronize their push registration after
login and when the token changes; build/install updates on both phones with the same project.

For a background call failure, capture these counters before and after one call:

```bash
sudo curl -s --unix-socket /run/connect-server/api.sock http://localhost/metrics | sed -n '/^connect_push_/p'
```

`configured=1` confirms the sender is enabled. Increasing `lookup_missing` means
the recipient lacks a live session-bound registration. `incoming_queued` and
`dispatch` show whether an invite reached the worker. Result labels identify
expired registrations, project mismatch, permission/credential rejection, quota
or provider/network failure. `accepted` is Firebase acceptance; `receipt_accepted`
is the phone confirming its notification presentation. Neither guarantees audible
sound if the phone is silenced. If all counters stay unchanged, check that both
phones use this backend and that the updated binary is running.

The new `POST /v1/calls/{id}/alerted` endpoint uses the existing REST proxy location,
not the WebSocket location. Deploy the backend before the updated phones; old
servers cannot confirm Ringing. No new public ports or Firebase keys in the APK.

## 5. Two-phone acceptance

Build/install the updated app (see client README). Use separate accounts and grant
microphone and call notification permissions. Test both directions on Wi-Fi and
mobile data: ring, answer, reject, caller cancel, remote/local hangup, mute, speaker,
Bluetooth if available, lock screen during audio, and reopen during an ongoing call.
Then background the receiving app and test notification Answer/Reject. Swipe it
from recents and repeat. Android **Force stop** blocks FCM until the user opens the
app again; manufacturer battery restrictions and notification/full-screen settings
also affect delivery. Neither the app nor FCM can bypass these OS rules.

Run one API process: presence/call state is in memory and restart ends calls.
The WebSocket relay forwards endpoint TLS ciphertext. Media keys stay on the phones. Verify peer fingerprints independently, especially
on first contact or after device/key changes. Packet/host tests do not establish acoustic or hardware acceptance.

## Troubleshooting

```bash
# Service status and recent logs
sudo systemctl status connect-server.socket connect-server.service
sudo journalctl -u connect-server.service -n 100 --no-pager

# Migration logs
sudo journalctl -u connect-server-migrate -n 100 --no-pager
```

References: [FCM HTTP v1](https://firebase.google.com/docs/cloud-messaging/send/v1-api),
[service account authorization](https://firebase.google.com/docs/cloud-messaging/auth-server),
[Android Telecom](https://developer.android.com/develop/connectivity/telecom/voip-app/telecom).

## Private calling v2 rollout

Deploy only after reviewing the coordinated media-v2 client/server changes.
Take the normal private database backup, apply migration 3 explicitly with the
migration CLI, restart the API, then upgrade both phones. Migration 3 changes
only the default for an unused session field; it does not delete existing data.
It is required for new session inserts. Readiness fails on the old schema.
The new server rejects `connect.media.v1`; mixed calling versions fail closed.
There is no plaintext fallback. The existing media WebSocket route is retained.

At the HTTPS **server** level, set `access_log off;` for REST, receipt and media
routes, not only the WebSocket location above. Avoid request-body, Authorization,
raw path/call-ID or TLS payload logging at every proxy/host layer. Restrict and
bound critical diagnostic log retention. These reference instructions do not
change a deployed VPS automatically. Keep only aggregate operational metrics
with fixed labels. Do not add call-history or media storage.

The relay cannot passively decrypt endpoint audio. Initial identity uses local
TOFU pins until users compare fingerprints through another trusted channel; a
malicious service can substitute keys on unverified first contact. Known key
changes stop capture/calling pending explicit comparison. Reinstallation, another
phone and recovery may create a new key; no server key escrow exists.

After deployment, test two updated physical phones in both directions: first
use/verification, changed-device key refusal, ring/answer/reject/cancel/hangup,
mute and routes, locked/background calls, revocation, network recovery and
blocked/degraded networks. Also test that an old media client fails clearly.
An APK build, loopback TLS, synthetic interop and one-phone JNI self-test do not
establish those acoustic/delivery results. No public-distribution readiness or
independent security audit is implied by automated test success.


## UDP and coturn

Use the production coturn template in `infra/coturn/turnserver.production.conf.example`.
Choose a relay host and domain, and allow UDP 3478 and the configured UDP relay
range through the firewall. If coturn is behind NAT, set its public/private
`external-ip` mapping. Use the same private TURN REST secret in coturn and
`CALL_TURN_SECRET` for the API, and set `CALL_TURN_SERVER` to the public
`host:port`. Keep credentials in deployment files accessible only to their
services. The API issues random, expiring TURN usernames only after verifying
call participation. The WebSocket remains the fallback when UDP is unavailable.
The original coturn file is for local tests.

The optional `POST /v1/call-quality` endpoint accepts credential-free,
coarse measurements. Keep access logging off for this endpoint. Its metrics
contain fixed buckets only, grouped by connection type and transport.
