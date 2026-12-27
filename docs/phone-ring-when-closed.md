# Calls that ring while JobShout is closed

A browser can ring for a call when no JobShout page is open in it. Each person
turns it on per browser: **Phone > Ring here when JobShout is closed**. Signing
out turns it off there.

    call -> JobShout API -> the browser maker's push service -> notification
    tap  -> JobShout opens, still ringing -> Accept

It rings for 45 seconds instead of 25. Nobody answers: the AI Receptionist takes
over, and the notification becomes "Missed call from ...". The AI can also put
callers through to someone whose JobShout is closed.

Off unless all are set on the API:

| Variable | Value |
| --- | --- |
| `PHONE_WEB_PUSH_ENABLED` | `true` |
| `PHONE_WEB_PUSH_KEY` | `openssl rand -base64 32`, from Vault. A new key means everyone must turn ringing on again |
| `PHONE_WEB_PUSH_CONTACT` | our `https://` address, which the push services require |

The API must be able to reach `fcm.googleapis.com`, `*.push.services.mozilla.com`,
`*.push.apple.com` and `*.notify.windows.com` on 443, and sends to nothing else.
What it sends is the caller's name, encrypted for that browser.

## Limits

- On a computer the browser must still be running, if only in the background.
- It is one notification with a sound, not a phone that keeps ringing. That
  needs the native app.
- iPhone: a web page can only do this once it is on the Home Screen, which
  JobShout is not set up for yet.
