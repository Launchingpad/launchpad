# Run Launchpad on CapRover

One one-click template installs everything. There is no second build step.

| App (name `launchpad`) | What it is | Public domain |
|---|---|---|
| `launchpad` | web app, sends `/api` to the API | `WEB_HOST` |
| `launchpad-api` | the API | none |
| `launchpad-files` | silo, the S3 API for attachments | `FILES_HOST` |
| `launchpad-db` | Postgres 16 | none |

The web app and the API share ONE host. The session cookie
(`__Host-odt_session`) belongs to one host only. Attachments need their own
host, because browsers use presigned URLs.

## Server size

Use a server with at least **2 GB of RAM**. CapRover itself uses about
400 MB, and Postgres, silo, the API and the web app share the rest. A server
with 1 GB of RAM runs out of memory when it loads a large move file (a 254 MB
file stopped the API with no error in the log). Use 4 GB if you plan to
restore a big install.

## Install

1. Create two DNS records that point at your CapRover server: `WEB_HOST` and
   `FILES_HOST` (for example `launchpad.example.com` and
   `launchpad-files.example.com`).
2. In CapRover open Apps, then One-Click Apps/Databases. Scroll to the
   bottom to the "TEMPLATE" box. Paste the full content of
   `deploy/caprover/one-click-app.yml` there and click Next.
3. Fill the form.
   - `Launchpad version` is a release such as `0.2.1`. The images
     `ghcr.io/launchingpad/launchpad-api` and `launchpad-web` must have that
     tag. There is no `latest`. The form also accepts `develop` and
     `develop-<7 hex characters>` (see "Track develop").
   - The template makes the random secrets for you, at the right length (the
     two encryption keys are 64 hex characters).
   - Keep the settings and backup keys. **Never change them** after the first
     start.
4. Click Deploy.
5. Add the domains. Open the app `launchpad` and add the domain `WEB_HOST`.
   Open the app `launchpad-files` and add the domain `FILES_HOST`. On both:
   enable HTTPS and tick "Force HTTPS".
6. **Check HTTPS on the files host.** Run
   `curl -sI https://<FILES_HOST>/minio/health/live`. The answer must start
   with `HTTP/2 200`, and curl must not report a certificate error. A browser
   shows a blank page at that address, and that is correct. Not yet tested on
   a real CapRover install (the health path is the one of the silo server;
   no one has run it here).

   Why it matters: the API makes presigned URLs on `https://<FILES_HOST>`
   (`S3_PUBLIC_ENDPOINT`). A files app without HTTPS shows a broken
   attachment picture, because a page on HTTPS blocks content from an HTTP
   host (mixed content). If the check passes but an upload fails in the
   browser, look at CORS. The variable `MINIO_API_CORS_ALLOW_ORIGIN` on the
   app `launchpad-files` must be exactly `https://<WEB_HOST>`.

## First run

Open the logs of the app `launchpad-api`. One line reads
`setup: open https://<WEB_HOST>/setup#<token>`. Open that link in your
browser. It is valid for 24 hours and works once. Do not share it.

A new link: restart the app `launchpad-api`.

Email sign-in needs mail. Until you set up mail, the sign-in page says "login
is not available on this server". The setup link needs no mail and logs you in.
Then open Settings, Platform, and set up mail (or fill in the two Postmark
fields in the template form).

To bring an existing install, use the "Restore" option on the setup page
instead (`docs/self-hosting.md`, move an install). Do not start a second
restore while the first one runs.

## Big uploads

A restore of a move file, and large attachments, pass through CapRover's own
nginx before they reach the web app. If an upload stops with "the result is
unknown", or the browser shows a 413 or a 504, look at CapRover's nginx
limits (request body size and timeouts) under Cluster, NGINX Configurations.
The web app's own nginx allows an unlimited restore upload on that one route.

## How the web app gets its config

The web app uses the stock web image. At start, its command writes the
production nginx config over the image's default one. That config comes from
`deploy/nginx/default.conf.template`, and the template file
`deploy/caprover/one-click-app.yml` holds a copy of it. Do not edit the copy.
Edit `deploy/caprover/one-click-app.yml.in` or the nginx file, then run
`deploy/caprover/gen-one-click.sh`. The test `deploy/caprover/test-one-click.sh`
fails when the generated file is out of date.

## Track develop

`develop` is a test channel, not a release. Use it only to try new work.
It can break, and a data migration in it may not be safe to undo.

The images `ghcr.io/launchingpad/launchpad-api` and `launchpad-web` get two
tags on each push to a `develop` branch of the public GitHub repository
(workflow `develop-images.yml`): `develop` (moves with each push) and
`develop-<short sha>` (fixed). There is no `latest`.

**The public repository has a `develop` branch only if the operator creates
and pushes one.** `scripts/export-public.sh` makes `master` only. Until a
`develop` branch is pushed to GitHub, the workflow does not run and no
develop image exists.

1. **Take a backup first.** The API runs the database migrations when it
   starts. There is no rollback: a newer schema stays after you go back to
   an older image. Make a `pg_dump` first (see "Backups" below).
   Off-site backup in the app does not work on CapRover.
2. **Install with `develop`.** Type `develop` in the `Launchpad version` field
   of the template. To pin one build, type `develop-` and the short sha
   (the tag on GHCR, for example `develop-a1ac4ad`).
3. **Deploy by image name, to move an existing install.** In CapRover open the
   app `launchpad-api`, then Deployment, "Deploy via ImageName".
   Enter `ghcr.io/launchingpad/launchpad-api:develop` and deploy. Do the same
   for the web app `launchpad`, with `ghcr.io/launchingpad/launchpad-web:develop`.
   The web app is built from the template's Dockerfile lines (its command
   writes the nginx config at start). Deploying a bare image replaces those
   lines and the command, so use "Deploy via Dockerfile" for the web
   app and paste the template's lines (`FROM ...launchpad-web:develop` and the
   `CMD`) instead. When you are not sure, change the `Launchpad version`
   by creating a new app from the template.
4. **Redeploy after a push.** A tag that moves is not pulled again by
   itself. Redeploy by hand: in each app open the Deployment tab and use
   "Deploy via ImageName" again with the same image name, or run
   `caprover deploy -i <image>` from the CLI. Neither way is tested.
   CapRover also has a Deployment Webhook, but it may be tied to the
   git-repository method and not re-pull an image-name deploy. That is
   unverified: check the webhook route on a live install before you rely on it.
5. **Both apps on the same commit.** The API and the web app must run the same
   build. Redeploy `launchpad-api` and `launchpad` together, after the
   `develop-images` run has pushed BOTH images. For a fixed pair, use the same
   `develop-<short sha>` for both.
6. **Keys.** See "Before you start" in the Update section. Never change the
   settings key or the backup key.

This procedure is NOT tested on a live CapRover install. The workflow, the
form check and the tag names are checked; the redeploy steps are not.

## Update

**Status: written from the repository. No one has tested it on a real
CapRover install.** A note "Not yet tested" below marks a step that is a
guess, not a result. Use the checklist at the end for the first real update,
and write down what you see.

What the repository tells us:

- The API app takes its image by name.
- The web app and the files app are built from `dockerfileLines`. The
  template sends those lines once, when it creates the apps. The web version
  is inside them.
- The web nginx config is in the variable `LAUNCHPAD_NGINX_CONF` of the app
  `launchpad`. The web command writes it to a file at each start.
- The API runs the database migrations at start. Migrations go forward only.

### Before you start

1. Read the release notes. Look for a change to
   `deploy/nginx/default.conf.template` and for new settings.
2. Pick an exact release tag, for example `0.2.2`. There is no `latest`.
   Check that BOTH images have the tag on GHCR:
   `ghcr.io/launchingpad/launchpad-api:<version>` and
   `ghcr.io/launchingpad/launchpad-web:<version>`.
3. Never change `SETTINGS_ENCRYPTION_KEY` or `BACKUP_ENCRYPTION_KEY`. A
   deploy keeps the environment variables of the app. Save the two values
   somewhere safe: a backup cannot be read without them.
4. Do the API step and the web step in one sitting. The two apps must run
   the same version. If the API step fails, stop. Do not deploy the web app.
5. Make the backup (next part).

### Back up the database first

Off-site backup does not work on CapRover (see "Backups" below). Use a
one-off dump from the CapRover server. In the commands, `launchpad` is your
app name. Run them as a user that can use Docker.

```
DB=$(docker ps -q -f name='^srv-captain--launchpad-db\.')
docker exec "$DB" pg_dump -U devops --format=custom devops > launchpad-before-<version>.dump
ls -l launchpad-before-<version>.dump
docker exec -i "$DB" pg_restore -l < launchpad-before-<version>.dump | head
```

The file must not be empty, and `pg_restore -l` must list tables. Copy the
file off the server. When attachments matter, also copy the files volume
`launchpad-files-data`. The database volume is `launchpad-db-data`. Check the
real volume names with `docker volume ls`. Not yet tested on a real CapRover
install.

### Update the API

Open the app `launchpad-api`, then Deployment. Use the box
"Deploy via ImageName". Enter `ghcr.io/launchingpad/launchpad-api:<version>`
and deploy. Then open the app logs. A good result: the migrations run, the
log shows no error, and the app is running.

### Update the web app

Read this first. The app `launchpad` has no visible Dockerfile in CapRover.
Use the box "Deploy via Dockerfile". Do NOT use "Deploy via ImageName" on
this app. It replaces the Dockerfile lines, and the `CMD` line is lost.
Without the `CMD` line, the web app does not write its nginx config, and it
is broken.

If the release changed the nginx config, do this FIRST, before the deploy.
Make the new value of the variable:

```
deploy/caprover/print-nginx-conf.sh launchpad
```

Run it from a checkout of the release. `launchpad` is your app name. It prints
the config with the API address filled in and with no indent. Open the app
`launchpad`, then App Configs, Environmental Variables. Replace the value of
`LAUNCHPAD_NGINX_CONF` with that output and save. Do not paste the block from
`one-click-app.yml`. It has `$$cap_appname` placeholders and a YAML indent,
and `/api` stops working. Not yet tested on a real CapRover install.

Then open Deployment and use "Deploy via Dockerfile". Paste these two lines
and replace `<version>`:

```
FROM ghcr.io/launchingpad/launchpad-web:<version>
CMD ["/bin/sh", "-c", "printf '%s\\n' \"$LAUNCHPAD_NGINX_CONF\" > /etc/nginx/templates/default.conf.template && exec /docker-entrypoint.sh nginx -g 'daemon off;'"]
```

These lines come from `deploy/caprover/one-click-app.yml.in`. A good result:
the app starts, the page loads and `/api` calls answer. Not yet tested on a
real CapRover install. We do not know where CapRover keeps the saved
definition of an app made from the template.

### Roll back

Migrations go forward only. An older API on a newer database may not start or
may misbehave. To go back, restore the dump from the backup, then deploy the
old version. Not yet tested on a real CapRover install.

1. Open the app `launchpad-api` and set the instance count to 0. This stops
   it.
2. Restore the dump into the database container. If you encrypted the dump
   with `age`, decrypt it first with `age -d`.

   ```
   DB=$(docker ps -q -f name='^srv-captain--launchpad-db\.')
   docker exec -i "$DB" pg_restore -U devops -d devops --clean --if-exists --no-owner < launchpad-before-<version>.dump
   ```

   `--clean` drops each object and creates it again. A database that the new
   release already migrated goes back to the state of the dump, with its old
   migration table. The other way is to stop `launchpad-db` and put back a
   copy of the volume `launchpad-db-data`.
3. Restore the files volume only if attachments changed since the backup.
4. Deploy the old version on BOTH apps. Use "Deploy via ImageName" on the
   API. Use "Deploy via Dockerfile" on the web app, with the old `<version>`.
   If the nginx config changed, put back the old `LAUNCHPAD_NGINX_CONF` too.
5. Set the API instance count back to 1. Check the logs.

The "Restore" option on the setup page is not for this. It takes a move file
into an EMPTY install. It does not take a `pg_dump` file.

### Checklist for the first real update

Run it on a spare install with a copy of the data. Write the result next to
each line.

- [ ] Backup: the dump is not empty, `pg_restore -l` lists tables, and you
      copied it off the server. The two keys are saved.
- [ ] API: the logs show the migrations and no error.
- [ ] Web: the page loads and `/api` calls answer 200.
- [ ] Same version: the Deployment tab of each app shows the same tag (the
      image name of the API, the `FROM` line of the web app). Settings shows
      no version.
- [ ] Nginx change: after the variable change and the deploy,
      `curl -sI https://<WEB_HOST>/` gives `HTTP/2 200`. Pass: 200 here and
      200 from `curl -sI https://<WEB_HOST>/api/v1/health`. Fail: a 502 or a
      404.
- [ ] Keys unchanged: Settings, Platform, Mail opens, and the saved values
      still show as saved.
- [ ] Rollback on the spare install: do "Roll back", then sign in.
- [ ] Files host: `curl -sI https://<FILES_HOST>/minio/health/live` gives
      `HTTP/2 200` (Install, step 6).

The update that adds full-text search builds four indexes when the app starts.
On a big install this can take minutes and writes wait. Build them first, see
"Search indexes" in [`deploy.md`](deploy.md).

## Limits

- `TRUSTED_PROXY_CIDRS` is not set by this template. CapRover's nginx sits
  in front of the app, so the app may see the proxy address as the client
  address. The per-client limits (sign-ups, invites, unsubscribe) can then
  count all clients as one. The steps in `docs/deploy.md` describe the
  compose network, not CapRover, and this guide does not know the right value
  yet. Set it only when you know the proxy address. A wrong value lets a
  client fake its address.
- There is no backup job and no off-site worker in this template. See
  "Backups" below.
- Mail is optional. Set the Postmark values in the template form, or later
  in the app.
- Postgres and silo data live in Docker named volumes on one CapRover node.
- This template has been tested piece by piece (nginx config, silo start
  script, API config check). It has had little testing on a full CapRover
  install.

## Backups

The CapRover template does NOT make database dumps and does NOT run the
off-site worker. Two services of the Docker Compose stack do those jobs
(`backup`, with `deploy/backup/backup.sh`, and `offsite`). The template has
neither, and CapRover has no scheduler.

What this means:

- Platform, Backups always shows "No local database dump finished in the last
  36 hours". That is correct: nothing makes `backup_dumps` rows.
- Off-site backup (a destination with a schedule) does NOT work on CapRover.
  The worker that sends the dumps is not there, and it needs a dump to send.
  Do not rely on the scheduled backups of the Backups page on this install.
- **Supported manual backup: Backups page, Download.** Open Settings,
  Platform, Backups and use "Download a backup now" (a platform admin who is
  a person). It makes one encrypted move file of the whole install and shows
  the passphrase one time. Save both, apart from each other. To restore, load
  the file on a fresh install of the same release at `/setup` ("Restore from
  a move file"). The file is a snapshot at one moment, it adds no row to the
  run history and the "no dump" warning stays. It is the same file as
  Settings, Platform, Move server. Tick "Include attachments" to add the
  uploaded files (bigger file). A large file goes through the CapRover
  proxy: raise its timeout and body limits, or leave attachments off. If the
  download fails, make a new file.
- Or make your own backups. Two ways:
  1. Prefer a `pg_dump` (below). The other way is a copy of the Docker volume
     `<app name>-db-data` (the name the template gives it; confirm the real
     name with `docker volume ls`). A plain copy of the live Postgres volume is NOT
     crash-consistent: stop the `launchpad-db` app first, copy, then start it
     again. The attachments are a separate volume,
     `<app name>-files-data` (confirm it with `docker volume ls`). A database restore does not bring
     them back, so copy that volume too.
  2. Run a dump from cron on the CapRover host, encrypted with `age`
     (https://age-encryption.org). Use your own public key and keep the
     private key off the server. Save this as
     `/usr/local/bin/launchpad-dump.sh` (mode 0755). `launchpad` in
     `srv-captain--launchpad-db` is a placeholder: use your app name.

     ```bash
     #!/usr/bin/env bash
     set -euo pipefail
     umask 077
     dir=/var/backups/launchpad
     recipient='age1yourpublickey...'
     mkdir -p "$dir"
     ids="$(docker ps -q -f name='^srv-captain--launchpad-db\.')"
     if [ "$(printf '%s\n' "$ids" | grep -c .)" -ne 1 ]; then
       echo "expected exactly one db container" >&2
       exit 1
     fi
     out="$dir/launchpad-$(date -u +%Y%m%dT%H%M%SZ).dump.age"
     trap 'rm -f "$out.partial"' EXIT
     docker exec "$ids" pg_dump -U devops --format=custom --compress=6 devops \
       | age -r "$recipient" > "$out.partial"
     size="$(wc -c < "$out.partial")"
     if [ "$size" -lt 1024 ]; then
       echo "dump is too small ($size bytes)" >&2
       exit 1
     fi
     mv "$out.partial" "$out"
     ```

     One crontab line (root) runs it each night at 03:15:

     ```
     15 3 * * * /usr/local/bin/launchpad-dump.sh
     ```

     The script checks the pipeline exit status and a minimum size. It cannot
     read the dump back, because only the private key can decrypt it. Copy the
     files off the server, and test a restore (`age -d`, then `pg_restore`)
     before you need it. The script does not prune old files. It makes no
     `backup_dumps` row, so the 36-hour banner stays on.
     **This recipe is untested on a live host.**
- Keep `BACKUP_ENCRYPTION_KEY` and `SETTINGS_ENCRYPTION_KEY`. A restore of a
  database dump needs both.

A real scheduled dump and off-site worker on CapRover are future work
(`docs/internal/decisions-T16-backups.md`, CapRover).
