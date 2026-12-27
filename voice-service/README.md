# voice-service

The ears and mouth of the AI Receptionist. Asterisk sends it a call's audio;
it turns speech into text, asks the JobShout API what to say, and says it.

    caller -> Asterisk -> voice-service -> JobShout API -> self-hosted model
                              |-> whisper-server (speech to text)
                              |-> Pocket TTS (text to speech, in process)

It knows nothing about the business. The API (`server/internal/receptionist`)
picks the business from the dialled number, decides every word, and gives each
call a token that works for that call only. No audio is stored, and nothing is
sent to an outside service.

## How a call behaves

- The caller speaks: we stop talking within about a quarter of a second.
- They pause: transcribing and thinking start straight away, but the answer is
  only spoken once they have been quiet for 0.9 s (1.1 s while they read out a
  number or a message). If they carry on, the early answer is thrown away.
- They press 0: they are put through, or a message is taken. The model is not
  involved.
- Anything breaks (this service, the API, speech, too many calls): Asterisk
  plays `receptionist/unavailable`. It asks `/outcome/<channel>` after every
  call, and no answer counts as a failure.

## Try it on your own machine

Needs Docker, Go, Ollama with `llama3.2:3b`, `whisper-server` (whisper.cpp) and
Python 3.12. Nothing here reaches a real phone line.

    uv venv -p 3.12 .venv && uv pip install -r requirements.txt
    curl -L -o .run/ggml-small.en.bin https://huggingface.co/ggerganov/whisper.cpp/resolve/main/ggml-small.en.bin
    local/run.sh up        # database, Asterisk, API, speech, this service
    local/run.sh web       # a second API for the dashboard, on port 28282
    local/run.sh seed      # test businesses: dial 100, 101 and 102 (the Workstation shop's FAQs)
    local/run.sh call 100 steps.json out
    local/run.sh down -v   # stop and delete the test data

The first start downloads the voices. After that set `HF_HUB_OFFLINE=1`.

`call` runs `local/caller/call.py`, a small SIP phone that follows a script
(see the top of that file) and times what it hears at its own end. Put its
mu-law clips and scripts in `.run/clips`; results and both sides of the test
call land in `.run/out`. Docker on a Mac does not pass phone audio (UDP) to the
host, so a desktop softphone needs a Linux machine or a VM with its own address.

To speak to it yourself, use **Start talking** on the agent's Workspace tab: the
browser's microphone goes through the API (`receptionist-voice/talk`) to this
service. It needs https or localhost, takes one of the `VOICE_MAX_CALLS` lines
and is recorded in the history like any call. Transfers are named, not dialled.

## Settings

See `app/config.py`. Required: `RECEPTIONIST_VOICE_SECRET` (32+ characters, the
same as the API's) and `VOICE_PASSWORD` (what Asterisk logs in with).

The API reads `RECEPTIONIST_ENABLED` (off unless `true`),
`RECEPTIONIST_VOICE_SECRET`, `RECEPTIONIST_MODEL`, `RECEPTIONIST_REPLY_TIMEOUT`,
and `RECEPTIONIST_ORGS`: the ids of the workspaces it is switched on for,
separated by commas. Everywhere else the agent is not created, listed or
mentioned, its API answers 404 and its numbers are not answered. Empty means
nowhere, and `*` on its own means every workspace. A change needs an API restart.
`run.sh seed` sets it for the test workspace.

Talking from the browser also needs `RECEPTIONIST_VOICE_URL` and
`RECEPTIONIST_VOICE_PASSWORD` (this service's `VOICE_PASSWORD`) on the API, and
`RECEPTIONIST_VOICE_USER` if it is not `asterisk`. Without them the button is hidden.

## On a server

`Dockerfile` puts this service, whisper-server and every model in one image, and
the chart's `voice` block runs it (`deploy/helm/jobshout/templates/voice.yaml`).
It has no phone line: people talk to it with **Start talking**. The secret
`jobshout-receptionist` must be synced first, or the pod cannot start and the
whole deploy fails. It needs amd64 with AVX2; `voice.nodes` says where it may run.

## Setting up a business

All under `/api/v1/receptionist/businesses`, for people who may edit agents.

| Path | What |
| --- | --- |
| `POST /`, `PUT /{business}` | name, `greeting`, `hours`, `special_days` (bank holidays), `emergency_info`, voice; `enabled` starts answering |
| `/{business}/numbers` | the numbers callers dial |
| `/{business}/entries` | what callers may be told: `kind` is `fact`, `faq` or `service` (with `price_pence`, `price_kind`, `plus_vat`, `offered`) |
| `/{business}/transfers` | who callers can be put through to, and whether outside opening hours |
| `GET /{business}/setup` | what is missing, and every statement the receptionist will use |

Entries are drafts until saved with `"approved": true`, and any later change
without it makes them drafts again. Drafts are never used.

`/{business}/quotes` holds quote calculators: a starting price plus counted
extras, add-ons and percentage discounts. The caller is asked for each part and
the API does the sum, never the model. Like entries, only approved ones are used.

A caller whose number is on a lead with a name is greeted by first name. Turn it
off with `greet_by_name` on the business.

The receptionist does not guess. Each sentence from the model is compared with
the approved entries before it is spoken; times and prices must come from a
single entry. Emergencies never go to the model: callers hear
`emergency_info`, or an approved entry about emergencies, word for word.
Anything else gets "I don't have that information" and the offer of a message.
The comparison is of words, not meaning, so write entries in the words callers
use, and expect it to refuse a right answer now and then.

## After a call

About 20 seconds after a call ends the API writes its record: an outcome, a
short summary and, if the caller left a message, a lead. The summary is put
together from what happened, not written by a model, so it cannot invent
anything and uses no GPU time. A caller who only asked a question is in the
history but is not made a lead.

| Path (under `/{business}`) | What |
| --- | --- |
| `GET /calls` | history; `?outcome=`, `?limit=`, `?before=<started_at>` for the next page |
| `GET`, `DELETE /calls/{id}` | transcript, messages, and what was passed on |
| `GET /leads`, `GET`, `PUT /leads/{id}` | callers who left details; `PUT` changes name, email, `status` (`new`, `done`) |
| `DELETE /leads/{id}` | forget a person: the lead and all their calls |
| `POST /leads/{id}/crm` | send to the CRM now (again, if it failed) |
| `GET /crm` | is the CRM ready? Reads only |
| `GET /receptionist/alert-channels` | the workspace's Slack and Teams channels |

All of this is on the agent's Workspace tab
(`web/nextjs/components/receptionist/`): calls, leads, services and FAQs, setup
and notifications. Drafts and approved entries are separate lists, and
"Everything callers can be told" is the server's own list, not the page's.
Hours, the greeting and emergency instructions have no draft: they are live
when saved.

**CRM.** Set the business's `crm_website` to the name of one of the workspace's
OpsAPI integrations. Empty means no CRM; one is never guessed. The API key needs
`crm` (read, create, update) and `crm_leads` (read, create, update and
**manage**). Without `manage` OpsAPI hides leads given to other people, a search
cannot rule out a duplicate, and nothing is added. A caller with an open lead
gets a note on it; their name, stage, owner and existing notes are not touched.
The message is sent, never the transcript. A failed send is tried 8 times over
about 22 hours, then marked failed.

**Alerts.** `alerts` on the business: `channels` (ids), `on` (`message`,
`urgent`, `transferred`, `unanswered`, `failed`; the first two by default) and
`details`. Without `details` an alert has no personal data in it.

**Deletion.** Every hour, and when the API starts, whether or not the
receptionist is switched on: transcripts after 30 days, then the call, its
messages and a lead with no calls left after 90. A business can choose less
(`transcript_days`, `call_days`), not more. The month's call and minute totals are
kept. Copies in the CRM, in Slack or Teams and in database backups are not
ours to delete. Langfuse gets timings for these calls but not the words.

## Tests

    .venv/bin/python -m pytest            # with pytest, pytest-asyncio
    cd ../server && go test ./internal/receptionist
    PLATFORM_TEST_DATABASE_URL=postgres://... go test ./internal/receptionist
    RECEPTIONIST_CRM_URL=... RECEPTIONIST_CRM_NAMESPACE=... RECEPTIONIST_CRM_KEY=... \
      go test ./internal/receptionist -run LiveCRM -v   # writes leads: a test workspace only
    RECEPTIONIST_EVAL=http://localhost:11434 go test ./internal/receptionist -run Eval -v
