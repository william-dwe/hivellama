# Hivellama

Run models on your own devices, over Tailscale, behind one OpenAI-compatible endpoint.
A **hub** routes requests; a **worker** on each device runs them with Ollama.
Design: [DESIGN.md](DESIGN.md).

## Hub (Linux with Docker and Tailscale)

```bash
./hive hub up                             # prints the address it listens on
./hive hub add-worker personal-macbook    # prints that worker's key, once
./hive hub client-key                     # for 9router
./hive hub admin-key                      # password for http://<hub>:11600/status
```

Assign models in `config/hive.yaml`.

## Worker on a Mac (Apple Silicon)

You need only Tailscale. `add-worker` on the hub prints the two commands:

```bash
curl -fu <name> http://<hub>:11600/hive/download/darwin-arm64 -o hive && chmod +x hive
./hive worker up --hub http://<hub>:11600 --name <name>
```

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

## How much a worker shares

| Option | Default | Meaning |
|---|---|---|
| `--max-memory <GB>` | 70% of RAM | Largest model accepted, counting file size plus a fifth |
| `--max-disk <GB>` | 50 | All downloaded models together |
| `--max-parallel <n>` | 2 | Requests at once; extra ones go to another worker or get 429 |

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
- The memory and disk check before a download needs `size_gb` in `config/hive.yaml`.
- Not yet tried with a real Ollama, on a real Mac, or with the Linux worker containers.

