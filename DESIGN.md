# Hivellama: the original design (v1)

This is the design Hivellama was built from, kept for its reasons. It has been corrected where it was
plainly out of date, but the [README](README.md), [docs/SETUP.md](docs/SETUP.md) and
[docs/ADMIN.md](docs/ADMIN.md) describe what it does now.

Run models of your choice on your own devices, across a Tailscale network, behind one
OpenAI-compatible endpoint that is registered in 9router once.

## Architecture

```
tools -> 9router -> HUB (VPS) --requests--> WORKER (each device) -> Ollama (127.0.0.1)
                      ^                        |
                      +------- check-in -------+
```

| Part | Runs | Does |
|---|---|---|
| Hub | Docker on the VPS | Holds config, tracks workers, routes and fails over requests |
| Worker | Docker on Linux; natively on a Mac (Docker on macOS can't use the GPU) | Checks in, downloads assigned models, forwards inference to Ollama |

Both are written in Go, as one `hive` program. Nobody installs Go or Ollama: the hub image
builds the Mac worker and serves it to holders of a worker key; a Mac worker downloads a pinned,
checksummed Ollama; a Linux worker runs Ollama as a container.

## Sharing limits

Each worker sets the largest model it accepts (default 70% of RAM), disk for models (50 GB)
and requests at once (2). The worker enforces them; the hub only plans around them.

Each request runs on one device. Splitting one model across devices is out of scope.

## Model types

| Type | Endpoint | v1 |
|---|---|---|
| chat | `/v1/chat/completions` | Yes |
| embedding | `/v1/embeddings` | Yes |
| systemone (decision models) | `/v1/systemone`, Ollama 0.35+, local GGUF only | Yes |
| rerank | `/v1/rerank` | Later: Ollama has no rerank, so it needs a second engine |

`/v1/models` lists models that at least one online worker can serve.

## Configuration

`hive.yaml`, in git, seeds the hub's own list, which the [admin API](docs/ADMIN.md) changes.
When the models in `hive.yaml` change, they replace that list:

```yaml
models:
  qwen3-coder:30b:  { type: chat,      workers: [personal-macbook] }
  nomic-embed-text: { type: embedding, workers: [personal-macbook, vps], keep_loaded: true }
  nimble:           { type: systemone, workers: [vps] }
```

- You assign models; the hub does not place them automatically in v1.
- The hub warns, and does not assign, when a model won't fit a worker's memory or disk.
- A request to the wrong endpoint for a model's type is rejected.

## Check-in protocol

The worker calls the hub every 10 seconds.

- Sends: name, tailnet address, its version, RAM and its average use over 5 minutes, free disk,
  Ollama version, installed and loaded models, download progress.
- Receives: the models it should have and which to keep loaded.
- On shutdown it sends "draining", and the hub stops sending it new requests.
- A worker that misses 3 check-ins is offline.

The worker reports its tailnet address explicitly. The hub accepts only addresses in
`100.64.0.0/10`, and never uses a LAN address.

## Routing

1. Pick online workers that have the model, preferring one with it already loaded, then
   the one with the fewest requests in progress.
2. On failure, try the next worker. A streamed reply can only fail over before its
   first byte. A model can have its own order of workers, or take turns; its replies are then
   held back until they have content, so more failures move on ([docs/ADMIN.md](docs/ADMIN.md)).
3. Embeddings only fail over to the **same** model. Vectors from different models are
   not comparable.
4. The response names the worker in `X-Hive-Worker`.

The hub's own combos can fall back to another model (chat only). Cloud fallback stays in 9router.

## Security rules

1. Every hub and worker endpoint requires a key, check-in included. The exceptions are the
   dashboard's files, signing in and out, and asking to join, which an admin must approve.
2. Four kinds of key:
   - **client** (9router and other tools): inference and model listing
   - **worker**, one per device: check-in, and hub-to-worker requests; revocable alone
   - **admin**: dashboard and admin API: workers and models
   - **viewer**: the admin API's read-only overview, nothing else
3. Hub and worker listen only on the tailnet (the hub also on its Docker network).
   Never `0.0.0.0` or a LAN address. With no tailnet address, they refuse to start.
4. Ollama stays on `127.0.0.1`. The worker refuses to start if Ollama is reachable on
   any other address. It checks again at every check-in; while Ollama is exposed, it refuses requests
   and tells the hub to send none.
5. The worker forwards only the three inference endpoints, and describes a model to the hub.
   Ollama's pull, delete and create APIs are never exposed.
6. Only the model list (`hive.yaml` and the admin key) triggers downloads. A request for an unknown model returns 404.
7. A worker deletes a model 10 minutes after the hub stops assigning it to that worker
   (`--keep-unused`), and only from an Ollama that Hivellama runs for itself.
8. No telemetry.
9. Keys never go in git or on a command line. They live in files with mode `0600`.
10. Logs never contain prompts, replies or keys.

Traffic is plain HTTP inside Tailscale, which encrypts it between devices. A worker may also check in
over https, through a reverse proxy in the tailnet that you run; the hub still calls the worker directly.

## Commands

```bash
./hive hub up                        # VPS
./hive hub add-worker <name>         # VPS: creates that worker's key
./hive worker up --hub <address>     # device: asks for the key once, then stores it
```

`./hive` on its own is a guided setup. All commands: [docs/SETUP.md](docs/SETUP.md).

## 9router

Add one OpenAI-compatible provider: the hub's URL ending in `/v1`, with the client key.

## Version 1 scope

In: macOS (Apple Silicon) and Linux, check-in, manual assignment, model download, the
three request types, failover, per-device keys, dashboard and admin API.

Out: automatic placement, rerank, Windows, Android, Grafana panels.

## Build order

1. Test the assumptions below.
2. Worker: Ollama checks and key-protected forwarding.
3. Hub: keys, check-in, routing, failover.
4. Model download from `hive.yaml`.
5. Register in 9router, then the status page, which became the dashboard.

## To test first

These were the open questions before building. Since then, workers have run on two real Macs and
requests through 9router work. The Linux worker containers are untested as far as we know, and the
other points below have no recorded answer here.

- 9router forwards `/v1/embeddings` and `/v1/systemone` to a custom provider. It has
  both routes, but forwarding to a custom provider is unconfirmed. If System One fails,
  those clients call the hub directly.
- The 9router container can reach the hub, and the hub container can reach a worker's
  tailnet address.
- The System One models you want are available in Ollama and fit the chosen device.
- CPU speed for embedding and decision models on the VPS (8 GB, shared with
  other services).

## Found while building

- A worker on the hub's VPS can check in, but the hub container can't connect back to it
  (timeout; UFW is the likely cause). The `vps` entries in the example above don't work
  until this is solved.
- The hub checks fit from the installed size or `size_gb`; with neither it doesn't check.
  A worker that knows its models folder checks the free disk itself, with the sizes Ollama
  reports and what is already fetched. For any other worker the hub compares `size_gb` with
  the free space.

## Prior art

Ollama Herd (MIT) is the closest existing tool; version 0.12.16 was read, not run.
Borrowed: check-ins with commands in the reply, draining, memory fit checks, a header
naming the worker. Done differently: keys everywhere, tailnet-only listening, no
automatic downloads, no telemetry.
