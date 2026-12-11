# AGENTS.md

For coding agents working in this repo. The renderer behind `t10.yaml`: it checks a deployment's config against the module catalog in `modules/`, then writes Compose or Kustomize output from the images a release in `releases/` pins.

## Build and test

```bash
make lint      # go vet, gofmt
make test      # every test; docker compose and kubectl tests skip where those are missing
make ci        # what CI runs
make doc       # docs/modules.md from the catalog; make test fails when it's stale
```

## Read first

- `README.md`
- `docs/config.md`, `docs/module-files.md`, `docs/releases.md`
- `../openspec/changes/add-deploy-config/` while that change is open, and `../openspec/specs/deploy/` once it's archived

## Rules

- This repo is public: module files name public images and placeholder development secrets only. A private add-on (t10-ops, t10-sessions) keeps its module file in its own repo and comes in through `module_paths`.
- The renderer's code knows no module by name except `core`. What a module adds to the shared lists (`MODULE_URLS`, grants, runtimes, agent tables) is data in its module file.
- A module file's `required_env` lists the settings its service refuses to start without, taken from that service's `internal/config`. A service change that adds one updates the module file in the same change.
- A new module or setting regenerates `docs/modules.md` (`make doc`).
- Every doc under `docs/` starts with front matter: `title`, `audience` (consumer, contributor or operator), `kind` (guide, reference, design or record), `status` and `summary`. Plans, reviews and validation logs go in `docs/records/`. The workspace's `make check` (`scripts/check-docs.py`) holds this and checks relative links.
- This repo is its own project inside the t10 workspace: it builds with nothing from the workspace. The workspace's `ARCHITECTURE.md` is the high-level design, and wins where they disagree.
