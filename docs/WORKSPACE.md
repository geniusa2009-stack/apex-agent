# Multi-file workspace engineering

APEX can change a real project (several files, several languages) inside an authorized directory, prove the change with the project's own build/tests, and undo it.

## Authorizing a project

Only directories listed in `APEX_WORKSPACE_PATHS` (colon-separated, default `data/workspace`) can be touched. Paths are resolved with symlinks before every check; an edit path must be relative, contain no `..`, and resolve inside the project. Anything else is rejected before a file is read.

Mention the project path in the request (English, Arabic or mixed). `~` is expanded:

```
In the project ~/code/billing the totals are wrong when a discount is 100%; fix it so the tests pass
في المشروع ~/code/billing دالة Add غلط، صلحها علشان التستات تعدي
```

## Pipeline (plan `inspect-plan-edit-verify`)

| Step | Tool | What happens |
|---|---|---|
| 1 | `workspace.inspect` | Files, languages, frameworks, manifests (`go.mod`, `package.json`, `pyproject.toml`, `pubspec.yaml`, `Makefile`…), git status, and the build/test/lint commands detected for the project. |
| 2 | `workspace.test` (baseline) | Runs the project's tests **before** editing, so the report can say "baseline: fail → after: pass" instead of guessing. |
| 3 | `workspace.context` | Selects the source files most relevant to the request (terms from the request matched against file paths and contents), within a size budget. The baseline test output reaches the model separately. |
| 4 | `llm.project_edit` | The model writes a short plan and minimal edits in a strict format (below). It never writes files itself. |
| 5 | `workspace.preview` | Parses the edits, validates every path, requires each SEARCH block to match **exactly once**, and produces unified diffs. Nothing is written. |
| 6 | `workspace.apply` | Re-hashes every target file and aborts if anything changed since the preview (your own edits are never overwritten). It backs up the originals, writes atomically, and records a rollback manifest. **Deletions require explicit approval.** |
| 7 | `workspace.test` (after) | Runs the tests on a sandboxed copy of the project. |
| 8 | `answer.compose` | Reports the changed files, the diffs, the baseline vs after test results, and the rollback id. |

### Repair is evidence-driven

- If a preview fails (for example, a SEARCH text is not in the file), the next `llm.project_edit` call receives the exact edit error.
- If the after-tests fail, it receives the real test output plus the previous diff, and the new change set is previewed, applied and tested again.
- An identical failed action is never repeated.
- Repairs stop at the retry budget, and the task then reports what failed. It never claims success without passing tests.

### Edit format

```
Plan:
- fix Add

FILE: calc/calc.go
<<<<<<< SEARCH
	return a - b
=======
	return a + b
>>>>>>> REPLACE

NEW FILE: calc/doc.go
package calc // Package calc does arithmetic.

DELETE FILE: old/unused.go
```

## Test execution

- Tests run in the Python sandbox on a **copy** of the project (`.git`, `node_modules`, virtualenvs and build outputs are skipped; `node_modules` is symlinked read-only).
- They run with no network, writes limited to the temporary copy, CPU/memory/time limits, and a minimal environment (no API keys).
- Only whitelisted programs may run: `go python3 python node npm dart make cargo gcc clang g++ clang++ bash sh`.

| Project | Test command detected |
|---|---|
| Go (`go.mod`) | `go test ./...` (build `go build ./...`, lint `go vet ./...`) |
| Node (`package.json`) | `npm test --silent` when a test script exists, else `node --test` |
| Python | `python3 -m unittest discover -v` (lint `python3 -m compileall -q .`) |
| Dart (`pubspec.yaml`) | `dart test` |
| Makefile | `make test` when nothing more specific exists |

## Rollback

Every applied change set has an id (`cs_…`), shown in the task result and in the dashboard's **Workspace changes** panel, which also shows the per-file diffs.

```bash
curl -X POST localhost:7070/api/v1/workspace/rollback/cs_88a3dfe4e6de
```

Or click **Roll back** in the dashboard; it asks for confirmation first. Rollback checks every file before writing anything: if a file was edited after the apply, it answers `409 conflict` and leaves everything untouched, so your later edits are never overwritten (`TestRollbackRefusesToOverwriteLaterUserEdits`). Go SDK: `client.RollbackWorkspace(ctx, id)`. Rollback ids are base-named and the manifest root is re-validated against the authorized workspaces, so an id cannot point outside them.

## Tests

- `tests/workspace_test.go` covers five scenarios:
  - Go fix with edit-error repair and rollback;
  - JavaScript repair from failing tests (Arabic request);
  - Python new file with path traversal rejected;
  - deletion requires approval;
  - conflict detection and confinement.
- `tests/security_test.go` covers rollback path traversal.
- Live (Ollama) behaviour is measured by the programming benchmark, not by these tests, which use a scripted model.
