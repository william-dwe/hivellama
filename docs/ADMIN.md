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

Base path `/hive/api/v1`, on the hub's existing port. Every call needs
`Authorization: Bearer <key>`. No cookies, no CORS headers.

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
| 400 | `invalid_name`, `invalid_model` |
| 401 | `unauthorized` |
| 403 | `read_only_key` |
| 404 | `unknown_worker`, `unknown_model` |
| 409 | `worker_exists` |
| 412 | `stale_revision` |
| 428 | `revision_required` |
| 429 | `too_many_attempts` |
| 500 | `internal` |

Ten wrong keys from one IP address within a minute block that address from the whole admin API,
right key included, until the minute ends (`Retry-After: 60`). A request without a key doesn't
count. A client or worker key is a wrong key here. Inference and check-ins are not affected.

### GET /overview

Everything a page needs, in one call. Poll every 5 seconds.

```json
{
  "version": "1.1.0",
  "revision": "9f2c1a",
  "differs_from_file": false,
  "workers": [{
    "name": "second-laptop",
    "state": "online",
    "last_seen": "2026-12-31T06:11:00Z",
    "address": "100.64.0.2:11500",
    "ollama_version": "0.40.26",
    "ram_bytes": 51539607552,
    "free_disk_bytes": 135600000000,
    "limits": { "max_memory_bytes": 36000000000, "max_disk_bytes": 50000000000, "max_parallel": 2 },
    "installed": [{ "name": "qwen3:0.6b", "size": 522000000 }],
    "loaded": ["qwen3:0.6b"]
  }],
  "models": [{
    "name": "qwen3:0.6b",
    "type": "chat",
    "keep_loaded": false,
    "size_gb": 0.6,
    "workers": ["second-laptop"],
    "available": true,
    "assignments": [{ "worker": "second-laptop", "state": "loaded", "detail": "" }]
  }]
}
```

- Worker `state`: `online`, `draining`, `offline`, `never_seen` (added, never checked in).
  A worker that is `never_seen` has only `name` and `state`. The hub keeps check-ins in memory,
  so after a restart every worker is `never_seen` until it checks in again.
- Assignment `state`: `loaded`, `ready`, `downloading` (`detail`: progress), `failed`
  (`detail`: reason), `too_big_memory`, `too_big_disk`, `pending`, `worker_offline`.
  `worker_offline` covers every worker that isn't `online` (draining and never seen too), and
  a name in `hive.yaml` that no worker has. `detail` is `""` for the other states.
- `available` means an online worker can serve the model now.
- `differs_from_file` is true when the list differs from `hive.yaml` as last applied, so the
  next change to that file discards something.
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

## Built-in dashboard

- `GET /dashboard`: one page (no key needed to load it; it holds no data), written in React and
  TypeScript under `web/`, built with Vite and embedded in the binary. No third-party assets are
  fetched at run time. `/status` redirects to it.
- The admin key is typed in once and kept in `sessionStorage`, so closing the tab forgets it.
- Shows workers, models and each assignment's state, and a notice when `differs_from_file`. Actions: add, rotate and revoke a
  worker; add, edit and remove a model.
- Workers report model names and error text, so the page renders them as text only, never as
  HTML, under `Content-Security-Policy: default-src 'self'`.

## Security

- The admin key can now change things, not only read them. It can make workers download any
  model, within each worker's own memory and disk limits.
- Failed admin logins are rate limited. Every change is logged, without keys.
- A server-side consumer keeps its key on its server. One that holds the admin key must do its
  own user login, because whoever can use its page has admin rights on the hub.
- Traffic stays inside Tailscale, as now.

## Not included

Request counts and speed charts, showing the client key, and deleting a model directly from a
worker.

## Build split

1. Hub: model store, API, tests.
2. Dashboard: the embedded page, against the contract above.
3. Each outside consumer: its own server-side proxy and page, against the same contract.

All three can run in parallel once this contract is agreed.
