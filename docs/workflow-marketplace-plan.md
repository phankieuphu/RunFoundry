# Plan: install workflows from a marketplace

Status: future work. Nothing here is built yet.

## Goal

A user opens a **Marketplace** tab, browses community workflows, previews one
(its steps, providers and prompts), and clicks **Install**. The workflow then
appears in the catalog next to the bundled and user-created ones and runs the
same way. Later the user can **update** or **uninstall** it.

## What exists today

| Concern | Current behaviour | Where |
| --- | --- | --- |
| Bundled workflows | `*.yaml` embedded at build time | [workflows/embed.go](../workflows/embed.go) |
| User workflows | `$UserConfigDir/ai-workflow-runner/workflows/*.yaml`, or the `-workflows` dir | [application.go](../internal/application/application.go) `serve` |
| Parsing | Strict YAML (`KnownFields(true)`), 1 MiB limit, one document per file | [yaml/load.go](../internal/adapters/yaml/load.go) |
| Validation | Version 1, ID pattern, 1–100 steps, known providers, valid placeholders and timeouts | `RunService.Validate` in [run.go](../internal/domain/services/run.go) |
| Saving | Writes to a temp file, then `os.Link`, which **never overwrites** | [yaml/save.go](../internal/adapters/yaml/save.go) |
| Catalog in memory | `handler.definitions` map + sorted `names`, guarded by `mu` | [handler/workflows.go](../internal/adapters/http/handler/workflows.go) |
| Run history | Each `Run` stores a copy of its `Definition` | [entity/run.go](../internal/domain/entity/run.go) |
| Provider sandbox | codex `--sandbox read-only`, claude `--tools ""`, agy `--sandbox` | [aiprovider/cli.go](../internal/adapters/aiprovider/cli.go) |

What this means for the design:
- An installed workflow is just another YAML file, so loading, validation and
  running need no changes.
- Runs keep their own copy of the definition, so update and uninstall cannot
  break run history or retries.
- `entity.Definition` is parsed strictly, so provenance (where a workflow came
  from, which version) **must not** go into the workflow YAML. It goes in a
  separate file instead (see below).
- `yaml.Save` cannot overwrite a file, so update needs a new replace function.

## Design

### 1. Marketplace index (remote, read-only)

A marketplace is a static JSON file served over HTTPS. The first version can be
a GitHub repo served via raw URLs, so no backend is needed.

```json
{
  "schema": 1,
  "name": "Official",
  "workflows": [
    {
      "id": "boxing-lesson",
      "name": "Boxing lesson video",
      "description": "Outline → script → Google Flow scene prompts",
      "author": "example",
      "version": "1.2.0",
      "providers": ["codex", "claude", "antigravity"],
      "tags": ["video", "fitness"],
      "url": "https://raw.githubusercontent.com/<org>/<repo>/<commit>/workflows/boxing-lesson.yaml",
      "sha256": "9f2c…",
      "size": 812
    }
  ]
}
```

- `url` should point at a fixed commit so the bytes cannot change behind the
  checksum.
- `version` is semver and is only used to detect updates.
- One default source is built in. More can be added with a repeatable
  `-marketplace <url>` flag, or later in settings.

### 2. Installed-workflows lock file (local)

Installed workflows go in their own directory, next to the user-created ones:

```
$UserConfigDir/ai-workflow-runner/
  workflows/            # created in the UI (existing)
  installed/
    boxing-lesson.yaml
    installed.json      # provenance, written atomically
```

```json
{
  "boxing-lesson": {
    "source": "https://…/index.json",
    "version": "1.2.0",
    "sha256": "9f2c…",
    "installedAt": "2026-12-11T10:00:00Z"
  }
}
```

A separate directory keeps origins clear: uninstall only ever deletes files
under `installed/`, and user-authored files are never touched. Why a file
instead of Postgres: workflows are file-based today, and the YAML and its
provenance should move together. Revisit this if workflows ever move into the
database.

### 3. Domain and ports

New entities in `internal/domain/entity/marketplace.go`:
- `MarketplaceEntry`: the index fields above.
- `Installed`: one lock-file entry.
- `WorkflowOrigin` enum: `bundled | user | installed`. The catalog API returns
  it so the UI can show badges and hide uninstall for workflows that weren't
  installed.

New ports:

```go
type MarketplaceSource interface {
    Index(ctx context.Context) ([]entity.MarketplaceEntry, error)
    Fetch(ctx context.Context, e entity.MarketplaceEntry) ([]byte, error) // verifies size + sha256
}

type InstalledStore interface {
    List() (map[string]entity.Installed, error)
    Install(def entity.Definition, meta entity.Installed) error   // fails if the ID exists
    Replace(def entity.Definition, meta entity.Installed) error   // for update
    Remove(id string) error
}
```

`MarketplaceService` (domain) ties these together with `RunService.Validate`
and the in-memory catalog.

### 4. Install flow

1. `GET /api/marketplace` merges the index with the lock file and the catalog.
   Each entry gets a status: `available | installed | update-available |
   conflict` (the ID is taken by a bundled or user workflow).
2. `GET /api/marketplace/{id}/preview` fetches the YAML, checks size ≤ 1 MiB
   and the sha256, parses it with the existing strict reader (make
   `yaml.read` callable on `[]byte`), runs `Validate`, and returns the steps
   and prompts **without saving**.
3. `POST /api/marketplace/{id}/install` runs the same checks again, then under
   `handler.mu`: rejects ID conflicts (409), calls `InstalledStore.Install`,
   and adds the workflow to `definitions` and `names`.
4. The new workflow shows up in the Catalog with an "Installed · v1.2.0" badge.

Validation fails if a workflow uses a provider this install doesn't have. The
UI should show why ("needs provider X") instead of offering a broken install.

### 5. Update and uninstall

- **Update** (`POST /api/marketplace/{id}/update`): fetch, verify and validate
  as for install, then call `Replace`. `Replace` writes a temp file and does
  `os.Rename` (atomic replace), then rewrites `installed.json` the same way.
  Show a diff of the prompts before confirming.
- **Uninstall** (`DELETE /api/marketplace/{id}`): only allowed when the origin
  is `installed`. Removes the YAML and the lock entry, then removes the
  workflow from the catalog. Past runs are unaffected because they store their
  own copy.
- **Fork**: "Copy to my workflows" saves it with a new ID through the existing
  `POST /api/workflows`, so the user can edit it without losing it on update.

### 6. Startup loading

In `serve`, load bundled, then `workflows/`, then `installed/` (the last one
via `InstalledStore`). Keep the existing rule that a duplicate ID stops
startup with an error, plus one exception: if a bundled workflow and an
installed one share an ID, log a warning and keep the bundled one, so an
upgrade that newly bundles a workflow can't stop the server from starting.

If `installed.json` is missing or corrupt, still load the YAML files and treat
them as installed with unknown provenance. Don't refuse to start.

### 7. Security

The provider CLIs already run sandboxed with no tools, so a malicious workflow
can mostly only produce misleading text. Even so:
- HTTPS only, checksum required, 1 MiB size limit, strict parsing, and the
  existing `Validate`.
- Always show the full prompts before install or update. Never install
  silently, and never auto-update.
- Don't follow redirects to other hosts, and set a fetch timeout (around 10 s).
- **Invariant to protect:** if a future provider change grants tools, network
  or write access, marketplace workflows become a prompt-injection path into
  the user's machine. Gate that behind a per-workflow trust flag before
  shipping such a change.
- Later: signed indexes (minisign/cosign) and a "verified publisher" badge.

### 8. Web UI

- New route `/marketplace` (`MarketplaceView.vue`): search, tag filter, cards
  with provider chips and status buttons.
- A preview drawer that reuses `StepList.vue` to show steps and prompts.
- In `CatalogView.vue`: origin badges, and Update/Uninstall actions on
  installed workflows.
- New calls in `api/client.ts` for the endpoints above.

### 9. Publishing (later phase)

Out of scope for v1. Publishing is a PR to the marketplace repo. CI there runs
the same strict parser and validator (ship it as `go run ./cmd/validate`) and
regenerates `index.json` with checksums.

## Delivery slices

1. **Refactor**: split `yaml.read` into a function that parses bytes, add
   `yaml.Replace` (rename-based), and add `Origin` to the catalog JSON. No
   behaviour change.
2. **Local install**: `InstalledStore` + lock file + startup loading +
   uninstall endpoint. Test it by installing from a local `file://` index.
3. **Remote source**: HTTP `MarketplaceSource` with checksum and size checks,
   `-marketplace` flag, list/preview/install endpoints.
4. **UI**: Marketplace view, preview drawer, catalog badges.
5. **Update flow**: version comparison, prompt diff, `Replace`.
6. **Hardening**: signatures, a validator CLI for the marketplace repo's CI.

## Tests to add

- Checksum mismatch, oversize file, multi-document YAML, unknown field and
  unknown provider are all rejected before anything is written.
- An ID that conflicts with a bundled or user workflow returns 409 and writes
  nothing.
- Install → restart → the workflow still loads with its origin `installed`.
- Uninstall removes only the `installed/` file. It is refused for bundled and
  user workflows.
- Update is atomic: a simulated failure during the write leaves the old
  version in place.
- Retrying a run whose workflow was uninstalled still works (it uses the
  stored copy).

## Open questions

- Should the marketplace list workflows needing providers the user hasn't set
  up (shown greyed out), or hide them?
- One official source only, or third-party sources from day one?
- Is `-workflows <dir>` mode (a custom directory) compatible with installs,
  or should installs require the default config directory?
