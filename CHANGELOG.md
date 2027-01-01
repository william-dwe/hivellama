# Changelog

What changed for people who use Hivellama, newest first. The text of each version is also the text
of its [GitHub release](https://github.com/william-dwe/hivellama/releases).
[docs/RELEASING.md](docs/RELEASING.md) says how versions are numbered and released.

## v1.3.0 - 2027-01-01

The first release with a version tag. It holds everything since the start of the project. New here?
Start with the [quick start](https://github.com/william-dwe/hivellama#quick-start).

**One endpoint for your devices**

- One OpenAI-compatible URL for chat and embeddings, streaming included, in front of the models on
  your own Apple Silicon Macs and Linux machines. Ollama's `/v1/systemone`, for decision models, works too.
- If a worker can't be reached or returns an error, the hub tries the next one that has the model.
- Each model can have its own routing: a fixed order of workers, or taking turns.
- Combos give several chat models one name. The vision adapter sends chat requests with images to a
  model that reads images.

**Dashboard**

- Pages for workers, models, keys, adapters, usage and settings, in light and dark, with a password.
- A live map of the hub and its workers that lights up the ones answering a request.
- Assign a model to a worker and it downloads by itself. Each model has a page with its details, its
  speed and its workers.
- Memory and disk of each worker: what it shares, what is in use and what is really free.
- Named keys for your tools, which you can switch off one by one, and a read-only key for other
  pages.

**Workers**

- `./hive` is a guided setup for the hub and for workers. A new device can also join without a key:
  approve it in the dashboard.
- A worker can use an `https` hub URL, for a hub behind a reverse proxy inside your tailnet. Update
  the hub and the worker first: older ones refuse it.
- Each device sets its own limits: model size, disk space and requests at once.
- Downloads show their progress, say when no data arrives, and stop with a clear error.
- A worker refuses a download that would leave less than 5 GB free on the device, and stops a running
  one if less than 2.5 GB would stay free. The dashboard shows what the model needs and what there
  is. The worker tries again when there is enough space. With your own Ollama, the worker may need to
  be told where the models are: see "How to update".

**Versions**

- Hivellama now has release versions. The dashboard shows the version of the hub and each worker, and
  says how to update a worker that has another one.
- On a Mac worker, `bin/hive-worker version` prints the version of the program, and
  `bin/hive-worker licenses` the licenses of everything in it.

**How to update**

Back up `data/hub` first. It holds the keys and the hub's model list. Update the hub, then each
worker. Keys, models and settings stay. Old and new versions work together in the meantime.

The commands below take the newest code, which may be newer than this release. For exactly this
release, use `git fetch --tags && git checkout v1.3.0` in place of `git checkout main && git pull`.

On the hub's machine, in the `hivellama` folder:

```bash
git checkout main && git pull && ./hive hub up
```

On a Mac worker, press Ctrl+C in its terminal first. `./hive` keeps using the worker program it
already has, so remove that to get the new one from the hub. In the `hivellama` folder:

```bash
git checkout main && git pull
rm bin/hive-worker && ./hive worker up
```

On a Linux worker, run this in the `hivellama` folder. If you started the worker with `HIVE_GPU=1`,
`HIVE_OLLAMA_MEM` or `HIVE_PARALLEL`, put them before `./hive` again, because they are not remembered:

```bash
git checkout main && git pull && ./hive worker up
```

If a Mac worker uses your own Ollama (`--ollama`), tell it at each start where that Ollama keeps its
models. Otherwise it may not be able to check the free space, and a download can fill the disk. For
Ollama's usual folder:

```bash
OLLAMA_MODELS=~/.ollama/models ./hive worker up
```

Workers from before this release show the version "unknown" until they are updated.

**Good to know**

- The Linux worker containers have not been tried on a real device yet.
- A worker on the hub's own machine gets no requests. Use another device.
