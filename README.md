# Hivellama

Run models on your own devices, over Tailscale, behind one OpenAI-compatible endpoint.
A **hub** routes requests; a **worker** on each device runs them with Ollama.
Design: [DESIGN.md](DESIGN.md).

## Quick start

```bash
git clone https://github.com/william-dwe/hivellama && cd hivellama
./hive          # guided setup for a hub or a worker
```

The sections below are the same steps as commands.

## Hub (Linux with Docker and Tailscale)

```bash
./hive hub up                             # prints the address it listens on
./hive hub add-worker personal-macbook    # prints that worker's key, once
./hive hub client-key                     # for 9router
./hive hub admin-key                      # first sign-in at http://<hub>:11600/dashboard
./hive hub viewer-key                     # read-only, for other tools' pages
```

Assign models in the dashboard or in `config/hive.yaml`. The hub keeps its own list
(`data/hub/models.yaml`), first copied from `hive.yaml`. Dashboard changes stay, restarts and
rebuilds included, until the models in `hive.yaml` change: then that file replaces the whole list
and the old one is kept as `models.yaml.bak`. Workers can be added and revoked in the dashboard.
API: [docs/ADMIN.md](docs/ADMIN.md).

Sign in once with the admin key and set a password in **Settings**. **Endpoint & Keys** has
the endpoint URL and the API keys. **Adapters** has combos and a vision adapter; **Usage** shows
requests, tokens and speed.

## Worker on a Mac (Apple Silicon)

You need Tailscale and git; no Go or Docker.

```bash
git clone https://github.com/william-dwe/hivellama && cd hivellama
./hive worker up      # asks for the hub URL and a worker name, once
```

There are two ways to give the device its key:

- **Dashboard first:** add the worker under **Hive Workers**, run the command it shows, and
  paste the key.
- **Device first:** run `./hive worker up` and press Enter at the key prompt. It prints a link;
  open it, sign in to the dashboard and select **Approve**.

The address and name are saved in `worker.env` (ignored by git; edit it to change them), the
key in `~/.config/hivellama`. Delete `bin/hive-worker` and run it again to update the worker.

The worker downloads a pinned Ollama into `~/.hivellama`, checks its checksum, and runs it on
`127.0.0.1:11501`. It doesn't touch an Ollama you installed yourself, but that one still uses
memory while running. Ctrl+C stops both.

## Worker on Linux

You need Docker and Tailscale.

```bash
./hive worker up --hub http://<hub>:11600 --name <name>     # HIVE_GPU=1 for an NVIDIA GPU
./hive worker logs
./hive worker down
```

To update a Mac worker after the hub was updated, stop it, then run
`rm bin/hive-worker && ./hive worker up`.

## How much a worker shares

| Option | Default | Meaning |
|---|---|---|
| `--max-memory <GB>` | 70% of RAM | Largest model accepted, counting file size plus a fifth |
| `--max-disk <GB>` | 50 | All downloaded models together |
| `--max-parallel <n>` | 2 | Requests at once; extra ones go to another worker or get 429 |
| `--keep-unused <time>` | `10m` | How long an unassigned model stays on disk (`24h`, `0s`, `never`) |

**Unused models are deleted.** Once the hub no longer assigns a model to a worker, the
worker removes it after `--keep-unused`. This applies to the Ollama that Hivellama runs; an
Ollama of your own (`--ollama`) is never touched.

Set them with `worker up`; they are remembered. The memory limit is per model: two models
loaded together can use more. On Linux, `HIVE_OLLAMA_MEM=8g` adds a hard cap on system memory
(not GPU memory).

## 9router

Add an OpenAI-compatible provider with base URL `http://<hub>:11600/v1` and the client key.
If you connected a device to 9router directly before, remove that provider.

## Known limits

- **A worker on the hub's own machine gets no requests.** It checks in, but the hub container
  can't connect to it (seen on a host with UFW), so chat returns 503. Workers on other
  devices use a different path.
- A Mac worker doesn't start by itself after a reboot.
- The memory and disk check before a download needs the model's `size_gb`.
- Not yet tried with a real Ollama, on a real Mac, or with the Linux worker containers.


## Development

```bash
go test ./...
cd web && npm ci && npm run build   # builds the dashboard into the hub
HIVE_HUB=http://<hub>:11600 npm run dev   # or work on it live against a running hub
```

Docker builds the dashboard itself. A plain `go build` without the npm step works, but has no
dashboard.
