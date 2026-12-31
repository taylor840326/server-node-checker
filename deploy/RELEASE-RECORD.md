# Release Record

All times are Asia/Shanghai (UTC+8). Releases are published by the GitHub Actions `Release` workflow on tag push; the executor for each entry is GitHub Actions under owner `taylor840326`.

| Release tag | Commit | Artifact digest (SHA-256) | Release link | Executor | Release time | Result |
|---|---|---|---|---|---|---|
| `v0.6.0` (server-node-checker) | `d07be9df2028cf89e1539d98aa1a63c3b902a27f` | `snc-linux-amd64`: `16eaff7e87d5c282c3a65d16c0e0846835dddbd8929c2800630eb7866c5c0c74` (12,193,976 B)<br>`snc-linux-arm64`: `2087adc15cdb9c45c4b44a852434263c67647313b52728a6a4d249720f38e5f1` (11,534,520 B)<br>`SHA256SUMS`: `b0970f4c763111e138dbc967e6c6184151cbafff6bf181df784ab1fc0ecf9c50` (164 B) | [v0.6.0](https://github.com/taylor840326/server-node-checker/releases/tag/v0.6.0) | GitHub Actions (`Release`, run [52952894749](https://github.com/taylor840326/server-node-checker/actions/runs/52952894749)) | 2026-12-31 19:04:15 | ✅ success, assets verified |
| `plugins-v0.1.5` (server-node-checker-plugins) | `d2b770334b4221d66c41cabba679453c979ae5ff` | `iperf2` plugin<br>`snc-plugin-iperf2-linux-amd64`: `e809e898e7dd2dd8396abb113212bad2ba9a4d13c3e13efdd0cd1169d1752275` (3,592,376 B)<br>`snc-plugin-iperf2-linux-arm64`: `adb591f397ed5a351e59461273a407a8ad46ec4a347015179b9b070044f324a6` (3,473,592 B)<br>All 30 plugin binaries + `SHA256SUMS` (`5a4a0335080797ae3621c4912013dde6429da8f32fb9987f3584fa99c4218556`, 2,922 B) published | [plugins-v0.1.5](https://github.com/taylor840326/server-node-checker-plugins/releases/tag/plugins-v0.1.5) | GitHub Actions (`Release`, run [52953129213](https://github.com/taylor840326/server-node-checker-plugins/actions/runs/52953129213)) | 2026-12-31 19:05:50 | ✅ success, assets verified, catalog pinned |

## Verification evidence

### server-node-checker `v0.6.0`

- Tag: annotated `v0.6.0` pushed to `origin` (`* [new tag] v0.6.0 -> v0.6.0`), pointing at `d07be9df2028cf89e1539d98aa1a63c3b902a27f` on `main`.
- `Release` run 52952894749: `go test -count=1 ./...`, linux/amd64 + linux/arm64 build, `SHA256SUMS`, release publish — **success** (finished 2026-12-31T11:04:19Z).
- Downloaded release assets into `/tmp/snc-v060-release`; `shasum -a 256 -c SHA256SUMS` → both `snc-linux-amd64` and `snc-linux-arm64` **OK**. Release body is bilingual and contains both English and Chinese sections (4,851 chars at publish).
- `CI` on `main`:
  - Tag commit `d07be9d` run [52952883452](https://github.com/taylor840326/server-node-checker/actions/runs/52952883452): `test & cross-compile` success; `e2e shortened check` **failed** because the CI e2e script parsed `dist/e2e-report.json` as JSON while the product now defaults to Markdown (script did not pass `--report-format json`).
  - Fix commit `59f3539ecfc9163f4b6e5afad6ecf4595fe65d0b` (`ci(e2e): request JSON report format explicitly when parsing reports`) adds `--report-format json` in `.github/workflows/ci.yml`, `tests/e2e/container-run.sh`, `tests/e2e/multinode-run.sh`; no product code change after the tag.
  - CI run [52953378913](https://github.com/taylor840326/server-node-checker/actions/runs/52953378913) on `59f3539`: **success** (both `test & cross-compile` and `e2e shortened check`, finished 2026-12-31T11:09:15Z).
- Local QA before tag: `gofmt -l` clean, `go vet ./...` clean, `go test -race -count=1 ./...` all packages ok, static linux/amd64 build ok.
- Release notes: `.github/release-notes/v0.6.0.md` (bilingual, compare link `v0.5.1...v0.6.0`); release body synced after adding the e2e-format bullet.

### server-node-checker-plugins `plugins-v0.1.5`

- Tag annotated pointing at `d2b770334b4221d66c41cabba679453c979ae5ff`; plugin release workflow checks out main `v0.6.0` SDK.
- `CI` run [52953066933](https://github.com/taylor840326/server-node-checker-plugins/actions/runs/52953066933) on `d2b7703`: **success**.
- `Release` run [52953129213](https://github.com/taylor840326/server-node-checker-plugins/actions/runs/52953129213): **success**; 31 assets (15 plugins × 2 platforms + `SHA256SUMS`).
- Release workflow pinned catalog: commit `c907c77b0515c96564c058bdbc8fb0623a5d8c57` (`catalog: pin plugins-v0.1.5 checksums`) on plugin `main` — `releaseTag: plugins-v0.1.5`, `minSncVersion: v0.6.0`, all 30 asset SHA-256 values refreshed; fast-forwarded locally with `git pull --rebase`.
- Downloaded `SHA256SUMS` and `snc-plugin-iperf2-linux-{amd64,arm64}` from the release; `shasum -a 256 -c` → both **OK**; `SHA256SUMS` has 30 entries, matching catalog values spot-checked for `iperf2` and `amd-numa` (e.g. `amd-numa-linux-amd64`: `8df863328a02e6ab62b33c06bc8aa4a8ffccf9ffc26f88605a35b0947fa345d7`).
- Local QA before tag: `gofmt -l cmd plugins` clean, `go vet ./...` clean, `go test -race -count=1 ./...` + root conformance package ok (with `GOWORK` replacing SDK `v0.6.0`).
- Release notes: `.github/release-notes/plugins-v0.1.5.md` (bilingual, compare link `plugins-v0.1.4...plugins-v0.1.5`).
- `server-node-scenarios` was **not** modified or released in this round, as agreed.
