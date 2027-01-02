# Admin API and dashboard

## Goal

Manage the hub over HTTP with the admin key: see workers and models, add or revoke workers,
assign models. Two consumers use the same API: a dashboard built into the hub, and other
tools' own pages.

## Where model assignments live

The hub owns the list: `models.yaml` in its data directory. The API and the dashboard write it,
and hand edits to it are read too. `hive.yaml`, kept in git and mounted read-only, seeds it on
first start.

**Git has priority, but only when `hive.yaml` changes.** When the models in `hive.yaml` differ
from those last applied, at start or while the hub runs, they replace the whole list. Otherwise
the list is kept, across restarts and image rebuilds too.

- Models are compared as read: comments, layout and order don't count. Changing `hive.yaml`
  back to earlier content is a change.
- A `hive.yaml` that is missing, unreadable or invalid replaces nothing; the hub logs it. A
  file without a `models:` key counts as invalid, so an empty or cut-off file is harmless.
  `models: {}` is a real change to no models.
- Before replacing, the old list is saved as `models.yaml.bak` (one copy), and the added and
  dropped models are logged. The revision changes, so an open page's change gets 412.
- Committing what you did in the dashboard replaces nothing.
- Workers delete the models they lose after `--keep-unused`.

The hub remembers what it applied in `hive.yaml.applied`. Back up the data directory
(`data/hub`); worker keys live there too.

## API

Base path `/hive/api/v1`, on the hub's existing port. A call carries either
`Authorization: Bearer <key>`, or the dashboard's session cookie together with an `X-Hive: 1`
header. No CORS headers are sent.

Two kinds of key work here: the **admin** key for everything, and a new **viewer** key that may
only call `GET /overview`. Get it with `./hive hub viewer-key`. A consumer that only displays
state, such as another tool's page, holds the viewer key. A hub upgraded from an older version
creates it when it starts.

Errors use the hub's existing shape, plus a stable `code`:

```json
{ "error": { "type": "hive_error", "code": "worker_exists", "message": "..." } }
```

| Status | `code` |
|---|---|
| 400 | `invalid_name`, `invalid_model`, `invalid_routing` |
| 401 | `unauthorized` |
| 403 | `read_only_key` |
| 404 | `unknown_worker`, `unknown_model` |
| 409 | `worker_exists`, `routing_damaged` |
| 412 | `stale_revision` |
| 428 | `revision_required` |
| 429 | `too_many_attempts` |
| 500 | `internal` |

Ten wrong keys from one IP address within a minute block that address from the whole admin API,
right key included, until the minute ends (`Retry-After: 60`). A request without a key doesn't
count. A client or worker key is a wrong key here. Inference and check-ins are not affected. Behind a
reverse proxy, everyone who comes through it has the proxy's address and shares this limit, unless
the hub [trusts the proxy](SETUP.md#trusting-the-proxy).

For these limits, and the one on [requests to join](#joining-without-a-key), a public IPv6 /64 counts
as one address. Private (`fd...`) and IPv4 addresses count one by one.

The hub remembers at most 10,000 addresses for wrong keys and sign-ins, and as many for requests to
join, each for a minute. When that is full, no address is forgotten early, and all further ones share
one limit: 10 wrong keys or passwords, or 5 requests to join, a minute between them. A right admin or
viewer key still works from any address that is not itself blocked, and so does signing in with the
admin key. Until there is room again, a new address may be unable to sign in with the password or ask
to join.

### GET /overview

Everything a page needs, in one call. Poll every 5 seconds.

```json
{
  "version": "1.3.0",
  "revision": "9f2c1a",
  "differs_from_file": false,
  "routing_damaged": false,
  "workers": [{
    "name": "second-laptop",
    "state": "online",
    "last_seen": "2026-12-31T06:11:00Z",
    "address": "100.64.0.2:11500",
    "version": "1.3.0",
    "ollama_version": "0.40.26",
    "ram_bytes": 51539607552,
    "free_disk_bytes": 135600000000,
    "memory_use": { "average_percent": 62.4, "seconds": 300, "models_percent": 38.1 },
    "limits": { "max_memory_bytes": 36000000000, "max_disk_bytes": 50000000000, "max_parallel": 2 },
    "installed": [{ "name": "qwen3:0.6b", "size": 522000000 }],
    "loaded": ["qwen3:0.6b"],
    "in_flight": 1,
    "downloading": false
  }],
  "models": [{
    "name": "qwen3:0.6b",
    "type": "chat",
    "keep_loaded": false,
    "size_gb": 0.6,
    "workers": ["second-laptop"],
    "available": true,
    "assignments": [{ "worker": "second-laptop", "state": "loaded", "detail": "" }],
    "routing": { "mode": "fallback", "workers": ["second-laptop"] }
  }]
}
```

- Worker `state`: `online`, `draining`, `offline`, `never_seen` (added, never checked in).
  A worker that is `never_seen` has only `name` and `state`. The hub keeps check-ins in memory,
  so after a restart every worker is `never_seen` until it checks in again.
- `version` is the hub's own at the top, and in a worker that worker's. `1.3.0` is that release;
  other builds say so, such as `1.3.0-5-gabc1234` or `dev`. It is left out for a worker older
  than 1.3.0, which doesn't report it.
- `free_disk_bytes` is the free space on the disk that holds the models, which are not part of
  it. `free_disk_unknown: true` appears when the worker could not read it; the 0 then means nothing.
- `downloading` is true while the worker downloads a model. The part already fetched is then
  missing from `free_disk_bytes` but not yet in `installed`, and its size is not known.
- `memory_use` is the share of the device's memory in use, by everything on it but without file
  cache, averaged over the last `seconds`: at most 300, less just after the worker started. It is
  left out until a worker reports it, which older ones never do. For a worker that isn't
  `online` it is the last value reported, like the rest.
- `memory_use.models_percent` is the part of `average_percent` that loaded models take, over the
  same window, from `size` and `size_vram` in Ollama's `/api/ps`. On a Mac, whose GPU uses the
  device's memory, that is `size`. Elsewhere it is `size` less `size_vram`: a graphics card has
  memory of its own. It is never more than `average_percent`, because the total leaves out
  file-backed pages, which a loaded model may partly be made of; what is left for other apps is
  then less than they really take. On Linux with an integrated GPU, whose memory is the
  device's too, the part in the GPU is not counted, so it shows up with the other apps. It is left
  out by an older worker, and unless every reading in the window has the sizes: so also for up to
  5 minutes after Ollama did not answer or gave none.
- `in_flight` is how many requests this hub has with the worker at the moment of the call: from
  when one is sent until its reply has ended. A request that starts and ends between two polls
  is never seen here; `GET /usage` has it afterwards.
- Assignment `state`: `loaded`, `ready`, `downloading` (`detail`: progress), `failed`
  (`detail`: reason), `too_big_memory`, `too_big_disk` (`detail`: needed and available space),
  `pending`, `worker_offline`. A download starts only if it will leave 5 GB free on the device,
  and stops if that drops under 2.5 GB. The worker checks with the sizes Ollama reports, less what
  is already fetched, and then `too_big_memory` has a `detail` too. For an older worker, or one
  that cannot tell which disk a user's own Ollama stores models on, the hub compares `size_gb` with
  `free_disk_bytes` instead, without the 5 GB; with no `size_gb` either, nothing checks the free
  disk. A refused download starts again when there is enough space, when the worker restarts with
  other limits, or when the model is unassigned and assigned again.
  `worker_offline` covers every worker that isn't `online` (draining and never seen too), and
  a name in `hive.yaml` that no worker has. `detail` is `""` for the other states.
- `available` means an online worker can serve the model now.
- `differs_from_file` is true when the list differs from `hive.yaml` as last applied, so the
  next change to that file discards something.
- `routing` is the saved setting, or `null` while the model uses the default; see Routing.
  `routing_damaged` is true when the hub cannot read the saved settings, so none apply.
- Byte fields are bytes. `size_gb` is the value from the config, 0 when unset.
- `revision` changes when the model assignments change.

### Workers

| Call | Body | Reply |
|---|---|---|
| `POST /workers` | `{"name":"office-mac"}` | 201 `{"name":"office-mac","key":"..."}` |
| `POST /workers/{name}/key` | none | 200 `{"name":"...","key":"..."}`; the old key stops working |
| `DELETE /workers/{name}` | none | 204; also removes it from every model |

A key is returned only by the call that creates it. A revoked worker can no longer check in,
so it does **not** delete its models; unassign them first to free its disk.

The hub can't edit `hive.yaml`: a name left there comes back into the list when that file next
changes. `./hive hub remove-worker` only revokes the key.

### Models

| Call | Body | Reply |
|---|---|---|
| `PUT /models` | the whole model, below | 200 `{"revision":"..."}` |
| `DELETE /models?name=qwen3%3A0.6b` | none | 204 |

```json
{ "name": "qwen3-coder:30b", "type": "chat", "workers": ["office-mac"],
  "keep_loaded": true, "size_gb": 19 }
```

`PUT` and `DELETE` need `If-Match: <revision>`, so two open pages cannot silently overwrite
each other. The name goes in the body or query because model names contain `/` and `:`.
`PUT` adds the model or replaces the one with that name (`x` and `x:latest` are the same).
Fields left out are empty, and unknown fields are refused (`invalid_model`). Workers must exist
(404 `unknown_worker`).
After a `DELETE`, read the new revision from `/overview`. Unassigning a model makes the worker delete it after `--keep-unused`,
and the page must say so before confirming.

### Routing

Which worker gets a request for a model that several workers have.

| Call | Body | Reply |
|---|---|---|
| `PUT /models/routing` | the setting, below | 204 |
| `DELETE /models/routing?name=qwen3%3A0.6b` | none | 204; the model is back to the default |

```json
{ "name": "qwen3:0.6b", "mode": "fallback", "workers": ["office-mac", "second-laptop"] }
```

Read it from `routing` in `GET /overview`. The last save wins: `If-Match` is not used, and
`revision` does not change.

- `mode`: `fallback` starts with the first worker in the order. `round_robin` starts with the
  next one each time. Both then try the others in turn. The turn starts over when the hub restarts.
- `workers`: the order. It may be empty or leave workers out: those go last, by name. A worker
  that is listed but offline, revoked, unassigned or without the model is skipped. Every name
  must be a worker that exists when saving (404 `unknown_worker`). A saved order may later name
  a revoked one, so leave that out when saving again.
- An unknown mode or field, or a worker listed twice, is `invalid_routing`. Saving for a model
  not in the list is `unknown_model`; clearing works for as long as a setting is saved.

**With a setting**, nothing reaches the client before there is an answer, so the next worker is
tried when one cannot be reached, replies 401, 403, 404, 429 or 5xx, breaks off, or ends without
content. For chat, content is text or a tool call, not a role or reasoning.

- A reply that ends at the token limit (`finish_reason` is `length`) is complete, even with no
  text or tool call: it is passed on and no other worker is tried.
- An empty reply that ends normally in another way, such as `stop`, is tried on the next worker.
  From the last worker it is passed on as it is. One that breaks off, reports an error or has no
  `finish_reason` is a failure from any worker.
- A streamed reply is held back, headers too, until its first content, but for at most 20 seconds
  from the worker's headers. After that the hub stays with this worker and passes on what there
  is. Loading a model comes before the headers, so it does not count.
- A reply that is not streamed is held until it is whole.
- After content was sent, or when the client leaves, no other worker is tried.
- When the last worker fails too, the client gets the last worker's error reply if it arrives whole within 20
  seconds, or 502 "every worker that has this model failed to answer".
- A request can be computed more than once. Usage counts only the reply that was passed on.

**Without a setting**, workers that have the model loaded go first, then the least busy. The next
is tried only when a worker cannot be reached or replies with one of those statuses, and the
reply is passed on as it comes.

Settings live in `routing.json` in the data directory. Changes to `hive.yaml` don't touch them:
a model that leaves the list and returns has its setting again. If the file is damaged, the hub
logs it, uses the default for every model, and refuses changes (409 `routing_damaged`) until the
file is repaired or removed. No restart is needed.

### Signing in

| Call | Does |
|---|---|
| `GET /session` | `{"signed_in":bool,"password_set":bool}`, no key needed |
| `POST /login` `{"password"}` | sets the `hive_session` cookie; takes the password or the admin key |
| `POST /logout` | ends the session |
| `PUT /password` `{"password"}` | at least 8 characters; ends every other session |

The password is stored hashed (PBKDF2-SHA256) in `keys.json`. A session lasts `session_hours` (24) and ends
when the hub restarts. The cookie is `HttpOnly` and `SameSite=Strict`, but not `Secure`: the hub
speaks plain HTTP inside the tailnet. The `X-Hive` header keeps another page on the same host
from using the cookie. Forgotten password: sign in with the admin key and set a new one.

### Keys, adapters and usage (admin only)

| Call | Does |
|---|---|
| `GET /keys` | `{"keys":[{"name","key","access","enabled","built_in"}]}`, the keys in full |
| `POST /keys` `{"name","access"}` | a new named key; `access` is `inference` or `viewer` |
| `PATCH /keys/{name}` `{"enabled"}` or `{"access"}` | turns a key off or on, or changes its permission |
| `POST /keys/{name}/rotate` | replaces a key's secret |
| `DELETE /keys/{name}` | removes an added key |
| `GET /settings`, `PUT /settings` | `{"session_hours","usage_days","count_stream_tokens"}` |
| `DELETE /usage` | forgets the usage history |
| `GET /adapters`, `PUT /adapters` | combos and the vision adapter, as one document |
| `GET /usage?days=7` | `{"totals":[...],"recent":[...]}`, up to `usage_days` |

`inference` keys use the models; `viewer` keys may only read the overview. The built-in
`default` and `viewer` keys keep their permission and can't be deleted, only turned off or
replaced. The admin key is not in the list and can't be turned off.

```json
{ "combos": [ { "name": "smart", "models": ["qwen3:8b", "qwen3:0.6b"], "strategy": "fallback" } ],
  "vision": { "enabled": true, "models": ["llava:7b"] } }
```

**Combos** work on chat only. A combo's name is used like a model's and is listed by
`/v1/models`. `fallback` tries its models in order; `round_robin` takes turns, then falls back.

**Vision adapter:** a chat request with images goes to the first of these models that answers,
when the model asked for (or every model of the combo) is known not to read images. A model
whose abilities are not known yet keeps the request. The reply's `X-Hive-Model` header names
the model that served it.

The last save wins: there is no revision check on adapters.

**Usage** holds counts only, never prompts or replies: daily totals for `usage_days` (30) and the last 50
requests, in `usage.json`, written every 30 seconds. To count the tokens of a streamed reply the
hub asks Ollama for them and removes that extra event if the client had not asked for it. Speed
is output tokens over the time the reply took to arrive, as seen by the hub.

### Model details

`GET /overview` adds `details` (family, parameter size, quantization, context length,
capabilities) to a model once the hub has asked a worker that has it, through the worker's
`POST /hive/show`. A worker older than this answers 404, so **update workers** to see details and
to let the vision adapter know what a model can read.

## Built-in dashboard

- `GET /dashboard`: written in React and TypeScript under `web/`, built with Vite and embedded in
  the binary. It holds no data until signed in, and fetches nothing from elsewhere.
- Pages: Endpoint & Keys, Hive Workers, Models, Adapters, Usage, Settings.
  Each model has its own page at `/dashboard#/model/<name>`, with the name percent-encoded
  (`#/model/qwen3%3A0.6b`), where its routing is set.
- Workers report model names and error text, so the page renders them as text only, never as
  HTML, under `Content-Security-Policy: default-src 'self'`.

## Security

- The admin key and the password can change things: make workers download any model, within
  each worker's own limits, and read every client key.
- Failed sign-ins and wrong keys are rate limited. Every change is logged, without keys.
- A server-side consumer keeps its key on its server. One that holds the admin key must do its
  own user login, because whoever can use its page has admin rights on the hub.
- Traffic stays inside Tailscale.

## Joining without a key

A device with no key asks to join, and the admin approves it on the dashboard
(`/dashboard#/approve/<code>`). The first two calls need no key and take
`Content-Type: application/json`.

| Call | Does |
|---|---|
| `POST /hive/join` `{"name"}` | `201 {"code","token","expires_in"}` |
| `POST /hive/join/poll` `{"token"}` | `202` while waiting; once approved, `200 {"name","key"}`, one time; `404` if rejected, used or expired |
| `GET /hive/api/v1/joins/{code}` | admin: `{"code","name","address","expires_at","replaces","approved"}` |
| `POST /hive/api/v1/joins/{code}/approve` | admin: approves |
| `DELETE /hive/api/v1/joins/{code}` | admin: rejects |

The **code** names a request and collects nothing. The **token** collects the key and stays on
the device. A request lasts 10 minutes and is lost when the hub restarts. Each address may ask
5 times a minute, and 20 requests may wait at once. The key is made when it is collected, so an
existing worker of that name keeps its key until then. Devices behind a reverse proxy count as one
address, unless the hub [trusts the proxy](SETUP.md#trusting-the-proxy).
