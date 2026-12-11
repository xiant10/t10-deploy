# t10-deploy

One file says what a t10 deployment runs. `t10-deploy` checks it, then writes plain Docker Compose or a Kustomize overlay, and starts it.

```yaml
# t10.yaml
target: compose            # or kubernetes
release: v2026.12.10.3     # one pin set for every image
modules:
  ti: on                   # needs gateway, which is turned on for it
  knowledge: on
  voice: {stt: openai, tts: openai}
  console: on
```

```sh
./t10 plan     # what would run and why; starts nothing
./t10 render   # writes .t10/compose.yml (or .t10/k8s/) and the files beside it
./t10 up       # renders, then docker compose up -d --wait (or kubectl apply)
```

`./t10` comes with [t10-quickstart](https://github.com/xiant10/t10-quickstart). It runs this repo's image, so a machine needs only Docker. From a checkout you can also run `go run ./cmd/t10-deploy plan -f t10.yaml`.

## What you choose

- **Modules.** `core` (workbench, sign-in, tasks, the Pi Assistant) always runs. The others are `gateway`, `control`, `tools`, `ti`, `knowledge`, `memory`, `automations`, `sandbox`, `voice`, `console` and `external-agents`. A module that needs another turns it on and says why; a soft link between two modules is wired only when both are on. [docs/modules.md](docs/modules.md) lists each one with its settings.
- **Target and mode.** `compose` or `kubernetes`; `local` (dev secrets, ports on loopback) or `production` (secrets generated once into `~/.t10/<name>/`, public addresses from `expose`).
- **Secrets stay out of the file.** A key is written `${NAME}` and comes from `.env` or the environment. Rendered output never holds a secret t10 generated.

[docs/config.md](docs/config.md) is the full reference.

## What it writes

- **Compose:** one self-contained Compose file and a `config/<name>/` folder with auth-server's `clients.yaml`, the first agent routes, the database list and permission catalogs. `docker compose -f .t10/compose.yml logs agent-ti` works as on a hand-written file.
- **Kubernetes:** a `kustomization.yaml` naming the manifests of the modules that are on, from each component repo's `deploy/k8s/`, the release's images and the wired settings as patches. Secrets go into a kustomization in the state directory.

## Adding a module

A module is one YAML file: its services, what it needs, its settings and what it provides (a workbench module, an MCP server, a harness, OAuth clients). [docs/module-files.md](docs/module-files.md) has the format. An add-on in another repo ships its own and is named under `module_paths`.

## License

Apache License 2.0. See [LICENSE](LICENSE).
