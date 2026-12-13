# Deploys

The **Deploys** app runs apps from Git repositories as systemd services:
Node.js, Python, PHP or anything with a command that starts it.

## Adding an app

Give the repository's HTTPS address and branch, and for a private
repository an access token with read access, such as a GitHub fine-grained
token. Choose the runtime to fill in usual build and start commands, and
adjust them:

- **Build command**: runs in the checkout after every fetch, such as
  `npm ci && npm run build`. Leave it empty if nothing needs building.
- **Start command**: starts the app and keeps running, such as
  `exec npm start`. The app gets its port as `PORT`.
- **Run as**: the Linux user the build and the app run as. Use a regular
  user, not root.
- **Environment**: `KEY=value` lines, stored encrypted and given to the
  app's service.

The commands run on the server, so adding or editing an app needs change
access to Sites and to the terminal.

## Deploying

**Deploy** clones the repository, or fetches the branch's latest commit,
runs the build as the app's user, writes the service
`kageos-app-<name>.service` and restarts it. A deploy counts as done only if
the app is still running a few seconds later; if it stops, the deploy fails
with the last lines of its log. The app list shows each app's state, the
commit it runs and why the last deploy failed.

To make the app reachable under a domain, add a reverse proxy site to its
port in the Sites app.

## Deploying on push

Each app has a webhook secret, shown once when the app is added or a new one
is made. Add a webhook to the repository with the payload URL
`https://<this server>/api/hooks/apps/<name>` and that secret:

- GitHub: Settings, Webhooks, Add webhook; content type
  `application/json`; just the push event.
- GitLab: Settings, Webhooks; put the secret in Secret token.
- Anything else: send a POST with `X-KageOS-Signature: sha256=<hex HMAC-SHA256
  of the body>`.

Pushes to other branches, and GitHub's test ping, do not deploy. Requests
with a wrong signature are refused and recorded in the audit log.

## Where things are

| Path | Holds |
|---|---|
| `/srv/kageos-apps/<name>` | The checkout, owned by the app's user. |
| `/etc/kageos-apps/<name>.env` | The environment, readable by root only. |
| `/etc/kageos-apps/<name>.start` | The start command. |
| `/etc/systemd/system/kageos-app-<name>.service` | The service. |

These are outside KageOS's own folders, so apps keep running if KageOS is
uninstalled.
