# Setup reference

The [README](../README.md) has the quick start with the guided setup, `./hive`. This page has the same
steps as commands, and the details.

## Setting up with commands

First get the code on each device:

```bash
git clone https://github.com/william-dwe/hivellama && cd hivellama
```

On the hub's machine:

```bash
./hive hub up           # builds and starts it, then prints its address and port
./hive hub admin-key    # for your first sign-in at http://<hub>:11600/dashboard
```

On a worker, with the hub's Tailscale address for `<hub>`:

```bash
./hive worker up --hub 'http://<hub>:11600' --name my-mac
```

On Linux with an NVIDIA GPU:

```bash
HIVE_GPU=1 ./hive worker up --hub 'http://<hub>:11600' --name my-linux-box
```

At the key prompt, paste the worker's key, or press Enter to approve the device in the dashboard. Then
give the worker a model: **Models** > **Add model** in the dashboard. To start a worker again later,
`./hive worker up` is enough (with `HIVE_GPU=1` again for the GPU).

## Hub commands

Run them on the hub's machine, in the `hivellama` folder.

| Command | Does |
|---|---|
| `./hive hub up` | Builds and starts the hub, and prints the address it listens on |
| `./hive hub down` | Stops it |
| `./hive hub logs` | Follows its log |
| `./hive hub add-worker my-mac` | Prints that worker's key, once |
| `./hive hub remove-worker my-mac` | Revokes that worker's key |
| `./hive hub client-key` | The key for your tools |
| `./hive hub admin-key` | The key for the first sign-in to the dashboard |
| `./hive hub viewer-key` | A read-only key, for other tools' pages |

Sign in once with the admin key and set a password in **Settings**. If you forget the password,
sign in with the admin key again.

A client in a container on the hub's own Docker network uses the hub container's name instead of the
Tailscale address.

## The model list

Assign models in the dashboard or in `config/hive.yaml`, which `./hive hub up` creates from
[`config/hive.example.yaml`](../config/hive.example.yaml).

The hub keeps its own list (`data/hub/models.yaml`), first copied from `hive.yaml`. Dashboard
changes stay, restarts and rebuilds included, until the models in `hive.yaml` change: then that file
replaces the whole list, and the old one is kept as `models.yaml.bak`.
[ADMIN.md](ADMIN.md#where-model-assignments-live) has the full rules.

Fill in a model's size (`size_gb`) if you can. Then the hub skips a worker whose memory or
`--max-disk` is too small before the download starts. Without it, the worker finds out once Ollama
reports the size. The worker checks the [free disk space](#sharing-limits) itself.

## Giving a worker its key

- **Dashboard first:** add the worker under **Hive Workers**, run the command it shows, and paste
  the key.
- **Device first:** run `./hive worker up` and press Enter at the key prompt. It prints a link. Open
  it, sign in to the dashboard and select **Approve**. A request lasts 10 minutes.

Without `--hub` and `--name`, `./hive worker up` asks for them once. The answers are saved in
`worker.env`, which git ignores. On a Mac, edit that file to change them. On Linux, pass
`--hub` or `--name` again: the worker's own saved settings come before `worker.env`.

## An https address for the hub

If a reverse proxy in your tailnet gives the hub an https address, a worker can use that as its hub URL:
`./hive worker up --hub 'https://<hub>' --name my-mac`. Check-ins then depend on the proxy too. The hub
still sends requests straight to the worker.

- The name must have a Tailscale IPv4 address (`100.64.0.0/10`). The worker checks the address of every
  connection it makes to the hub, also for `http`. It uses no proxy from the environment and follows no
  redirect.
- The certificate must be valid. No option skips that. On Linux the worker trusts the public
  authorities in its Docker image, so a private one does not work there. On a Mac the worker uses the
  system's check. If `SSL_CERT_FILE` or `SSL_CERT_DIR` is set there, it trusts the authorities in those
  instead.
- Approving a device replaces the key that is in use under its name, so `./hive` checks the hub before it
  asks for a key or an approval. It stops if the hub has no Tailscale address, and without a saved key
  also if the hub can't be used for another reason.
- **That check is not complete on a Mac without `bin/hive-worker`.** Only `curl` can check the certificate
  then, and it may trust an authority that the worker program does not, for example through
  `CURL_CA_BUNDLE`. The device is then approved, its old key stops working, and the worker can't check in.
  With a certificate from a public authority this is unlikely.
- Behind the proxy, the hub sees the proxy's address for every device, unless you
  [tell it to trust the proxy](#trusting-the-proxy). "Asked from" on the approval page shows that
  address, so compare the code and the name. The limits on requests to join and on wrong keys and
  passwords are shared by everyone who comes through the proxy. Two devices that ask to join under the
  same name replace each other's request.
- Update first. A hub from before v1.3.0 gives Macs a worker program that refuses `https`, and `./hive`
  then says so. If `bin/hive-worker` itself is that old, `./hive` asks you to remove it.
- Update the `hivellama` folder on the device too (`git pull`). An older `./hive` doesn't check: it gets
  the device approved, which replaces the key, and then an older worker program stops with "hub URL must look like
  http://<hub>:11600". A worker that still ran with the old key is then refused by the hub.

### Trusting the proxy

Set `HIVE_TRUSTED_PROXIES` on the hub to the address of the proxy. The hub then counts the limits on
requests to join, sign-ins and wrong keys for each client's own address, and shows that address as
"Asked from". It is unset by default, and then `X-Forwarded-For` is ignored.

```bash
HIVE_TRUSTED_PROXIES=192.0.2.10 ./hive hub up
```

It is not remembered: give it every time, or put `HIVE_TRUSTED_PROXIES=192.0.2.10` in a `.env` file in
the `hivellama` folder, which git ignores. The value is IP addresses or CIDR ranges, separated by
commas. The hub does not start if one of them is invalid, and logs the list when it starts
(`trusted proxies`).

- **The proxy must append the client's address to `X-Forwarded-For`, or overwrite the header with
  it.** A proxy that passes the header on unchanged lets every client choose its own address, and so
  escape the limits.
- **List only the proxy's own address.** Whoever connects from a listed address is believed. Do not
  list a range that clients are in, such as your whole tailnet. A proxy on the hub's own machine
  shares its address with every other program there.
- List the address the hub sees, which with Docker or a proxy on the same machine may not be the one
  you expect. Before you set it, sign in through the proxy: `./hive hub logs` shows
  `signed in to the dashboard from=<address>`. If clients that skip the proxy get that same address,
  do not list it.
- An IPv6 address with a port must be in brackets (`[2001:db8::5]:443`). Without them the port can
  read as part of the address, and for a private (`fd...`) address each connection then counts as a
  new client.
- With several proxies in a row, list each of them. The hub takes the rightmost address in the header
  that is not listed.
- A request with no readable address there counts as the proxy's.
- Only those limits and "Asked from" change, and the log lines about sign-ins, wrong keys and requests
  to join. Other log lines still show the proxy, and the hub reaches workers as before.
- The limits are for each address, a public IPv6 /64 counting as one, and there is no total one. A
  proxy open to many addresses allows that many times more guesses.
  [ADMIN.md](ADMIN.md#api) says what happens with very many addresses.

## Worker on a Mac

- The key is saved in `~/.config/hivellama`.
- The worker downloads a pinned version of Ollama into `~/.hivellama`, checks its checksum, and runs
  it on `127.0.0.1:11501`. Ollama's log is `~/.hivellama/ollama.log`.
- It doesn't touch an Ollama you installed yourself, but that one still uses memory while it runs.
- To use your own Ollama instead, add `--ollama http://127.0.0.1:11434`. Hivellama then never
  deletes models from it. Tell the worker where that Ollama keeps its models, so that it can check
  the [free disk space](#sharing-limits): `OLLAMA_MODELS=<folder> ./hive worker up --ollama ...`.
  Ollama's usual folder is `~/.ollama/models`. This is not remembered, so give it each time.
- Ctrl+C stops the worker and the Ollama it runs.

**Update** it after the hub was updated: stop it, then run

```bash
rm bin/hive-worker && ./hive worker up
```

This downloads the worker program from the hub again.

## Worker on Linux

The worker and its Ollama run in Docker. Settings and the key are in `data/worker`, models in
`data/ollama`.

```bash
./hive worker up      # builds and starts it
./hive worker logs
./hive worker down
```

**Update** it after the hub was updated. This takes the newest code. For a release, use
`git fetch --tags && git checkout v1.3.0` in place of the first two commands:

```bash
git checkout main && git pull && ./hive worker up
```

These go before `./hive worker up`. They are not remembered, so give them each time:

| Setting | Does |
|---|---|
| `HIVE_GPU=1` | Uses NVIDIA GPUs. Needs the NVIDIA Container Toolkit |
| `HIVE_OLLAMA_MEM=8g` | A hard cap on Ollama's system memory, not GPU memory |
| `HIVE_PARALLEL=4` | Requests Ollama runs at once (2). Set it when you change `--max-parallel` |

## Sharing limits

The options are in the [README](../README.md#how-much-a-worker-shares). The worker enforces them; the
hub only plans around them.

- A model larger than the memory limit is refused. The size counted is its file size plus a fifth.
- The limit is for each model, not for all together. On Linux, `HIVE_OLLAMA_MEM` caps the total.
- A download that goes over `--max-disk`, or would leave less than 5 GB free on the device, is
  refused as soon as Ollama reports the size. Once it runs, it stops if less than 2.5 GB would stay
  free. The dashboard shows what it needs and what there is. The worker tries again when there is
  enough space.
- With your own Ollama, the worker checks the free space only when it knows the models folder: from
  `OLLAMA_MODELS`, or once it has seen where that Ollama keeps a model. Until then the hub compares
  the size you filled in with the free space on the disk of `~/.ollama`, without keeping 5 GB free.
  With no size filled in, nothing checks it, and the download can fill the disk.
- A worker at its request limit answers 429, and the hub tries the next worker.

## Updating the hub

To a [release](../CHANGELOG.md), here v1.3.0:

```bash
git fetch --tags && git checkout v1.3.0 && ./hive hub up
```

To the newest code instead, released or not:

```bash
git checkout main && git pull && ./hive hub up
```

Then update the workers. The dashboard lists the ones that have another version than the hub, with the
commands. Back up `data/hub` first: it holds the keys and the hub's model list.
