# Changelog

What changed for people who use Hivellama, newest first. The text of each version is also the text
of its [GitHub release](https://github.com/william-dwe/hivellama/releases).
[docs/RELEASING.md](docs/RELEASING.md) says how versions are numbered and released.

## v1.3.0 (not released yet)

The first release with a version tag. It holds everything since the start of the project.

**One endpoint for your devices**

- One OpenAI-compatible URL for chat and embeddings, streaming included, in front of the models on
  your own Macs and Linux machines. Ollama's `/v1/systemone`, for decision models, works too.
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
- Each device sets its own limits: model size, disk space and requests at once.
- Downloads show their progress, say when no data arrives, and stop with a clear error.
- **WAITING FOR PULL REQUEST 16:** A worker checks that a model fits on its disk before and during
  the download, and keeps 5 GB free. If it doesn't fit, the dashboard says how much space is needed
  and how much there is.

**Versions**

- The version now comes from the release. The dashboard shows it for the hub and each worker, and
  says how to update a worker that has another one.
- `hive version` prints the version of the program, and `hive licenses` the licenses of everything in
  it.

**How to update**

Back up `data/hub` first. It holds the keys and the hub's model list. Update the hub, then each
worker. Keys, models and settings stay. Old and new versions work together in the meantime.

On the hub's machine, in the `hivellama` folder:

```bash
git fetch --tags && git checkout v1.3.0 && ./hive hub up
```

On a Mac worker, press Ctrl+C in its terminal first. Then, in the `hivellama` folder:

```bash
git fetch --tags && git checkout v1.3.0
rm bin/hive-worker && ./hive worker up
```

On a Linux worker, in the `hivellama` folder:

```bash
git fetch --tags && git checkout v1.3.0 && ./hive worker up
```

Workers from before this release show the version "unknown" until they are updated.

**Good to know**

- The Linux worker containers have not been tried on a real device yet, as far as we know.
- A worker on the hub's own machine gets no requests. Use another device.
