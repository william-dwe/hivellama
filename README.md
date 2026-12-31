<p align="center">
  <img src="web/public/favicon.svg" width="128" alt="Hivellama icon: a yellow llama with the stripes and wing of a bee">
</p>

<h1 align="center">Hivellama</h1>

<p align="center"><strong>Your own devices, one private AI endpoint.</strong><br>
Run local models on the computers you already have, over Tailscale, behind one OpenAI-compatible URL.</p>

![The Hivellama dashboard: a map of the hub with three workers, two of them answering a request, above a list with each worker's memory, disk and models](docs/dashboard.png)

*The dashboard, with made-up devices and data.*

## Why

You have a laptop with plenty of memory, perhaps another Mac at the office, and a small server that
is always on. Each could run a model, but every tool then needs to know which device has which
model, what its address is, and whether it is awake.

Hivellama puts one **hub** in front of them. Your tools get one URL and one key. The hub knows
which **workers** are online and which models they have, and sends each request to one that can
answer it. The models run in [Ollama](https://ollama.com) on your devices.

It is for people who already use [Tailscale](https://tailscale.com), or are happy to, and want
to share local models between their own devices and tools.

## What it does

- **One OpenAI-compatible endpoint** for chat and embeddings, streaming included. It also passes
  on Ollama's `/v1/systemone` for decision models.
- **Failover.** If a worker can't be reached or returns an error, the hub tries the next one that
  has the model. Once an answer has started, it stays with that worker.
- **You choose which model runs where**, in the dashboard. The worker downloads it for you.
- **Limits set on each device**: model size, disk space and requests at once.
- **Routing per model**: a fixed order of workers, or taking turns.
- **Combos**: one name for several chat models, which are tried in order or take turns.
- **A vision adapter**: chat requests with images can go to a model that reads images.
- **A separate key for each worker and tool**, which you can revoke on its own.
- **A dashboard** for workers, models, keys and usage: requests, tokens and speed.

## How it works

![Architecture: inside your Tailscale network, tools send requests to the hub, directly or through 9router. The hub runs on Linux in Docker and handles keys, routing, failover and the dashboard. It sends prompts to a native worker on a Mac or a Docker worker on Linux, and each worker passes them to Ollama on 127.0.0.1. Workers check in with the hub every 10 seconds](docs/architecture.svg)

Each worker checks in with the hub every 10 seconds, says what it has, and hears which models it
should have. After about 30 seconds without a check-in, the hub treats it as offline. Each request
runs on one device; Hivellama doesn't split a model across devices.

## Quick start

You need Tailscale and git on every device that joins. Prefer to be asked questions? Run `./hive`
on its own for a guided setup of a hub or a worker.

### 1. Hub: a Linux machine that stays on

It also needs Docker with the Compose plugin.

```bash
git clone https://github.com/william-dwe/hivellama && cd hivellama
./hive hub up           # builds and starts it, then prints its address and port
./hive hub admin-key    # for your first sign-in
```

Open `http://<hub>:11600/dashboard`, where `<hub>` is the hub's Tailscale address. Sign in with the
admin key and set a password in **Settings**.

### 2. A worker on a Mac (Apple Silicon)

No Go, Docker or Ollama to install.

```bash
git clone https://github.com/william-dwe/hivellama && cd hivellama
./hive worker up --hub 'http://<hub>:11600' --name my-mac
```

At the key prompt, press Enter. Open the link it prints and select **Approve** in the dashboard.
The worker then downloads its own copy of Ollama and runs in this terminal. Ctrl+C stops both.

### 3. A worker on Linux

It needs Docker with the Compose plugin. **The Linux worker containers have not been tried on a
real device yet, as far as we know.** Reports are welcome.

```bash
git clone https://github.com/william-dwe/hivellama && cd hivellama
./hive worker up --hub 'http://<hub>:11600' --name my-linux-box
./hive worker logs
./hive worker down
```

For an NVIDIA GPU, install the NVIDIA Container Toolkit and put `HIVE_GPU=1` before
`./hive worker up`. Use a different device from the hub: see [Known limits](#known-limits).

### 4. Give the worker a model

In the dashboard, open **Models**, select **Add model**, enter a name from the
[Ollama library](https://ollama.com/library), such as `qwen3:0.6b`, and tick the worker. It
starts the download at its next check-in.

More on all of this, such as updating and adding workers with a key: [docs/SETUP.md](docs/SETUP.md).

## Use it from your tools

Any client that lets you set an OpenAI base URL can use the hub, if it runs on a device in your
Tailscale network.

| Setting | Value |
|---|---|
| Base URL | `http://<hub>:11600/v1` |
| API key | From **Endpoint & Keys** in the dashboard, or `./hive hub client-key` |
| Model | A name from your **Models** page |

```bash
curl 'http://<hub>:11600/v1/chat/completions' \
  -H 'Authorization: Bearer <client-key>' \
  -H 'Content-Type: application/json' \
  -d '{"model": "qwen3:0.6b", "messages": [{"role": "user", "content": "Hello!"}]}'
```

`/v1/models` lists what can be used right now. The `X-Hive-Worker` header of a reply names the
device that answered.

### 9router

[9router](https://github.com/decolua/9router) is optional. Add an OpenAI-compatible provider there with
the same base URL and key. If you had connected a device to 9router directly, remove that provider.

## How much a worker shares

Add these to `./hive worker up`. They are remembered.

| Option | Default | Meaning |
|---|---|---|
| `--max-memory <GB>` | 70% of RAM | Largest model accepted, counting its file size plus a fifth |
| `--max-disk <GB>` | 50 | All downloaded models together |
| `--max-parallel <n>` | 2 | Requests at once; extra ones go to another worker or get a 429 error |
| `--keep-unused <time>` | `10m` | How long an unassigned model stays on disk (`24h`, `0s`, `never`) |

- **Unused models are deleted.** When you unassign a model from a worker, the worker removes it after
  `--keep-unused`. This applies only to the Ollama that Hivellama runs, never to one of your own.
- **The memory limit is per model.** Two models loaded together can use more.

[docs/SETUP.md](docs/SETUP.md#sharing-limits) has the extra settings for Linux.

## Security

- The hub and the workers listen on your Tailscale network, not on the internet or your local
  network. Traffic is plain HTTP inside Tailscale, which encrypts it between devices.
- Ollama listens on `127.0.0.1` only. A worker refuses requests if it finds that other machines can
  reach its Ollama.
- Every request for a model needs a key, and so does every check-in. Workers accept only the inference
  endpoints, plus a model description for the hub.
- Prompts pass through the hub to the worker. Hivellama doesn't log or store them, or the replies.
  Usage history holds only counts, timings, statuses, and the names of models, workers and keys.
- Hivellama sends no telemetry. Workers do use the internet to download models, and a Mac worker
  to download Ollama, whose checksum it verifies.
- The admin key and the dashboard password control everything, including the client keys. Keep
  them safe.

## Known limits

- **A worker on the hub's own machine gets no requests.** It checks in, but the hub's container can't
  connect to it (seen on a machine with the UFW firewall), so requests that need it fail. Use
  another device.
- **It is young.** Workers have run on two real Macs, and requests through 9router work. The Linux
  worker containers are untested as far as we know.
- Workers run on Apple Silicon Macs and Linux. There is no Windows, Intel Mac or phone worker.
- A Mac worker doesn't start by itself after a reboot.
- The hub is one machine. If it is down, so is the endpoint.
- You place the models yourself; the hub doesn't choose devices for you.
- **Fill in a model's size, or its download can fill the disk.** Only then does the hub compare it
  with the device's free space. Without a size, the worker checks just its own limits (`--max-disk`
  and `--max-memory`), not the space that is really free.
- No reranking.

## Development

```bash
cd web && npm ci && npm run build && cd ..   # builds the dashboard into the hub
go build ./...
go vet ./...
go test ./...
```

To work on the dashboard against a running hub, run this in `web/`:

```bash
HIVE_HUB='http://<hub>:11600' npm run dev
```

Docker builds the dashboard itself. A plain `go build` without the npm step works, but has no dashboard.

## More

- [docs/SETUP.md](docs/SETUP.md): commands, model list, updating, files and settings
- [docs/ADMIN.md](docs/ADMIN.md): the dashboard, the admin API and how routing works
- [DESIGN.md](DESIGN.md): the original design and the reasons behind it

## License

No license has been chosen yet.
