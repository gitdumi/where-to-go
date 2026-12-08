---
name: ship-to-pi
description: Ship where-to-go changes to the Raspberry Pi. Use when the user says commit and push, ship it, deploy, update the Pi, "push it", or asks how to get the latest version running at home. Runs the checks, rebuilds assets, commits, pushes main and explains the Portainer redeploy.
---

# Ship where-to-go to the Pi

The Pi runs where-to-go as a Portainer git stack from the separate
`home-server` repo. Its compose service builds the image straight from
`https://github.com/gitdumi/where-to-go.git#main` with `pull_policy: build`,
and the Dockerfile bakes `config.yaml` into the image. Shipping is therefore:
push where-to-go main, then the user clicks **Pull and redeploy** in Portainer.
The home-server repo only needs a push when the compose file itself changes.

## Steps

1. **Only ship when asked.** Commit or push only when the user asked for it in
   this turn or clearly approved it.
2. **Rebuild assets** if anything under `internal/web/src/` or the templates
   changed: `make assets`. Tailwind only emits the classes it finds in the
   templates, so a new utility class in `index.html` also needs this step.
   `internal/web/static/app.css` is committed, because the Docker build has no
   Node.
3. **Check:** `gofmt -l .` must print nothing, then `go vet ./... && go test ./...`.
   If anything fails, stop and show the output; don't ship a red build.
4. **Review what's going in:** `git status --short` and `git diff --stat`. Don't
   commit `events.db`, `.research/`, `bin/` or anything with secrets.
   `config.yaml` is committed on purpose, so secrets go in env vars instead
   (`EVENTS_REFRESH_TOKEN`, `EVENTS_NTFY_TOPIC`). If you see a token or password
   in it, stop and tell the user.
5. **Commit** on `main` (the user works on main directly) with a message that
   says what changed for the user, in plain words, e.g. "Save events as
   favorites". End it with the Co-Authored-By trailer given in the current
   system instructions.
6. **Push:** `git push origin main`.
7. **Tell the user:**
   - the commit hash and title
   - "In Portainer, open the where-to-go stack and click Pull and redeploy."
     It rebuilds from GitHub, which takes a few minutes on the Pi.
   - Something specific to check after the redeploy, e.g. "the star should be
     on every card". For a new source, check its scrape in the logs:
     `docker logs where-to-go 2>&1 | grep -i <source>`.
   - Hard reload if a style looks stale. Static files are served `no-cache`,
     but an already-open tab keeps the old CSS.

## If home-server changed too

Don't push the home-server repo (`/Users/vladu523/real-projects/home-server`)
yourself: an automatic safety check blocks it, and the user pushes it. Commit there only if asked,
then say it needs a push before the Portainer redeploy.

## Troubleshooting the Pi

- Data lives in `/home/pi/home-server/where-to-go_data` (mounted at `/data`,
  owned by uid 1000).
- The app listens on 8080 in the container (8085 on the host). Nginx Proxy
  Manager points `wtg.home.dumicat.cc` at `http://where-to-go:8080`, the
  container port, not 8085.
- "sources=N" in the startup log line tells you how many sources are enabled.
