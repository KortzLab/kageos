# Sites

The **Sites** app serves websites from this server through nginx, with
certificates from Let's Encrypt.

## Kinds of site

| Kind | Serves |
|---|---|
| Reverse proxy | An app on a local port, such as one installed from the Docker app, or another address. WebSocket connections are passed through. |
| Static files | A folder of HTML, CSS and other files. |
| PHP | A folder of PHP files, through PHP-FPM, which needs to be installed and running. |

If nginx is not installed, the app offers to install it with the system's
package manager.

## How KageOS changes nginx

Each site is one file, `/etc/nginx/conf.d/kageos-<domain>.conf`, marked as
managed by KageOS; edit sites in the app, not in the file. Domains, folders
and addresses are checked before they reach nginx's configuration. After
every change KageOS runs `nginx -t`; if nginx refuses the configuration, the
previous file is put back, nothing changes, and the app shows nginx's
message. Otherwise nginx is reloaded.

On Arch Linux, whose nginx does not read `conf.d`, KageOS adds that include
to `nginx.conf` once and keeps a copy of the original as
`nginx.conf.kageos-backup`.

## Certificates

**Get certificate** requests a certificate from Let's Encrypt for the site's
domain. Before that:

- the domain's A or AAAA record must point to this server, and
- port 80 must be open, in the server's firewall and the cloud provider's.

Let's Encrypt checks the domain by fetching a file KageOS places in
`/var/lib/kageos-webroot`. Requesting a certificate agrees to the
[Let's Encrypt Subscriber Agreement](https://letsencrypt.org/repository/).
Once issued, the site is served over HTTPS and plain HTTP redirects to it.

Certificates are kept in `/etc/ssl/kageos/<domain>/`, readable by root only,
and renewed automatically when they have less than 30 days left; KageOS
checks twice a day and records renewals and failures in the audit log. If a
request fails, the reason shows next to the site.

To receive expiry notices from Let's Encrypt, or to use another ACME
certificate authority, set in `/etc/kageos/kageos.toml`:

```toml
[acme]
email = "admin@example.com"
directory_url = "https://acme-v02.api.letsencrypt.org/directory"
```

## Uninstalling KageOS

Sites keep working after `kage uninstall`: their nginx files and
certificates stay. Certificates are no longer renewed, so they expire
within 90 days; renew them with another ACME client, such as certbot, before
then.
