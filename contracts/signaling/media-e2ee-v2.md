# Endpoint-encrypted relayed voice v2

This replaces the trusted-relay PCMU transport. Accounts and signaling remain v1.
The only supported media subprotocol is `connect.media.e2ee.v2`; `connect.media.v1`
is rejected. There is no plaintext fallback. Deployment requires migration 3 and
coordinated Android/server updates. Nothing in this document establishes a live
deployment, independent security audit or two-phone acoustic acceptance.

## Trust and endpoint identity

The Android endpoints run a standard, mutually authenticated TLS connection
**inside** their authenticated WSS media connections. The relay forwards the
inner TLS stream without terminating it. Outer verified TLS still protects
transport metadata from network intermediaries. This uses the platform TLS
implementation, not custom encryption, key derivation or a new handshake.

Each origin/account has a device-local P-256 signing key in Android Keystore.
The private key is non-exportable through the application API. Its self-signed
SHA-256/ECDSA certificate has a generic subject without a CIDN or username.
Callers are TLS clients; callees are TLS servers requiring a client certificate.
Enable TLS 1.3 where supported and TLS 1.2 with ECDHE-ECDSA/AES-GCM on older
supported Android devices. No RSA key exchange, CBC, TLS 1.0/1.1 or 0-RTT.
A fresh SSLContext per media connection prevents cross-call session resumption;
ephemeral TLS key exchange provides forward secrecy. Media secrets are not
sent to the server or stored in the database.

Trust is SHA-256 of the peer certificate's SubjectPublicKeyInfo, scoped locally
to origin/account/peer CIDN. Validate the self-signature, validity and key type.
On first use, remember the public-key fingerprint only after the protected call
binding below succeeds. Storage failures stop the call before capture. This is
TOFU, **not independently verified identity**: a malicious signaling service can
substitute identities on first contact until users independently compare their
connection. Android 12+ TLS 1.3 clients display 12 numbered emojis from the first
12 bytes of the RFC 9266 `tls-exporter` channel binding (label
`EXPORTER-Channel-Binding`, empty context, 32 output bytes), using the client's
fixed version-1 256-symbol alphabet. These 96 comparison bits are public display
data, not media keys. Both phones compute them locally after the protected call
binding succeeds; the server does not supply, receive or retain them. A fresh
TLS connection (including reconnect) produces a fresh comparison code. Verification
must match the current native call, peer key and code before marking the device
pin verified. Unsupported platforms/TLS 1.2 must not substitute a static code or
claim the call was compared. A separate verified-device flag may persist locally.
A changed known key stops the call; accepting a replacement
requires explicit out-of-band comparison and never automatically redials.
Reinstallation, new phones and account recovery do not recover old device keys.
There is no server key escrow or key-transparency service in this version.

Public-key pins live in a bounded, atomically written and validated JSON file
in private, backup-excluded app storage, not in the server database. Missing or
unreadable state fails closed when device identities already exist; it must never
silently reset a known peer to first-use trust. They are public verification material, not media secrets.
Compromise of an endpoint/OS is outside this protection. A participant can still
record or share audio; E2EE does not certify a human voice or prevent that.

## Connection and framing

Use `GET /v1/calls/{call_id}/media`, header-only Bearer authorization and
`connect.media.e2ee.v2`. Preserve exact live-session/participant checks, verified
HTTPS, no query/Origin/redirect/compression, single attachment and bounded call
lifetime. Tokens and call IDs do not belong in WebSocket query parameters.

The relay sends text `{"type":"ready"}` to each side **only after both media
legs attach**. Then begin inner TLS. An early ClientHello must never be dropped.
Binary messages are ordered chunks of the inner TLS byte stream, from 1 through
18,432 bytes; boundaries do not have to match TLS records. Reject other text,
empty/oversized messages and more than 100 messages or 256 KiB per second per
sender. Each outgoing relay queue holds at most 16 chunks. On overflow or failed
write, close/reconnect rather than discarding encrypted stream bytes. Preserve
two-second writes/auth checks, pings, resource caps and same-session call authority.

Within authenticated inner TLS, each application frame starts with a two-byte
big-endian length (1..2048), then one type byte and the payload. The first frame
has type 0 and this exact ASCII payload, including its final newline:

```text
CONNECT-E2EE/2
<canonical API origin>
<call UUID>
<sender CIDN>
<receiver CIDN>
opus/48000/mono/20/cbr32000
```

The receiver matches its own call, origin, reversed identities and codec exactly.
Do not begin microphone capture/playback or accept audio before mutual TLS and
this protected binding succeed. Subsequent frames have type 1 and exactly 92
bytes of constrained RTP/Opus. Repeated bindings, wrong types/lengths, tampering,
wrong peers or mismatched contexts terminate the media connection. TLS supplies
record authentication, ordering and replay protection; the relay cannot validate
encrypted RTP fields and must not try to decode or log the payload.

Signaling `connected` means relay attachment, not encryption or audible speech.
The client requires native endpoint authentication and accepted incoming audio
before reporting active audio or starting its connected timer.

## Codec and native lifecycle

Opus 1.6.1 is fetched by immutable release URL with SHA-256
`6ffcb593207be92584df15b32466ed64bbec99109f007c82205f0194572411a1`.
The unmodified BSD license is distributed with the APK. PCM is 48 kHz mono,
960 samples/20 ms. Configure VOIP mode, complexity 5, 32 kbit/s CBR and no DTX.
Encoded payload is always 80 bytes, including mute/silence. Constant-size media
reduces speech-dependent size leakage; this is not traffic-analysis resistance.

The inner RTP v2 profile has a 12-byte header, payload type 111, no CSRC,
extensions or padding. Random nonzero SSRC, initial sequence and timestamp;
increment sequence by one and the 48 kHz clock by 960 per frame, including mute.
All of these fields are inside TLS. Native receivers validate size, frame
duration, sequence/timestamp and source. Sixteen jitter slots, three-frame startup
target and bounded Opus PLC remain native. No PCM, encryption keys or plaintext
encoded audio cross Flutter; only ciphertext and public verification information.

Mute changes future native capture encoding without dropping already encrypted
stream bytes. Hangup, revoked sessions, call/service loss and media EOF stop
capture immediately. Preserve explicit local consent, microphone permission and
Android foreground-call service requirements. Reconnection creates fresh inner
TLS and native RTP state; never replay or reuse old encrypted bytes or keys.
The legacy G.711 implementation remains a host-tested reference, not a fallback.

## Metadata and future detection

The server persists account/authentication material, absolute session lifetime,
temporary throttle digests and session-bound push addresses. It has no media
keys, recordings, contact lists, call-history table, transcripts, embeddings or
detector scores. Live call routing is bounded in memory and terminal snapshots
expire after one minute. Push addresses are removed transactionally on revocation;
expired/revoked session rows and throttle entries have bounded periodic cleanup.
Migration 3 stops generating an unused random session device UUID through a
reversible constant default; existing values follow ordinary session cleanup.

FCM gets only kind, random call ID, deadline, short-lived presentation proof when
needed and destination registration token. Show a generic incoming notification;
authenticated signaling provides caller details. FCM and the relay can still see
delivery/connection metadata. TLS 1.2 can expose endpoint public certificates in
the inner handshake. Do not claim anonymity or concealment of all metadata.
Disable Nginx access logging and minimize host/proxy diagnostic retention.

Receiver-side AI detection is deferred. A later bounded native PCM branch may
analyze incoming audio locally alongside playback; it must never block speech,
upload audio/features by default or claim a detector score proves identity.

References: [TLS 1.3](https://www.rfc-editor.org/rfc/rfc8446.html),
[TLS 1.2](https://www.rfc-editor.org/rfc/rfc5246.html),
[Opus RTP](https://www.rfc-editor.org/rfc/rfc7587.html).
