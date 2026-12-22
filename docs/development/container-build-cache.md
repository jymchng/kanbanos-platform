# Container build caching

Both images are built so a source-only change reuses the dependency layers.

## Server image (`Dockerfile`)

1. `COPY go.mod go.sum` and `go mod download` come before the source copy.
2. `go mod download` and `go build` use BuildKit cache mounts
   (`/go/pkg/mod`, `/root/.cache/go-build`), so modules and compiled packages
   survive across builds even when a layer is invalidated.
3. `.dockerignore` excludes `web`, `docs`, `tests`, `scripts`, `examples`,
   Markdown and the Makefile: changes there no longer invalidate the source
   layer.

## Web image (`web/Dockerfile`)

1. `COPY package.json package-lock.json` then `npm ci` (locked tree, matching CI).
2. `npm ci` uses a `/root/.npm` cache mount before the source copy.
3. `web/.dockerignore` excludes `node_modules`, `dist`, `coverage` and logs from
   the build context.

## Measured timings

Measured on this machine (overlayfs, BuildKit, warm base images), `docker build`
wall clock:

| Image | Cold (`--no-cache`) | Source-only change |
|---|---|---|
| Server (`Dockerfile`) | 36 s | 6 s |
| Web (`web/Dockerfile`) | 20 s | 14 s |

On the source-only rebuilds, `go mod download` and `npm ci` reported `CACHED`;
only the compile/build step re-ran. "Cold" here means no layer cache: BuildKit
cache mounts are intentionally persistent, so they may still be warm.

The web build keeps the bundle-budget check (`npm run build` runs
`check-web-budget.mjs`), so a cached dependency layer cannot hide a budget
regression.

Reproduce:

```bash
docker build --no-cache -t kb-go-cold .
docker build -t kb-go-warm .            # after editing one Go file
docker build --no-cache -t kb-web-cold web/
docker build -t kb-web-warm web/        # after editing one web file
```
