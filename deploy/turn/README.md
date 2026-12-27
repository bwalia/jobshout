# TURN server for the internet phone

Lets two people in JobShout hear each other when their networks do not let their
browsers connect directly. It is free software (coturn) on a server of ours, and
it cannot ring a mobile or landline number: that needs a paid SIP trunk.

    Ben's browser  <------ direct, whenever that works ------>  Asha's browser
                   <------ otherwise through this server ----->
    who calls whom: the JobShout API, as before

The sound is encrypted from browser to browser. The TURN server passes it on and
cannot listen. During a call the page says **Direct** or **Relay**.

It is not part of the JobShout chart and nothing here deploys itself.

## Where it may run

**On a machine of its own, not on a k3s node.** The nodes talk to each other
over VXLAN (UDP 8472) on their public addresses, which has no password and
trusts the sender's address. A relay on a node sends from such an address, and
must be allowed to send to its own, as two callers who both need it meet there.
Anyone in a call, a customer with a link included, could then send into the
cluster's network.

A small virtual machine is enough: a public IPv4 address, 1 CPU, 1 GB. A call
that needs the relay is about 100 kbit/s in and as much out (an estimate; measure
it). With an address of its own it can also take port 443, which gets through
offices that block everything else (see Limits).

| Open to the internet | For |
| --- | --- |
| 3478 UDP and TCP | TURN |
| 5349 TCP | TURN over TLS, with a certificate |
| 61000-61999 UDP | the sound |

Nothing needs opening on an office router.

## Settings

On the TURN machine, `.env` next to `docker-compose.yml`, readable by root only:

| Variable | Value |
| --- | --- |
| `PHONE_TURN_SECRET` | `openssl rand -hex 32`, the same as the API's |
| `REALM` | its name, such as `turn.jobshout.co.uk`. The DNS record must point straight at it, not at an edge |
| `LISTEN_IP` | the machine's address |
| `EXTERNAL_IP` | its public address, only if `LISTEN_IP` is a private one |
| `DENY` | the public addresses of all our other servers, separated by spaces |
| `TLS_DIR` | optional: a folder with `fullchain.pem` and `privkey.pem` that user 65534 can read |

On the JobShout API, all off unless set:

| Variable | Value |
| --- | --- |
| `PHONE_RECONNECT_ENABLED` | `true`: a call waits 30 seconds for someone changing networks |
| `PHONE_TURN_ENABLED` | `true` |
| `PHONE_TURN_URLS` | `turn:NAME:3478?transport=udp,turn:NAME:3478?transport=tcp,turns:NAME:5349?transport=tcp` |
| `PHONE_TURN_SECRET` | from Vault, never in values files |
| `PHONE_TURN_RELAY_GUESTS` | `true`: calls with customers only use the relay, so neither side can learn the other's address |

If TURN is switched on with a setting missing, the API logs an error and calls
carry on without it.

## Who can use it

The API makes a login for each side once a call is accepted. It works for four
hours. The server never sends to private addresses or to those in `DENY`, only
over UDP, and each login can hold 12 places.

## Test it

Needs Docker Desktop, Go, Node and ffmpeg. Two browsers in containers, on
networks that cannot reach each other, with this folder's config:

    test/run.sh up
    test/run.sh test      # about 30 seconds; DEBUG=1 shows the signalling
    test/run.sh down

## Limits

- Offices that only let port 443 out still cannot connect until TURN over TLS
  listens there.
- Each browser holds up to three ports for the whole call, even a direct one:
  900 places are roughly 150 calls at once.
- After a change of network the sound is gone for some 5 to 8 seconds.
- An API restart still ends every call.
- It rings only while JobShout is open.
