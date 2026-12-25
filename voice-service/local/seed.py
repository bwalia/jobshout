"""Sets up the test businesses through the API, as an admin would."""

import json
import os
import pathlib
import sys
import urllib.error
import urllib.request

API = os.environ["API"]
PW = os.environ["SEED_PASSWORD"]
WEEK = [{"day": d, "open": "08:00", "close": "17:30"} for d in range(1, 6)]
# Always open, so putting a caller through can be tried at any hour.
ALWAYS = [{"day": d, "open": "00:00", "close": "23:59"} for d in range(1, 8)]

# The Workstation shop's own FAQs, shortened for the phone.
SHOP = json.loads((pathlib.Path(__file__).parent / "workstation-shop.json").read_text())["faqs"]


def fact(title, body):
    return {"kind": "fact", "title": title, "body": body, "approved": True}


def faq(question, answer):
    return {"kind": "faq", "title": question, "body": answer, "approved": True}


def service(name, body="", pounds=None, **more):
    price = {} if pounds is None else {"price_pence": pounds * 100}
    return {"kind": "service", "title": name, "body": body, "approved": True} | price | more


BUSINESSES = [
    ({"name": "Harbour Lane Plumbing", "enabled": True, "hours": WEEK}, "100", [], [
        service("Call-out", "This includes the first half hour.", 65, plus_vat=True),
        service("Boiler servicing", "Gas boilers only."),
        service("New boilers", offered=False),
        fact("Areas covered", "We cover Leeds, Bradford and Wakefield."),
        fact("Gas smell", "If you smell gas, call the National Gas Emergency Service on 0800 111 999."),
        faq("How can I pay?", "We take card and bank transfer once the work is done. We do not take cash."),
        # A draft: callers must never hear it.
        {"kind": "fact", "title": "Emergencies", "body": "We do emergency call-outs at weekends for £150."},
    ]),
    ({"name": "Moor View Dental", "enabled": True, "hours": ALWAYS, "voice": "charles",
      "emergency_info": "If you are in severe pain, call NHS 111."}, "101",
     [{"label": "Reception", "number": "200", "always": True}, {"label": "Accounts", "number": "201"}], [
        faq("Are you taking new patients?", "We are taking new private patients. The NHS list is full."),
        service("Check-up", pounds=48),
        fact("Parking", "There is free parking behind the building."),
    ]),
    # No opening hours: the shop publishes none, only its members' phone line's.
    ({"name": "Workstation Shop", "enabled": True}, "102", [], [faq(q, a) for q, a in SHOP]),
]


def call(method: str, path: str, body=None, token: str = ""):
    req = urllib.request.Request(API + path, json.dumps(body).encode() if body is not None else None, method=method)
    req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    with urllib.request.urlopen(req) as r:
        return json.load(r)


who = {"email": "admin@receptionist.example", "password": PW}
try:
    res = call("POST", "/auth/register", who | {"full_name": "Test Admin", "org_name": "Receptionist Test"})
except urllib.error.HTTPError:
    res = call("POST", "/auth/login", who)
token = res.get("access_token") or res["tokens"]["access_token"]
org = call("GET", "/auth/me", token=token)["org_id"]
if len(sys.argv) > 1:  # run.sh asks which workspace to switch the feature on for
    print(org)
    sys.exit()

have = {b["name"]: b for b in call("GET", "/receptionist/businesses", token=token)}
for biz, number, transfers, entries in BUSINESSES:
    if biz["name"] in have:
        continue
    b = call("POST", "/receptionist/businesses", biz, token)
    base = f"/receptionist/businesses/{b['id']}"
    call("POST", base + "/numbers", {"number": number, "label": "Test extension"}, token)
    for t in transfers:
        call("POST", base + "/transfers", t, token)
    for e in entries:
        call("POST", base + "/entries", e, token)
for b in call("GET", "/receptionist/businesses", token=token):
    print(b["name"], b["id"])
